// Package trend 用 Theil-Sen 估计容量的周变化量，用修正的 Mann-Kendall
// 检验判断是否有持续趋势。返回趋势需要的历史拟合信息。
package trend

import (
	"math"
	"sort"
)

// Point 是趋势拟合的一个观测点：TS 为 Unix 秒，V 与调用方数据同单位（µAh）。
type Point struct {
	TS int64
	V  int64
}

const (
	secondsPerDay = 86400
	MinPts        = 14
	MinSpanDay    = 28
	mkZ           = 1.96 // Mann-Kendall 双侧 5% 正态近似临界值

	stepMinPoints      = 4    // 阶跃两侧各至少需要四个观测日
	stepMaxErrorRate   = 0.80 // 两段平坦模型至少降低 20% 的绝对误差
	stepTransitionHalf = 7    // 允许平滑估算在分界两侧各过渡最多七个观测日
)

// State 为趋势三态：insufficient 数据不足、stable 无显著持续变化、significant 显著变化。
type State string

const (
	Insufficient State = "insufficient"
	Stable       State = "stable"
	Significant  State = "significant"
)

// Result 为稳健趋势拟合结果。MahPerWeek 与估算点同单位（µAh/周），SpanDay 为跨度天数。
// FitFromUAh/FitToUAh 是拟合直线在首末入选日的观测时刻上的取值（µAh）。
type Result struct {
	MahPerWeek float64
	R2         float64
	State      State
	SpanDay    int64
	FitFromUAh float64
	FitToUAh   float64
	StartTs    int64
	// Autocorr 是去趋势残差的 lag-1 正自相关，EffectiveN 是 AR(1) 近似有效样本数。
	Autocorr   float64
	EffectiveN float64
}

// ValueAt 返回拟合直线在给定时刻的容量（µAh）。
func (t Result) ValueAt(ts int64) float64 {
	return t.FitFromUAh + (t.MahPerWeek/7/secondsPerDay)*float64(ts-t.StartTs)
}

func utcDay(ts int64) int64 {
	day := ts / secondsPerDay
	if ts%secondsPerDay < 0 {
		day--
	}
	return day
}

// dailyPoints 每个 UTC 日只保留最新的观测。最后一个时间戳重复时取并列读数的中位位置，
// 使结果与输入顺序无关。保留实际观测时间供斜率计算。
func dailyPoints(pts []Point) []Point {
	ordered := append([]Point(nil), pts...)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].TS == ordered[j].TS {
			return ordered[i].V < ordered[j].V
		}
		return ordered[i].TS < ordered[j].TS
	})
	daily := make([]Point, 0, len(ordered))
	for i := 0; i < len(ordered); {
		day := utcDay(ordered[i].TS)
		end := i + 1
		for end < len(ordered) && utcDay(ordered[end].TS) == day {
			end++
		}
		firstAtLastTS := end - 1
		for firstAtLastTS > i && ordered[firstAtLastTS-1].TS == ordered[end-1].TS {
			firstAtLastTS--
		}
		daily = append(daily, ordered[firstAtLastTS+(end-firstAtLastTS)/2])
		i = end
	}
	return daily
}

// residualAutocorr 估计相邻观测日之间的 AR(1) 相关性，按观测顺序计算。
// 负相关不放大有效样本数。长时间没有新估算也不假定 EMA 已经重新独立。
func residualAutocorr(xs, ys []float64, slope float64) (rho, nEff float64) {
	n := float64(len(ys))
	res := make([]float64, len(ys))
	var mean float64
	for i := range ys {
		res[i] = (ys[i] - ys[0]) - slope*(xs[i]-xs[0])
		mean += res[i]
	}
	mean /= n
	var lag1, variance float64
	for i, r := range res {
		d := r - mean
		variance += d * d
		if i > 0 {
			lag1 += d * (res[i-1] - mean)
		}
	}
	if variance == 0 {
		return 0, n
	}
	rho = max(0, min(0.95, lag1/variance))
	return rho, max(2, n*(1-rho)/(1+rho))
}

// rankSummary 返回独立观测下的 MK 方差（按容量并列组修正）和秩累积差最大的位置。
// 后者是 Pettitt 的候选分界，仅作为两段常量模型的拟合位置。
func rankSummary(ys []float64) (variance float64, split int) {
	n := float64(len(ys))
	order := make([]int, len(ys))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool { return ys[order[i]] < ys[order[j]] })
	rank := make([]float64, len(ys))
	var ties float64
	for i := 0; i < len(order); {
		end := i + 1
		for end < len(order) && ys[order[end]] == ys[order[i]] {
			end++
		}
		t := float64(end - i)
		ties += t * (t - 1) * (2*t + 5)
		for _, idx := range order[i:end] {
			rank[idx] = float64(i+end+1) / 2
		}
		i = end
	}
	var score, best float64
	for i, r := range rank[:len(rank)-stepMinPoints] {
		score += 2*r - (n + 1)
		if i+1 >= stepMinPoints && math.Abs(score) > best {
			split, best = i+1, math.Abs(score)
		}
	}
	return (n*(n-1)*(2*n+5) - ties) / 18, split
}

func median(sorted []float64) float64 {
	mid := len(sorted) / 2
	return (sorted[(len(sorted)-1)/2] + sorted[mid]) / 2
}

func medianLevel(ys []float64) float64 {
	sorted := append([]float64(nil), ys...)
	sort.Float64s(sorted)
	return median(sorted)
}

// stepError 对所有观测计算两平台模型的绝对误差。过渡宽度为零时是阶跃，
// 非零时在两平台之间线性过渡，容许估算器逐步追随一次工况变化。
func stepError(xs, ys []float64, split, halfWidth int) float64 {
	leftEnd, rightStart := split-halfWidth, split+halfWidth
	left, right := medianLevel(ys[:leftEnd]), medianLevel(ys[rightStart:])
	start, end := xs[leftEnd-1], xs[rightStart]
	var err float64
	for i, x := range xs {
		fraction := max(0, min(1, (x-start)/(end-start)))
		err += math.Abs(ys[i] - (left + fraction*(right-left)))
	}
	return err
}

func stepDominates(xs, ys []float64, split int, lineError float64) bool {
	if split == 0 {
		return false
	}
	limit := stepMaxErrorRate * lineError
	if stepError(xs, ys, split, 0) < limit {
		return true
	}
	halfWidth := min(stepTransitionHalf, split-stepMinPoints, len(ys)-split-stepMinPoints)
	return halfWidth > 0 && stepError(xs, ys, split, halfWidth) < limit
}

// FitTrend 按日去重后用实际时间间隔拟合 Theil-Sen 斜率。MK 点对统计 S 使用实际点数，
// 正自相关通过 n/nEff 放大并列校正后的方差。点数或跨度不足返回 insufficient。
// 仅当斜率非零、MK 通过且拟合没有被单次阶跃主导时返回 significant。
func FitTrend(pts []Point) (Result, bool) {
	daily := dailyPoints(pts)
	n := len(daily)
	if n == 0 {
		return Result{State: Insufficient}, false
	}
	t0 := daily[0].TS
	spanDay := (daily[n-1].TS - t0) / secondsPerDay
	if n < MinPts || spanDay < MinSpanDay {
		return Result{State: Insufficient, SpanDay: spanDay}, false
	}

	xs := make([]float64, n)
	ys := make([]float64, n)
	for i, p := range daily {
		xs[i] = float64(p.TS-t0) / secondsPerDay
		ys[i] = float64(p.V)
	}

	slopes := make([]float64, 0, n*(n-1)/2)
	var mkS int
	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			dy := ys[j] - ys[i]
			slopes = append(slopes, dy/(xs[j]-xs[i]))
			switch {
			case dy > 0:
				mkS++
			case dy < 0:
				mkS--
			}
		}
	}
	sort.Float64s(slopes)
	slope := median(slopes)

	ints := make([]float64, n)
	var sumY float64
	for i, y := range ys {
		ints[i] = y - slope*xs[i]
		sumY += y
	}
	sort.Float64s(ints)
	intercept := median(ints)
	meanY := sumY / float64(n)

	var lineError, sse, sst float64
	for i, y := range ys {
		res := y - (intercept + slope*xs[i])
		lineError += math.Abs(res)
		sse += res * res
		sst += (y - meanY) * (y - meanY)
	}
	r2 := 1.0
	if sst != 0 {
		r2 = 1 - sse/sst
	}

	rho, nEff := residualAutocorr(xs, ys, slope)
	variance, split := rankSummary(ys)
	variance *= float64(n) / nEff
	state := Stable
	if slope != 0 && variance > 0 && math.Abs(float64(mkS))-1 > mkZ*math.Sqrt(variance) && !stepDominates(xs, ys, split, lineError) {
		state = Significant
	}
	return Result{
		MahPerWeek: slope * 7,
		R2:         r2,
		State:      state,
		SpanDay:    spanDay,
		FitFromUAh: intercept,
		FitToUAh:   intercept + slope*xs[n-1],
		StartTs:    t0,
		Autocorr:   rho,
		EffectiveN: nEff,
	}, state == Significant
}
