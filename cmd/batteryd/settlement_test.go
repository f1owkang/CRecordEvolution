package main

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

// 结算暂存区：commit 之前所有写入都只在内存，库里看不到；commit 一次落盘。
func TestSettlementBufferInvisibleUntilCommit(t *testing.T) {
	st := openTestStore(t, filepath.Join(t.TempDir(), "battery.db"))
	defer st.Close()

	st.beginSettlement("uid-1")
	if err := st.KVSet("ema_ua", "4000000"); err != nil {
		t.Fatalf("KVSet: %v", err)
	}
	if v, ok := st.KVGet("ema_ua"); !ok || v != "4000000" {
		t.Fatalf("暂存期应读到自己刚写的值, got (%q,%v)", v, ok)
	}
	// 绕过 Store 直接查库：暂存值不应落盘。
	var raw string
	if err := st.db.QueryRow(`SELECT v FROM kv WHERE k='ema_ua'`).Scan(&raw); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("提交前不应写库, err=%v raw=%q", err, raw)
	}
	if _, err := st.InsertSession(Session{StartTs: 10, EndTs: 20, Valid: true}); err != nil {
		t.Fatalf("InsertSession(暂存): %v", err)
	}
	if n := countRows(t, st, "sessions"); n != 0 {
		t.Fatalf("提交前 sessions 行数 = %d, want 0", n)
	}
	if err := st.CommitSettlement(); err != nil {
		t.Fatalf("CommitSettlement: %v", err)
	}
	if n := countRows(t, st, "sessions"); n != 1 {
		t.Fatalf("提交后 sessions 行数 = %d, want 1", n)
	}
	wantKV(t, st, "ema_ua", "4000000")
	if n := countRows(t, st, "settled_sessions"); n != 1 {
		t.Fatalf("提交后应有 1 条结算标识, got %d", n)
	}
}

// 结算失败（此处模拟数据库不可用）时整体回滚：不会留下「模型已更新、会话行
// 没写」的分叉，重启后仍可按未结算状态重算。
func TestSettlementRollsBackWholeCommit(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "battery.db")
	st := openTestStore(t, dbPath)
	if err := st.KVSet("ema_ua", "4000000"); err != nil {
		t.Fatalf("预置 kv: %v", err)
	}

	st.beginSettlement("uid-rollback")
	if err := st.KVSet("ema_ua", "9999999"); err != nil {
		t.Fatalf("KVSet: %v", err)
	}
	if _, err := st.InsertSession(Session{StartTs: 10, EndTs: 20, Valid: true}); err != nil {
		t.Fatalf("InsertSession: %v", err)
	}
	if err := st.InsertEstimate(20, 5_000_000); err != nil {
		t.Fatalf("InsertEstimate: %v", err)
	}
	if err := st.InsertEvent("cur_cal", "should-rollback"); err != nil {
		t.Fatalf("InsertEvent: %v", err)
	}
	// 关掉底层连接让事务无法开始：模拟提交失败。
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := st.CommitSettlement(); err == nil {
		t.Fatal("数据库不可用时提交应返回错误")
	}

	// 重开库：整次结算没有任何部分写入。
	st2 := openTestStore(t, dbPath)
	defer st2.Close()
	wantKV(t, st2, "ema_ua", "4000000")
	if n := countRows(t, st2, "sessions"); n != 0 {
		t.Fatalf("回滚后 sessions 行数 = %d, want 0", n)
	}
	if n := countRows(t, st2, "estimates"); n != 0 {
		t.Fatalf("回滚后 estimates 行数 = %d, want 0", n)
	}
	if n := countRows(t, st2, "events"); n != 0 {
		t.Fatalf("回滚后 events 行数 = %d, want 0", n)
	}
	if n := countRows(t, st2, "settled_sessions"); n != 0 {
		t.Fatalf("回滚后不应留结算标识, got %d", n)
	}
}

// 会话唯一标识保证幂等：同一会话重复提交（异常恢复路径）不会写第二行，也不会
// 把估算器状态再次推进。
func TestSettlementIdempotentByUID(t *testing.T) {
	st := openTestStore(t, filepath.Join(t.TempDir(), "battery.db"))
	defer st.Close()

	st.beginSettlement("uid-dup")
	if err := st.KVSet("ema_ua", "4000000"); err != nil {
		t.Fatalf("KVSet: %v", err)
	}
	if _, err := st.InsertSession(Session{StartTs: 10, EndTs: 20, Valid: true}); err != nil {
		t.Fatalf("InsertSession: %v", err)
	}
	if err := st.CommitSettlement(); err != nil {
		t.Fatalf("首次提交: %v", err)
	}

	// 重放同一 uid：不同模型值与会话行都不得落库。
	st.beginSettlement("uid-dup")
	if err := st.KVSet("ema_ua", "9999999"); err != nil {
		t.Fatalf("KVSet(重放): %v", err)
	}
	if _, err := st.InsertSession(Session{StartTs: 10, EndTs: 30, Valid: true}); err != nil {
		t.Fatalf("InsertSession(重放): %v", err)
	}
	if err := st.CommitSettlement(); !errors.Is(err, errSettlementCommitted) {
		t.Fatalf("重复提交应返回 errSettlementCommitted, got %v", err)
	}
	if n := countRows(t, st, "sessions"); n != 1 {
		t.Fatalf("重放后 sessions 行数 = %d, want 1", n)
	}
	wantKV(t, st, "ema_ua", "4000000")
	if n := countRows(t, st, "settled_sessions"); n != 1 {
		t.Fatalf("重放后结算标识 = %d, want 1", n)
	}
}

// 采样管线端到端：结算提交后会话行、估算点、估算器 kv、active=0 与唯一标识
// 同时存在，且标识与会话状态里持久化的 uid 一致。
func TestPipelineSettlementCommitsUID(t *testing.T) {
	r := newPipeRig(t)
	for k := int64(1); k <= 17; k++ {
		r.put(15+5*k, 6000000, 4200000)
		r.step("Charging")
	}
	r.put(100, 20000, 4350000)
	r.step("Full")
	r.step("Full")
	if out := r.step("Full"); !out.SessionSettled {
		t.Fatal("电流停歇 3 拍应结算")
	}
	if n := countRows(t, r.st, "sessions"); n != 1 {
		t.Fatalf("sessions = %d, want 1", n)
	}
	if n := countRows(t, r.st, "estimates"); n != 1 {
		t.Fatalf("estimates = %d, want 1", n)
	}
	wantKV(t, r.st, "sess_active", "0")
	var uid string
	if err := r.st.db.QueryRow(`SELECT uid FROM settled_sessions`).Scan(&uid); err != nil {
		t.Fatalf("读取结算标识: %v", err)
	}
	if uid == "" {
		t.Fatal("结算标识不应为空")
	}
	wantKV(t, r.st, "sess_uid", uid)
}
