package main

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestChargeSettlementPreservesEndAcrossRestart(t *testing.T) {
	r := newPipeRig(t)
	for _, capVal := range []int64{30, 36, 42, 48, 54, 60} {
		r.put(capVal, 6_000_000, 4_200_000)
		r.step("Charging")
	}
	uid, start, acc := r.p.sess.uid, r.p.sess.startTs, r.p.sess.accUAs
	mustExec(t, r.st, `CREATE TRIGGER fail_charge_commit BEFORE INSERT ON sessions
		BEGIN SELECT RAISE(ABORT, 'session write failed'); END`)
	for i := 1; i < notChargDebounce; i++ {
		r.step("Discharging")
	}
	r.cur = r.cur.Add(time.Minute)
	end := r.cur.Unix()
	if _, err := r.p.Tick("Discharging"); err == nil {
		t.Fatal("应在写入历史记录时失败")
	}
	if n := countRows(t, r.st, "sessions"); n != 0 {
		t.Fatalf("失败后留下了 %d 条会话", n)
	}
	path := dischargeTestStorePath(t, r.st)
	if err := r.st.Close(); err != nil {
		t.Fatal(err)
	}
	r.st = openTestStore(t, path)
	t.Cleanup(func() { _ = r.st.Close() })
	r.est = NewStable(r.st)
	mustExec(t, r.st, `DROP TRIGGER fail_charge_commit`)
	r.cur = r.cur.Add(2 * time.Hour)
	r.rebuildPipeline()
	if r.p.sess.endTs != end || r.p.sess.uid != uid {
		t.Fatalf("重启后待结算记录未恢复：%+v", r.p.sess)
	}
	r.put(70, 5_000_000, 4_300_000)
	if !r.step("Charging").SessionSettled {
		t.Fatal("重新插电时应先完成上一条结算")
	}
	got := onlySession(t, r.st)
	if got.EndTs != end || got.Duration != end-start || got.EndCap != 60 || got.AccUAs != acc || got.AvgI != acc/(end-start) {
		t.Fatalf("结算重试改变了会话统计：%+v", got)
	}
	wantKV(t, r.st, kvSessEndTs, "0")
	r.rebuildPipeline()
	r.step("Charging")
	if r.p.sess.uid == uid || !r.p.sess.active || countRows(t, r.st, "sessions") != 1 {
		t.Fatal("后续采样应开启新会话，旧会话只提交一次")
	}
}

func TestChargeWritesRejectPreviousBatteryGeneration(t *testing.T) {
	r := newPipeRig(t)
	r.p.sess = sessionState{active: true, startTs: tickBaseTs, uid: "old"}
	cli := openTestStore(t, dischargeTestStorePath(t, r.st))
	t.Cleanup(func() { _ = cli.Close() })
	if _, err := cli.NewBatteryProfile(tickBaseTs + 1); err != nil {
		t.Fatal(err)
	}
	commitErr := r.st.withChargeSettlement(r.p.batteryGen, "old", func(tx *chargeSettlement) error {
		t.Error("旧档案不应进入结算")
		return tx.insertSession(Session{StartTs: tickBaseTs, EndTs: tickBaseTs + 60})
	})
	for _, err := range []error{commitErr, r.p.persistSession(), r.p.chargeThroughput(2_000_000)} {
		if !errors.Is(err, errBatteryProfileChanged) {
			t.Fatalf("旧档案写操作应被拒绝：%v", err)
		}
	}
	if countRows(t, r.st, "sessions") != 0 || kvInt(r.st, kvSessActive) != 0 || kvInt(r.st, kvChargedTotal) != 0 {
		t.Fatal("旧档案的写入影响了新电池")
	}
}

func TestSettlementWritesInvisibleUntilCommit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "battery.db")
	st := openTestStore(t, path)
	t.Cleanup(func() { _ = st.Close() })
	reader, err := OpenStoreReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })

	err = st.withChargeSettlement(0, "uid-1", func(tx *chargeSettlement) error {
		if err := tx.KVSet(kvKeyEmaUAh, "4000000"); err != nil {
			return err
		}
		if got := kvInt(tx, kvKeyEmaUAh); got != 4_000_000 {
			t.Fatalf("结算事务内应读到写入的容量，实际 %d", got)
		}
		if err := tx.insertSession(Session{StartTs: 10, EndTs: 20, Valid: true}); err != nil {
			return err
		}
		if _, ok := reader.KVGet(kvKeyEmaUAh); ok || countRows(t, reader, "sessions") != 0 {
			t.Fatal("独立读连接在提交前不应看到结算结果")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	wantKV(t, reader, kvKeyEmaUAh, "4000000")
	if countRows(t, reader, "sessions") != 1 || countRows(t, reader, "settled_sessions") != 1 {
		t.Fatal("提交后应同时可见会话与结算标识")
	}
}

func TestSettlementRollsBackWholeCommit(t *testing.T) {
	st := openTestStore(t, filepath.Join(t.TempDir(), "battery.db"))
	t.Cleanup(func() { _ = st.Close() })
	if err := st.KVSetMany([][2]string{
		{kvKeyEmaUAh, "4000000"}, {kvSessUid, "uid-rollback"}, {kvSessActive, "1"}, {kvSessEndTs, "20"},
	}); err != nil {
		t.Fatal(err)
	}
	mustExec(t, st, `CREATE TRIGGER fail_settled_insert BEFORE INSERT ON settled_sessions
		BEGIN SELECT RAISE(ABORT, 'settlement write failed'); END`)
	err := st.withChargeSettlement(0, "uid-rollback", func(tx *chargeSettlement) error {
		if err := tx.KVSet(kvKeyEmaUAh, "9999999"); err != nil {
			return err
		}
		if err := tx.insertSession(Session{StartTs: 10, EndTs: 20, Valid: true}); err != nil {
			return err
		}
		if err := tx.insertEstimate(20, 5_000_000, estimateIntegral); err != nil {
			return err
		}
		return tx.InsertEvent("cur_cal", "should-rollback")
	})
	if err == nil {
		t.Fatal("结算标识写入失败应返回错误")
	}
	wantKV(t, st, kvKeyEmaUAh, "4000000")
	wantKV(t, st, kvSessActive, "1")
	wantKV(t, st, kvSessEndTs, "20")
	for _, table := range []string{"sessions", "estimates", "daily", "events", "settled_sessions"} {
		if n := countRows(t, st, table); n != 0 {
			t.Fatalf("回滚后 %s 留下 %d 行", table, n)
		}
	}
}

func TestSettlementPropagatesIgnoredStateFailure(t *testing.T) {
	st := openTestStore(t, filepath.Join(t.TempDir(), "battery.db"))
	t.Cleanup(func() { _ = st.Close() })
	mustExec(t, st, `CREATE TRIGGER fail_calibration_state BEFORE INSERT ON kv
		WHEN NEW.k = 'cur_scale'
		BEGIN SELECT RAISE(ABORT, 'calibration state write failed'); END`)
	err := st.withChargeSettlement(0, "uid-state-error", func(tx *chargeSettlement) error {
		_ = tx.KVSet(kvCurrentScale, "1")
		return tx.insertSession(Session{StartTs: 10, EndTs: 20})
	})
	if err == nil || countRows(t, st, "sessions") != 0 || countRows(t, st, "settled_sessions") != 0 {
		t.Fatalf("刻度状态写入失败应回滚整次结算，实际错误：%v", err)
	}
}

func TestSettlementIdempotentByUID(t *testing.T) {
	st := openTestStore(t, filepath.Join(t.TempDir(), "battery.db"))
	t.Cleanup(func() { _ = st.Close() })
	const uid = "uid-dup"
	if err := st.withChargeSettlement(0, uid, func(tx *chargeSettlement) error {
		if err := tx.KVSet(kvKeyEmaUAh, "4000000"); err != nil {
			return err
		}
		return tx.insertSession(Session{StartTs: 10, EndTs: 20, Valid: true})
	}); err != nil {
		t.Fatalf("首次提交：%v", err)
	}
	if err := st.KVSetMany([][2]string{{kvSessUid, "next"}, {kvSessActive, "1"}}); err != nil {
		t.Fatal(err)
	}
	err := st.withChargeSettlement(0, uid, func(tx *chargeSettlement) error {
		t.Error("已提交的会话不能再次执行估算")
		return tx.insertSession(Session{StartTs: 10, EndTs: 30, Valid: true})
	})
	if !errors.Is(err, errSettlementCommitted) {
		t.Fatalf("重复提交返回 %v", err)
	}
	wantKV(t, st, kvKeyEmaUAh, "4000000")
	wantKV(t, st, kvSessActive, "1")
	if countRows(t, st, "sessions") != 1 || countRows(t, st, "settled_sessions") != 1 {
		t.Fatal("重试只能保留首次提交的结果")
	}
}

// 采样管线端到端：结算提交后会话行、估算点、估算器 kv、active=0 与唯一标识
// 同时存在，且标识与会话状态里持久化的 uid 一致。
func TestPipelineSettlementCommitsUID(t *testing.T) {
	t.Run("stable", func(t *testing.T) {
		r := newPipeRig(t)
		assertPipelineSettlement(t, r)
	})
	t.Run("ml", func(t *testing.T) {
		r := newPipeRig(t)
		r.p.SetEstimator(NewLearning(r.st, 1))
		assertPipelineSettlement(t, r)
	})
}

func assertPipelineSettlement(t *testing.T, r *pipeRig) {
	t.Helper()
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
	wantKV(t, r.st, kvKeySamples, "1")
	var uid string
	if err := r.st.db.QueryRow(`SELECT uid FROM settled_sessions`).Scan(&uid); err != nil {
		t.Fatalf("读取结算标识: %v", err)
	}
	if uid == "" {
		t.Fatal("结算标识不应为空")
	}
	wantKV(t, r.st, "sess_uid", uid)
}
