package main

import (
	"errors"
	"math"
	"path/filepath"
	"strings"
	"testing"
)

func newTestStable(t *testing.T) (*Stable, *Store) {
	t.Helper()
	st, err := OpenStore(filepath.Join(t.TempDir(), "battery.db"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return NewStable(st), st
}

func baseSession() Session {
	return Session{
		StartTs: 1000, EndTs: 2000,
		StartCap: 40, EndCap: 100,
		AccUAs:  8208000000,
		AvgI:    1500000,
		CRate:   0.375,
		TempMin: 25, TempMax: 33, TempAvg: 29,
		VStart: 4200000, Duration: 1000,
		Valid: true,
	}
}

func kvString(t *testing.T, st *Store, key string) (string, bool) {
	t.Helper()
	return st.KVGet(key)
}

// 自适应权重：各质量分项独立降权，离群阻尼压到上限，权重
// 夹在 [0.02, 0.35]。
func TestStableSessionWeightQuality(t *testing.T) {
	good := SettledSession{
		Session: Session{
			StartCap: 20, EndCap: 100, TempMin: 25, TempMax: 33,
			AvgI: 2_000_000, Duration: 1000,
		},
		CounterUAh: 3_000_000, CounterKnown: true, Calibrated: true,
		CurrentStdUA: 100_000, // CV 0.05
	}
	const ema = int64(4_000_000)
	const est = int64(4_000_000)
	base := stableSessionWeight(good, ema, 10, est)
	if math.Abs(base.Weight-0.30) > 1e-9 || base.Note != "" {
		t.Fatalf("高质量满充会话权重 = %+v, want 0.30 无备注", base)
	}

	cases := []struct {
		name   string
		modify func(SettledSession) SettledSession
		want   float64
		note   string
	}{
		{"SOC 幅度 20 点降权", func(s SettledSession) SettledSession {
			s.StartCap = 80
			s.EndCap = 100
			return s
		}, 0.21, "soc"},
		{"温度波动 30 度", func(s SettledSession) SettledSession {
			s.TempMin, s.TempMax = 15, 45
			return s
		}, 0.21, "temp"},
		{"电流 CV 1.2", func(s SettledSession) SettledSession {
			s.CurrentStdUA = 2_400_000
			return s
		}, 0.27, "current"},
		{"缺失 30%", func(s SettledSession) SettledSession {
			s.MissingSecs = 300
			return s
		}, 0.21, "gap"},
		{"有电量计但被拒", func(s SettledSession) SettledSession {
			s.CounterUAh = 0
			return s
		}, 0.21, "integral"},
		{"电流单位未校准", func(s SettledSession) SettledSession {
			s.Calibrated = false
			return s
		}, 0.24, "uncalibrated"},
	}
	for _, tc := range cases {
		got := stableSessionWeight(tc.modify(good), ema, 10, est)
		if math.Abs(got.Weight-tc.want) > 1e-9 {
			t.Fatalf("%s: 权重 = %v, want %v", tc.name, got.Weight, tc.want)
		}
		if !strings.Contains(got.Note, tc.note) {
			t.Fatalf("%s: 备注 = %q, 应包含 %q", tc.name, got.Note, tc.note)
		}
	}

	// 离群阻尼：samples≥5 且隐含容量偏离 EMA 30% 以上 ⇒ 权重上限 0.05。
	outlier := stableSessionWeight(good, ema, 10, 6_000_000)
	if math.Abs(outlier.Weight-stableOutlierWeight) > 1e-9 || !strings.Contains(outlier.Note, "outlier") {
		t.Fatalf("离群会话权重 = %+v, want %.2f(outlier)", outlier, stableOutlierWeight)
	}
	// 样本不足 5 个不做离群比较（仍在建立基线）。
	if w := stableSessionWeight(good, ema, 4, 6_000_000); math.Abs(w.Weight-0.30) > 1e-9 {
		t.Fatalf("样本不足时不应阻尼, got %v", w.Weight)
	}

	// 全部分项叠加后夹到下界 0.02（用未满充会话，基准权重 0.10）。
	worst := good
	worst.StartCap, worst.EndCap = 80, 98
	worst.TempMin, worst.TempMax = 15, 45
	worst.CurrentStdUA = 4_000_000
	worst.MissingSecs = 800
	worst.CounterUAh = 0
	worst.Calibrated = false
	if w := stableSessionWeight(worst, ema, 10, est); math.Abs(w.Weight-stableWeightMin) > 1e-9 {
		t.Fatalf("最差会话权重 = %v, want 下界 %.2f", w.Weight, stableWeightMin)
	}
}

// 首笔会话是种子，不经过 EMA 融合，权重应为 0（日志不显示权重）。
func TestStableSeedHasNoWeight(t *testing.T) {
	est, _ := newTestStable(t)
	upd, err := est.OnSession(SettledSession{Session: baseSession(), AccUAs: 8208000000, DesignUAh: 4000000})
	if err != nil {
		t.Fatal(err)
	}
	if upd.Weight != 0 || upd.WeightNote != "" {
		t.Fatalf("种子会话权重 = (%v,%q), want (0,\"\")", upd.Weight, upd.WeightNote)
	}
}

func TestOnSessionRejectsTempOutOfRange(t *testing.T) {
	est, st := newTestStable(t)

	cases := []struct {
		name    string
		tempMin int64
		tempMax int64
	}{
		{"temp_min低于15", 12, 35},
		{"temp_max高于45", 20, 46},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sess := baseSession()
			sess.TempMin = tc.tempMin
			sess.TempMax = tc.tempMax
			sr := SettledSession{Session: sess, AccUAs: 8208000000, DesignUAh: 4000000}

			upd, err := est.OnSession(sr)
			if err == nil {
				t.Fatalf("越温会话应被拒绝，得到 %+v", upd)
			}
			var re *RejectError
			if !errors.As(err, &re) {
				t.Fatalf("错误类型 = %T, want *RejectError", err)
			}
			if re.Result.Accepted {
				t.Fatal("拒绝结果 Accepted 不应为 true")
			}
			if re.Result.Reason != "temp_out_of_range" {
				t.Fatalf("Reason = %q, want temp_out_of_range", re.Result.Reason)
			}
			if upd.Changed {
				t.Fatal("拒绝时 Changed 应为 false")
			}
			if _, ok := kvString(t, st, "samples"); ok {
				t.Fatal("拒绝时 samples 不应写入")
			}
		})
	}
}

func TestStableAcceptsUnknownTemp(t *testing.T) {
	// temp 节点缺失时 TempMin=TempMax=0，视为未知温度，不做门控
	est, _ := newTestStable(t)

	sess := baseSession()
	sess.TempMin = 0
	sess.TempMax = 0
	sr := SettledSession{Session: sess, AccUAs: 8208000000, DesignUAh: 4000000}

	upd, err := est.OnSession(sr)
	if err != nil {
		t.Fatalf("未知温度会话应被接受: %v", err)
	}
	if !upd.Changed {
		t.Fatal("接受时 Changed 应为 true")
	}
	if upd.Samples != 1 {
		t.Fatalf("Samples = %d, want 1", upd.Samples)
	}
}

func TestOnSessionRejectsDeltaBelow20(t *testing.T) {
	est, st := newTestStable(t)

	sess := baseSession()
	sess.EndCap = 55
	sr := SettledSession{Session: sess, AccUAs: 8208000000, DesignUAh: 4000000}

	upd, err := est.OnSession(sr)
	if err == nil {
		t.Fatalf("delta<20 会话应被拒绝，得到 %+v", upd)
	}
	var re *RejectError
	if !errors.As(err, &re) {
		t.Fatalf("错误类型 = %T, want *RejectError", err)
	}
	if re.Result.Reason != "delta_lt_20" {
		t.Fatalf("Reason = %q, want delta_lt_20", re.Result.Reason)
	}
	if upd.Changed {
		t.Fatal("拒绝时 Changed 应为 false")
	}
	if _, ok := kvString(t, st, "samples"); ok {
		t.Fatal("拒绝时 samples 不应写入")
	}
}

func TestOnSessionRejectsOutsideWindow(t *testing.T) {
	est, _ := newTestStable(t)

	cases := []struct {
		name   string
		accUAs int64
	}{
		{"低于0.5倍设计容量", 3420000000},
		{"高于1.5倍设计容量", 13176000000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sr := SettledSession{Session: baseSession(), AccUAs: tc.accUAs, DesignUAh: 4000000}

			upd, err := est.OnSession(sr)
			if err == nil {
				t.Fatalf("窗口外会话应被拒绝，得到 %+v", upd)
			}
			var re *RejectError
			if !errors.As(err, &re) {
				t.Fatalf("错误类型 = %T, want *RejectError", err)
			}
			if re.Result.Reason != "out_of_window" {
				t.Fatalf("Reason = %q, want out_of_window", re.Result.Reason)
			}
			if upd.Changed {
				t.Fatal("拒绝时 Changed 应为 false")
			}
		})
	}
}

func TestOnSessionEMAAcrossSessions(t *testing.T) {
	est, st := newTestStable(t)

	first := SettledSession{Session: baseSession(), AccUAs: 1440000000, DesignUAh: 4000000}
	first.StartCap = 80
	first.EndCap = 100
	first.TempMin = 15
	first.TempMax = 45

	upd, err := est.OnSession(first)
	if err != nil {
		t.Fatalf("首会话(delta恰为20、窗口下界恰为0.5倍、温度恰在15/45边界)应被接受: %v", err)
	}
	if !upd.Changed {
		t.Fatal("接受时 Changed 应为 true")
	}
	if upd.EstUAh != 2000000 {
		t.Fatalf("首会话 EstUAh = %d, want 2000000(种子即 ua_full)", upd.EstUAh)
	}
	if upd.Samples != 1 {
		t.Fatalf("首会话 Samples = %d, want 1", upd.Samples)
	}
	if v, ok := kvString(t, st, "samples"); !ok || v != "1" {
		t.Fatalf(`kv[samples] = (%q,%v), want ("1",true)`, v, ok)
	}
	if v, ok := kvString(t, st, "ema_ua"); !ok || v != "2000000" {
		t.Fatalf(`kv[ema_ua] = (%q,%v), want ("2000000",true)`, v, ok)
	}

	second := SettledSession{Session: baseSession(), AccUAs: 3000000240, DesignUAh: 4000000}
	second.StartCap = 80
	second.EndCap = 100
	second.StartTs = 5000
	second.EndTs = 6000

	upd2, err := est.OnSession(second)
	if err != nil {
		t.Fatalf("第二会话应被接受: %v", err)
	}
	if !upd2.Changed {
		t.Fatal("接受时 Changed 应为 true")
	}
	// 自适应权重：满充基准 0.30 × SOC 幅度 delta20 的 0.70 ×
	// 未校准 0.80 = 0.168；(2000000*0.832 + 4166667*0.168) ≈ 2364000。
	if upd2.EstUAh != 2364000 {
		t.Fatalf("第二会话 EstUAh = %d, want 2364000(质量权重 0.168)", upd2.EstUAh)
	}
	if math.Abs(upd2.Weight-0.168) > 1e-9 || upd2.WeightNote != "soc,uncalibrated" {
		t.Fatalf("权重 = (%.3f, %q), want (0.168, soc,uncalibrated)", upd2.Weight, upd2.WeightNote)
	}
	if upd2.Samples != 2 {
		t.Fatalf("第二会话 Samples = %d, want 2", upd2.Samples)
	}
	if v, ok := kvString(t, st, "samples"); !ok || v != "2" {
		t.Fatalf(`kv[samples] = (%q,%v), want ("2",true)`, v, ok)
	}
	if v, ok := kvString(t, st, "ema_ua"); !ok || v != "2364000" {
		t.Fatalf(`kv[ema_ua] = (%q,%v), want ("2364000",true)`, v, ok)
	}
}

func TestOnSessionPartialWeightReduced(t *testing.T) {
	// 未满充会话（EndCap<fullSealCap）不作门控但降权至 1/10：保留采信资格，
	// 抑制其偏高隐含容量对显示值的拉动
	est, st := newTestStable(t)

	first := SettledSession{Session: baseSession(), AccUAs: 1440000000, DesignUAh: 4000000}
	first.StartCap = 80
	first.EndCap = 100
	if upd, err := est.OnSession(first); err != nil {
		t.Fatalf("种子会话应被接受: %v", err)
	} else if upd.EstUAh != 2000000 {
		t.Fatalf("种子 EstUAh = %d, want 2000000", upd.EstUAh)
	}

	second := SettledSession{Session: baseSession(), AccUAs: 3000000240, DesignUAh: 4000000}
	second.StartCap = 78
	second.EndCap = 98
	second.StartTs = 5000
	second.EndTs = 6000
	upd2, err := est.OnSession(second)
	if err != nil {
		t.Fatalf("未满充会话应被接受（不作门控）: %v", err)
	}
	// 未满充基准 0.10 × SOC delta20 的 0.70 × 未校准 0.80 = 0.056；
	// (2000000*0.944 + 4166667*0.056) ≈ 2121333。
	if want := int64(2121333); upd2.EstUAh != want {
		t.Fatalf("未满充会话 EstUAh = %d, want %d", upd2.EstUAh, want)
	}
	if math.Abs(upd2.Weight-0.056) > 1e-9 {
		t.Fatalf("未满充权重 = %v, want 0.056", upd2.Weight)
	}
	if v, _ := st.KVGet(kvKeyEmaUAh); v != "2121333" {
		t.Fatalf(`kv[ema_ua] = %q, want "2121333"`, v)
	}
}

func TestStableNeverProducesSigma(t *testing.T) {
	// stable 通道无 P 矩阵：返回值 SigmaMah 恒为 0，且不落 kv 键
	est, st := newTestStable(t)

	sr := SettledSession{Session: baseSession(), AccUAs: 8208000000, DesignUAh: 4000000}
	upd, err := est.OnSession(sr)
	if err != nil {
		t.Fatalf("会话应被接受: %v", err)
	}
	if upd.SigmaMah != 0 {
		t.Fatalf("stable 的 SigmaMah = %v, want 0", upd.SigmaMah)
	}
	if _, ok := st.KVGet(kvKeyEmaSigma); ok {
		t.Fatalf("stable 通道不应写入 kv[%s] 键", kvKeyEmaSigma)
	}
}

type brokenKV struct{}

func (brokenKV) KVGet(string) (string, bool) { return "", false }
func (brokenKV) KVSet(string, string) error  { return errors.New("disk full") }

func TestOnSessionPropagatesKVPersistError(t *testing.T) {
	est := NewStable(brokenKV{})

	sr := SettledSession{Session: baseSession(), AccUAs: 8208000000, DesignUAh: 4000000}

	upd, err := est.OnSession(sr)
	if err == nil || err.Error() != "disk full" {
		t.Fatalf("err = %v, want disk full", err)
	}
	if upd.Changed {
		t.Fatal("持久化失败时 Changed 应为 false")
	}
}

// 窗口门控为会话通道与中段校准通道共用：两条通道都会吃到量纲误判/脏样本，
// 量纲误判或脏样本会同比放大，门控口径必须一致。
func TestCapacityInWindow(t *testing.T) {
	cases := []struct {
		name    string
		fullUAh int64
		design  int64
		want    bool
	}{
		{"0.75 倍设计容量", 3_000_000, 4_000_000, true},
		{"下边界 0.5 倍", 2_000_000, 4_000_000, true},
		{"上边界 1.5 倍", 6_000_000, 4_000_000, true},
		{"低于下界", 1_999_999, 4_000_000, false},
		{"高于上界", 6_000_001, 4_000_000, false},
		// 量纲误乘 1000 倍后的中段隐含值（15592mAh）应被窗口拒绝
		{"实测污染值", 15_592_000, 4_000_000, false},
		{"设计容量缺失放行正值", 999_999, 0, true},
		{"设计容量缺失拒收零", 0, 0, false},
		{"设计容量缺失拒收负值", -1, 0, false},
	}
	for _, c := range cases {
		if got := capacityInWindow(c.fullUAh, c.design); got != c.want {
			t.Errorf("%s: capacityInWindow(%d, %d) = %v, want %v", c.name, c.fullUAh, c.design, got, c.want)
		}
	}
}

// 无设计容量时不能把非正隐含容量当首笔基线：两拍长间隔的残缺积分会给出 0。
func TestEvaluateStableRejectsNonPositiveCapacityWithoutDesign(t *testing.T) {
	for _, accUAs := range []int64{0, -8_208_000_000} {
		sr := SettledSession{
			Session: Session{
				StartCap: 40, EndCap: 100,
				TempMin: 20, TempMax: 30,
			},
			AccUAs:    accUAs,
			DesignUAh: 0,
		}
		res := evaluateStable(sr)
		if res.Accepted || res.Reason != "out_of_window" {
			t.Errorf("AccUAs=%d: evaluateStable = %+v, want rejected out_of_window", accUAs, res)
		}
	}
}
