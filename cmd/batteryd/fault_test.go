package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 故障注入：sysfs 节点暂时消失时应返回可重试的瞬态错误，节点恢复后同一
// Pipeline 继续采样，不把一次抖动变成永久停采。
func TestFaultSysfsNodeVanishesThenReturns(t *testing.T) {
	r := newPipeRig(t)
	r.put(50, 2_400_000, 4_100_000)
	node := filepath.Join(r.fs.Base, "battery", "current_now")
	if err := os.Remove(node); err != nil {
		t.Fatalf("移除节点: %v", err)
	}
	r.cur = r.cur.Add(time.Minute)
	_, err := r.p.Tick("Charging")
	var transient *SysfsTransient
	if !errors.As(err, &transient) {
		t.Fatalf("节点消失应返回 SysfsTransient, got %v", err)
	}
	// 节点恢复后能继续采样（不依赖重启进程）。
	r.put(50, 2_400_000, 4_100_000)
	r.cur = r.cur.Add(time.Minute)
	if _, err := r.p.Tick("Charging"); err != nil {
		t.Fatalf("节点恢复后 Tick 应成功: %v", err)
	}
}

// 故障注入：备份目标不可写（父路径是普通文件）时返回错误，源库保持只读可用。
func TestFaultBackupTargetUnwritable(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.db")
	st := openTestStore(t, src)
	if _, err := st.InsertSession(Session{StartTs: 1000, EndTs: 2000, Valid: true}); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	block := filepath.Join(dir, "block")
	if err := os.WriteFile(block, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := backupDatabase(src, filepath.Join(block, "out.db")); err == nil {
		t.Fatal("父路径不是目录时应失败")
	}
	if n, err := countSessionsIn(src); err != nil || n != 1 {
		t.Fatalf("失败后源库应保持可读且数据不变: n=%d err=%v", n, err)
	}
}

// 故障注入：daemon 锁被占用时后续获取必须失败（恢复命令据此拒绝运行），
// 释放后可再次获取。
func TestFaultDaemonLockHeld(t *testing.T) {
	path := filepath.Join(t.TempDir(), "batteryd.lock")
	l1, err := acquireDaemonLock(path)
	if err != nil {
		t.Fatalf("首次获取锁: %v", err)
	}
	if _, err := acquireDaemonLock(path); !errors.Is(err, errDaemonLocked) {
		t.Fatalf("锁被占用应返回 errDaemonLocked, got %v", err)
	}
	_ = l1.Close()
	l2, err := acquireDaemonLock(path)
	if err != nil {
		t.Fatalf("锁释放后应可再次获取: %v", err)
	}
	_ = l2.Close()
}

// 故障注入：Store 已关闭时写入返回错误而不是 panic/静默成功。
func TestFaultClosedStoreWritesFail(t *testing.T) {
	st := openTestStore(t, filepath.Join(t.TempDir(), "closed.db"))
	_ = st.Close()
	if err := st.InsertSampleFull(SampleRow{TS: 1, UA: 1, UV: 1, Cap: 1}); err == nil {
		t.Fatal("关闭后的 Store 写入应失败")
	}
	if _, err := st.SessionsSince(0); err == nil {
		t.Fatal("关闭后的 Store 查询应失败")
	}
}
