// ICA（Incremental Capacity Analysis，增量容量分析）主峰追踪 MVP：把会话样本
// 按 ΔV=10 mV 网格分桶累计 ΔQ=I·Δt，对桶密度序列做 5 点滑动平均后在搜索域内
// 取最大者为绝对峰高。文献综述（MDPI Energies 2024，B 级）明言 ICA 无标准化
// 计算方法：分辨率、滤波与显著性参数均系自主选定，实现取舍在此备注。
//
// 纯函数约束：FindPeak 只做数值计算；峰高 rel 化依赖 kv 基准（ica_peak_base），
// 由调用方 recordICA 结合存储层完成，保持本文件无 IO。

package ica

import "charging_record/internal/analysis/ccseg"

const (
	BinUV             = 10_000    // ΔV 分桶网格宽（µV），自主选定
	icaSmoothHalf     = 2         // 滑动平均半窗宽，窗口 = 2×2+1 = 5 点（自主选定）
	icaSearchLoUVBase = 3_500_000 // 单电芯主峰搜索域下沿（µV）
	icaSearchHiUVBase = 4_250_000 // 单电芯主峰搜索域上沿（µV）
	icaMinProminence  = 1.20      // 显著性门槛：平滑峰值须超域内均值×此系数（自主选定）
	// icaMaxGapSecs 相邻样本最大可信间隔：recordCCCT 会把同一会话的多个恒流段
	// 拼成一个切片交给 ICA，段间可能是任意长的非 CC 区间；若照常把
	// UA×整个 gap 记进到达电压桶，连接点可凭非 CC 区间的电量伪造主峰
	// （600s × 2A ≈ 330mAh，远大于 10mV 桶的真实 dQ），首个会话还会把伪峰写成
	// ica_peak_base。取与 midwin 一致的 300s 段界口径。
	icaMaxGapSecs int64 = 300
)

// 由 initICAVoltage 按电芯数缩放；默认值为单电芯。
var icaSearchLoUV int64 = icaSearchLoUVBase
var icaSearchHiUV int64 = icaSearchHiUVBase

// initICAVoltage 按电芯串联数缩放 ICA 搜索域电压阈值。
func InitVoltage(cellCount int) {
	// 无条件赋值：cellCount=1 即复位回单电芯默认（缩放是包级可变量，
	// 有复位路径才能保证测试间互不污染）
	icaSearchLoUV = icaSearchLoUVBase * int64(cellCount)
	icaSearchHiUV = icaSearchHiUVBase * int64(cellCount)
}

// SearchLoUV/SearchHiUV 返回当前搜索域边界（供 cmd 侧诊断/测试读取）。
func SearchLoUV() int64 { return icaSearchLoUV }
func SearchHiUV() int64 { return icaSearchHiUV }

// FindPeak 在样本行上累计 ΔQ 密度并定位主峰。返回峰所在桶左沿电压 peakUV 与
// 绝对峰高（平滑后最大 dQ/dV 桶值）；无显著主峰或输入不足时 ok=false。
//
// 细节取舍：
//   - ΔQ 归入目标样本所在电压桶，跨桶大步进整段计入到达桶（60s 采样下粗化可接受）；
//   - 仅累计并统计搜索域 [icaSearchLoUV, icaSearchHiUV) 内的桶，域内空洞计 0；
//   - 峰值须显著高于域均值（>×icaMinProminence），平滑缓变线不产出伪峰。
func FindPeak(rows []ccseg.SampleRow) (peakUV int64, peakH float64, ok bool) {
	loBin := int64(icaSearchLoUV / BinUV)
	nBins := int(icaSearchHiUV/BinUV - icaSearchLoUV/BinUV)
	dens := make([]float64, nBins)
	hit := false

	for i := 1; i < len(rows); i++ {
		prev, cur := rows[i-1], rows[i]
		dt := cur.TS - prev.TS
		if dt <= 0 || cur.UV < prev.UV || cur.UA < 0 {
			continue
		}
		if dt > icaMaxGapSecs {
			// 段间拼接/重启/停充间隙：连接点不累计，避免把非 CC 区间电量记进
			// 到达电压桶伪造主峰。
			continue
		}
		b := cur.UV / BinUV
		idx := int(b - loBin)
		if idx < 0 || idx >= nBins {
			continue
		}
		dens[idx] += float64(cur.UA) * float64(dt)
		hit = true
	}
	if !hit {
		return 0, 0, false
	}

	smoothed := movingAvg(dens, icaSmoothHalf)
	maxIdx := -1
	var sum float64
	nHit := 0
	for i, v := range smoothed {
		if dens[i] > 0 {
			sum += v
			nHit++
		}
		if maxIdx < 0 || v > smoothed[maxIdx] {
			maxIdx = i
		}
	}
	if maxIdx < 0 || nHit == 0 {
		return 0, 0, false
	}
	// 均值只统计轨迹覆盖桶的平滑值（分子分母同口径）：空洞桶的滑动平均泄漏值
	// 不参与分母也不参与分子，避免泄漏抬高均值、把显著性门槛 1.2×mean 拉严到漏检。
	mean := sum / float64(nHit)
	if h := smoothed[maxIdx]; h > 0 && h > icaMinProminence*mean {
		return (loBin + int64(maxIdx)) * BinUV, h, true
	}
	return 0, 0, false
}

// movingAvg 中心滑动平均：两端窗口不足时按实际点数归一。
func movingAvg(xs []float64, half int) []float64 {
	out := make([]float64, len(xs))
	for i := range xs {
		lo, hi := i-half, i+half+1
		if lo < 0 {
			lo = 0
		}
		if hi > len(xs) {
			hi = len(xs)
		}
		var s float64
		for _, v := range xs[lo:hi] {
			s += v
		}
		out[i] = s / float64(hi-lo)
	}
	return out
}
