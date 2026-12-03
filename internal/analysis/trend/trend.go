// 趋势外推采用日级容量稳健线性拟合（Theil-Sen，点对斜率中位数，抗离群），
// 对模块自身的历史估算点外推每周衰减量，属通用稳健统计。
//
// 显著性判定用 Mann-Kendall 点对符号检验，不用 R²≥0.5 门控：单次会话
// 估算噪声（健康电池 ±2~3%，百 mAh 级）远大于真实周衰减（1~2 mAh 量级），
// 真实数据上 R² 长期为负值，该门控等于趋势永远不可达。Mann-Kendall 只问
// 「序关系是否显著单调」，与斜率估计（同为点对统计）天然同源。
//
// 结果分三态上报：insufficient（点数/跨度不足，尚无法判定）、stable（数据
// 足够但无显著变化）、significant（显著变化，方向与速率由斜率给出）；前端
// 据此直接回答「容量趋势如何」，避免把判定过程术语暴露给用户。

package trend

import (
	"math"
	"sort"
)

// Point 是趋势拟合的一个观测点：TS 为 Unix 秒，V 与调用方数据同单位
// （CRecordEvolution 里是 µAh）。
type Point struct {
	TS int64
	V  int64
}

const (
	// 日级序列至少 14 个点、跨度至少 28 天（4 周）才判趋势。
	// 旧值 8/21 天在单点噪声 ±2~3% 下斜率容易受少数天影响；日级数据 + 4 周
	// 跨度配合自相关修正，显著性更可信。
	MinPts     = 14
	MinSpanDay = 28
	mkZ        = 1.96 // Mann-Kendall 双侧 5% 显著性临界值
	// LifeTarget 健康度终点目标：设计容量的 80%（业界通行的「寿终」口径）。
	LifeTarget = 0.8
	// LifeMaxWeeks 预测上限（约 10 年）：斜率极小但统计显著时，外推
	// 出的年限没有实际意义，宁可不显示也不给出离谱数字。
	LifeMaxWeeks = 520
	// slopeCILow/slopeCIHigh 斜率区间取点对斜率分布的 10%/90% 分位：
	// Theil-Sen 的中位数斜率不附带解析方差，经验分位区间足以表达不确定性，
	// 用于把「剩余寿命」从单值扩展为区间。
	slopeCILow  = 0.10
	slopeCIHigh = 0.90
)

// State 为趋势三态：insufficient / stable / significant。
type State string

// 趋势三态取值：insufficient 数据不足、stable 无显著变化、significant 显著变化。
const (
	Insufficient State = "insufficient"
	Stable       State = "stable"
	Significant  State = "significant"
)

// Result 为稳健趋势拟合结果：MahPerWeek 与估算点同单位（µAh/周），SpanDay 为跨度天数。
// FitFromUAh/FitToUAh 是拟合直线在首/末输入点时刻上的取值（µAh），供前端直接画
// 趋势线端点；只给斜率会让前端拿首个实际点当锚点，虚线整体偏移。
// SlopeLowPerWeek/SlopeHighPerWeek 是点对斜率的 10%/90% 分位（µAh/周），用于
// 剩余寿命预测区间；Autocorr/EffectiveN 记录残差 lag-1 自相关与修正后的有效
// 样本数（报告值，不直接展示）。
type Result struct {
	MahPerWeek float64
	R2         float64
	State      State
	SpanDay    int64
	FitFromUAh float64
	FitToUAh   float64
	// StartTs 是拟合窗口首个点的时刻（值端点换算/趋势线投影用）。
	StartTs int64
	// SlopeLowPerWeek/SlopeHighPerWeek 斜率分位（µAh/周，负值表示衰减）。
	SlopeLowPerWeek  float64
	SlopeHighPerWeek float64
	// Autocorr 是去趋势残差的 lag-1 自相关系数；EffectiveN 是修正后的有效样本数。
	Autocorr   float64
	EffectiveN float64
}

// ValueAt 返回拟合直线在给定时刻的容量（µAh）。
func (t Result) ValueAt(ts int64) float64 {
	return t.FitFromUAh + (t.MahPerWeek/7/86400)*float64(ts-t.StartTs)
}

// WeeksTo80 按显著衰减斜率推算当前采信估算降到设计容量 80% 的周数。
// perWeekUAh 为 FitTrend 输出的斜率（µAh/周，负值表示衰减），estUAh/designUAh
// 同为 µAh。只有「已采信估算、设计容量有效、斜率在衰减方向、且未跌破目标」
// 时才给出结果；周数超出 [1, LifeMaxWeeks] 时视为不可预测。
// 前端只展示这个由后端算好的终点，不自行拿斜率外推。
func WeeksTo80(estUAh, designUAh int64, perWeekUAh float64) (int64, bool) {
	if estUAh <= 0 || designUAh <= 0 || perWeekUAh >= 0 {
		return 0, false
	}
	target := float64(designUAh) * LifeTarget
	if float64(estUAh) <= target {
		return 0, false
	}
	weeks := (float64(estUAh) - target) / -perWeekUAh
	if math.IsNaN(weeks) || math.IsInf(weeks, 0) {
		return 0, false
	}
	w := int64(math.Round(weeks))
	if w < 1 || w > LifeMaxWeeks {
		return 0, false
	}
	return w, true
}

// WeeksTo80Bounds 在点估计之外给出斜率分位对应的预测区间。只有趋势显著、
// 斜率为衰减且点估计有效时才返回 ok；斜率分位的两端都能得到有效周数时返回
// [lo,hi]，否则该侧退回点估计（表示无法给出有界区间），不会伪造精度。
func WeeksTo80Bounds(estUAh, designUAh int64, tr Result) (weeks, lo, hi int64, ok bool) {
	if tr.State != Significant {
		return 0, 0, 0, false
	}
	w, ok := WeeksTo80(estUAh, designUAh, tr.MahPerWeek)
	if !ok {
		return 0, 0, 0, false
	}
	weeks, lo, hi = w, w, w
	fast, slow := tr.SlopeLowPerWeek, tr.SlopeHighPerWeek
	if fast > slow {
		fast, slow = slow, fast
	}
	if slow >= 0 {
		return weeks, lo, hi, true // 斜率区间含回升：上限无法界定
	}
	if wSlow, okSlow := WeeksTo80(estUAh, designUAh, slow); okSlow && wSlow > hi {
		hi = wSlow
	}
	if wFast, okFast := WeeksTo80(estUAh, designUAh, fast); okFast && wFast < lo {
		lo = wFast
	}
	return weeks, lo, hi, true
}

// ResidualAutocorr 计算去趋势残差的 lag-1 自相关与 AR(1) 有效样本数。
// EMA 平滑过的序列残差正相关会让 Mann-Kendall 的方差被低估、显著性虚高
// ；n_eff = n·(1-ρ)/(1+ρ)，负相关不放大样本数，ρ 夹到
// [0, 0.95] 避免 n_eff 塌缩到 0。
func ResidualAutocorr(ys, xs []float64, intercept, slope float64) (rho, nEff float64) {
	n := len(ys)
	if n < 3 {
		return 0, float64(n)
	}
	res := make([]float64, n)
	var mean float64
	for i := range ys {
		res[i] = ys[i] - (intercept + slope*xs[i])
		mean += res[i]
	}
	mean /= float64(n)
	var num, den float64
	for i := range res {
		d := res[i] - mean
		den += d * d
		if i+1 < n {
			num += d * (res[i+1] - mean)
		}
	}
	if den <= 0 {
		return 0, float64(n)
	}
	rho = num / den
	if rho < 0 {
		rho = 0
	}
	if rho > 0.95 {
		rho = 0.95
	}
	nEff = float64(n) * (1 - rho) / (1 + rho)
	if nEff < 2 {
		nEff = 2
	}
	if nEff > float64(n) {
		nEff = float64(n)
	}
	return rho, nEff
}

// percentileIndex 返回升序切片中 q 分位对应的下标（四舍五入后夹到边界）。
func percentileIndex(n int, q float64) int {
	if n <= 1 {
		return 0
	}
	i := int(math.Round(q * float64(n-1)))
	if i < 0 {
		i = 0
	}
	if i >= n {
		i = n - 1
	}
	return i
}

// FitTrend 对容量估计点做 Theil-Sen 稳健线性拟合：x=(ts-first)/86400 天，斜率×7 折算为
// 每周衰减量。中位数斜率对偶发离群点不敏感（OLS 会被单个坏点拉偏）。返回的
// MahPerWeek 与入参 V 同单位（estimates 表存 µAh，调用方需自行 ÷1000 得 mAh，
// 见 main.go stats() 装配）。bool=false 表示未达显著趋势：
// 点数 < MinPts / 跨度 < MinSpanDay 天 ⇒ State=insufficient；
// 数据足够但 Mann-Kendall |S| ≤ 1.96·√Var ⇒ State=stable。
// 显著性方差用去趋势残差的 AR(1) 有效样本数修正。
// 入参任意序，函数内部按 ts 升序整理。
func FitTrend(pts []Point) (Result, bool) {
	n := len(pts)
	if n == 0 {
		return Result{}, false
	}
	sorted := make([]Point, n)
	copy(sorted, pts)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].TS < sorted[j].TS })
	spanDay := (sorted[n-1].TS - sorted[0].TS) / 86400
	if n < MinPts || spanDay < MinSpanDay {
		return Result{State: Insufficient, SpanDay: spanDay}, false
	}

	t0 := sorted[0].TS
	xs := make([]float64, n)
	ys := make([]float64, n)
	for i, p := range sorted {
		xs[i] = float64(p.TS-t0) / 86400
		ys[i] = float64(p.V)
	}

	// Theil-Sen：所有点对斜率取中位数。
	var slopes []float64
	mkS := 0
	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			dx := xs[j] - xs[i]
			if dx == 0 {
				continue
			}
			slopes = append(slopes, (ys[j]-ys[i])/dx)
			switch {
			case ys[j] > ys[i]:
				mkS++
			case ys[j] < ys[i]:
				mkS--
			}
		}
	}
	if len(slopes) == 0 {
		return Result{State: Insufficient, SpanDay: spanDay}, false
	}
	sort.Float64s(slopes)
	slopeDay := slopes[len(slopes)/2]

	// 截距取 y−slope·x 的中位数。
	ints := make([]float64, n)
	for i := range xs {
		ints[i] = ys[i] - slopeDay*xs[i]
	}
	sort.Float64s(ints)
	intercept := ints[len(ints)/2]

	var sse, sst float64
	meanY := 0.0
	for _, y := range ys {
		meanY += y
	}
	meanY /= float64(n)
	for i := range xs {
		y := ys[i]
		pred := intercept + slopeDay*xs[i]
		sse += (y - pred) * (y - pred)
		sst += (y - meanY) * (y - meanY)
	}
	r2 := 1.0
	if sst != 0 {
		r2 = 1 - sse/sst
	}

	// 斜率区间：点对斜率的 10%/90% 分位（µAh/天，沿用排序后的 slopes）。
	slopeLow := slopes[percentileIndex(len(slopes), slopeCILow)]
	slopeHigh := slopes[percentileIndex(len(slopes), slopeCIHigh)]

	// 拟合线端点：xs[0]=0，故起点即截距；终点为末尾点时刻的拟合值。
	fitTo := intercept + slopeDay*xs[n-1]

	// 自相关修正：EMA 平滑后的日级序列残差仍可能正相关，
	// Mann-Kendall 的无并列方差会低估，显著性虚高。用残差 lag-1 自相关折算
	// 有效样本数后再算方差；负相关不放大样本数。
	rho, nEff := ResidualAutocorr(ys, xs, intercept, slopeDay)
	state := Stable
	mkVar := nEff * (nEff - 1) * (2*nEff + 5) / 18
	if float64(abs64(int64(mkS))) > mkZ*math.Sqrt(mkVar) {
		state = Significant
	}
	return Result{
		MahPerWeek:       slopeDay * 7,
		R2:               r2,
		State:            state,
		SpanDay:          spanDay,
		FitFromUAh:       intercept,
		FitToUAh:         fitTo,
		StartTs:          t0,
		SlopeLowPerWeek:  slopeLow * 7,
		SlopeHighPerWeek: slopeHigh * 7,
		Autocorr:         rho,
		EffectiveN:       nEff,
	}, state == Significant
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
