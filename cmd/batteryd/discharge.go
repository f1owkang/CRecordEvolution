// 放电会话记录（初步）：读电量计硬件库仑计 charge_counter（µAh）做差分累计，
// 转入充电时结算一条放电会话。与 current_now 积分不同，差分口径的采样在
// 芯片内完成，不受负载电流毫秒级突变混叠影响——这也是 AccuBattery 类应用
// 的取数路径。
//
// 已知取舍：
//   - status=Full 时充电器仍在，只有 charge_counter 连续可信下降且累计达到
//     disBypassStartUAh 才按「满电旁路放电」累计（不依赖 current_now 符号，
//     部分内核充电报负、放电报正）；该段起点 cap 通常是 100，隐含容量仍走
//     原有掉幅门控且被 disCalMaxStart 排除在标定之外；
//   - 电量计回修（差分反向或单跳 > disResyncUAh）只重置基线不计数；
//   - 隐含容量 = 放出电量×100÷显示掉幅，掉幅 ≥ disMinEstCap 才给出，
//     其余行仅作使用量记录，不参与任何估算通道。

package main

import (
	"errors"
	"time"
)

const (
	kvDisActive         = "dis_active"
	kvDisStartTs        = "dis_start_ts"
	kvDisStartCap       = "dis_start_cap"
	kvDisAcc            = "dis_acc_uah"
	kvDisLastCounterUAh = "dis_last_cc"
	kvDisLastCounterTs  = "dis_last_cc_ts"
	kvDisBatteryGen     = "dis_battery_gen"
	kvDisPending        = "dis_pending"
	// kvDisImpliedUAh 最近一次通过校准门控的放电差分隐含容量（µAh），供通道互检
	kvDisImpliedUAh = "dis_implied_ua"

	disResyncUAh = 100_000 // 单次差分超 100mAh 判电量计回修，只重置基线
	// disResyncMaxDt 回修判据只用于短间隔：休眠/重启造成的长间隙里真实放电也可以
	// 远超 100mAh，交给 plausibleDelta 的 25A 物理上界兜底。
	disResyncMaxDt int64 = 120
	disMinRowCap         = 5  // 显示掉幅 <5 个百分点不落行
	disMinEstCap         = 10 // 显示掉幅 <10 个百分点不给隐含容量
	// disCalMinCap 校准用掉幅门限：显示百分比→mAh 映射非线性，掉幅越大越把
	// 局部非线性平滑掉（同区间配对下 30 点以上掉幅的行隐含值离散约 ±5%）。
	disCalMinCap = 30
	// disCalMaxStart 校准用起始百分比上限：从满电起步的行隐含值系统性偏高
	// （from_full 均值比 from_mid 高约 5%），顶部区间显示被
	// 压缩所致，校准只取中段起步的行，观测行不受此限。
	disCalMaxStart = 95
	// disSampleGapSecs 放电样本落库间隔：放电期 tick 为 60s，逐拍落样本
	// 会让 samples 表按 1440 条/天膨胀（90 天约 13 万条，是充电样本的
	// 数百倍）。5 分钟一条对分窗分析足够（每窗格仍有多个采样点），
	// 数据量降到与充电样本同量级。等于 midSegMaxDt，段判定仍连续。
	disSampleGapSecs = 300
	// 满电旁路放电：status=Full 时充电器还在，但高负载/旁路供电会让电池净放电。
	// 方向只认电量计差分，不认 current_now 符号（部分内核充电报负、放电报正）。
	// 真机满电充电期会出现单拍回芯（实测 5995→5987→5950mAh，而电流仍是充电方向），
	// 所以开账要求连续 2 拍可信下降且累计 ≥disBypassStartUAh（≈300mA×1min），
	// 单拍跳变只当回芯重置，不建会话；disBypassResumeUAh：会话期间单拍回升
	// ≥2mAh 或慢涓流连续 3 拍回升视为充电方向恢复并结算。
	disBypassStartUAh  = 5_000
	disBypassMinTicks  = 2
	disBypassResumeUAh = 2_000
)

// disState 放电会话状态；active 取 0/1 便于 kv 持久化。
// accUAh 逐拍累进「物理可信」的电量计增量（含负增量，跳过回修跳变）：与充电侧
// 同口径，正负都记才能既不漏休眠长间隙、也不被电量计抖动高估。
type disState struct {
	active         int64
	startTs        int64
	startCap       int64
	accUAh         int64
	lastCounterUAh int64
	lastCounterTs  int64
	pending        *pendingDischarge
	pendingSaved   bool
}

// pendingDischarge 冻结首次决定结算时的历史数据与设计容量口径。
// 重试不读 sysfs，校准基线在提交事务内读取。
type pendingDischarge struct {
	Row        DischargeRow
	DesignUAh  int64
	BatteryGen int64
}

// disCounterJumpResync 判本拍电量计差分是否属于「回修跳变」：短间隔内单跳幅值
// 超过 disResyncUAh（100mAh）既非真实负载（短拍要 6A 以上）也非休眠累计，只重置
// 基线不计数。长间隔不设此限，由 plausibleDelta 的 25A 物理上界兜底。
func disCounterJumpResync(d, dt int64) bool {
	return dt > 0 && dt <= disResyncMaxDt && absI64(d) > disResyncUAh
}

// trackDischarge 每 Tick 首位调用：按 status 与电量计方向推进放电会话。
// Discharging 直接差分累计；Charging 触发结算；Full 交给 trackFullBypass 判
// 旁路放电；其余状态保持会话等待（拔充后继续同一会话）。
func (p *Pipeline) trackDischarge(status string) {
	if p.dis.pending != nil {
		p.commitPendingDischarge()
		return
	}
	// 探测基线只在 Full 连续拍之间有意义；离开 Full 即作废，下次重新建立。
	if status != "Full" {
		p.resetDisProbe()
	}
	if p.dis.active == 1 && status == "Charging" {
		p.settleDischarge()
		return
	}
	if status != "Discharging" && status != "Full" {
		return
	}
	// charge_counter 缺失时一次性禁用：nodePath 对 miss 不做负缓存，
	// 否则每拍都全树扫 /sys（AGENTS 已知局限的hot路径版）
	if p.disCounterOff {
		return
	}
	// 显示电量先读：counter 的单位归一需要它做绝对交叉校验（见 normCounterUAh），
	// 否则 µAh 机在低电量边缘会被误判成 mAh。读不到就整拍跳过，下一拍再试。
	capVal, err := p.readNode("capacity")
	if err != nil {
		return
	}
	// 非充电拍也刷新显示电量，供采样间隔策略使用（否则 Full/Not charging 会
	// 沿用上次充电末值，按满电稳定档 300s 采样）。
	p.lastCap = capVal
	raw, ok := p.readChargeCounterRaw()
	if !ok {
		if p.disCounterOff {
			// 只有确认节点不存在才负缓存停用；瞬时读取失败（suspend 竞态等）下一拍
			// 重试，否则一次抖动会把电量计口径永久关掉直到进程重启。
			p.log("[放电] charge_counter 节点缺失，放电记录停用")
		}
		return
	}
	// 与充电侧同口径：mAh 报数的机型先归一成 µAh，否则放出电量、
	// samples.cc、放电差分校准全部小 1000 倍。
	counterUAh := normCounterUAh(raw, p.fullUAh, capVal)
	now := p.now().Unix()
	if status == "Full" {
		p.trackFullBypass(now, capVal, counterUAh)
		return
	}
	// 放电样本按 disSampleGapSecs 降采样落库，供放电侧分窗分析
	if now-p.lastDisSampleTs >= disSampleGapSecs {
		p.lastDisSampleTs = now
		p.sampleDischarge(now, capVal, counterUAh)
	}
	if p.dis.active != 1 {
		p.dis = disState{active: 1, startTs: now, startCap: capVal, lastCounterUAh: counterUAh, lastCounterTs: now}
		p.persistDis()
		p.log("[放电] 会话开始 cap=%d%%", capVal)
		return
	}
	if p.dis.lastCounterUAh == 0 { // 重启后续记且无基线：首拍只重定基线，无从判这段 Δt
		p.dis.lastCounterUAh = counterUAh
		p.dis.lastCounterTs = now
		p.persistDis()
		return
	}
	// 放出电量＝逐拍可信增量之和：零/负增量（电量计抖动）与休眠长间隙都照记，
	// 只有回修跳变（短拍超阈值、差分反向）才跳过/只重定基线。
	d := counterUAh - p.dis.lastCounterUAh
	dt := now - p.dis.lastCounterTs
	switch {
	case d > 0:
		// 放电期读数回升（回芯/回修）：只重定基线，不冲减已累计的放出电量；
		// 若实际已转充电，status 会在下一拍触发结算。
	case disCounterJumpResync(d, dt):
		// 短拍巨幅跳变：电量计回修，跳过本拍不计数。
	case plausibleDelta(d, dt):
		p.dis.accUAh -= d // 放电时计数下降，故取负增量为放出电量
	}
	p.dis.lastCounterUAh = counterUAh
	p.dis.lastCounterTs = now
	p.persistDis()
}

// trackFullBypass 处理 status=Full 时的放电：充电器仍在，但高负载/旁路供电会
// 让电池净放电。只用电量计差分判方向（不信任 current_now 符号）：未开账时用
// 相邻两拍建立探测基线，连续下降达到拍数和电量门槛才开账；开账后明显回升
// 或连续三拍回升视为充电方向恢复并结算。
func (p *Pipeline) trackFullBypass(now, capVal, counterUAh int64) {
	if p.dis.active != 1 {
		if p.disProbeUAh == 0 || p.disProbeTs == 0 {
			p.disProbeUAh, p.disProbeTs = counterUAh, now
			p.disProbeDropUAh, p.disProbeTicks = 0, 0
			return
		}
		prevUAh, prevTs := p.disProbeUAh, p.disProbeTs
		p.disProbeUAh, p.disProbeTs = counterUAh, now
		d := counterUAh - prevUAh
		if !plausibleDelta(d, now-prevTs) {
			// 回芯/复位：不是真实放电，清空连续下降累计，下一拍重新数。
			p.disProbeDropUAh, p.disProbeTicks = 0, 0
			return
		}
		if d >= 0 {
			p.disProbeDropUAh, p.disProbeTicks = 0, 0
			return
		}
		p.disProbeDropUAh += -d
		p.disProbeTicks++
		// 真机满电充电期有单拍回芯（实测 -8/-48mAh 而电流仍是充电方向），
		// 必须连续 ≥2 拍下降且累计 ≥5mAh 才认定为旁路放电。
		if p.disProbeTicks < disBypassMinTicks || p.disProbeDropUAh < disBypassStartUAh {
			return
		}
		// 满电下电量计确实在持续下降：开账（起点 cap 通常已是 100）。
		p.dis = disState{active: 1, startTs: now, startCap: capVal, lastCounterUAh: counterUAh, lastCounterTs: now}
		p.persistDis()
		p.resetDisProbe()
		p.log("[放电] 满电旁路会话开始 cap=%d%%", capVal)
		return
	}
	if p.dis.lastCounterUAh == 0 {
		p.dis.lastCounterUAh = counterUAh
		p.dis.lastCounterTs = now
		p.persistDis()
		return
	}
	d := counterUAh - p.dis.lastCounterUAh
	if d > 0 {
		p.disRiseStreak++
	} else {
		p.disRiseStreak = 0
	}
	// 充电方向恢复：单拍明显回升，或慢涓流连续 3 拍回升（单拍增量可能低于
	// disBypassResumeUAh）。结算按现有语义：掉幅不足时静默丢弃（不落行）。
	if d >= disBypassResumeUAh || p.disRiseStreak >= 3 {
		p.settleDischarge()
		return
	}
	if plausibleDelta(d, now-p.dis.lastCounterTs) &&
		!disCounterJumpResync(d, now-p.dis.lastCounterTs) {
		p.dis.accUAh -= d
	}
	p.dis.lastCounterUAh = counterUAh
	p.dis.lastCounterTs = now
	p.persistDis()
}

// resetDisProbe 清空满电旁路探测状态（离开 Full、开账或结算后调用）。
func (p *Pipeline) resetDisProbe() {
	p.disProbeUAh, p.disProbeTs = 0, 0
	p.disProbeDropUAh, p.disProbeTicks = 0, 0
	p.disRiseStreak = 0
}

// sampleDischarge 落一条放电样本（带符号电流，放电为负），供放电侧分窗分析。
// counterUAh 为采样时刻的电量计读数（µAh，0=未采到）。
func (p *Pipeline) sampleDischarge(now, capVal, counterUAh int64) {
	vUV, verr := p.readNode("voltage_now")
	if verr != nil || vUV <= 0 {
		return
	}
	dUA := int64(0)
	flags := int64(sampleFlagCurrentMissing)
	if iRaw, ierr := p.readNodeSigned("current_now"); ierr == nil {
		dUA = -absI64(p.currentUA(iRaw))
		flags = observedSampleCurrentFlags(iRaw, dUA)
	}
	temp, tempErr := p.readNode("temp")
	if err := p.st.insertDischargeSample(p.batteryGen, SampleRow{
		TS: now, UA: dUA, UV: vUV, Cap: capVal, CounterUAh: counterUAh,
		TempC: sampleTempC(tempErr == nil, NormTempC(temp)), Screen: readScreenState(), Flags: flags,
	}); err != nil && !errors.Is(err, errBatteryProfileChanged) {
		_ = p.st.InsertEvent("sample_fail", err.Error())
	}
}

// settleDischarge 捕获触发结算时的电量与时间，持久化后才能尝试写历史。
func (p *Pipeline) settleDischarge() {
	endCap := p.dis.startCap
	if v, err := p.readNode("capacity"); err == nil {
		endCap = v
	}
	now := p.now().Unix()
	row := DischargeRow{
		TS: now, Secs: now - p.dis.startTs, UAh: p.dis.accUAh,
		StartCap: p.dis.startCap, EndCap: endCap,
	}
	if drop := row.StartCap - row.EndCap; drop >= disMinEstCap {
		implied := row.UAh * 100 / drop
		row.Implied = &implied
	} else {
		row.InvalidReason = "drop_lt_10"
	}
	p.dis.pending = &pendingDischarge{Row: row, DesignUAh: p.designUAh, BatteryGen: p.batteryGen}
	p.commitPendingDischarge()
}

func (p *Pipeline) commitPendingDischarge() {
	if !p.dis.pendingSaved {
		if err := p.st.savePendingDischarge(p.dis.pending); err != nil {
			p.recordDischargeFailure("dis_persist_fail", err)
			return
		}
		p.dis.pendingSaved = true
	}
	var (
		written bool
		logCal  string
	)
	now := p.now().Unix()
	err := p.st.commitDischarge(p.batteryGen, func(tx batteryProfileTx, pending pendingDischarge) error {
		row := pending.Row
		if row.StartCap-row.EndCap < disMinRowCap || row.UAh <= 0 {
			return nil
		}
		if err := insertDischargeRow(tx, row); err != nil {
			return err
		}
		cal, err := calibrateDischarge(tx, row, pending.DesignUAh)
		if err != nil {
			return err
		}
		written, logCal = true, cal
		return nil
	})
	if err != nil {
		p.recordDischargeFailure("discharge_fail", err)
		return
	}
	if written {
		row := p.dis.pending.Row
		dur := time.Duration(row.Secs) * time.Second
		if row.Implied != nil {
			p.log("[放电] 结算 cap=%d→%d dur=%s 放出=%dmAh 隐含≈%dmAh",
				row.StartCap, row.EndCap, dur, row.UAh/1000, *row.Implied/1000)
		} else {
			p.log("[放电] 结算 cap=%d→%d dur=%s 放出=%dmAh（掉幅不足，不给隐含）",
				row.StartCap, row.EndCap, dur, row.UAh/1000)
		}
		if logCal != "" {
			p.log("%s", logCal)
		}
	}
	p.clearDis()
	if logCal != "" {
		p.checkDischargeQuality(now)
	}
}

// checkDischargeQuality 保留结算后的互检，同时防止换档后的旧口径回填。
func (p *Pipeline) checkDischargeQuality(now int64) {
	var detail string
	if err := p.st.withBatteryProfile(p.batteryGen, func(tx batteryProfileTx) error {
		detail = p.checkQualityWithStore(tx, now)
		return nil
	}); err == nil && detail != "" {
		p.log("%s", detail)
	}
}

func (p *Pipeline) recordDischargeFailure(kind string, err error) {
	if !errors.Is(err, errBatteryProfileChanged) {
		_ = p.st.InsertEvent(kind, err.Error())
	}
}

// restoreDischarge 恢复同档案的放电累计，或下拍优先补写待结算记录。
func (p *Pipeline) restoreDischarge() {
	dis, err := p.st.loadDischargeState(p.batteryGen)
	if err != nil {
		p.recordDischargeFailure("dis_restore_fail", err)
		return
	}
	p.dis = dis
}

// persistDis 原子写放电累计和读数基线。持久化失败只留痕，后续放电继续累计。
func (p *Pipeline) persistDis() {
	if err := p.st.saveDischargeState(p.batteryGen, p.dis); err != nil {
		p.recordDischargeFailure("dis_persist_fail", err)
	}
}

// clearDis 只清理内存。结算事务与档案切换事务分别负责清除持久化状态。
func (p *Pipeline) clearDis() {
	p.dis = disState{}
	p.resetDisProbe()
}
