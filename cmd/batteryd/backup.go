// backup/check 子命令：为安装器和 SQLite 导出生成包含已提交 WAL 的一致性快照。
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"modernc.org/sqlite"
)

// errBackupSourceMissing 表示源库不存在（尚无历史数据，不是错误）。
var errBackupSourceMissing = errors.New("源数据库不存在")

var snapshotSidecarSuffixes = [...]string{"-wal", "-shm", "-journal"}

type databaseSnapshotCopier func(*sql.Conn, string) error

// backupDatabase 在同一读事务中取快照并核对会话数，再换入目标路径。
func backupDatabase(src, dst string) (int64, error) {
	return backupDatabaseWithCopy(src, dst, copySQLiteSnapshot)
}

func backupDatabaseWithCopy(src, dst string, copySnapshot databaseSnapshotCopier) (int64, error) {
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
	defer cleanup()

	source, err := openSnapshotDatabase(src, "ro")
	if err != nil {
		return 0, fmt.Errorf("打开源数据库失败：%w", err)
	}
	defer source.Close()
	n, err := writeDatabaseSnapshot(source, stage, true, copySnapshot)
	if err != nil {
		return 0, err
	}
	if err := checkSnapshotTarget(src, srcInfo, dst); err != nil {
		return 0, err
	}
	if err := replaceSnapshotFile(stage, dst, os.Rename); err != nil {
		return 0, fmt.Errorf("发布备份失败：%w", err)
	}
	return n, nil
}

func databaseSourceInfo(path string) (os.FileInfo, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errBackupSourceMissing
	}
	if err != nil {
		return nil, fmt.Errorf("读取源数据库失败：%w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("源数据库必须是普通文件：%s", path)
	}
	return info, nil
}

// checkSnapshotTarget 在创建暂存目录和发布之前检测文件身份，包含硬链接及符号链接。
func checkSnapshotTarget(src string, srcInfo os.FileInfo, dst string) error {
	srcAbs, err := filepath.Abs(src)
	if err != nil {
		return err
	}
	dstAbs, err := filepath.Abs(dst)
	if err != nil {
		return err
	}
	if sameSnapshotName(srcAbs, dstAbs) {
		return fmt.Errorf("源和目标指向同一个数据库文件：%s", dst)
	}
	for _, suffix := range snapshotSidecarSuffixes {
		if sameSnapshotName(srcAbs+suffix, dstAbs) {
			return fmt.Errorf("目标指向源数据库辅助文件：%s", dst)
		}
	}
	info, err := os.Stat(dst)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("读取目标路径失败：%w", err)
	}
	if srcInfo != nil && info != nil && os.SameFile(srcInfo, info) {
		return fmt.Errorf("源和目标指向同一个数据库文件：%s", dst)
	}
	// 目标也可能指向源库的辅助文件。即使辅助文件尚未创建，这些名称也保留给 SQLite。
	realSrc := srcAbs
	if srcInfo != nil {
		realSrc, err = filepath.EvalSymlinks(srcAbs)
		if err != nil {
			return fmt.Errorf("解析源数据库路径失败：%w", err)
		}
	}
	srcDir, err := os.Stat(filepath.Dir(realSrc))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("读取源数据库目录失败：%w", err)
	}
	dstDir, err := os.Stat(filepath.Dir(dst))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("读取目标数据库目录失败：%w", err)
	}
	sameDir := os.SameFile(srcDir, dstDir)
	dstName := filepath.Base(dst)
	if sameDir && sameSnapshotName(filepath.Base(realSrc), dstName) {
		return fmt.Errorf("源和目标指向同一个数据库文件：%s", dst)
	}
	for _, suffix := range snapshotSidecarSuffixes {
		auxPath := realSrc + suffix
		if sameDir && sameSnapshotName(filepath.Base(auxPath), dstName) {
			return fmt.Errorf("目标指向源数据库辅助文件：%s", dst)
		}
		if info == nil {
			continue
		}
		aux, err := os.Stat(auxPath)
		if err == nil && os.SameFile(info, aux) {
			return fmt.Errorf("目标指向源数据库辅助文件：%s", dst)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("读取源数据库辅助文件失败：%w", err)
		}
	}
	return nil
}

func sameSnapshotName(a, b string) bool {
	return a == b || runtime.GOOS == "windows" && strings.EqualFold(a, b)
}

// newSnapshotStage 隔离 SQLite 辅助文件，并保证最终换入不跨文件系统。
func newSnapshotStage(dst string) (path string, cleanup func(), err error) {
	parent := filepath.Dir(dst)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", nil, fmt.Errorf("创建快照目录失败：%w", err)
	}
	dir, err := os.MkdirTemp(parent, ".battery-snapshot-*")
	if err != nil {
		return "", nil, fmt.Errorf("创建快照暂存目录失败：%w", err)
	}
	return filepath.Join(dir, "snapshot.db"), func() { _ = os.RemoveAll(dir) }, nil
}

// replaceSnapshotFile 不移除已有数据库或辅助文件。无法安全换入时保留旧文件。
func replaceSnapshotFile(stage, dst string, replace func(string, string) error) error {
	info, err := os.Lstat(dst)
	if err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("目标数据库必须是普通文件：%s", dst)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, suffix := range snapshotSidecarSuffixes {
		if _, err := os.Lstat(dst + suffix); err == nil {
			return fmt.Errorf("目标数据库存在 SQLite 辅助文件：%s", dst+suffix)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return replace(stage, dst)
}

func openSnapshotDatabase(path, mode string) (*sql.DB, error) {
	dsn, err := snapshotDatabaseURI(path, mode)
	if err != nil {
		return nil, err
	}
	return sql.Open("sqlite", dsn)
}

func snapshotDatabaseURI(path, mode string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	u := url.URL{Path: filepath.ToSlash(abs)}
	escaped := u.EscapedPath()
	if strings.HasPrefix(escaped, "//") {
		// UNC 路径的前导斜杠属于路径，避免 SQLite 将其当作 URI authority。
		escaped = "%2F" + escaped[1:]
	}
	return "file:" + escaped + "?mode=" + mode + "&_pragma=busy_timeout(5000)", nil
}

func writeDatabaseSnapshot(source *sql.DB, dst string, quick bool, copySnapshot databaseSnapshotCopier) (int64, error) {
	ctx := context.Background()
	conn, err := source.Conn(ctx)
	if err != nil {
		return 0, fmt.Errorf("连接源数据库失败：%w", err)
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("打开源数据库读事务失败：%w", err)
	}
	defer tx.Rollback()

	// 第一条查询固定读快照。Online Backup 复用同一连接和读事务，因此即使
	// WAL 写入者随后提交，快照内容仍与这次会话计数一致。
	srcN, err := countSnapshotSessions(tx)
	if err != nil {
		return 0, fmt.Errorf("读取源库会话数失败：%w", err)
	}
	if err := copySnapshot(conn, dst); err != nil {
		return 0, fmt.Errorf("一致性备份失败：%w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("结束源数据库读事务失败：%w", err)
	}

	// Online Backup 可能复制源库的 WAL 模式。在暂存路径退出 WAL，交付单文件快照。
	if err := switchSnapshotToDeleteMode(dst); err != nil {
		return 0, fmt.Errorf("生成独立快照失败：%w", err)
	}
	stage, err := openSnapshotDatabase(dst, "ro")
	if err != nil {
		return 0, fmt.Errorf("打开快照失败：%w", err)
	}
	defer stage.Close()
	if err := checkDatabaseIntegrity(stage, quick); err != nil {
		return 0, fmt.Errorf("备份校验失败：%w", err)
	}
	dstN, err := countSnapshotSessions(stage)
	if err != nil {
		return 0, fmt.Errorf("读取备份会话数失败：%w", err)
	}
	if srcN != dstN {
		return 0, fmt.Errorf("备份行数不一致：源 %d 条会话，备份 %d 条", srcN, dstN)
	}
	return dstN, nil
}

func copySQLiteSnapshot(source *sql.Conn, dst string) error {
	dsn, err := snapshotDatabaseURI(dst, "rwc")
	if err != nil {
		return err
	}
	return source.Raw(func(driverConn any) error {
		copier, ok := driverConn.(interface {
			NewBackup(string) (*sqlite.Backup, error)
		})
		if !ok {
			return errors.New("SQLite 驱动不支持在线备份")
		}
		backup, err := copier.NewBackup(dsn)
		if err != nil {
			return err
		}
		_, stepErr := backup.Step(-1)
		return errors.Join(stepErr, backup.Finish())
	})
}

func switchSnapshotToDeleteMode(path string) error {
	db, err := openSnapshotDatabase(path, "rw")
	if err != nil {
		return err
	}
	defer db.Close()
	return setDeleteJournalMode(db)
}

func setDeleteJournalMode(db *sql.DB) error {
	var mode string
	if err := db.QueryRow(`PRAGMA journal_mode=DELETE`).Scan(&mode); err != nil {
		return err
	}
	if mode != "delete" {
		return fmt.Errorf("无法退出数据库日志模式 %s", mode)
	}
	return nil
}

func countSnapshotSessions(db interface {
	QueryRow(string, ...any) *sql.Row
}) (int64, error) {
	var n int64
	err := db.QueryRow(`SELECT (SELECT COUNT(*) FROM main.sessions)
		FROM main.sqlite_schema WHERE type = 'table' AND name = 'sessions'`).Scan(&n)
	return n, err
}

// countSessionsIn 只读查询指定路径的会话总数。
func countSessionsIn(path string) (int64, error) {
	db, err := openSnapshotDatabase(path, "ro")
	if err != nil {
		return 0, err
	}
	defer db.Close()
	return countSnapshotSessions(db)
}

// runBackup 实现 `batteryd backup <srcDB> <dstDB>`。
// 源库不存在时视为「没有历史数据」直接成功；成功时打印快照会话数。
func runBackup(args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("用法: batteryd backup <源数据库> <目标数据库>")
	}
	n, err := backupDatabase(args[0], args[1])
	if errors.Is(err, errBackupSourceMissing) {
		fmt.Println("源数据库不存在，无需备份")
		return nil
	}
	if err != nil {
		return err
	}
	fmt.Printf("备份完成：%d 条会话\n", n)
	return nil
}

// runCheck 实现 `batteryd check <db>`，只读执行完整 integrity_check。
func runCheck(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("用法: batteryd check <数据库路径>")
	}
	if err := verifyDatabase(args[0], false); err != nil {
		return err
	}
	fmt.Println("数据库完整性检查通过")
	return nil
}

func verifyDatabase(path string, quick bool) error {
	db, err := openSnapshotDatabase(path, "ro")
	if err != nil {
		return fmt.Errorf("打开数据库失败：%w", err)
	}
	defer db.Close()
	return checkDatabaseIntegrity(db, quick)
}

func checkDatabaseIntegrity(db *sql.DB, quick bool) error {
	pragma := "PRAGMA integrity_check"
	if quick {
		pragma = "PRAGMA quick_check"
	}
	rows, err := db.Query(pragma)
	if err != nil {
		return fmt.Errorf("完整性检查失败：%w", err)
	}
	defer rows.Close()
	ok := false
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return err
		}
		if line != "ok" {
			return fmt.Errorf("数据库不完整：%s", line)
		}
		ok = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("完整性检查无输出")
	}
	return nil
}
