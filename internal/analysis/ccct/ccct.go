// CCCT（固定电压窗恒流充电时长）特征：取唯一「自窗下沿以下起步、越过窗上沿」
// 的恒流段，段内首个 uv≥WinLo 与首个 uv≥WinHi 两点的时长即穿窗耗时，机制上等价
// 于该窗内充入的电量 Q=I·t。Lin 等（Energy 2022）研究了 0.01 V 与 0.1 V 窗；本项目取 0.1 V，窗位取
// 4.2~4.3V——全会话扫描表明该区间能稳定覆盖日常快充段。论文图 2 和图 3(b) 的 Oxford 数据
// 示例用 3.77~3.87 V。项目早期试用的 3.9~4.0V 落在低电量区，日常补电会话起点普遍高于
// 窗上沿（belowLo 永不成立）。倍率门控（≤1C）由调用方持 designUAh 过滤，本文件
// 保持纯函数。

package ccct

import "charging_record/internal/analysis/ccseg"

const (
	ccctWinLoBase = 4_200_000 // 单电芯观察窗下沿（µV）
	ccctWinHiBase = 4_300_000 // 单电芯观察窗上沿（µV）
	ccctSegWin    = 5         // Detectccseg.CCSegs 切窗步长（样本数）
)

// ccctWinLo/Hi 由 initCCCTVoltage 按电芯数缩放；默认值为单电芯。
var ccctWinLo int64 = ccctWinLoBase
var ccctWinHi int64 = ccctWinHiBase

// initCCCTVoltage 按电芯串联数缩放 CCCT 观察窗电压阈值。
func InitVoltage(cellCount int) {
	// 无条件赋值：cellCount=1 即复位回单电芯默认（缩放是包级可变量，
	// 有复位路径才能保证测试间互不污染）
	ccctWinLo = ccctWinLoBase * int64(cellCount)
	ccctWinHi = ccctWinHiBase * int64(cellCount)
}

// WindowLo/WindowHi 返回当前观察窗边界（供 cmd 侧诊断/测试读取）。
func WindowLo() int64 { return ccctWinLo }
func WindowHi() int64 { return ccctWinHi }

// LocateWindowCross 在 seg 时间范围内扫描 rows：判定是否「跨越整窗」——先有
// uv<WinLo 的起步样本，随后升到首个 uv≥WinLo（出下沿）与首个 uv≥WinHi（过
// 上沿）。命中时返回这两个穿越点；否则 crossed=false。
func LocateWindowCross(rows []ccseg.SampleRow, seg ccseg.CCSeg) (lo, hi ccseg.SampleRow, crossed bool) {
	var belowLo bool
	var haveLo bool
	for _, r := range rows {
		if r.TS < seg.FromTs || r.TS > seg.ToTs {
			continue
		}
		if !haveLo {
			if r.UV < ccctWinLo {
				belowLo = true
			} else if r.UV < ccctWinHi {
				lo = r
				haveLo = true
			} else {
				// 首个样本已越过窗上沿：整窗在单个采样间隔内被跨过，没有窗内
				// 锚点，耗时会退化成 1 拍且不可信，判为未跨越。
				return ccseg.SampleRow{}, ccseg.SampleRow{}, false
			}
			continue
		}
		if r.UV >= ccctWinHi && r.TS > lo.TS {
			return lo, r, belowLo
		}
	}
	return ccseg.SampleRow{}, ccseg.SampleRow{}, false
}

// RowsInRange 返回 rows 中落在 seg [FromTs, ToTs] 闭区间内的子集（保持升序），
// 供同源特征（ICA）复用恒流段覆盖样本。
func RowsInRange(rows []ccseg.SampleRow, seg ccseg.CCSeg) []ccseg.SampleRow {
	out := []ccseg.SampleRow{}
	for _, r := range rows {
		if r.TS >= seg.FromTs && r.TS <= seg.ToTs {
			out = append(out, r)
		}
	}
	return out
}

// AnalyzeCCCT 求唯一跨越整窗 [ccctWinLo, ccctWinHi] 的恒流段穿窗耗时。
// 0 或 ≥2 个跨界段均返回 ok=false（无可采信样本 / 无法唯一归因）。
// 注意：belowLo 只在 lo 锚定前累计，出下沿后的回落不参与判定。
func AnalyzeCCCT(rows []ccseg.SampleRow, segs []ccseg.CCSeg) (secs int64, ok bool) {
	crossings := 0
	var lo, hi ccseg.SampleRow
	for _, g := range segs {
		l, h, cross := LocateWindowCross(rows, g)
		if !cross {
			continue
		}
		crossings++
		lo, hi = l, h
	}
	if crossings != 1 || hi.TS <= lo.TS {
		return 0, false
	}
	return hi.TS - lo.TS, true
}
