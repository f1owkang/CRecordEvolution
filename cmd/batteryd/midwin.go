// 中段分窗校准：本文件保留窗位别名、calibrateMid 装配（存储写入）与
// MidImplied 薄包装；纯聚合实现在 internal/analysis/midwin。
package main

import (
	"errors"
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

// calibrateMid 只使用当前档案、上次采信之后的样本。采信水位与 EMA 一起提交，
// 写入失败时仍可用同一批样本重试。校准错误不影响已提交的充电会话。
func (p *Pipeline) calibrateMid(now int64) {
	var detail string
	err := p.st.withBatteryProfile(p.batteryGen, func(tx batteryProfileTx) error {
		last, _, err := txKVInt(tx.Tx, kvMidCalTs)
		if err != nil || now-last < midCalGapSecs {
			return err
		}
		ema, _, err := txKVInt(tx.Tx, kvKeyEmaUAh)
		if err != nil || ema <= 0 {
			return err
		}
		start, _, err := txKVInt(tx.Tx, kvBatteryGenTs)
		if err != nil {
			return err
		}
		rows, err := queryAll(tx, `SELECT `+sampleColumns+` FROM samples
			WHERE ts > ? AND ts <= ? AND (flags & ?) = 0 ORDER BY ts`,
			scanSample, max(start, last), now, sampleFlagDetailOnly)
		if err != nil {
			return err
		}
		mid, ok := MidImplied(rows, midWinLo, midWinHi)
		if !ok || mid <= 0 {
			return nil
		}
		if !capacityInWindow(mid, p.designUAh) {
			return tx.InsertEvent("mid_cal_skip", fmt.Sprintf("mid=%d 超出窗口", mid))
		}
		blended := emaBlend(ema, mid, 0)
		if err := saveCalibratedEstimate(tx, ema, blended, now, estimateMid); err != nil {
			return err
		}
		for _, pair := range []struct {
			key   string
			value int64
		}{
			{kvMidImpliedUAh, mid},
			{kvMidImpliedTs, now}, {kvMidCalTs, now},
		} {
			if err := tx.KVSet(pair.key, strconv.FormatInt(pair.value, 10)); err != nil {
				return err
			}
		}
		detail = fmt.Sprintf("mid=%d ema=%d→%d", mid, ema, blended)
		return tx.InsertEvent("mid_cal", detail)
	})
	if err != nil {
		if !errors.Is(err, errBatteryProfileChanged) {
			_ = p.st.InsertEvent("mid_cal_fail", err.Error())
		}
	} else if detail != "" {
		p.log("[校准] 中段分窗(%d~%d%%) 按1/10权重并入（%s）", midWinLo, midWinHi, detail)
	}
}
