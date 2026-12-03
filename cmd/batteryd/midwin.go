// 中段分窗校准：本文件保留窗位别名、calibrateMid 装配（存储写入）与
// MidImplied 薄包装；纯聚合实现在 internal/analysis/midwin。
package main

import (
	"fmt"
	"strconv"

	"charging_record/internal/analysis/midwin"
)

const (
	midWinLo      = midwin.WinLo
	midWinHi      = midwin.WinHi
	midSegMaxDt   = midwin.SegMaxDt
	midSegMaxUAh  = midwin.SegMaxUAh
	midCalGapSecs = 86400 // 校准最小间隔：至多每日一次，避免重复计入
	kvMidCalTs    = "mid_cal_ts"
	// kvMidImpliedUAh 最近一次通过门控的中段隐含容量（µAh），供通道互检
	kvMidImpliedUAh = "mid_implied_ua"
)

// MidImplied 聚合充电样本并返回 pass 归一的中段隐含满容量（实现见 internal 包）。
func MidImplied(rows []SampleRow, lo, hi int) (int64, bool) {
	return midwin.Implied(rows, lo, hi)
}

// calibrateMid 结算采信后的中段校准装配：至多每日一次；EMA 未初始化或覆盖
// 不足时静默跳过。混合沿用部分会话权重（1/10），量级保守且与既有语义一致。
// 任何失败只落 events，绝不影响结算主链路。
func (p *Pipeline) calibrateMid(now int64) {
	if now-kvInt(p.st, kvMidCalTs) < midCalGapSecs {
		return
	}
	ema := kvInt(p.st, kvKeyEmaUAh)
	if ema <= 0 {
		return
	}
	rows, err := p.st.SamplesRange(0, now)
	if err != nil {
		_ = p.st.InsertEvent("mid_cal_fail", err.Error())
		return
	}
	mid, ok := MidImplied(rows, midWinLo, midWinHi)
	if !ok || mid <= 0 {
		return
	}
	// 与会话通道同口径的合理性门控：中段隐含值来自电量计差分（无电量计读数才
	// 回退积分），同样会吃到量纲误判/脏样本（1000 倍误乘可把隐含值推到设计容量
	// 的 1.5 倍），不设门则这条旁路能把无界垃圾灌进用户可见的实测值。
	if !capacityInWindow(mid, p.designUAh) {
		p.log("[校准] 中段分窗(%d~%d%%) 隐含=%dmAh 超出设计容量窗口，不采信",
			midWinLo, midWinHi, mid/1000)
		_ = p.st.InsertEvent("mid_cal_skip", fmt.Sprintf("mid=%d 超出窗口", mid))
		return
	}
	blended := emaBlend(ema, mid, 0)
	if err := p.st.KVSet(kvKeyEmaUAh, strconv.FormatInt(blended, 10)); err != nil {
		_ = p.st.InsertEvent("mid_cal_fail", err.Error())
		return
	}
	// 留给通道互检（checkQuality）作对照口径：值与最近更新时间成对落盘，
	// 互检据此判时效（超保留窗口的旧值不参与互检）。先写值再写 ts；ts 写失败
	// 只留痕，不影响校准主链路。
	_ = p.st.KVSet(kvMidImpliedUAh, strconv.FormatInt(mid, 10))
	if err := p.st.KVSet(kvMidImpliedTs, strconv.FormatInt(now, 10)); err != nil {
		_ = p.st.InsertEvent("mid_cal_fail", "写 mid_implied_ts 失败："+err.Error())
	}
	_ = p.st.KVSet(kvMidCalTs, strconv.FormatInt(now, 10))
	p.log("[校准] 中段分窗(%d~%d%%) 隐含=%dmAh，按1/10权重并入（%d→%d）",
		midWinLo, midWinHi, mid/1000, ema/1000, blended/1000)
	_ = p.st.InsertEvent("mid_cal", fmt.Sprintf("mid=%d ema=%d→%d", mid, ema, blended))
}
