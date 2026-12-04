package trend

import (
	"math"
	"math/rand/v2"
	"slices"
	"sort"
	"testing"
)

func TestFitTrendDailyObservations(t *testing.T) {
	const day = int64(secondsPerDay)
	// 30 天跨度内只有 3 个观测日，即使有几十次会话也不能判趋势。
	var bursts []Point
	for _, d := range []int64{0, 14, 30} {
		for i := int64(0); i < 20; i++ {
			bursts = append(bursts, Point{d*day + i, 4_500_000 - d*1000})
		}
	}
	if tr, ok := FitTrend(bursts); ok || tr.State != Insufficient || tr.SpanDay != 30 {
		t.Fatalf("只覆盖三个观测日的密集数据应为 insufficient，得到 %+v", tr)
	}

	var daily, dense []Point
	for d := int64(0); d < 35; d++ {
		p := Point{d*day + 3600, 4_500_000 - d*1000}
		daily = append(daily, p)
		dense = append(dense, Point{p.TS - 1, p.V - 200_000}, p, p, p)
	}
	slices.Reverse(dense)
	want, wantOK := FitTrend(daily)
	if tr, ok := FitTrend(dense); !wantOK || ok != wantOK || tr != want {
		t.Fatalf("日内增加旧点和重复点后结果应一致，得到 %+v，期望 %+v", tr, want)
	}
}

func TestTrendDayBoundaryAndDuplicateTimestamp(t *testing.T) {
	pts := []Point{{0, 5}, {-1, 2}, {-2, 8}, {-1, 6}, {0, 99}, {-1, 4}}
	original := slices.Clone(pts)
	want := []Point{{-1, 4}, {0, 99}}
	if got := dailyPoints(pts); !slices.Equal(got, want) || !slices.Equal(pts, original) {
		t.Fatalf("按日去重得到 %v 期望 %v，输入必须保持原序", got, want)
	}
}

func TestMannKendallTies(t *testing.T) {
	// n=8，有三项与两项的并列组，分别扣除 66 和 18。
	variance, _ := rankSummary([]float64{1, 1, 1, 2, 2, 3, 4, 5})
	if want := float64(8*7*21-66-18) / 18; variance != want {
		t.Fatalf("修正并列值后的 MK 方差 = %v，期望 %v", variance, want)
	}
	variance, _ = rankSummary(make([]float64, 30))
	if variance != 0 {
		t.Fatalf("全并列的 MK 方差 = %v，期望 0", variance)
	}
}

func TestTrendResidualAutocorr(t *testing.T) {
	xs := []float64{0, 1, 2, 3, 4}
	// 去掉斜率 3 后，去均值残差为 [-2,-1,0,1,2]。
	rho, nEff := residualAutocorr(xs, []float64{1, 5, 9, 13, 17}, 3)
	if math.Abs(rho-0.4) > 1e-9 || math.Abs(nEff-5*0.6/1.4) > 1e-9 {
		t.Fatalf("正自相关修正得到 rho=%v、nEff=%v，期望 0.4 和约 2.14", rho, nEff)
	}
	rho, nEff = residualAutocorr(xs, []float64{10, 12, 10, 12, 10}, 0)
	if rho != 0 || nEff != 5 {
		t.Fatalf("负自相关不应放大有效样本，得到 rho=%v、nEff=%v", rho, nEff)
	}
}

func TestFitTrendSynthetic(t *testing.T) {
	const runs = 240
	cases := []struct {
		name             string
		days             int
		rho, sigmaMAh    float64
		mAhPerWeek       float64
		stepWeight       float64
		minHits, maxHits int
	}{
		{"无衰减_独立噪声", 168, 0, 25, 0, 0, 0, 20},
		{"无衰减_正自相关", 168, 0.65, 25, 0, 0, 0, 24},
		{"无衰减_强正自相关", 168, 0.85, 25, 0, 0, 0, 30},
		{"无衰减_强正自相关短窗", 56, 0.85, 25, 0, 0, 0, 40},
		{"缓慢衰减_长窗", 168, 0.65, 25, -2, 0, 150, runs},
		{"缓慢衰减_短窗", 56, 0.65, 25, -2, 0, 0, 70},
		{"缓慢衰减_高噪声", 168, 0.65, 100, -2, 0, 0, 70},
		{"工况切换_一步到位", 168, 0.65, 25, 0, 1, 0, 12},
		{"工况切换_EMA过渡", 168, 0.65, 25, 0, 0.10, 0, 35},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var oldHits, hits int
			slopes := make([]float64, 0, runs)
			for seed := uint64(1); seed <= runs; seed++ {
				pts := syntheticPoints(seed, tc.days, tc.rho, tc.sigmaMAh, tc.mAhPerWeek, tc.stepWeight)
				base := legacySignificant(pts, tc.mAhPerWeek < 0)
				tr, ok := FitTrend(pts)
				if base {
					oldHits++
				}
				if ok && (tc.mAhPerWeek == 0 || tr.MahPerWeek < 0) {
					hits++
				}
				slopes = append(slopes, tr.MahPerWeek/1000)
			}
			sort.Float64s(slopes)
			t.Logf("显著 %d/%d（旧版 %d/%d），所有拟合周斜率中位数 %.2f mAh/周", hits, runs, oldHits, runs, median(slopes))
			if hits < tc.minHits || hits > tc.maxHits {
				t.Fatalf("显著数 %d，期望落在 [%d,%d]", hits, tc.minHits, tc.maxHits)
			}
		})
	}
}

func syntheticPoints(seed uint64, days int, rho, sigmaMAh, mAhPerWeek, stepWeight float64) []Point {
	rng := rand.New(rand.NewPCG(seed, 937))
	noise := sigmaMAh * rng.NormFloat64()
	innovation := sigmaMAh * math.Sqrt(1-rho*rho)
	var pts []Point
	// 30–70% 处切换工况，升降各半，两侧都没有真实衰减。
	stepDay := days * (3 + int(seed%5)) / 10
	targetOffset := float64(1-2*int(seed%2)) * 175
	var offset float64
	for d := 0; d < days; d++ {
		if d%7 == 6 {
			continue // 每周漏测一天，斜率仍使用实际时间
		}
		noise = rho*noise + innovation*rng.NormFloat64()
		if d >= stepDay {
			offset += stepWeight * (targetOffset - offset)
		}
		value := 4500 + float64(d)*mAhPerWeek/7 + noise + offset
		// 取整到 5 mAh 以产生并列容量，时刻在每天的几个小时内变化。
		pts = append(pts, Point{int64(d*secondsPerDay + (d%5)*3600), int64(math.Round(value/5)) * 5000})
	}
	return pts
}

// 复现 b2792303 的无并列校正 MK 判定和 nEff 方差替换，只供对照实验。
func legacySignificant(pts []Point, decay bool) bool {
	n := len(pts)
	xs := make([]float64, n)
	ys := make([]float64, n)
	for i, p := range pts {
		xs[i] = float64(p.TS-pts[0].TS) / secondsPerDay
		ys[i] = float64(p.V)
	}
	var s int
	slopes := make([]float64, 0, n*(n-1)/2)
	for i := range pts {
		for j := i + 1; j < n; j++ {
			delta := ys[j] - ys[i]
			slopes = append(slopes, delta/(xs[j]-xs[i]))
			switch {
			case delta > 0:
				s++
			case delta < 0:
				s--
			}
		}
	}
	sort.Float64s(slopes)
	slope := slopes[len(slopes)/2]
	if decay && slope >= 0 {
		return false
	}
	_, nEff := residualAutocorr(xs, ys, slope)
	variance := nEff * (nEff - 1) * (2*nEff + 5) / 18
	return math.Abs(float64(s)) > mkZ*math.Sqrt(variance)
}
