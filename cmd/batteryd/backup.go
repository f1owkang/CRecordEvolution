// backup/check 子命令：模块升级时的 SQLite 一致性备份与完整性校验。
//
// 安装器不能直接 cp 正在使用的 battery.db：WAL 模式下已提交数据可能还在
// -wal 里，复制「主库 + 半截 WAL」会得到撕裂的库；旧 daemon 未完全退出时
// 尤其危险。这里用 SQLite 自带的 VACUUM INTO 生成一致性快照（只读源库、
// 快照包含已提交的 WAL 内容），随后在新库上跑 quick_check 并核对会话行数，
// 任一步失败都返回非零退出码，安装器据此中止升级且不改动旧数据。
package main

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// errBackupSourceMissing 表示源库不存在（尚无历史数据，不是错误）。
var errBackupSourceMissing = fmt.Errorf("源数据库不存在")

// backupDatabase 用 VACUUM INTO 生成一致性快照，校验后核对会话行数；返回
// 快照中的会话数。源库不存在时返回 errBackupSourceMissing。
func backupDatabase(src, dst string) (int64, error) {
	if _, err := os.Stat(src); err != nil {
		if os.IsNotExist(err) {
			return 0, errBackupSourceMissing
		}
		return 0, fmt.Errorf("读取源数据库失败：%w", err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return 0, fmt.Errorf("创建备份目录失败：%w", err)
	}
	// 目标库及可能残留的 -wal/-shm 必须先删：VACUUM INTO 拒绝已存在的目标，
	// 残留 WAL 还会把旧事务套在快照上。
	for _, p := range []string{dst, dst + "-wal", dst + "-shm"} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return 0, fmt.Errorf("清理备份目标失败：%w", err)
		}
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(src)+"?mode=ro&_busy_timeout=5000")
	if err != nil {
		return 0, fmt.Errorf("打开源数据库失败：%w", err)
	}
	defer db.Close()
	if _, err := db.Exec(`VACUUM INTO ?`, dst); err != nil {
		return 0, fmt.Errorf("一致性备份失败：%w", err)
	}
	// 校验快照可读且结构完整，并核对会话行数与源库一致（防止静默截断）。
	if err := verifyDatabase(dst, true); err != nil {
		return 0, fmt.Errorf("备份校验失败：%w", err)
	}
	srcN, err := countSessionsIn(src)
	if err != nil {
		return 0, fmt.Errorf("读取源库会话数失败：%w", err)
	}
	dstN, err := countSessionsIn(dst)
	if err != nil {
		return 0, fmt.Errorf("读取备份会话数失败：%w", err)
	}
	if srcN != dstN {
		return 0, fmt.Errorf("备份行数不一致：源 %d 条会话，备份 %d 条", srcN, dstN)
	}
	return dstN, nil
}

// runBackup 实现 `batteryd backup <srcDB> <dstDB>`。
// 源库不存在时视为「没有历史数据」直接成功；成功时打印源/目标会话行数。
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

// runCheck 实现 `batteryd check <db>`：对已有数据库跑完整 integrity_check。
// 只读打开，不改变任何数据。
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

// countSessionsIn 只读统计会话行数。
func countSessionsIn(path string) (int64, error) {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&_busy_timeout=5000")
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var n int64
	err = db.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&n)
	return n, err
}

// verifyDatabase 打开数据库并执行完整性检查：quick=true 用 quick_check（安装
// 器路径，速度约快一个数量级），否则用完整 integrity_check。
func verifyDatabase(path string, quick bool) error {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&_busy_timeout=5000")
	if err != nil {
		return fmt.Errorf("打开数据库失败：%w", err)
	}
	defer db.Close()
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
	var first string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return err
		}
		if first == "" {
			first = line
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
