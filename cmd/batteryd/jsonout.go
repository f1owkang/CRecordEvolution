package main

import (
	"encoding/json"
	"math"
	"time"
)

// recentEntry 为容量估算时间序列点（Mah 单位为 mAh）。
type recentEntry struct {
	TS  int64 `json:"ts"`
	Mah int64 `json:"mah"`
}

// sessionEntry 为充电会话 JSON 条目（DeltaPct 为显示涨幅，EstMah 单位为 mAh）。
type sessionEntry struct {
	StartTs  int64    `json:"start_ts"`
	EndTs    int64    `json:"end_ts"`
	StartCap int64    `json:"start_cap"`
	EndCap   int64    `json:"end_cap"`
	DeltaPct int64    `json:"delta_pct"`
	EstMah   *int64   `json:"est_mah"`
	Valid    bool     `json:"valid"`
	TempAvg  *int64   `json:"temp_avg"`
	TempMin  *int64   `json:"temp_min,omitempty"`
	TempMax  *int64   `json:"temp_max,omitempty"`
	CRate    *float64 `json:"c_rate"`
	// InvalidReason 未参与估算的机器可读原因（delta_lt_20 / temp_out_of_range /
	// out_of_window / outlier）；有效会话与旧数据无此字段（缺失即省略）
	InvalidReason string `json:"invalid_reason,omitempty"`
}

// restEntry 为静置点 JSON 条目（UV 单位 µV，Cap 为显示电量 %）。
type restEntry struct {
	TS  int64 `json:"ts"`
	UV  int64 `json:"uv"`
	Cap int64 `json:"cap"`
}

// ccctEntry 为 CCCT 特征 JSON 条目（穿窗电压 µV，Secs 为耗时秒）。
type ccctEntry struct {
	TS   int64 `json:"ts"`
	Secs int64 `json:"secs"`
	// VwLo/VwHi 穿窗电压上下沿（µV），供 WebUI 点按详情展示；旧版本 JSON
	// 无此字段，前端按缺失降级
	VwLo int64 `json:"vw_lo,omitempty"`
	VwHi int64 `json:"vw_hi,omitempty"`
}

// icaEntry 为 ICA 主峰 JSON 条目（PeakUV 单位 µV）。
type icaEntry struct {
	TS     int64 `json:"ts"`
	PeakUV int64 `json:"peak_uv"`
	// PeakHRel 防御性过滤后的相对峰高：非有限值按「缺失即省略」输出，
	// 前端对缺省行降级跳过（不画 0 点）
	PeakHRel *float64 `json:"peak_h_rel,omitempty"`
}

// CalibInfo 是电流刻度校准与采样节点的诊断出口（设置页展示）。
// 字段缺失即省略：未校准没有 Scale，读不到节点没有路径，读不到电流没有读数。
// Unit 取值 ua（按量纲初判 µA）/ ma（按量纲初判 mA）/ auto（无 ×1/×1000 初判，
// 或学习刻度不是 10 的整数次幂；仅作诊断展示，不参与归一计算）。
type CalibInfo struct {
	CurrentNode string   `json:"current_node,omitempty"`
	CounterNode string   `json:"counter_node,omitempty"`
	Scale       *float64 `json:"current_scale,omitempty"`
	// AnchorScale 为未校准时的 charge_full 量纲锚点（1/1000），仅诊断展示，
	// 用来说明 auto 单位是按哪一侧推断的。
	AnchorScale *float64 `json:"anchor_scale,omitempty"`
	Unit        string   `json:"current_unit,omitempty"`
	Raw         *int64   `json:"raw_current,omitempty"`
	UA          *int64   `json:"current_ua,omitempty"`
	// 校准版本与待确认候选：仅诊断展示；变化要连续
	// curScaleConfirmSessions 次会话确认，CandScale/CandN 给出观察进度。
	ScaleVer  *int64   `json:"current_scale_ver,omitempty"`
	CandScale *float64 `json:"current_scale_cand,omitempty"`
	CandN     *int64   `json:"current_scale_cand_n,omitempty"`
}

// jsonProtocolVersion 是 WebUI 读取的 JSON 协议版本：新增/改变语义的顶层字段
// 时递增，前端遇到更高版本会拒绝而不是按旧结构误读。
const jsonProtocolVersion = 1

// jsonDoc 是 `batteryd json` 的输出结构；字段全为指针或 omitempty，缺失即省略。
type jsonDoc struct {
	// Protocol 协议版本（见 jsonProtocolVersion）
	Protocol int    `json:"protocol"`
	Channel  string `json:"channel"`
	// Version 为模块版本（"1.3.6(35)"），WebUI 关于页展示；读不到时省略。
	Version         string   `json:"version,omitempty"`
	DesignMah       *int64   `json:"design_mah"`
	FullMah         *int64   `json:"full_mah"`
	Cycles          *int64   `json:"cycles"`
	Pct             *int64   `json:"pct"`
	EstMah          *int64   `json:"est_mah"`
	EstMahSigma     *float64 `json:"est_mah_sigma"`
	Samples         int64    `json:"samples"`
	CycleEquiv      *float64 `json:"cycle_equiv"`
	RMoh            *float64 `json:"r_moh"`
	TempC           *float64 `json:"temp_c"`
	TrendMahPerWeek *float64 `json:"trend_mah_per_week"`
	// TrendState/TrendSpanDay 趋势三态（insufficient/stable/significant）与积累进度天数；
	// 无估算点时两者皆省略，前端按缺失降级（旧前端只认 trend_mah_per_week）
	TrendState   string `json:"trend_state,omitempty"`
	TrendSpanDay *int64 `json:"trend_span_day,omitempty"`
	// TrendFromMah/TrendToMah 趋势拟合线在 recent 首/末点时刻上的容量（mAh）；
	// 趋势显著时给出，供概览趋势图直接画虚线端点。只下发斜率会让前端拿首个
	// 实际点当锚点，虚线整体偏移。
	TrendFromMah *int64 `json:"trend_from_mah,omitempty"`
	TrendToMah   *int64 `json:"trend_to_mah,omitempty"`
	// WeeksTo80 按显著衰减斜率推算降到设计容量 80% 的周数；趋势不显著、
	// 未采信估算或方向不为衰减时省略（旧前端忽略未知字段）。
	WeeksTo80 *int64 `json:"weeks_to_80,omitempty"`
	// WeeksTo80Lo/Hi 剩余寿命预测区间（斜率分位推出）；无有界区间时省略。
	WeeksTo80Lo *int64 `json:"weeks_to_80_lo,omitempty"`
	WeeksTo80Hi *int64 `json:"weeks_to_80_hi,omitempty"`
	// Quality 通道互检（各路容量口径互相印证）；可用路数 <2 时整体省略，
	// 旧前端忽略未知字段，缺失即省略纪律不破坏
	Quality *Quality `json:"quality,omitempty"`
	// Device 设备适配自检（节点/电芯/单位/设计容量来源/功能支持）
	Device *DeviceInfo `json:"device,omitempty"`
	// EstSource/EstUpdated/EstAgeSec 最近一次采信会话的电量来源与估算更新时间
	EstSource  string `json:"est_source,omitempty"`
	EstUpdated *int64 `json:"est_updated,omitempty"`
	EstAgeSec  *int64 `json:"est_age_sec,omitempty"`
	// Evidence 健康度证据链（状态 + 样本/会话/算法/校准/电池档案）；
	// 无可用数据时省略，旧前端忽略未知字段。
	Evidence *CapacityEvidence `json:"evidence,omitempty"`
	// Calib 电流刻度校准诊断（采样节点 / 学习刻度 / 当前读数）；节点全缺失时省略
	Calib *CalibInfo `json:"calib,omitempty"`
	// DupRepair 多 daemon 遗留重复记录的累计清理结果；从未清理过时省略
	DupRepair *dupRepairInfo `json:"dup_repair,omitempty"`
	// Live 实时节点与进行中充电会话；四个实时节点全读不到时省略
	Live *liveInfo `json:"live,omitempty"`
	// Daemon 守护进程心跳（version/ts/age_sec/stale）；心跳文件缺失/损坏时省略
	Daemon     *daemonInfo    `json:"daemon,omitempty"`
	Updated    string         `json:"updated"`
	Recent     []recentEntry  `json:"recent"`
	Sessions   []sessionEntry `json:"sessions"`
	RestPoints []restEntry    `json:"rest_points"`
	Ccct       []ccctEntry    `json:"ccct"`
	IcaPeaks   []icaEntry     `json:"ica_peaks"`
	// DischargeRecent 放电会话（charge_counter 差分，时间倒序）；旧前端
	// 忽略未知字段，缺失即省略纪律不破坏
	DischargeRecent []dischargeEntry `json:"discharge_recent,omitempty"`
	SamplesN        int64            `json:"samples_n"`
	// SessionsN 为 sessions 表总行数；sessions 数组只是最近 10 条，不能拿长度
	// 冒充会话总数。
	SessionsN int64 `json:"sessions_n"`
}

// dischargeEntry 为放电会话 JSON 条目：Mah 为放出电量（mAh），Implied 为按显示
// 掉幅反推的隐含满容量（mAh，掉幅不足时省略）；JSON 字段名 uah_mah 是历史契约，
// 保持不变。
type dischargeEntry struct {
	TS       int64  `json:"ts"`
	Secs     int64  `json:"secs"`
	Mah      int64  `json:"uah_mah"`
	StartCap int64  `json:"start_cap"`
	EndCap   int64  `json:"end_cap"`
	Implied  *int64 `json:"implied_mah,omitempty"`
	// InvalidReason 放电行未通过门控的原因（缺失即省略）
	InvalidReason string `json:"invalid_reason,omitempty"`
}

func finitePtr(f *float64) *float64 {
	if f == nil || math.IsNaN(*f) || math.IsInf(*f, 0) {
		return nil
	}
	return f
}

func intPtr(v int64) *int64 { return &v }

// reverseInPlace 原地反转切片：查询结果是新→旧，趋势图需要旧→新。
func reverseInPlace[T any](rows []T) {
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
}

func convSession(se Session) sessionEntry {
	e := sessionEntry{StartTs: se.StartTs, EndTs: se.EndTs,
		StartCap: se.StartCap, EndCap: se.EndCap,
		DeltaPct: (se.EndCap - se.StartCap), Valid: se.Valid, InvalidReason: se.InvalidReason}
	if e.DeltaPct > 0 {
		// 估算优先按会话期电量计差分折算（与结算采信口径一致）；cc=0（无电量计或
		// 裁决未采信）时回退电流积分，避免展示口径与结算口径不一致。
		var mah int64
		if se.CounterUAh > 0 {
			mah = se.CounterUAh * 100 / (e.DeltaPct * 1000)
		} else {
			mah = se.AccUAs * 100 / (e.DeltaPct * 3_600_000)
		}
		e.EstMah = &mah
	}
	if se.TempAvg > 0 {
		t := se.TempAvg
		e.TempAvg = &t
	}
	if se.TempMin > 0 {
		t := se.TempMin
		e.TempMin = &t
	}
	if se.TempMax > 0 {
		t := se.TempMax
		e.TempMax = &t
	}
	if se.CRate > 0 {
		e.CRate = finitePtr(&se.CRate)
	}
	return e
}

// convDischarge 把放电行转成 JSON 条目：UAh（µAh）与 Implied（µAh）折算为 mAh，
// 隐含容量缺失时保持 nil（JSON 省略）。
func convDischarge(r DischargeRow) dischargeEntry {
	e := dischargeEntry{TS: r.TS, Secs: r.Secs, Mah: r.UAh / 1000,
		StartCap: r.StartCap, EndCap: r.EndCap, Implied: r.Implied,
		InvalidReason: r.InvalidReason}
	if e.Implied != nil {
		v := *e.Implied / 1000
		e.Implied = &v
	}
	return e
}

// 以下批量转换是「查询行 → JSON 条目」的唯一实现：概览（runJson）、历史
// （history）与诊断共用，避免同一字段换算在两处各写一遍循环而口径漂移。
// 返回值恒为非 nil 切片：空结果序列化为 []，与既有「空数据输出 [] 而非 null」
// 的契约一致。
func convSessions(rows []Session) []sessionEntry {
	out := make([]sessionEntry, 0, len(rows))
	for _, r := range rows {
		out = append(out, convSession(r))
	}
	return out
}

func convDischarges(rows []DischargeRow) []dischargeEntry {
	out := make([]dischargeEntry, 0, len(rows))
	for _, r := range rows {
		out = append(out, convDischarge(r))
	}
	return out
}

func convRestPoints(rows []RestPoint) []restEntry {
	out := make([]restEntry, 0, len(rows))
	for _, r := range rows {
		out = append(out, restEntry{TS: r.TS, UV: r.UV, Cap: r.Cap})
	}
	return out
}

func convCCCT(rows []CcctRow) []ccctEntry {
	out := make([]ccctEntry, 0, len(rows))
	for _, r := range rows {
		out = append(out, ccctEntry{TS: r.TS, Secs: r.Secs, VwLo: r.VwLo, VwHi: r.VwHi})
	}
	return out
}

// convICAPeaks 保留非有限峰高的条目（PeakHRel 省略），是否丢弃该点由调用方
// 决定：概览原样透传，历史趋势图只画有峰高的点。
func convICAPeaks(rows []ICAPeakRow) []icaEntry {
	out := make([]icaEntry, 0, len(rows))
	for _, r := range rows {
		out = append(out, icaEntry{TS: r.TS, PeakUV: r.PeakUV, PeakHRel: finitePtr(&r.PeakHRel)})
	}
	return out
}

func convEstimates(rows []TsVal) []recentEntry {
	out := make([]recentEntry, 0, len(rows))
	for _, r := range rows {
		out = append(out, recentEntry{TS: r.TS, Mah: r.V / 1000})
	}
	return out
}

func convArchive(rows []DailyRow) []archiveEntry {
	out := make([]archiveEntry, 0, len(rows))
	for _, r := range rows {
		out = append(out, archiveEntry{TS: r.TS, Mah: r.UAh / 1000})
	}
	return out
}

// RenderJSON 把概览数据渲染为 `batteryd json` 的 JSON 输出。
// live/daemon 可为 nil（对应字段整体省略）：live 由构建实时节点得到，daemon 由
// 心跳文件解析得到。
func RenderJSON(ch string, d Design, snap Snapshot, recent []TsVal, sess []sessionEntry, rests []restEntry, ccct []ccctEntry, icaPeaks []icaEntry, disch []dischargeEntry, live *liveInfo, daemon *daemonInfo, samplesN int64, now time.Time) ([]byte, error) {
	doc := jsonDoc{
		Protocol:        jsonProtocolVersion,
		Channel:         ch,
		Version:         snap.Version,
		Samples:         snap.Samples,
		RMoh:            finitePtr(snap.RMoh),
		TempC:           finitePtr(snap.TempC),
		TrendMahPerWeek: finitePtr(snap.TrendMahPerWeek),
		TrendState:      snap.TrendState,
		TrendSpanDay:    snap.TrendSpanDay,
		WeeksTo80:       snap.WeeksTo80,
		WeeksTo80Lo:     snap.WeeksTo80Lo,
		WeeksTo80Hi:     snap.WeeksTo80Hi,
		EstMahSigma:     finitePtr(snap.SigmaMah),
		Updated:         now.Format("2006-01-02 15:04:05"),
		SamplesN:        samplesN,
		SessionsN:       snap.SessionsN,
	}
	if d.HasDesign {
		doc.DesignMah = intPtr(d.DesignMah)
	}
	if d.HasFull {
		doc.FullMah = intPtr(d.FullMah)
	}
	if d.HasCycles {
		doc.Cycles = intPtr(d.Cycles)
	}
	if d.HasPct {
		doc.Pct = intPtr(d.Pct)
	}
	if !math.IsNaN(snap.CycleEquiv) && !math.IsInf(snap.CycleEquiv, 0) {
		doc.CycleEquiv = &snap.CycleEquiv
	}
	if snap.EstUAh != nil {
		mah := *snap.EstUAh / 1000
		doc.EstMah = &mah
	}
	doc.Quality = snap.Quality
	doc.Device = snap.Device
	doc.EstSource = snap.EstSource
	if snap.EstUpdated > 0 {
		updated := snap.EstUpdated
		doc.EstUpdated = &updated
		if age := now.Unix() - updated; age >= 0 {
			doc.EstAgeSec = &age
		}
	}
	doc.Calib = snap.Calib
	doc.DupRepair = snap.DupRepair
	doc.Evidence = snap.Evidence
	doc.Live = live
	doc.Daemon = daemon
	// estimates 表存 µAh，convEstimates 统一换算为 mAh 展示
	doc.Recent = convEstimates(recent)
	// 趋势线端点：优先使用 stats() 用日级长期趋势投影到 recent 时间轴的结果；
	// 旧调用方/测试未填 Snapshot 端点时退回按 recent 拟合（保持既有行为）。
	doc.TrendFromMah, doc.TrendToMah = snap.TrendFromMah, snap.TrendToMah
	if snap.TrendMahPerWeek != nil && doc.TrendFromMah == nil {
		if tr, ok := FitTrend(recent); ok {
			from := int64(math.Round(tr.FitFromUAh / 1000))
			to := int64(math.Round(tr.FitToUAh / 1000))
			doc.TrendFromMah = &from
			doc.TrendToMah = &to
		}
	}
	// sessions/rest_points/ccct/ica_peaks 直接透传调用方切片：nil 输出 null，非 nil 空
	// 切片输出 []，「空数据 ⇒ [] 禁止 null 噪声」由调用方（runJson）以 make(...,0) 保证
	doc.Sessions = sess
	doc.RestPoints = rests
	doc.Ccct = ccct
	doc.IcaPeaks = icaPeaks
	doc.DischargeRecent = disch
	b, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return b, nil
}
