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

	trendMinPts = trend.MinPts
)

// FitTrend 把仓储层的 TsVal 转成 analysis/trend.Point 后做稳健拟合。
func FitTrend(pts []TsVal) (TrendResult, bool) {
	in := make([]trend.Point, len(pts))
	for i, p := range pts {
		in[i] = trend.Point{TS: p.TS, V: p.V}
	}
	return trend.FitTrend(in)
}
