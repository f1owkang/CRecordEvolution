// 趋势拟合由 internal/analysis/trend 提供；本文件保留类型别名与薄包装。
package main

import "charging_record/internal/analysis/trend"

// TrendState/TrendResult 是 analysis/trend 的类型别名。
type TrendState = trend.State
type TrendResult = trend.Result

// 趋势三态取值与门槛：供 cmd 侧（stats 装配、文案）继续使用。
const (
	TrendInsufficient = trend.Insufficient
	TrendStable       = trend.Stable
	TrendSignificant  = trend.Significant

	trendMinPts       = trend.MinPts
	trendMinSpanDay   = trend.MinSpanDay
	trendLifeTarget   = trend.LifeTarget
	trendLifeMaxWeeks = trend.LifeMaxWeeks
)

// FitTrend 把仓储层的 TsVal 转成 analysis/trend.Point 后做稳健拟合。
func FitTrend(pts []TsVal) (TrendResult, bool) {
	in := make([]trend.Point, len(pts))
	for i, p := range pts {
		in[i] = trend.Point{TS: p.TS, V: p.V}
	}
	return trend.FitTrend(in)
}

// WeeksTo80 按显著衰减斜率推算降到设计容量 80% 的周数。
func WeeksTo80(estUAh, designUAh int64, perWeekUAh float64) (int64, bool) {
	return trend.WeeksTo80(estUAh, designUAh, perWeekUAh)
}

// WeeksTo80Bounds 在点估计之外给出斜率分位对应的预测区间。
func WeeksTo80Bounds(estUAh, designUAh int64, tr TrendResult) (weeks, lo, hi int64, ok bool) {
	return trend.WeeksTo80Bounds(estUAh, designUAh, tr)
}

// residualAutocorr 保留给既有趋势测试；实现见 internal/analysis/trend。
func residualAutocorr(ys, xs []float64, intercept, slope float64) (rho, nEff float64) {
	return trend.ResidualAutocorr(ys, xs, intercept, slope)
}
