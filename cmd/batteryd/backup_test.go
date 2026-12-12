package main

import (
	"bytes"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// copyFile 为回放测试复制已导出的 SQLite 主文件。
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	return errors.Join(copyErr, out.Close())
}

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

func TestBackupFailurePreservesPreviousBackup(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "battery.db")
	dst := filepath.Join(dir, "snapshot.db")
	seedSnapshotSessions(t, src, 1000)
	if _, err := backupDatabase(src, dst); err != nil {
		t.Fatal(err)
	}
	before := readSnapshotBytes(t, dst)

	st := openTestStore(t, src)
	insertSnapshotSession(t, st, 2000)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("模拟生成快照时写入失败")
	if _, err := backupDatabaseWithCopy(src, dst, func(conn *sql.Conn, stage string) error {
		if err := copySQLiteSnapshot(conn, stage); err != nil {
			return err
		}
		return failure
	}); !errors.Is(err, failure) {
		t.Fatalf("错误 = %v，期待 %v", err, failure)
	}
	if !bytes.Equal(readSnapshotBytes(t, dst), before) {
		t.Fatal("备份失败后上次备份发生变化")
	}
	assertSnapshotSessions(t, dst, 1000)
	assertNoSnapshotStage(t, dir)
}

func TestBackupOnlineSnapshotExcludesConcurrentCommit(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "battery.db")
	st := openTestStore(t, src)
	defer st.Close()
	insertSnapshotSession(t, st, 1000)
	dst := filepath.Join(dir, "export.db")
	// 在快照固定之后、复制之前通过另一个 WAL 连接提交；不依赖调度或延时。
	n, err := backupDatabaseWithCopy(src, dst, func(conn *sql.Conn, stage string) error {
		if _, err := st.InsertSession(Session{StartTs: 2000, EndTs: 2100, Valid: true}); err != nil {
			return err
		}
		return copySQLiteSnapshot(conn, stage)
	})
	if err != nil || n != 1 {
		t.Fatalf("在线 SQLite 导出 = (%d, %v)，期待 1 条", n, err)
	}
	assertSnapshotSessions(t, src, 1000, 2000)
	assertSnapshotSessions(t, dst, 1000)
}

func TestBackupRejectsSameFileBeforeCreatingSnapshot(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "battery.db")
	seedSnapshotSessions(t, src, 1000)
	before := readSnapshotBytes(t, src)
	for _, setup := range []struct {
		name string
		path func(*testing.T) string
	}{
		{"same path", func(*testing.T) string { return src }},
		{"path alias", func(*testing.T) string {
			return dir + string(os.PathSeparator) + "." + string(os.PathSeparator) + "battery.db"
		}},
		{"hard link", func(t *testing.T) string {
			alias := filepath.Join(dir, "hardlink.db")
			if err := os.Link(src, alias); err != nil {
				t.Skipf("文件系统无法创建硬链接：%v", err)
			}
			return alias
		}},
		{"symlink", func(t *testing.T) string {
			alias := filepath.Join(dir, "symlink.db")
			if err := os.Symlink(src, alias); err != nil {
				t.Skipf("平台无法创建符号链接：%v", err)
			}
			return alias
		}},
	} {
		t.Run(setup.name, func(t *testing.T) {
			alias := setup.path(t)
			if _, err := backupDatabaseWithCopy(src, alias, func(*sql.Conn, string) error {
				t.Fatal("拒绝同文件之前已开始复制")
				return nil
			}); err == nil || !strings.Contains(err.Error(), "同一个数据库文件") {
				t.Fatalf("应在写入前拒绝同文件，err=%v", err)
			}
			if !bytes.Equal(readSnapshotBytes(t, src), before) {
				t.Fatal("源库发生变化")
			}
			assertSnapshotSessions(t, alias, 1000)
			assertNoSnapshotStage(t, dir)
		})
	}
}

func TestBackupRejectsReservedSourceSidecarPath(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "battery.db")
	seedSnapshotSessions(t, src, 1000)
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		dst := src + suffix
		if _, err := backupDatabase(src, dst); err == nil || !strings.Contains(err.Error(), "辅助文件") {
			t.Fatalf("应拒绝把备份写到源数据库的辅助文件路径，err=%v", err)
		}
		if _, err := os.Lstat(dst); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("拒绝后不应留下辅助文件，err=%v", err)
		}
	}
	assertSnapshotSessions(t, src, 1000)
}

func TestBackupPathWithURICharacters(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "电池 #100%.db")
	dst := filepath.Join(dir, "备份 #100%.db")
	// 用路径转义后的 URI 建夹具，避免存储层路径拼接干扰备份路径测试。
	db, err := openSnapshotDatabase(src, "rwc")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(schemaDDL); err != nil {
		t.Fatal(err)
	}
	insertSnapshotSession(t, storeFromDB(db), 1000)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if n, err := backupDatabase(src, dst); err != nil || n != 1 {
		t.Fatalf("带 URI 字符的备份 = (%d, %v)，期待 1 条", n, err)
	}
	assertSnapshotSessions(t, dst, 1000)
}
