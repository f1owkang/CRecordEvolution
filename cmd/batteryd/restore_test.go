package main

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRestoreDatabaseRollsBackThroughDefaultBackup(t *testing.T) {
	dir := t.TempDir()
	current := filepath.Join(dir, "battery.db")
	source := filepath.Join(dir, "import.db")
	seedSnapshotSessions(t, current, 1000, 2000)
	seedSnapshotSessions(t, source, 3000, 4000)

	if n, err := restoreDatabase(source, current); err != nil || n != 2 {
		t.Fatalf("恢复导入库 = (%d, %v)，期待 2 条", n, err)
	}
	rollback := current + restoreBackupSuffix
	assertSnapshotSessions(t, current, 3000, 4000)
	assertSnapshotSessions(t, rollback, 1000, 2000)
	if n, err := restoreDatabase(rollback, current); err != nil || n != 2 {
		t.Fatalf("从默认备份恢复 = (%d, %v)，期待 2 条", n, err)
	}
	assertSnapshotSessions(t, current, 1000, 2000)
	assertSnapshotSessions(t, rollback, 3000, 4000)
}

func TestRestoreReplaceFailureKeepsDefaultBackupUsable(t *testing.T) {
	dir := t.TempDir()
	current := filepath.Join(dir, "battery.db")
	rollback := current + restoreBackupSuffix
	seedSnapshotSessions(t, current, 1000)
	seedSnapshotSessions(t, rollback, 2000)

	failure := errors.New("模拟主文件替换失败")
	if _, err := restoreDatabaseWithReplace(rollback, current, func(string, string) error {
		return failure
	}); !errors.Is(err, failure) {
		t.Fatalf("应返回注入的替换错误，err=%v", err)
	}
	assertSnapshotSessions(t, current, 1000)
	assertSnapshotSessions(t, rollback, 2000)
	if _, err := restoreDatabase(rollback, current); err != nil {
		t.Fatalf("应能从默认回滚路径重试：%v", err)
	}
	assertSnapshotSessions(t, current, 2000)
}

func TestRestoreReplaceFailureKeepsPreviousRollback(t *testing.T) {
	for _, fixture := range []struct {
		name string
		seed func(*testing.T, string)
	}{
		{"standalone", func(t *testing.T, path string) {
			original := filepath.Join(filepath.Dir(path), "original.db")
			seedSnapshotSessions(t, original, 1000, 2000)
			if _, err := backupDatabase(original, path); err != nil {
				t.Fatal(err)
			}
		}},
		{"uncheckpointed WAL", seedUncheckpointedSnapshotWAL},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			dir := t.TempDir()
			current := filepath.Join(dir, "battery.db")
			rollback := current + restoreBackupSuffix
			source := filepath.Join(dir, "import.db")
			seedSnapshotSessions(t, current, 3000)
			seedSnapshotSessions(t, source, 4000)
			fixture.seed(t, rollback)

			failure := errors.New("模拟主文件替换失败")
			if _, err := restoreDatabaseWithReplace(source, current, func(stage, target string) error {
				if target != current {
					t.Fatalf("换入目标 = %s，期待 %s", target, current)
				}
				assertSnapshotSessions(t, stage, 4000)
				for _, path := range []string{target, rollback} {
					for _, suffix := range snapshotSidecarSuffixes {
						if _, err := os.Lstat(path + suffix); !errors.Is(err, os.ErrNotExist) {
							t.Fatalf("换入前应由 SQLite 清理辅助文件 %s：%v", path+suffix, err)
						}
					}
				}
				return failure
			}); !errors.Is(err, failure) {
				t.Fatalf("应返回注入的替换错误，err=%v", err)
			}
			assertSnapshotSessions(t, current, 3000)
			assertSnapshotSessions(t, rollback, 1000, 2000)
			assertSnapshotSessions(t, source, 4000)
			assertNoSnapshotStage(t, dir)
		})
	}
}

func TestRestoreRejectsInvalidSourceWithoutChangingCurrent(t *testing.T) {
	dir := t.TempDir()
	current := filepath.Join(dir, "battery.db")
	rollback := current + restoreBackupSuffix
	seedSnapshotSessions(t, current, 1000)
	seedSnapshotSessions(t, rollback, 2000)
	beforeCurrent := readSnapshotBytes(t, current)
	beforeRollback := readSnapshotBytes(t, rollback)

	foreign := filepath.Join(dir, "foreign.db")
	db, err := openSnapshotDatabase(foreign, "rwc")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE foreign_records(id INTEGER PRIMARY KEY); INSERT INTO foreign_records VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := verifyDatabase(foreign, false); err != nil {
		t.Fatalf("外部库应为有效 SQLite 数据库：%v", err)
	}
	corrupt := filepath.Join(dir, "corrupt.db")
	writeFile(t, corrupt, "not a sqlite database")
	for _, path := range []string{foreign, corrupt, filepath.Join(dir, "missing.db")} {
		t.Run(filepath.Base(path), func(t *testing.T) {
			if _, err := restoreDatabase(path, current); err == nil {
				t.Fatal("应拒绝无有效业务表的恢复源")
			}
			if !bytes.Equal(readSnapshotBytes(t, current), beforeCurrent) ||
				!bytes.Equal(readSnapshotBytes(t, rollback), beforeRollback) {
				t.Fatal("拒绝后当前库或默认回滚备份发生变化")
			}
			assertSnapshotSessions(t, current, 1000)
		})
	}
}

func TestRestoreIncludesUncheckpointedSourceWAL(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "source.db")
	dst := filepath.Join(dir, "battery.db")
	seedSnapshotSessions(t, dst, 3000)
	seedUncheckpointedSnapshotWAL(t, src)

	if n, err := restoreDatabase(src, dst); err != nil || n != 2 {
		t.Fatalf("从 WAL 源库恢复 = (%d, %v)，期待 2 条", n, err)
	}
	assertSnapshotSessions(t, dst, 1000, 2000)
	assertSnapshotSessions(t, dst+restoreBackupSuffix, 3000)
}

func TestRestoreReplaceFailureKeepsOriginalWALRecords(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "source.db")
	dst := filepath.Join(dir, "battery.db")
	seedSnapshotSessions(t, src, 3000)
	seedUncheckpointedSnapshotWAL(t, dst)
	failure := errors.New("模拟主文件替换失败")
	called := false
	if _, err := restoreDatabaseWithReplace(src, dst, func(stage, target string) error {
		called = true
		if target != dst {
			t.Fatalf("换入目标 = %s，期待 %s", target, dst)
		}
		assertSnapshotSessions(t, stage, 3000)
		return failure
	}); !called || !errors.Is(err, failure) {
		t.Fatalf("应到达主库替换步骤并返回注入错误，called=%v err=%v", called, err)
	}
	// 通过新连接读取原路径，避免旧连接的缓存掩盖已提交数据遗失。
	assertSnapshotSessions(t, dst, 1000, 2000)
	assertSnapshotSessions(t, dst+restoreBackupSuffix, 1000, 2000)
}

func seedSnapshotSessions(t *testing.T, path string, starts ...int64) {
	t.Helper()
	st := openTestStore(t, path)
	for _, start := range starts {
		insertSnapshotSession(t, st, start)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
}

func insertSnapshotSession(t *testing.T, st *Store, start int64) {
	t.Helper()
	if _, err := st.InsertSession(Session{StartTs: start, EndTs: start + 100, Valid: true}); err != nil {
		t.Fatal(err)
	}
}

func assertSnapshotSessions(t *testing.T, path string, starts ...int64) {
	t.Helper()
	dsn, err := snapshotDatabaseURI(path, "ro")
	if err != nil {
		t.Fatal(err)
	}
	assertSnapshotSessionURI(t, dsn, starts...)
}

func assertSnapshotSessionURI(t *testing.T, dsn string, starts ...int64) {
	t.Helper()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT start_ts FROM sessions ORDER BY start_ts`)
	if err != nil {
		t.Fatalf("读取 %s 失败：%v", dsn, err)
	}
	defer rows.Close()
	var got []int64
	for rows.Next() {
		var start int64
		if err := rows.Scan(&start); err != nil {
			t.Fatal(err)
		}
		got = append(got, start)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, starts) {
		t.Fatalf("%s 会话起点 = %v，期待 %v", dsn, got, starts)
	}
}

func readSnapshotBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

const snapshotWALFixtureEnv = "CRE_TEST_SNAPSHOT_WAL_PATH"

func seedUncheckpointedSnapshotWAL(t *testing.T, path string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestSnapshotWALWriterProcess$")
	cmd.Env = append(os.Environ(), snapshotWALFixtureEnv+"="+path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("写 WAL 夹具失败：%v\n%s", err, out)
	}
	if info, err := os.Stat(path + "-wal"); err != nil || info.Size() == 0 {
		t.Fatalf("WAL 夹具缺失或为空：%v", err)
	}
	dsn, err := snapshotDatabaseURI(path, "ro")
	if err != nil {
		t.Fatal(err)
	}
	// immutable 模式只读主文件，证明第二条记录不在主文件中。
	assertSnapshotSessionURI(t, dsn+"&immutable=1", 1000)
}

func TestSnapshotWALWriterProcess(t *testing.T) {
	path := os.Getenv(snapshotWALFixtureEnv)
	if path == "" {
		return
	}
	st := openTestStore(t, path)
	st.db.SetMaxOpenConns(1)
	if _, err := st.db.Exec(`PRAGMA wal_autocheckpoint=0`); err != nil {
		t.Fatal(err)
	}
	insertSnapshotSession(t, st, 1000)
	var busy, pages, done int
	if err := st.db.QueryRow(`PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &pages, &done); err != nil || busy != 0 {
		t.Fatalf("第一次提交无法检查点：busy=%d err=%v", busy, err)
	}
	insertSnapshotSession(t, st, 2000)
	// 模拟进程退出而未运行 SQLite 的最后连接关闭检查点。
	os.Exit(0)
}

func assertNoSnapshotStage(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".battery-snapshot-") {
			t.Fatalf("发现遗留暂存目录 %s", entry.Name())
		}
	}
}
