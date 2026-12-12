package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
)

// sessionSampleLimit 单次会话详情下发的采样点上限：15s 步长下 5 小时约 1200
// 点，足够画曲线；超过时按等距抽稀，避免一次详情把长会话的全部样本都发出。
const (
	sessionSampleLimit = 1200

	// 充电通常 15/30s，非 Charging 的会话尾段为 60s，另留 15s 抖动余量。
	// 放电每 300s 落库，给 60s 轮询留一拍余量。
	sessionChargeMaxGapSecs    = 75
	sessionDischargeMaxGapSecs = disSampleGapSecs + 60
	// 放电点因休眠迟到时，可用虚线连接不超过两个标称存储间隔的观测点。
	// 屏幕时长和能耗仍使用更严格的覆盖阈值。
	sessionDischargeGuideGapSecs = 2 * disSampleGapSecs
	sessionScreenUncovered       = screenDoze + 1
)

// sessionSamplePoint 是会话详情曲线的一点（原始单位：µA/µV/%/µAh）。
// 省略电流表示缺测。GapsBefore 列出不得与前一个下发点相连的曲线字段。
type sessionSamplePoint struct {
	TS          int64    `json:"ts"`
	UA          *int64   `json:"current_ua,omitempty"`
	UV          int64    `json:"voltage_uv"`
	Cap         int64    `json:"cap"`
	TempC       int64    `json:"temp_c,omitempty"`
	Screen      string   `json:"screen,omitempty"`
	CC          int64    `json:"counter_uah,omitempty"`
	GapsBefore  []string `json:"gaps_before,omitempty"`
	GuideBefore bool     `json:"guide_before,omitempty"`
}

// sessionDetailDoc 是 `batteryd session <end_ts> [charge|discharge]` 的输出：充电/放电记录二选一，
// 外加该时段采样曲线与采信/拒绝原因。
type sessionDetailDoc struct {
	Protocol      int                   `json:"protocol"`
	Charge        *sessionEntry         `json:"charge,omitempty"`
	Discharge     *dischargeEntry       `json:"discharge,omitempty"`
	Samples       []sessionSamplePoint  `json:"samples"`
	Reason        string                `json:"reason,omitempty"`
	ScreenSummary *sessionScreenSummary `json:"screen_summary,omitempty"`
}

type sessionScreenTotal struct {
	Secs      int64 `json:"secs,omitempty"`
	EnergyUWh int64 `json:"energy_uwh,omitempty"`
}

// Runs 从 StartTS 开始按 [状态, 秒数] 依次排列，相邻同状态区间合并。
// Totals 按同一枚举索引：未知、息屏、亮屏、AOD、未覆盖。
type sessionScreenSummary struct {
	StartTS int64                                          `json:"start_ts"`
	EndTS   int64                                          `json:"end_ts"`
	Runs    [][2]int64                                     `json:"runs"`
	Totals  [sessionScreenUncovered + 1]sessionScreenTotal `json:"totals"`
}

// 旧调用省略类型时保持充电优先。
func parseSessionArgs(args []string) (endTs int64, kind string, id int64, err error) {
	if len(args) < 1 || len(args) > 3 {
		return 0, "", 0, fmt.Errorf("用法: batteryd session <end_ts> [charge [id]|discharge]")
	}
	endTs, err = strconv.ParseInt(args[0], 10, 64)
	if err != nil || endTs <= 0 {
		return 0, "", 0, fmt.Errorf("session: end_ts 必须是正整数")
	}
	if len(args) >= 2 {
		kind = args[1]
		if kind != "charge" && kind != "discharge" {
			return 0, "", 0, fmt.Errorf("session: 类型必须是 charge 或 discharge")
		}
	}
	if len(args) == 3 {
		id, err = strconv.ParseInt(args[2], 10, 64)
		if err != nil || id <= 0 || kind != "charge" {
			return 0, "", 0, fmt.Errorf("session: id 必须是充电记录的正整数标识")
		}
	}
	return endTs, kind, id, nil
}

// buildSessionDetail 读取指定结束时刻的充电/放电记录与该时段采样。只读：
// 供 WebUI 详情使用；未找到记录时返回错误。
func buildSessionDetail(st *Store, endTs int64, kind string) (*sessionDetailDoc, error) {
	return buildSessionDetailWithSampleLimit(st, endTs, kind, 0, sessionSampleLimit)
}

func buildSessionDetailWithSampleLimit(st *Store, endTs int64, kind string, id int64, sampleLimit int) (*sessionDetailDoc, error) {
	var doc *sessionDetailDoc
	err := st.withTx(func(tx *sql.Tx) error {
		var err error
		doc, err = readSessionDetail(storeReader{tx}, endTs, kind, id, sampleLimit)
		return err
	})
	return doc, err
}

func readSessionDetail(st storeReader, endTs int64, kind string, id int64, sampleLimit int) (*sessionDetailDoc, error) {
	var sess *Session
	var dis *DischargeRow
	var err error
	if kind != "discharge" {
		sess, err = st.LookupChargeSession(endTs, id)
		if err != nil {
			return nil, err
		}
	}
	if sess == nil && kind != "charge" {
		dis, err = st.DischargeByEnd(endTs)
		if err != nil {
			return nil, err
		}
	}
	if sess == nil && dis == nil {
		return nil, fmt.Errorf("未找到结束时刻为 %d 的会话", endTs)
	}
	doc := &sessionDetailDoc{Protocol: jsonProtocolVersion}
	var from, to int64
	switch {
	case sess != nil:
		entry := convSession(*sess)
		doc.Charge = &entry
		from, to = sess.StartTs, sess.EndTs
		if sess.Valid {
			doc.Reason = "valid"
		} else {
			doc.Reason = sess.InvalidReason
		}
	case dis != nil:
		entry := convDischarge(*dis)
		doc.Discharge = &entry
		to = dis.TS
		from = to - dis.Secs
		doc.Reason = dis.InvalidReason
		if doc.Reason == "" {
			doc.Reason = "valid"
		}
	}
	if from <= 0 || from > to {
		from = to
	}
	rows, err := st.SessionSamplesRange(from, to)
	if err != nil {
		return nil, err
	}
	maxGapSecs, guideGapSecs := int64(sessionChargeMaxGapSecs), int64(sessionChargeMaxGapSecs)
	if dis != nil {
		maxGapSecs, guideGapSecs = sessionDischargeMaxGapSecs, sessionDischargeGuideGapSecs
	}
	doc.ScreenSummary = summarizeSessionScreen(rows, from, to, maxGapSecs)
	doc.Samples = sessionSamplePoints(rows, sampleLimit, maxGapSecs, guideGapSecs)
	return doc, nil
}

func sessionCurrentAvailable(r SampleRow) bool {
	return r.Flags&sampleFlagCurrentMissing == 0 && (r.UA != 0 || r.Flags&sampleFlagCurrentZero != 0)
}

// summarizeSessionScreen 用 [from,to] 内未抽稀、按时刻升序的存储行汇总整个会话。
// 每段状态取左端采样，能量用两端功率幅值做梯形积分。首尾无配对证据的时间不外推。
func summarizeSessionScreen(rows []SampleRow, from, to, maxGapSecs int64) *sessionScreenSummary {
	if to <= from {
		return nil
	}
	summary := &sessionScreenSummary{StartTS: from, EndTS: to}
	var energyUWh [sessionScreenUncovered + 1]float64
	appendRun := func(state, secs int64) {
		if secs <= 0 {
			return
		}
		summary.Totals[state].Secs += secs
		last := len(summary.Runs) - 1
		if last >= 0 && summary.Runs[last][0] == state {
			summary.Runs[last][1] += secs
		} else {
			summary.Runs = append(summary.Runs, [2]int64{state, secs})
		}
	}
	if len(rows) == 0 {
		appendRun(sessionScreenUncovered, to-from)
		return summary
	}
	appendRun(sessionScreenUncovered, rows[0].TS-from)
	for i := 1; i < len(rows); i++ {
		left, right := rows[i-1], rows[i]
		secs := right.TS - left.TS
		if secs <= 0 {
			continue
		}
		if secs > maxGapSecs || left.UV <= 0 || right.UV <= 0 ||
			!sessionCurrentAvailable(left) || !sessionCurrentAvailable(right) ||
			(left.Flags|right.Flags)&sampleFlagSuppressed != 0 {
			appendRun(sessionScreenUncovered, secs)
			continue
		}
		state := left.Screen
		if state < screenOff || state > screenDoze {
			appendRun(screenUnknown, secs)
			continue
		}
		appendRun(state, secs)
		leftPower := math.Abs(float64(left.UA)) * float64(left.UV)
		rightPower := math.Abs(float64(right.UA)) * float64(right.UV)
		energyUWh[state] += (leftPower + rightPower) * float64(secs) / (2 * 3600 * 1e6)
	}
	appendRun(sessionScreenUncovered, to-rows[len(rows)-1].TS)
	for state := screenOff; state <= screenDoze; state++ {
		summary.Totals[state].EnergyUWh = int64(math.Round(energyUWh[state]))
	}
	return summary
}

// sessionSamplePoints 等距抽稀到 limit 点并保留首末点。先检查原始间距与略过的
// 采样值，再在下个绘图点标出对应序列的断点，避免抽稀把缺测变成连续观测。
func sessionSamplePoints(rows []SampleRow, limit int, maxGapSecs, guideGapSecs int64) []sessionSamplePoint {
	count := len(rows)
	step := 1.0
	if limit >= 2 && count > limit {
		step = float64(count-1) / float64(limit-1)
		count = limit
	}
	out := make([]sessionSamplePoint, 0, count)
	prev := 0
	for i := 0; i < count; i++ {
		idx := int(math.Round(float64(i) * step))
		r := rows[idx]
		gaps, guide := sessionSampleGaps(rows[prev:idx+1], maxGapSecs, guideGapSecs)
		point := sessionSamplePoint{
			TS: r.TS, UV: r.UV, Cap: r.Cap, TempC: r.TempC,
			Screen: screenText(r.Screen), CC: r.CounterUAh,
			GapsBefore: gaps, GuideBefore: guide,
		}
		if sessionCurrentAvailable(r) {
			point.UA = intPtr(r.UA)
		}
		out = append(out, point)
		prev = idx
	}
	return out
}

func sessionSampleGaps(rows []SampleRow, maxGapSecs, guideGapSecs int64) ([]string, bool) {
	var current, voltage, temperature, cap, guide bool
	for i := 1; i < len(rows); i++ {
		gap := rows[i].TS - rows[i-1].TS
		if gap > guideGapSecs {
			return []string{"power_w", "current_ua", "voltage_uv", "temp_c", "cap"}, false
		}
		guide = guide || gap > maxGapSecs

		// 保留的端点缺值由曲线直接处理，仅记录抽稀后不可见的缺值。
		if i < len(rows)-1 {
			r := rows[i]
			current = current || !sessionCurrentAvailable(r)
			voltage = voltage || r.UV <= 0
			temperature = temperature || r.TempC == 0
			cap = cap || r.Cap < 0 || r.Cap > 100
		}
	}
	var gaps []string
	if current || voltage {
		gaps = append(gaps, "power_w")
	}
	if current {
		gaps = append(gaps, "current_ua")
	}
	if voltage {
		gaps = append(gaps, "voltage_uv")
	}
	if temperature {
		gaps = append(gaps, "temp_c")
	}
	if cap {
		gaps = append(gaps, "cap")
	}
	return gaps, guide
}

// runSession 只读打开数据库，输出会话详情
// JSON（记录 + 采样曲线 + 原因）。
func runSession(args []string) error {
	ts, kind, id, err := parseSessionArgs(args)
	if err != nil {
		return err
	}
	st, err := openReadOnlyModuleStore()
	if err != nil {
		return err
	}
	defer st.Close()
	doc, err := buildSessionDetailWithSampleLimit(st, ts, kind, id, sessionSampleLimit)
	if err != nil {
		return err
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}
