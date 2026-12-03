package main

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
)

// sessionSampleLimit 单次会话详情下发的采样点上限：15s 步长下 5 小时约 1200
// 点，足够画曲线；超过时按等距抽稀，避免一次详情把长会话的全部样本都发出。
const sessionSampleLimit = 1200

// sessionSamplePoint 是会话详情曲线的一点（原始单位：µA/µV/%/µAh）。
type sessionSamplePoint struct {
	TS     int64  `json:"ts"`
	UA     int64  `json:"current_ua"`
	UV     int64  `json:"voltage_uv"`
	Cap    int64  `json:"cap"`
	TempC  int64  `json:"temp_c,omitempty"`
	Screen string `json:"screen,omitempty"`
	CC     int64  `json:"counter_uah,omitempty"`
}

// sessionDetailDoc 是 `batteryd session <end_ts> [charge|discharge]` 的输出：充电/放电记录二选一，
// 外加该时段采样曲线与采信/拒绝原因。
type sessionDetailDoc struct {
	Protocol  int                  `json:"protocol"`
	Charge    *sessionEntry        `json:"charge,omitempty"`
	Discharge *dischargeEntry      `json:"discharge,omitempty"`
	Samples   []sessionSamplePoint `json:"samples"`
	Reason    string               `json:"reason,omitempty"`
}

// 旧调用省略类型时保持充电优先。
func parseSessionArgs(args []string) (int64, string, error) {
	if len(args) < 1 || len(args) > 2 {
		return 0, "", fmt.Errorf("用法: batteryd session <end_ts> [charge|discharge]")
	}
	ts, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil || ts <= 0 {
		return 0, "", fmt.Errorf("session: end_ts 必须是正整数")
	}
	kind := ""
	if len(args) == 2 {
		kind = args[1]
		if kind != "charge" && kind != "discharge" {
			return 0, "", fmt.Errorf("session: 类型必须是 charge 或 discharge")
		}
	}
	return ts, kind, nil
}

// buildSessionDetail 读取指定结束时刻的充电/放电记录与该时段采样。只读：
// 供 WebUI 详情使用；未找到记录时返回错误。
func buildSessionDetail(st *Store, endTs int64, kind string) (*sessionDetailDoc, error) {
	var sess *Session
	var dis *DischargeRow
	var err error
	if kind != "discharge" {
		sess, err = st.SessionByEnd(endTs)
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
	doc := &sessionDetailDoc{Protocol: jsonProtocolVersion, Samples: []sessionSamplePoint{}}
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
	rows, err := st.SamplesRange(from, to)
	if err != nil {
		return nil, err
	}
	if len(rows) > sessionSampleLimit {
		rows = downsampleSessionSamples(rows, sessionSampleLimit)
	}
	for _, r := range rows {
		doc.Samples = append(doc.Samples, sessionSamplePoint{
			TS: r.TS, UA: r.UA, UV: r.UV, Cap: r.Cap, TempC: r.TempC,
			Screen: screenText(r.Screen), CC: r.CounterUAh,
		})
	}
	return doc, nil
}

// downsampleSessionSamples 等距抽稀到 limit 点（保留首末点），只用于展示。
func downsampleSessionSamples(rows []SampleRow, limit int) []SampleRow {
	if limit < 2 || len(rows) <= limit {
		return rows
	}
	step := float64(len(rows)-1) / float64(limit-1)
	out := make([]SampleRow, 0, limit)
	for i := 0; i < limit; i++ {
		idx := int(math.Round(float64(i) * step))
		if idx >= len(rows) {
			idx = len(rows) - 1
		}
		out = append(out, rows[idx])
	}
	return out
}

// runSession 只读打开数据库，输出会话详情
// JSON（记录 + 采样曲线 + 原因）。
func runSession(args []string) error {
	ts, kind, err := parseSessionArgs(args)
	if err != nil {
		return err
	}
	a, err := newAppReadOnly()
	if err != nil {
		return err
	}
	defer a.st.Close()
	doc, err := buildSessionDetail(a.st, ts, kind)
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
