// CCCT 特征计算：本文件保留窗位镜像变量与调用包装（窗位在电芯数变化时由
// initCCCTVoltage 同步）；算法在 internal/analysis/ccct。
package main

import "charging_record/internal/analysis/ccct"

const (
	ccctSegWin = 5 // DetectCCSegs 切窗步长（样本数）
)

var (
	ccctWinLo int64 = 4_200_000
	ccctWinHi int64 = 4_300_000
)

// initCCCTVoltage 按电芯串联数缩放 CCCT 观察窗。
func initCCCTVoltage(cellCount int) {
	ccct.InitVoltage(cellCount)
	ccctWinLo = ccct.WindowLo()
	ccctWinHi = ccct.WindowHi()
}

// locateWindowCross/rowsInRange 保留给 cmd 侧测试与特征采集。
func locateWindowCross(rows []SampleRow, seg CCSeg) (lo, hi SampleRow, crossed bool) {
	return ccct.LocateWindowCross(rows, seg)
}

func rowsInRange(rows []SampleRow, seg CCSeg) []SampleRow {
	return ccct.RowsInRange(rows, seg)
}

// AnalyzeCCCT 返回唯一跨窗恒流段的穿窗时长（实现见 internal 包）。
func AnalyzeCCCT(rows []SampleRow, segs []CCSeg) (secs int64, ok bool) {
	return ccct.AnalyzeCCCT(rows, segs)
}
