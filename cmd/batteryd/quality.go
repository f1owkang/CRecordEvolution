// 通道互检（数据质量哨兵）：把各路容量口径摆到一起互相印证。四路分别是
//   - ema：会话电流积分经 EMA 融合后的「实测」基线；
//   - mid：中段分窗隐含容量（电量计差分优先，无电量计读数才回退电流积分）；
//   - dis：放电差分隐含容量（charge_counter 芯片内积分 + 显示掉幅折算）；
//   - full：内核 charge_full（电量计自学习值）。
//
// 依据：四路同源于电池真实容量，正常设备存在系统性偏差但不大（同区间配对下
// ema 与内核口径差 ≤16%、dis 与内核差 0.8%），而量纲误判/脏样本会把电流积分
// 通道整体放大数倍——中段口径可达内核口径的 258%、单会话隐含达设计容量的
// 1.5 倍，且单看任一路都察觉不了，只有四路互检能及时暴露。
//
// 纪律与 ica.go / midwin.go 一致：CapacityQuality 为无 IO 纯函数；装配（取 kv、
// 事件留痕、出口字段）分别在 Pipeline.checkQuality 与 jsonout 完成。

package main

import (
	"fmt"
	"strconv"
	"strings"

	"charging_record/internal/quality"
)

const (
	// kvQualityOK 上一次互检结论（"1"/"0"）：只在结论翻转时落事件，避免刷屏
	kvQualityOK = "quality_ok"
	// kvMidImpliedTs / kvDisImpliedTs 对应隐含容量的最近更新时间（Unix 秒）：
	// 互检前按 retainDays 保留窗口做时效判定，过期渠道按缺失处理，避免半年没
	// 放电的设备拿旧值永久误报/掩盖问题。写隐含值时与值一起落盘。
	kvMidImpliedTs = "mid_implied_ts"
	kvDisImpliedTs = "dis_implied_ts"
)

// impliedFreshness 为一路隐含容量口径的时效判定结果。
type impliedFreshness struct {
	// ValueUAh 参与互检的值（µAh）：过期渠道为 0（按缺失处理）。
	ValueUAh int64
	// AgeSecs 距最近更新的秒数；ts 缺失或非法时为 0。
	AgeSecs int64
	// Stale 值存在但已超过保留窗口，不参与互检。
	Stale bool
	// MissingTS 值存在但缺时间戳（旧库升级）：不判死，按未过期处理，
	// 由装配层回填当前时间给一次宽限。
	MissingTS bool
}

// judgeImpliedFreshness 判断某路隐含容量口径是否仍在保留窗口内。retainDays
// 复用数据保留窗口（main.go 的 retainDays），不另设时效 magic number：
// 超过 retainDays×86400 秒未更新即视为过期。valueUAh<=0 表示该路本就缺失；
// ts<=0 表示旧库无时间戳，按「未过期 + 需回填宽限」处理；时钟回拨（ts 在未来）
// 不判过期。
func judgeImpliedFreshness(valueUAh, updatedTs, now int64, retainDays int) impliedFreshness {
	f := impliedFreshness{ValueUAh: valueUAh}
	if valueUAh <= 0 {
		return f
	}
	if updatedTs <= 0 {
		f.MissingTS = true
		return f
	}
	if age := now - updatedTs; age > 0 {
		f.AgeSecs = age
	}
	if maxAge := int64(retainDays) * 86400; f.AgeSecs > maxAge {
		f.Stale = true
		f.ValueUAh = 0
	}
	return f
}

// freshImpliedUAh 只读地读取一路隐含容量并按保留窗口过滤，供 stats() 的
// JSON 出口使用（不写库、不落事件）：概览的「口径一致/互差」必须与结算侧
// checkQuality 用同一份时效口径，否则旧值仍会在概览里误报。
func freshImpliedUAh(st KVStore, valueKey, tsKey string, now int64) int64 {
	return impliedFreshnessFor(st, valueKey, tsKey, now).ValueUAh
}

// impliedFreshnessFor 返回一路隐含容量的时效判定（值 + 是否过期 + 年龄），
// 供分维度质量评价使用；只读、不写库。
func impliedFreshnessFor(st KVStore, valueKey, tsKey string, now int64) impliedFreshness {
	return judgeImpliedFreshness(kvInt(st, valueKey), kvInt(st, tsKey), now, retainDays)
}

// Quality / QualityInput 是 internal/quality 的别名：装配层与 JSON 出口继续
// 使用同一组字段。
type Quality = quality.Quality
type QualityInput = quality.Input

// AssessQuality 是 internal/quality.Assess 的包装，保留既有调用点。
func AssessQuality(in QualityInput) *Quality {
	return quality.Assess(in)
}

// CapacityQuality 是四路值、无时效/校准信息的兼容入口。
func CapacityQuality(emaUAh, midUAh, disUAh, fullUAh int64) *Quality {
	return quality.Assess(quality.Input{
		EmaUAh: emaUAh, MidUAh: midUAh, DisUAh: disUAh, FullUAh: fullUAh,
		Calibrated: true,
	})
}

// checkQuality 通道互检装配：取各路口径比对，结论翻转时落事件留痕。mid/dis
// 两路隐含容量先过时效判定：超过保留窗口的按缺失处理（不参与互检）并落一次
// quality_stale 事件；旧库缺时间戳时回填当前时间给一次宽限。任何失败只静默，
// 绝不影响结算主链路。分维度信息（等级/渠道数/过期数/校准/σ）随事件留痕。
func (p *Pipeline) checkQuality() {
	if detail := p.checkQualityWithStore(p.st, p.now().Unix()); detail != "" {
		p.log("%s", detail)
	}
}

type eventKVStore interface {
	KVStore
	InsertEvent(kind, detail string) error
}

func (p *Pipeline) checkQualityWithStore(st eventKVStore, now int64) string {
	mid := impliedForQuality(st, kvMidImpliedUAh, kvMidImpliedTs, "mid", now)
	dis := impliedForQuality(st, kvDisImpliedUAh, kvDisImpliedTs, "dis", now)
	// σ 只有 ML 通道有效：stable 读到残留 kv 会污染质量评价，按通道过滤。
	sigma := 0.0
	if _, isML := p.est.(*Learning); isML {
		sigma = parseCurrentScale(kvText(st, kvKeyEmaSigma))
	}
	q := AssessQuality(QualityInput{
		EmaUAh:   kvInt(st, kvKeyEmaUAh),
		MidUAh:   mid.ValueUAh,
		DisUAh:   dis.ValueUAh,
		FullUAh:  p.fullUAh,
		MidStale: mid.Stale,
		DisStale: dis.Stale,
		// 有已学刻度或 charge_full 锚点可判都算已校准；否则是幅值启发式。
		Calibrated: func() bool { _, ok := p.effectiveCurrentScale(); return ok }(),
		Samples:    kvInt(st, kvKeySamples),
		SigmaMah:   sigma,
	})
	if q == nil {
		return ""
	}
	cur := "1"
	if !q.OK {
		cur = "0"
	}
	if prev, ok := st.KVGet(kvQualityOK); ok && prev == cur {
		return ""
	}
	_ = st.KVSet(kvQualityOK, cur)
	if q.OK {
		return fmt.Sprintf("[互检] 四路容量口径一致（最大互差 %d%%，等级 %s）", q.SpreadPct, q.Grade)
	}
	_ = st.InsertEvent("quality_warn", fmt.Sprintf(
		"spread=%d%% high=%s low=%s grade=%s ch=%d stale=%d notes=%s",
		q.SpreadPct, q.High, q.Low, q.Grade, q.Channels, q.Stale, strings.Join(q.Notes, ",")))
	return fmt.Sprintf("[互检] 容量口径互差 %d%% 超限（%s 偏高 / %s 偏低，等级 %s），已留痕",
		q.SpreadPct, q.High, q.Low, q.Grade)
}

// impliedForQuality 读取一路隐含容量并做时效装配：过期的按缺失（0）返回并落
// quality_stale 事件；缺时间戳的旧库回填当前时间（宽限 retainDays 天）并说明。
// 值本身缺失（≤0）时什么都不做。返回时效判定供分维度质量评价复用。
func impliedForQuality(st eventKVStore, valueKey, tsKey, name string, now int64) impliedFreshness {
	f := judgeImpliedFreshness(kvInt(st, valueKey), kvInt(st, tsKey), now, retainDays)
	switch {
	case f.MissingTS:
		if err := st.KVSet(tsKey, strconv.FormatInt(now, 10)); err != nil {
			_ = st.InsertEvent("quality_stale", fmt.Sprintf(
				"%s 缺少时间戳且回填失败：%v（本次仍参与互检）", name, err))
		} else {
			_ = st.InsertEvent("quality_stale", fmt.Sprintf(
				"%s 缺少时间戳，已按当前时间回填宽限 %d 天", name, retainDays))
		}
	case f.Stale:
		_ = st.InsertEvent("quality_stale", fmt.Sprintf(
			"%s 已 %d 天未更新，不参与互检", name, f.AgeSecs/86400))
	}
	return f
}
