package main

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

// 新建库直接写入当前 schema 版本，重开幂等。
func TestOpenStoreSetsSchemaVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "battery.db")
	st := openTestStore(t, path)
	if got := st.SchemaVersion(); got != currentSchemaVersion {
		t.Fatalf("SchemaVersion = %d, want %d", got, currentSchemaVersion)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st = openTestStore(t, path)
	defer st.Close()
	if got := st.SchemaVersion(); got != currentSchemaVersion {
		t.Fatalf("重开后 SchemaVersion = %d, want %d", got, currentSchemaVersion)
	}
}

// 旧库（user_version=0、缺列）升级时按版本补齐列并写入当前版本。
func TestOpenStoreMigratesLegacySchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE sessions(
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			start_ts INTEGER NOT NULL, end_ts INTEGER NOT NULL,
			start_cap INTEGER, end_cap INTEGER, ua INTEGER, avg_i INTEGER, c_rate REAL,
			temp_min INTEGER, temp_max INTEGER, temp_avg INTEGER, v_start INTEGER, duration INTEGER,
			valid INTEGER NOT NULL)`,
		`CREATE TABLE samples(ts INTEGER PRIMARY KEY, ua INTEGER NOT NULL, uv INTEGER NOT NULL, cap INTEGER NOT NULL)`,
		`CREATE TABLE kv(k TEXT PRIMARY KEY, v TEXT NOT NULL)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("建旧表失败: %v", err)
		}
	}
	_ = db.Close()

	st := openTestStore(t, path)
	defer st.Close()
	if got := st.SchemaVersion(); got != currentSchemaVersion {
		t.Fatalf("迁移后 SchemaVersion = %d, want %d", got, currentSchemaVersion)
	}
	for _, tc := range []struct{ table, col string }{
		{"sessions", "invalid_reason"},
		{"sessions", "cc"},
		{"samples", "cc"},
		{"samples", "raw_ua"},
		{"samples", "scale_milli"},
		{"samples", "cc_raw"},
		{"samples", "cc_scale"},
		{"samples", "temp_c"},
		{"samples", "screen"},
	} {
		has, err := hasColumn(st.db, tc.table, tc.col)
		if err != nil {
			t.Fatalf("hasColumn(%s.%s): %v", tc.table, tc.col, err)
		}
		if !has {
			t.Fatalf("迁移后 %s 应包含 %s", tc.table, tc.col)
		}
	}
	if n := countRows(t, st, "settled_sessions"); n != 0 {
		t.Fatalf("迁移后 settled_sessions 应存在且为空, got %d", n)
	}
}

// 只读查询遇到旧 schema：返回「尚未初始化」，由 newApp 的 bootstrap 走一次
// 受控迁移；迁移完成后只读打开正常。
func TestOpenStoreReadOnlyRequiresCurrentSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE sessions(id INTEGER PRIMARY KEY, start_ts INTEGER, end_ts INTEGER)`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	if _, err := OpenStoreReadOnly(path); !errors.Is(err, errStoreUninitialized) {
		t.Fatalf("旧 schema 只读打开应返回 errStoreUninitialized, got %v", err)
	}
	st := openTestStore(t, path)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenStoreReadOnly(path)
	if err != nil {
		t.Fatalf("迁移后只读打开失败: %v", err)
	}
	defer ro.Close()
	if !ro.IsReadOnly() || ro.SchemaVersion() != currentSchemaVersion {
		t.Fatalf("只读连接状态不符: readonly=%v ver=%d", ro.IsReadOnly(), ro.SchemaVersion())
	}
}

// 数据库版本高于程序：写/读路径都拒绝，避免旧二进制误读新 schema。
func TestOpenStoreRejectsNewerSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "future.db")
	st := openTestStore(t, path)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA user_version = 99`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	if _, err := OpenStore(path); !errors.Is(err, errStoreNewerSchema) {
		t.Fatalf("写路径应拒绝更新版本的库, got %v", err)
	}
	if _, err := OpenStoreReadOnly(path); !errors.Is(err, errStoreNewerSchema) {
		t.Fatalf("读路径应拒绝更新版本的库, got %v", err)
	}
}
