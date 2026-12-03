// ICA 主峰计算：本文件保留阈值/搜索域别名与薄包装；算法在
// internal/analysis/ica。
package main

import "charging_record/internal/analysis/ica"

const (
	icaBinUV      = ica.BinUV
	kvICAPeakBase = "ica_peak_base"
)

// 搜索域镜像变量：cmd 侧测试/诊断读取，initICAVoltage 时与包内状态同步。
var (
	icaSearchLoUV int64 = 3_500_000
	icaSearchHiUV int64 = 4_250_000
)

// FindPeak 在采样行上定位 ICA 主峰（实现见 internal 包）。
func FindPeak(rows []SampleRow) (peakUV int64, peakH float64, ok bool) {
	return ica.FindPeak(rows)
}

// initICAVoltage 由调用方在电芯数变化时缩放搜索域。
func initICAVoltage(cellCount int) {
	ica.InitVoltage(cellCount)
	icaSearchLoUV = ica.SearchLoUV()
	icaSearchHiUV = ica.SearchHiUV()
}
