package main

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const restoreBackupSuffix = ".before-restore"

// parseRestoreArgs 解析 `restore <src> --yes`：恢复会覆盖当前库，必须显式确认。
func parseRestoreArgs(args []string) (src string, yes bool, err error) {
	for _, arg := range args {
		switch {
		case arg == "--yes":
			yes = true
		case strings.HasPrefix(arg, "-"):
			return "", false, fmt.Errorf("restore: 未知参数 %s", arg)
		case src == "":
			src = arg
		default:
			return "", false, fmt.Errorf("restore: 只接受一个数据库路径")
		}
	}
	if src == "" {
		return "", false, fmt.Errorf("用法: batteryd restore <数据库路径> --yes")
	}
	return src, yes, nil
}

// restoreDatabase 先从输入生成并验证独立快照，再备份和替换目标库。
// 调用方必须确保 daemon 已停止并持有锁。
func restoreDatabase(src, dst string) (int64, error) {
	return restoreDatabaseWithReplace(src, dst, os.Rename)
}

func restoreDatabaseWithReplace(src, dst string, replace func(string, string) error) (int64, error) {
	srcInfo, err := databaseSourceInfo(src)
	if err != nil {
		return 0, err
	}
	if err := checkSnapshotTarget(src, srcInfo, dst); err != nil {
		return 0, err
	}
	stage, cleanup, err := newSnapshotStage(dst)
	if err != nil {
		return 0, err
	}
	keepStage := false
	defer func() {
		if !keepStage {
			cleanup()
		}
	}()

	n, err := stageRestoreSource(src, stage)
	if err != nil {
		return 0, fmt.Errorf("源库校验失败：%w", err)
	}
	// 输入可能就是默认回滚备份。先把输入制成独立快照，才能更新回滚备份。
	rollbackPath := dst + restoreBackupSuffix
	var previousRollback string
	if info, err := os.Lstat(dst); err == nil {
		if !info.Mode().IsRegular() {
			return 0, fmt.Errorf("当前数据库必须是普通文件：%s", dst)
		}
		if err := checkSnapshotTarget(dst, info, rollbackPath); err != nil {
			return 0, err
		}
		target, err := lockRestoreTarget(dst)
		if err != nil {
			return 0, fmt.Errorf("无法独占当前数据库，请关闭占用后重试：%w", err)
		}
		defer target.Close()
		rollback := filepath.Join(filepath.Dir(stage), "rollback.db")
		if _, err := writeDatabaseSnapshot(target, rollback, true, copySQLiteSnapshot); err != nil {
			return 0, fmt.Errorf("恢复前备份当前库失败：%w", err)
		}
		// 无论本次恢复源在哪里，主库换入之前都保留上一份回滚备份。
		if info, err := os.Lstat(rollbackPath); err == nil {
			if !info.Mode().IsRegular() {
				return 0, fmt.Errorf("回滚备份必须是普通文件：%s", rollbackPath)
			}
			previous, err := lockRestoreTarget(rollbackPath)
			if err != nil {
				return 0, fmt.Errorf("无法独占回滚备份：%w", err)
			}
			defer previous.Close()
			previousRollback = filepath.Join(filepath.Dir(stage), "previous-rollback.db")
			if _, err := writeDatabaseSnapshot(previous, previousRollback, true, copySQLiteSnapshot); err != nil {
				return 0, fmt.Errorf("保留旧回滚备份失败：%w", err)
			}
			if err := previous.Close(); err != nil {
				return 0, fmt.Errorf("关闭回滚备份失败：%w", err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return 0, fmt.Errorf("读取回滚备份失败：%w", err)
		}
		if err := replaceSnapshotFile(rollback, rollbackPath, os.Rename); err != nil {
			return 0, fmt.Errorf("发布恢复前备份失败：%w", err)
		}
		// SQLite 可在 EXCLUSIVE 模式下保留回滚日志，关闭连接后才清理。
		// restore 仍持有 daemon 锁，换入前还会检查目标辅助文件。
		if err := target.Close(); err != nil {
			return 0, preservePreviousRollback(previousRollback, rollbackPath, &keepStage,
				fmt.Errorf("关闭当前数据库失败：%w", err))
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return 0, fmt.Errorf("读取当前数据库失败：%w", err)
	}
	if err := replaceSnapshotFile(stage, dst, replace); err != nil {
		return 0, preservePreviousRollback(previousRollback, rollbackPath, &keepStage,
			fmt.Errorf("替换数据库失败：%w", err))
	}
	return n, nil
}

func preservePreviousRollback(previousRollback, rollbackPath string, keepStage *bool, failure error) error {
	if previousRollback != "" {
		if err := replaceSnapshotFile(previousRollback, rollbackPath, os.Rename); err != nil {
			*keepStage = true
			return errors.Join(failure, fmt.Errorf("还原回滚备份失败，旧回滚备份保留在 %s：%w", previousRollback, err))
		}
	}
	return failure
}

func stageRestoreSource(src, dst string) (int64, error) {
	source, err := openSnapshotDatabase(src, "ro")
	if err != nil {
		return 0, err
	}
	defer source.Close()
	n, err := writeDatabaseSnapshot(source, dst, false, copySQLiteSnapshot)
	if err != nil {
		return 0, err
	}
	db, err := openSnapshotDatabase(dst, "ro")
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var businessTables int
	if err := db.QueryRow(`SELECT COUNT(*) FROM main.sqlite_schema
		WHERE type = 'table' AND name IN ('kv', 'sessions')`).Scan(&businessTables); err != nil {
		return 0, err
	}
	if businessTables != 2 {
		return 0, errors.New("缺少电池记录业务表")
	}
	if _, err := db.Exec(`SELECT k, v FROM main.kv LIMIT 0;
		SELECT start_ts, end_ts, valid FROM main.sessions LIMIT 0`); err != nil {
		return 0, fmt.Errorf("电池记录业务表结构不完整：%w", err)
	}
	version, err := readUserVersion(db)
	if err != nil {
		return 0, err
	}
	if version > currentSchemaVersion {
		return 0, fmt.Errorf("%w：库 v%d > 程序 v%d，请升级模块", errStoreNewerSchema, version, currentSchemaVersion)
	}
	return n, nil
}

// lockRestoreTarget 让 SQLite 自己将已提交的 WAL 安全并回原库。失败时不移动
// 主文件或辅助文件，成功时原路径已能读全数据，之后即使替换失败也不丢记录。
func lockRestoreTarget(path string) (*sql.DB, error) {
	db, err := openSnapshotDatabase(path, "rw")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA locking_mode=EXCLUSIVE`); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := setDeleteJournalMode(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	// 已处于 DELETE 模式时，上面的 PRAGMA 可能不需要锁。显式取得并保留
	// EXCLUSIVE 锁，让回滚快照一直覆盖到替换前的最后一次提交。
	if _, err := db.Exec(`BEGIN EXCLUSIVE; COMMIT`); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := removeRestoreSHM(path); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// SQLite 退出 WAL 后可能遗留旧的共享索引。只在独占锁内、确认 WAL 已由
// SQLite 清理后移除它。共享索引不保存业务数据，不需要随原库保留。
func removeRestoreSHM(path string) error {
	if _, err := os.Lstat(path + "-wal"); err == nil {
		return errors.New("当前数据库仍保留 WAL 文件")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	shm := path + "-shm"
	info, err := os.Lstat(shm)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("SQLite 共享索引必须是普通文件：%s", shm)
	}
	return os.Remove(shm)
}

// runRestore 实现 `batteryd restore <db> --yes`，恢复期间持有 daemon 锁。
func runRestore(args []string) error {
	src, yes, err := parseRestoreArgs(args)
	if err != nil {
		return err
	}
	if !yes {
		return fmt.Errorf("恢复会替换当前数据库，确认后加 --yes")
	}
	if _, err := databaseSourceInfo(src); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("定位可执行文件失败：%w", err)
	}
	dataDir := filepath.Join(deriveModdir(exe), "data")
	lock, err := acquireDaemonLock(filepath.Join(dataDir, daemonLockFile))
	if err != nil {
		if errors.Is(err, errDaemonLocked) {
			return fmt.Errorf("守护进程仍在运行，请先停止模块后再恢复")
		}
		return err
	}
	defer lock.Close()
	dst := filepath.Join(dataDir, "battery.db")
	n, err := restoreDatabase(src, dst)
	if err != nil {
		return err
	}
	fmt.Printf("恢复完成：%s（%d 条会话；旧库备份在 %s%s）\n", dst, n, dst, restoreBackupSuffix)
	return nil
}
