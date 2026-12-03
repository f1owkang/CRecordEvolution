package main

import (
	"math"
	"path/filepath"
	"strconv"
	"testing"
)

func TestWeeksTo80(t *testing.T) {
	cases := []struct {
		name    string
		est     int64
		design  int64
		perWeek float64
		want    int64
		wantOK  bool
	}{
		{"正常衰减", 4_500_000, 5_000_000, -5_000, 100, true},
		{"四舍五入", 4_500_000, 5_000_000, -4_900, 102, true},
		{"已跌破 80%", 4_000_000, 5_000_000, -5_000, 0, false},
		{"回升趋势", 4_500_000, 5_000_000, 5_000, 0, false},
		{"斜率过小超上限", 4_500_000, 5_000_000, -500, 0, false},
		{"周数不足 1", 4_000_001, 5_000_000, -100_000, 0, false},
		{"无设计容量", 4_500_000, 0, -5_000, 0, false},
		{"无估算", 0, 5_000_000, -5_000, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := WeeksTo80(tc.est, tc.design, tc.perWeek)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("WeeksTo80(%d,%d,%.0f)=(%d,%v) want (%d,%v)",
					tc.est, tc.design, tc.perWeek, got, ok, tc.want, tc.wantOK)
			}
		})
	}
	// 端点：恰好 520 周可给出（gap=520×1000µAh/周），521 周超出上限。
	if w, ok := WeeksTo80(4_520_000, 5_000_000, -1_000); !ok || w != 520 {
		t.Fatalf("上限结果=(%d,%v) want (520,true)", w, ok)
	}
	if _, ok := WeeksTo80(4_521_000, 5_000_000, -1_000); ok {
		t.Fatal("521 周应超出预测上限")
	}
}

func TestFitTrend(t *testing.T) {
	base := int64(1735689600) // 2025-01-01
	var rising []TsVal
	for d := 0; d < 30; d++ {
		rising = append(rising, TsVal{TS: base + int64(d)*86400, V: 4_500_000 - int64(d)*3000})
	}
	tr, ok := FitTrend(rising)
	if !ok || tr.State != TrendSignificant {
		t.Fatal("30天单调线性降应为显著趋势")
	}
	if tr.MahPerWeek > -19_000 || tr.MahPerWeek < -22_000 {
		t.Fatalf("斜率每周约 -21 mAh, got %.0f", tr.MahPerWeek)
	}
	// 拟合线端点（供前端画虚线）：完美线性序列应精确落在首末点容量上。
	if tr.FitFromUAh != 4_500_000 || tr.FitToUAh != 4_413_000 {
		t.Fatalf("拟合线端点 = (%.0f, %.0f), want (4500000, 4413000)", tr.FitFromUAh, tr.FitToUAh)
	}
	tr5, ok := FitTrend(rising[:5])
	if ok || tr5.State != TrendInsufficient {
		t.Fatal("点数不足应为 insufficient")
	}
	if tr5.FitFromUAh != 0 || tr5.FitToUAh != 0 {
		t.Fatalf("未达显著时不应给出拟合端点, got (%.0f, %.0f)", tr5.FitFromUAh, tr5.FitToUAh)
	}
	if tr5.SpanDay != 4 {
		t.Fatalf("insufficient 应携带跨度天数, got %d", tr5.SpanDay)
	}
	short := []TsVal{{TS: base, V: 4_500_000}, {TS: base + 40*86400, V: 4_400_000}}
	if _, ok := FitTrend(short); ok {
		t.Fatal("跨度不足应拒绝")
	}
	var flat []TsVal
	for d := 0; d < 8; d++ {
		flat = append(flat, TsVal{TS: base + int64(d)*2*86400, V: 4_500_000})
	}
	if tr, ok := FitTrend(flat); ok || tr.State != TrendInsufficient {
		t.Fatal("跨度不足应为 insufficient")
	}
}

// 交替噪声（无净衰减）数据足够但序关系不显著 ⇒ flat，区别于「还在积累」。
func TestFitTrendStableNoise(t *testing.T) {
	base := int64(1735689600)
	var noisy []TsVal
	for d := 0; d < 30; d++ {
		v := int64(4_500_000)
		if d%2 == 0 {
			v += 400_000
		} else {
			v -= 400_000
		}
		noisy = append(noisy, TsVal{TS: base + int64(d)*86400, V: v})
	}
	tr, ok := FitTrend(noisy)
	if ok || tr.State != TrendStable {
		t.Fatalf("无净衰减的交替噪声应为 stable, got state=%s ok=%v", tr.State, ok)
	}
	// 全等值序列：斜率为 0、S=0，同样是平稳而非趋势
	var flat []TsVal
	for d := 0; d < 30; d++ {
		flat = append(flat, TsVal{TS: base + int64(d)*86400, V: 5_200_000})
	}
	if tr, ok := FitTrend(flat); ok || tr.State != TrendStable {
		t.Fatalf("全等值应为 stable, got state=%s ok=%v", tr.State, ok)
	}
}

// 真实信噪比：以真实设备量级（µAh 值 + 百 mAh 级噪声）验证健康电池
// 不应被判为显著趋势——R² 门控时代这类数据是永久拒绝，现应落为 flat。
func TestFitTrendRealisticNoiseIsFlat(t *testing.T) {
	vals := []int64{5031321, 5248992, 5390526, 5187214, 5194461, 5128611,
		5025493, 4873371, 5018747, 5077712, 5118972, 5105287, 5280233,
		5276404, 5200105, 5301036, 5263403, 5234970, 5180247, 5217032, 5307552}
	base := int64(1787838387)
	// 30 个日级点（跨度 29 天，满足 28 天门槛），沿用真实噪声量级循环。
	pts := make([]TsVal, 30)
	for i := range pts {
		pts[i] = TsVal{TS: base + int64(i)*86400, V: vals[i%len(vals)]}
	}
	tr, ok := FitTrend(pts)
	if ok || tr.State != TrendStable {
		t.Fatalf("实测噪声量级应为 stable, got state=%s ok=%v", tr.State, ok)
	}
	if tr.MahPerWeek > 0 {
		t.Logf("注意：拟合斜率为正（噪声伪趋势 %.1f µAh/周），未达显著不展示", tr.MahPerWeek)
	}
}

func TestFitTrendRobustToOutlier(t *testing.T) {
	base := int64(1735689600)
	var pts []TsVal
	// 30 天每天 -20000 µAh（每周 -140000）；真实斜率陡峭，便于离群点与基线区分。
	for d := 0; d < 30; d++ {
		pts = append(pts, TsVal{TS: base + int64(d)*86400, V: 4_500_000 - int64(d)*20_000})
	}
	// 末端高杠杆点注入 +200000 µAh：单点让 OLS 斜率明显拉偏，Theil-Sen 中位数
	// 斜率不受影响（含该点的点对斜率中位数仍被纯基线点对压住），序关系显著性
	// （Mann-Kendall）也不被单点翻转。
	pts[29].V += 200_000

	tr, ok := FitTrend(pts)
	if !ok || tr.State != TrendSignificant {
		t.Fatal("陡峭单调降 + 单离群点应仍为显著趋势")
	}
	// 真值 -140000/周，±5% 窗口：OLS 会被离群点拉偏，Theil-Sen 保持 -140000。
	if tr.MahPerWeek > -133_000 || tr.MahPerWeek < -147_000 {
		t.Fatalf("离群点不应拉偏稳健斜率, got %.0f", tr.MahPerWeek)
	}
}

// 去趋势残差的正自相关应折算有效样本数，负相关不放大样本。
func TestResidualAutocorrCorrection(t *testing.T) {
	// 残差 [1,2,3,4,5]：lag-1 自相关 0.4，n_eff = 5×0.6/1.4 ≈ 2.14。
	xs := []float64{0, 1, 2, 3, 4}
	ys := []float64{1, 2, 3, 4, 5}
	rho, nEff := residualAutocorr(ys, xs, 0, 0)
	if math.Abs(rho-0.4) > 1e-9 {
		t.Fatalf("rho = %v, want 0.4", rho)
	}
	if math.Abs(nEff-5*0.6/1.4) > 1e-9 {
		t.Fatalf("nEff = %v, want %.3f", nEff, 5*0.6/1.4)
	}
	// 交替残差：负相关不放大有效样本。
	yticks := []float64{10, 12, 10, 12, 10}
	rho2, nEff2 := residualAutocorr(yticks, xs, 0, 0)
	if rho2 != 0 || nEff2 != 5 {
		t.Fatalf("负自相关应 clamp 到 0 且 nEff=n, got (%v,%v)", rho2, nEff2)
	}
}

// 剩余寿命区间：斜率分位两端都给得出时返回 [lo,hi]；含回升时只给点估计。
func TestWeeksTo80Bounds(t *testing.T) {
	tr := TrendResult{
		State:            TrendSignificant,
		MahPerWeek:       -5_000,
		SlopeLowPerWeek:  -6_000,
		SlopeHighPerWeek: -4_000,
	}
	w, lo, hi, ok := WeeksTo80Bounds(4_500_000, 5_000_000, tr)
	if !ok || w != 100 || lo != 83 || hi != 125 {
		t.Fatalf("区间 = (%d,%d,%d,%v), want (100,83,125,true)", w, lo, hi, ok)
	}
	// 斜率区间跨 0：上限无法界定，lo=hi=点估计。
	tr.SlopeHighPerWeek = 1_000
	if w, lo, hi, ok := WeeksTo80Bounds(4_500_000, 5_000_000, tr); !ok || w != 100 || lo != 100 || hi != 100 {
		t.Fatalf("含回升时应只给点估计, got (%d,%d,%d,%v)", w, lo, hi, ok)
	}
	// 不显著/无设计容量时不返回。
	if _, _, _, ok := WeeksTo80Bounds(4_500_000, 5_000_000, TrendResult{State: TrendStable, MahPerWeek: -5_000}); ok {
		t.Fatal("非显著趋势不应给区间")
	}
}

func TestTrendResultValueAt(t *testing.T) {
	tr := TrendResult{StartTs: 1000, FitFromUAh: 5_000_000, MahPerWeek: -7_000}
	// 一周后的拟合值 = 起点 - 7000µAh。
	if got := tr.ValueAt(1000 + 7*86400); math.Abs(got-4_993_000) > 1e-6 {
		t.Fatalf("ValueAt = %v, want 4993000", got)
	}
}

// 日级趋势点只取当前电池档案起点之后的行：换电池后不能把旧电池的衰减
// 带进新电池的趋势。
func TestDailyTrendPointsFiltersBatteryGen(t *testing.T) {
	st := openTestStore(t, filepath.Join(t.TempDir(), "trend.db"))
	defer func() { _ = st.Close() }()
	const base = int64(1_800_000_000)
	for i := int64(0); i < 3; i++ {
		if err := st.InsertEstimate(base+i*86400, 4_500_000-int64(i)*1000); err != nil {
			t.Fatal(err)
		}
	}
	a := &app{st: st}
	if pts := a.dailyTrendPoints(); len(pts) != 3 {
		t.Fatalf("无档案过滤时应返回全部日点, got %d", len(pts))
	}
	if err := st.KVSet(kvBatteryGenTs, strconv.FormatInt(base+86400, 10)); err != nil {
		t.Fatal(err)
	}
	pts := a.dailyTrendPoints()
	if len(pts) != 2 || pts[0].TS != base+86400 {
		t.Fatalf("应只保留档案起点后的日点, got %+v", pts)
	}
}
