// 准恒流段识别器：滑动窗电流变异系数 |σ/μ| ≤ 0.10 判平稳，相邻平稳窗同向衔接
// 合并成段；电压位于观察序列最高 3% 区间且电流较段均值下滑逾 30% 的后续窗判为
// CV 尾段剔除。恒流前提溯源 Lin 2022, Energy（A 级）；倍率门控不在识别器内做，
// 由调用方持 designUAh 过滤（倍率阈值属工程折衷），保持纯函数。

package ccseg

import (
	"math"
	"sort"
)

const (
	ccMaxCV       = 0.10 // 平稳判别：窗口内 |σ/μ| 上限
	ccTailDrop    = 0.30 // CV 尾段：较段均值下滑逾此比例
	ccTopVoltFrac = 0.03 // CV 尾段：电压须处观察序列最高 3% 区间
)

// SampleRow 一行采样。UA 为电流（µA，带符号），UV 为电压（µV），Cap 为显示电量
// （%），CounterUAh 为电量计 charge_counter 读数（µAh，0 表示该行未采到——旧库
// 遗留行或节点不可读）；有电量计时消费方跳过该区间，仅整批无读数才回退电流积分。
// SampleRow 是一行原始/归一化采样。原始读数与归一化值分开保存：
// RawUA 是归一前的 current_now 幅值，ScaleMilli 是当时生效的 µA/原始单位
// （×1000，0=未知），Src 记录刻度来源（learned/anchor/heuristic），CalVer 是
// 写入时的 cur_scale_ver；CounterRaw/CounterScale 保留 charge_counter 原始读数
// 与缩放倍数（1/1000，0=未知）。Flags 保存采样有效性与历史修复标记。
type SampleRow struct {
	TS, UA, UV, Cap, CounterUAh int64
	// TempC 为该采样点的电池温度（℃，0=该拍未读到温度）。会话详情据此画
	// 逐点温度曲线；旧库/未迁移行默认 0，前端按缺失降级。
	TempC int64
	// Screen 为该采样点的屏幕状态（0=未知、1=灭、2=亮、3=Doze/AOD）。
	Screen       int64
	RawUA        int64
	ScaleMilli   int64
	Src          string
	Flags        int64
	CalVer       int64
	CounterRaw   int64
	CounterScale int64
}

// CCSeg 描述一个准恒流段：起止时刻（Unix 秒）与段内平均电流（µA）。
type CCSeg struct {
	FromTs int64
	ToTs   int64
	MeanUA int64
}

// DetectCCSegs 把采样行按步长 win 切成非重叠窗，窗内电流变异系数 |σ/μ| ≤ ccMaxCV
// 判平稳；最大连续平稳窗串合并成候选段。段内自前往后首个「平均电压达全序列最高
// ccTopVoltFrac 区间、且窗平均电流低于段均值 ×(1-ccTailDrop)」的窗及其后续窗整体
// 剔除（CC-CV 转折尾段）。样本数 < win×2 的残段丢弃。结果按时间升序返回；输入不足
// 一个窗或 win 非正时返回 nil。
func DetectCCSegs(samps []SampleRow, win int) []CCSeg {
	if win <= 0 || len(samps) < win {
		return nil
	}
	samps = medianFilterUA(samps)
	nblk := len(samps) / win
	fn := float64(win)
	stat := make([]bool, nblk)
	meanUA := make([]float64, nblk)
	meanUV := make([]float64, nblk)
	for b := 0; b < nblk; b++ {
		w := samps[b*win : (b+1)*win]
		var sa, sv float64
		for _, r := range w {
			sa += float64(r.UA)
			sv += float64(r.UV)
		}
		meanUA[b], meanUV[b] = sa/fn, sv/fn
		if mu := math.Abs(meanUA[b]); mu > 0 {
			var ss float64
			for _, r := range w {
				d := float64(r.UA) - meanUA[b]
				ss += d * d
			}
			stat[b] = math.Sqrt(ss/fn)/mu <= ccMaxCV
		}
	}

	thrv := voltTopThreshold(samps)
	segs := make([]CCSeg, 0, 4)
	b := 0
	for b < nblk {
		if !stat[b] {
			b++
			continue
		}
		e := b
		// 相邻平稳窗须同向衔接：正电流窗与负电流窗不能合并成一条均值近 0
		// 的伪恒流段（samples 表同时存带符号的充电/放电行）。
		for e+1 < nblk && stat[e+1] && (meanUA[e+1] > 0) == (meanUA[e] > 0) {
			e++
		}
		lo, hi := b*win, (e+1)*win
		var sum float64
		for _, r := range samps[lo:hi] {
			sum += float64(r.UA)
		}
		// 基数口径：segMean 含待剔候选窗自身（brief 字面「较段均值下滑逾 30%」），
		// 长尾时会抬高基数导致偏保守多剔，属有意取舍。
		segMean := sum / float64(hi-lo)
		for i := e; i >= b; i-- { // 后续窗均为尾段：首个命中处截断
			if meanUV[i] >= thrv && meanUA[i] < segMean*(1-ccTailDrop) {
				hi = i * win
			}
		}
		if hi-lo >= win*2 {
			into := samps[lo:hi]
			var sumSeg int64
			for _, r := range into {
				sumSeg += r.UA
			}
			segs = append(segs, CCSeg{
				FromTs: into[0].TS,
				ToTs:   into[len(into)-1].TS,
				MeanUA: int64(math.Round(float64(sumSeg) / float64(len(into)))),
			})
		}
		b = e + 1
	}
	return segs
}

// medianFilterUA 对电流序列做 k=3 滑动中值滤波（首尾样本保留原值）：低电量
// 区充电电流常见单拍离群（0.3A↔11.8A 相邻跳变），单拍尖峰把 5 样本窗的
// 变异系数顶破平稳门槛，恒流段整体识别失败（cc_unstable）。中值滤除单拍离群
// 而不改变缓变趋势，对真平稳段的中值几乎无影响。
func medianFilterUA(samps []SampleRow) []SampleRow {
	if len(samps) < 3 {
		return samps
	}
	out := make([]SampleRow, len(samps))
	copy(out, samps)
	for i := 1; i < len(samps)-1; i++ {
		a, b, c := samps[i-1].UA, samps[i].UA, samps[i+1].UA
		switch {
		case (a >= b && b >= c) || (c >= b && b >= a):
			out[i].UA = b
		case (b >= a && a >= c) || (c >= a && a >= b):
			out[i].UA = a
		default:
			out[i].UA = c
		}
	}
	return out
}

// voltTopThreshold 返回观察序列 UV 的最高 ccTopVoltFrac 区间下界：升序数组中
// 自顶端倒数 ceil(n×frac) 个样本，取其中的最小值。
func voltTopThreshold(samps []SampleRow) float64 {
	uvs := make([]float64, len(samps))
	for i, r := range samps {
		uvs[i] = float64(r.UV)
	}
	sort.Float64s(uvs)
	idx := len(uvs) - int(math.Ceil(float64(len(uvs))*ccTopVoltFrac))
	return uvs[idx]
}
