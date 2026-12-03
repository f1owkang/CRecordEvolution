package main

import (
	"os"
	"path/filepath"
	"testing"
)

// 一致性备份：应生成自包含快照，会话/估算/kv 行数与源库一致且通过完整性检查。
func TestBackupConsistentSnapshot(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "battery.db")
	st := openTestStore(t, src)
	if _, err := st.InsertSession(Session{StartTs: 10, EndTs: 20, StartCap: 5, EndCap: 90, Valid: true}); err != nil {
		t.Fatalf("InsertSession: %v", err)
	}
	if err := st.InsertEstimate(20, 4_200_000); err != nil {
		t.Fatalf("InsertEstimate: %v", err)
	}
	if err := st.KVSet("ema_ua", "4200000"); err != nil {
		t.Fatalf("KVSet: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	dst := filepath.Join(dir, "backup", "battery.db")
	if err := runBackup([]string{src, dst}); err != nil {
		t.Fatalf("runBackup: %v", err)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("备份文件不存在: %v", err)
	}
	// 备份必须是自包含的：不应带 -wal/-shm。
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(dst + suffix); !os.IsNotExist(err) {
			t.Fatalf("备份不应留下 %s 文件, err=%v", suffix, err)
		}
	}
	b := openTestStore(t, dst)
	defer b.Close()
	if n := countRows(t, b, "sessions"); n != 1 {
		t.Fatalf("备份 sessions = %d, want 1", n)
	}
	if n := countRows(t, b, "estimates"); n != 1 {
		t.Fatalf("备份 estimates = %d, want 1", n)
	}
	wantKV(t, b, "ema_ua", "4200000")
	if err := verifyDatabase(dst, false); err != nil {
		t.Fatalf("备份完整性检查失败: %v", err)
	}
}

// 目标已存在（上次备份残留）时应覆盖，而不是让 VACUUM INTO 失败。
func TestBackupReplacesExistingTarget(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "battery.db")
	st := openTestStore(t, src)
	if err := st.KVSet("k", "v"); err != nil {
		t.Fatalf("KVSet: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	dst := filepath.Join(dir, "battery.db.bak")
	writeFile(t, dst, "stale")
	if err := runBackup([]string{src, dst}); err != nil {
		t.Fatalf("runBackup(覆盖): %v", err)
	}
	b := openTestStore(t, dst)
	defer b.Close()
	wantKV(t, b, "k", "v")
}

// 源库不存在（新装/数据目录不完整）时按「没有历史数据」成功返回，不阻断安装。
func TestBackupMissingSourceIsOK(t *testing.T) {
	dir := t.TempDir()
	if err := runBackup([]string{filepath.Join(dir, "absent.db"), filepath.Join(dir, "out.db")}); err != nil {
		t.Fatalf("源库缺失不应报错: %v", err)
	}
}

// 非数据库文件（损坏/半截主库）必须备份失败，让安装器中止而不是静默丢数据。
func TestBackupRejectsCorruptSource(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "battery.db")
	writeFile(t, src, "not a sqlite database")
	if err := runBackup([]string{src, filepath.Join(dir, "out.db")}); err == nil {
		t.Fatal("损坏的源库应备份失败")
	}
}

// check 子命令：完整 integrity_check 通过正常库；损坏库返回错误。
func TestRunCheck(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.db")
	st := openTestStore(t, good)
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := runCheck([]string{good}); err != nil {
		t.Fatalf("runCheck(正常库): %v", err)
	}
	bad := filepath.Join(dir, "bad.db")
	writeFile(t, bad, "garbage")
	if err := runCheck([]string{bad}); err == nil {
		t.Fatal("损坏库应返回错误")
	}
}

// 备份快照必须包含 WAL 中已提交但未检查点的数据（安装器最危险的场景）。
func TestBackupIncludesUncheckpointedWAL(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "battery.db")
	st := openTestStore(t, src)
	// 关掉自动检查点，确保数据只留在 -wal 里。
	if _, err := st.db.Exec("PRAGMA wal_autocheckpoint=0"); err != nil {
		t.Fatalf("关闭自动检查点: %v", err)
	}
	if err := st.KVSet("wal_only", "yes"); err != nil {
		t.Fatalf("KVSet: %v", err)
	}
	// 不关闭写连接（模拟 daemon 仍在运行）：备份必须自行取得一致快照。
	dst := filepath.Join(dir, "snapshot.db")
	if err := runBackup([]string{src, dst}); err != nil {
		t.Fatalf("runBackup(WAL): %v", err)
	}
	b := openTestStore(t, dst)
	defer b.Close()
	wantKV(t, b, "wal_only", "yes")
	_ = st.Close()
}
