package main

import (
	"strings"
	"testing"
	"time"
)

// 积分口径：首拍不积分、后续拍按真实间隔做梯形积分。
func TestSessionIntegrationTrapezoidFirstTick(t *testing.T) {
	r := newPipeRig(t)
	// 4 拍 6A：首拍建立端点不积分，后 3 个区间各 6A×60s。
	for i := int64(0); i < 4; i++ {
		r.put(20+i, 6_000_000, 4_200_000)
		r.step("Charging")
	}
	if got := kvInt(r.st, kvSessAcc); got != 1_080_000_000 {
		t.Fatalf("sess_acc_uas = %d, want 1080000000（3 个 6A×60s 区间）", got)
	}
}

// 采样中断（休眠/进程暂停）：间隔 >90s 的区间不计入积分，而是标记为缺失，
// 不假定这段时间一直在充电。
func TestSessionIntegrationMarksGapMissing(t *testing.T) {
	r := newPipeRig(t)
	for i := int64(0); i < 3; i++ {
		r.put(20+i, 6_000_000, 4_200_000)
		r.step("Charging")
	}
	if got := kvInt(r.st, kvSessAcc); got != 720_000_000 {
		t.Fatalf("前 3 拍积分 = %d, want 720000000", got)
	}
	// 跳过 4 分钟（step 自身再 +1 分钟 ⇒ 间隔 300s > 90s）。
	r.cur = r.cur.Add(4 * time.Minute)
	r.put(23, 6_000_000, 4_200_000)
	r.step("Charging")
	if got := kvInt(r.st, kvSessAcc); got != 720_000_000 {
		t.Fatalf("长间隔不应被假定持续充电, acc = %d, want 720000000", got)
	}
	if got := kvInt(r.st, kvSessMissingSecs); got != 300 {
		t.Fatalf("sess_missing_secs = %d, want 300", got)
	}
	// 结算时把缺失区间落事件（不静默丢数据）。
	r.put(23, 500_000, 4_300_000)
	r.step("Discharging")
	r.step("Discharging")
	if out := r.step("Discharging"); !out.SessionSettled {
		t.Fatal("三拍拔出应结算")
	}
	var detail string
	if err := r.st.db.QueryRow(`SELECT detail FROM events WHERE kind='sess_gap' ORDER BY rowid DESC LIMIT 1`).Scan(&detail); err != nil {
		t.Fatalf("应有 sess_gap 事件: %v", err)
	}
	if !strings.Contains(detail, "300") {
		t.Fatalf("sess_gap detail 应包含缺失秒数, got %q", detail)
	}
}

// 时钟回拨：真实间隔无法确定，本区间不计积分也不计入缺失秒数（回拨量不代表
// 真实流逝时间），并落 sess_clock 事件。
func TestSessionIntegrationClockRollback(t *testing.T) {
	r := newPipeRig(t)
	r.put(20, 6_000_000, 4_200_000)
	r.step("Charging")
	r.put(21, 6_000_000, 4_200_000)
	r.step("Charging")
	if got := kvInt(r.st, kvSessAcc); got != 360_000_000 {
		t.Fatalf("回拨前积分 = %d, want 360000000", got)
	}
	// 回拨 2 分钟，step 再 +1 分钟 ⇒ 新时刻比上一拍早 60s。
	r.cur = r.cur.Add(-2 * time.Minute)
	r.put(22, 6_000_000, 4_200_000)
	r.step("Charging")
	if got := kvInt(r.st, kvSessAcc); got != 360_000_000 {
		t.Fatalf("时钟回拨区间不应积分, acc = %d, want 360000000", got)
	}
	if got := kvInt(r.st, kvSessMissingSecs); got != 0 {
		t.Fatalf("回拨不应计入缺失秒数, got %d", got)
	}
	var n int
	if err := r.st.db.QueryRow(`SELECT count(*) FROM events WHERE kind='sess_clock'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("应落 1 条 sess_clock 事件, got %d", n)
	}
	// 回拨后的下一拍恢复积分（基线已推进到回拨后的时刻）。
	r.put(23, 6_000_000, 4_200_000)
	r.step("Charging")
	if got := kvInt(r.st, kvSessAcc); got != 720_000_000 {
		t.Fatalf("回拨后应恢复积分, acc = %d, want 720000000", got)
	}
}

// 保留电流方向：充电中的净放电（负电流）应冲减积分，而不是被绝对值掩盖；
// 样本表仍按幅值记录（样本口径是电流幅值，不是会话净电量）。
func TestSessionIntegrationKeepsDirection(t *testing.T) {
	r := newPipeRig(t)
	r.put(20, 6_000_000, 4_200_000)
	r.step("Charging")
	r.put(30, 6_000_000, 4_200_000)
	r.step("Charging")
	if got := kvInt(r.st, kvSessAcc); got != 360_000_000 {
		t.Fatalf("充电积分 = %d, want 360000000", got)
	}
	r.put(40, -2_000_000, 4_190_000)
	r.step("Charging")
	// 梯形 (6A + -2A)/2 × 60s = 1.2e8，总 4.8e8。
	if got := kvInt(r.st, kvSessAcc); got != 480_000_000 {
		t.Fatalf("负电流应冲减积分, acc = %d, want 480000000", got)
	}
	rows, err := r.st.SamplesRange(0, 1<<62)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 || rows[len(rows)-1].UA != 2_000_000 {
		t.Fatalf("样本应记录电流幅值 2A, got %+v", rows)
	}
}

// 部分内核充电报负、放电报正：会话首拍学习符号修正，积分为正；样本口径不变。
func TestSessionIntegrationLearnsInvertedSign(t *testing.T) {
	r := newPipeRig(t)
	for i := int64(0); i < 3; i++ {
		r.put(20+i, -6_000_000, 4_200_000)
		r.step("Charging")
	}
	if got := kvInt(r.st, kvSessSignFix); got != -1 {
		t.Fatalf("sess_sign_fix = %d, want -1（内核充电报负）", got)
	}
	if got := kvInt(r.st, kvSessAcc); got != 720_000_000 {
		t.Fatalf("符号修正后积分 = %d, want 720000000", got)
	}
	rows, err := r.st.SamplesRange(0, 1<<62)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.UA != 6_000_000 {
			t.Fatalf("样本仍按幅值记录, got %d", row.UA)
		}
	}
}

// finishChargeForTest 用低电流满电去抖三拍结束当前充电会话。
func finishChargeForTest(t *testing.T, r *pipeRig) Session {
	t.Helper()
	r.put(r.p.sess.lastCap, 20_000, 4_100_000)
	for k := 0; k < 3; k++ {
		if out := r.step("Full"); out.SessionSettled {
			return onlySession(t, r.st)
		}
	}
	t.Fatal("满电去抖三拍后未结算")
	return Session{}
}

// 电量计末段缺测：40→100 每分钟 2.4A，每拍差分 +40000µAh，85% 后 cc 为 0。
// 历史和估算都应采用全程积分，不能将前 45 个百分点的差分当作全段电量。
func TestChargeCounterTailMissingUsesFullIntegral(t *testing.T) {
	r := newPipeRig(t)
	cc := int64(6_000_000)
	putCounter(t, r, cc)
	for i := int64(0); i <= 60; i++ {
		capVal := 40 + i
		if i > 0 && capVal <= 85 {
			cc += 40_000
		}
		if capVal > 85 {
			putCounter(t, r, 0)
		} else {
			putCounter(t, r, cc)
		}
		r.put(capVal, 2_400_000, 4_100_000)
		r.step("Charging")
		if i == 55 {
			r.rebuildPipeline()
		}
	}
	sess := finishChargeForTest(t, r)
	if !sess.Valid {
		t.Fatalf("电量计末段缺测时应采信完整积分，实际被拒 reason=%s", sess.InvalidReason)
	}
	if sess.CounterUAh != 0 || sess.AccUAs/3600 != 2_400_000 {
		t.Fatalf("未回退到完整积分：%+v", sess)
	}
	if est := convSession(sess).EstMah; est == nil || *est != 4000 {
		t.Fatal("历史记录应显示 4000 mAh")
	}
	if got := kvInt(r.st, kvKeyEmaUAh); got != 4_000_000 {
		t.Fatalf("EMA = %d, want 4000000", got)
	}
}

// 中间缺测后恢复：电量计的累计差分包含缺测区间，按可信差分补回，仍覆盖全段。
// 重启发生在缺测期间时，覆盖端点与差分基线也必须随会话恢复。
func TestChargeCounterMiddleMissingRecoverySurvivesRestart(t *testing.T) {
	r := newPipeRig(t)
	const cc0 = int64(6_000_000)
	for i := int64(0); i <= 60; i++ {
		if i >= 10 && i <= 15 {
			putCounter(t, r, 0)
		} else {
			putCounter(t, r, cc0+i*40_000)
		}
		r.put(40+i, 2_400_000, 4_100_000)
		r.step("Charging")
		if i == 12 {
			r.rebuildPipeline()
		}
	}
	sess := finishChargeForTest(t, r)
	if !sess.Valid {
		t.Fatalf("中间缺测恢复后应采信电量计，实际被拒 reason=%s", sess.InvalidReason)
	}
	if sess.CounterUAh != 2_400_000 {
		t.Fatalf("sessions.cc = %d, want 2400000（恢复后的可信差分包含缺测区间）", sess.CounterUAh)
	}
	if got := kvInt(r.st, kvKeyEmaUAh); got != 4_000_000 {
		t.Fatalf("EMA = %d, want 4000000", got)
	}
}

// 电量计末段缺测且采样中断造成积分同样缺测时，两路都不完整：既不能把部分
// 电量除以全段 SOC，也不能用残缺积分，必须拒收而不是学进一个偏低的容量。
func TestChargeCounterTailMissingWithIntegralGapRejected(t *testing.T) {
	r := newPipeRig(t)
	cc := int64(6_000_000)
	putCounter(t, r, cc)
	for i := int64(0); i <= 45; i++ {
		if i > 0 {
			cc += 40_000
		}
		putCounter(t, r, cc)
		r.put(40+i, 2_400_000, 4_100_000)
		r.step("Charging")
	}
	// 下一拍间隔 3660s（> sessionMaxGap）：85→100 这一段积分与电量计都缺。
	r.cur = r.cur.Add(time.Hour)
	putCounter(t, r, 0)
	r.put(100, 2_400_000, 4_100_000)
	r.step("Charging")
	sess := finishChargeForTest(t, r)
	if sess.Valid {
		t.Fatal("电量计末段缺测且积分也缺测时不应采信")
	}
	if sess.InvalidReason != "out_of_window" {
		t.Fatalf("invalid_reason = %q, want out_of_window", sess.InvalidReason)
	}
	if n := countRows(t, r.st, "estimates"); n != 0 {
		t.Fatalf("被拒会话不应写估算, rows=%d", n)
	}
}

// 无设计容量、无电量计，40→100 仅两拍且间隔 3600s（> sessionMaxGap）：积分
// 未覆盖任何区间，隐含满容量为 0。旧实现因设计容量缺失而放行，把 0 采信为
// 首笔基线；应拒收非正隐含容量。
func TestChargeWithoutDesignRejectsZeroImpliedCapacity(t *testing.T) {
	r := newPipeRig(t)
	r.p.SetDesignUAh(0)
	r.put(40, 2_400_000, 4_100_000)
	r.step("Charging")
	r.cur = r.cur.Add(59 * time.Minute)
	r.put(100, 2_400_000, 4_100_000)
	r.step("Charging")
	sess := finishChargeForTest(t, r)
	if sess.Valid {
		t.Fatalf("无设计容量时隐含容量为 0 不应采信（sessions.ua=%d cc=%d）", sess.AccUAs, sess.CounterUAh)
	}
	if sess.InvalidReason != "out_of_window" {
		t.Fatalf("invalid_reason = %q, want out_of_window", sess.InvalidReason)
	}
	if got := kvInt(r.st, kvKeySamples); got != 0 {
		t.Fatalf("被拒会话不应推进样本计数, got %d", got)
	}
}
