// Package quality 是四路容量互检的纯函数实现：只接收各路容量值与质量证据，
// 不读库、不读 sysfs、不落事件。装配（时效判定、事件留痕、JSON 出口）留在
// cmd/batteryd；这样估算/分析逻辑可以独立测试与演进。
package quality

const maxSpreadPct = 40

// Quality 通道互检结果。各路单位 mAh，缺哪路省哪路（出口按「缺失即省略」降级）。
//
// 四路同源（共享电量计与 SOC 数据），「互差不大」不等于「四路都对」，因此除了
// 统一的 OK 之外再给出分维度评价：
//   - Grade：综合等级 good/partial/poor；
//   - Channels：有值渠道数（完整性）；Stale：因过期被剔除的隐含渠道数（时效性）；
//   - Calibrated：电流单位是否已校准（校准状态）；
//   - Samples/SigmaMah：有效会话数与估算不确定度（不确定性）；
//   - Notes：扣分项（few_channels/spread/stale/uncalibrated/high_sigma）。
//
// OK 仍只表示「口径一致性」（互差 ≤maxSpreadPct），旧前端语义不变。
type Quality struct {
	OK        bool   `json:"ok"`
	SpreadPct int64  `json:"spread_pct"`
	High      string `json:"high,omitempty"`
	Low       string `json:"low,omitempty"`
	EmaMah    *int64 `json:"ema_mah,omitempty"`
	MidMah    *int64 `json:"mid_mah,omitempty"`
	DisMah    *int64 `json:"dis_mah,omitempty"`
	FullMah   *int64 `json:"full_mah,omitempty"`

	Grade      string   `json:"grade,omitempty"`
	Channels   int      `json:"channels,omitempty"`
	Stale      int      `json:"stale,omitempty"`
	Calibrated bool     `json:"calibrated,omitempty"`
	Samples    int64    `json:"samples,omitempty"`
	SigmaMah   *float64 `json:"sigma_mah,omitempty"`
	Notes      []string `json:"notes,omitempty"`
}

// Input 是分维度质量评价的输入：四路容量（µAh）、隐含渠道时效、校准状态、
// 有效样本数与估算 σ（mAh，仅 ML）。MidUAh/DisUAh 为 0 且对应 Stale=true
// 表示该渠道「有旧值但已过期」，与「从未有过」区分开。
type Input struct {
	EmaUAh, MidUAh, DisUAh, FullUAh int64
	MidStale, DisStale              bool
	Calibrated                      bool
	Samples                         int64
	SigmaMah                        float64
}

// Assess 比较各路容量口径并给出分维度评价。可用路数 < 2 时返回 nil（无从
// 互检）；各路 ≤0 视为缺失，不参与比较。Grade 规则：
//   - 可用渠道 ≥3、互差达标、无时效/校准/σ 扣分 ⇒ good；
//   - 只有 2 路、有过期渠道、未校准或 σ/EMA >5% ⇒ partial；
//   - 互差超限 ⇒ poor（与旧 OK=false 一致）。
func Assess(in Input) *Quality {
	names := [...]string{"ema", "mid", "dis", "full"}
	vals := [...]int64{in.EmaUAh, in.MidUAh, in.DisUAh, in.FullUAh}
	q := Quality{OK: true}
	var slots [4]*int64
	lo, hi := int64(0), int64(0)
	loName, hiName := "", ""
	n := 0
	for i, v := range vals {
		if v <= 0 {
			continue
		}
		n++
		mah := v / 1000
		slots[i] = &mah
		if lo == 0 || v < lo {
			lo, loName = v, names[i]
		}
		if v > hi {
			hi, hiName = v, names[i]
		}
	}
	if n < 2 {
		return nil
	}
	q.EmaMah, q.MidMah, q.DisMah, q.FullMah = slots[0], slots[1], slots[2], slots[3]
	q.High, q.Low = hiName, loName
	q.SpreadPct = (hi - lo) * 100 / lo
	q.OK = q.SpreadPct <= maxSpreadPct

	q.Channels = n
	q.Stale = int(boolInt(in.MidStale) + boolInt(in.DisStale))
	q.Calibrated = in.Calibrated
	q.Samples = in.Samples
	if in.SigmaMah > 0 {
		sigma := in.SigmaMah
		q.SigmaMah = &sigma
	}
	q.Grade = "good"
	if n < 3 {
		q.Grade = "partial"
		q.Notes = append(q.Notes, "few_channels")
	}
	if !q.OK {
		q.Grade = "poor"
		q.Notes = append(q.Notes, "spread")
	}
	if q.Stale > 0 {
		if q.Grade == "good" {
			q.Grade = "partial"
		}
		q.Notes = append(q.Notes, "stale")
	}
	if !in.Calibrated {
		if q.Grade == "good" {
			q.Grade = "partial"
		}
		q.Notes = append(q.Notes, "uncalibrated")
	}
	if in.SigmaMah > 0 && in.EmaUAh > 0 {
		// σ 是 mAh，EMA 是 µAh：相对不确定度 = σ×1000/EMA。
		if rel := in.SigmaMah * 1000 / float64(in.EmaUAh); rel > 0.05 {
			if q.Grade == "good" {
				q.Grade = "partial"
			}
			q.Notes = append(q.Notes, "high_sigma")
		}
	}
	return &q
}

func boolInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}
