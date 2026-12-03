// 准恒流段识别：SampleRow/CCSeg 类型别名与 DetectCCSegs 薄包装；识别算法
// 在 internal/analysis/ccseg。
package main

import "charging_record/internal/analysis/ccseg"

type SampleRow = ccseg.SampleRow
type CCSeg = ccseg.CCSeg

// DetectCCSegs 把采样行切成非重叠窗并合并准恒流段（实现见 internal 包）。
func DetectCCSegs(samps []SampleRow, win int) []CCSeg {
	return ccseg.DetectCCSegs(samps, win)
}
