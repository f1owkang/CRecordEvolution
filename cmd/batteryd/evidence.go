package main

import (
	"database/sql"
	"fmt"
)

// MetricStatus 是后端对健康度可用性的唯一判断。前端只负责把这个枚举翻译成
// 文案和样式，不再根据 est_mah 是否为 0、设计容量是否缺失去猜设备状态。
const (
	metricReady       = "ready"
	metricLearning    = "learning"
	metricUnavailable = "unavailable"
	metricUncertain   = "uncertain"
	metricStale       = "stale"
	// metricError 预留给后续写入失败/计算异常；当前只读路径没有可安全上报的
	// 错误，因此不会主动产生该值。
	metricError = "error"

	// metricStaleAfterSec 与前端此前的 14 天口径保持一致：超过两周没有新的
	// 采信估算，只说明“结果旧了”，不把它误判成“设备不支持”。
	metricStaleAfterSec = 14 * 86400

	// capacityAlgorithmVersion 是证据链里的算法版本前缀；实际值带通道后缀，
	// 例如 stable-1 / ml-1，换算法时递增。
	capacityAlgorithmVersion = "1"
	recentEvidenceSessions   = 20
)

// CapacityEvidence 是健康度结论的可追溯依据。JSON 字段采用 mAh / Unix 秒，
// 与 WebUI 现有展示单位一致；缺失字段省略，不把“没有”伪装成 0。
//
// session_ids 用 start_ts-end_ts 标识会话（sessions 表没有独立公开 id）；
// 最多保留最近 recentEvidenceSessions 条有效会话，避免 JSON 随历史无限膨胀。
type CapacityEvidence struct {
	ValueMah           *int64   `json:"value_mah,omitempty"`
	DesignMah          *int64   `json:"design_mah,omitempty"`
	Source             string   `json:"source,omitempty"`
	Status             string   `json:"status,omitempty"`
	UpdatedAt          *int64   `json:"updated_at,omitempty"`
	SampleCount        int64    `json:"sample_count,omitempty"`
	SessionIDs         []string `json:"session_ids,omitempty"`
	AlgorithmVersion   string   `json:"algorithm_version,omitempty"`
	CalibrationVersion string   `json:"calibration_version,omitempty"`
	BatteryEpoch       string   `json:"battery_epoch,omitempty"`
	BatterySince       int64    `json:"battery_since"`
}

// metricStatusFor 是健康度状态的纯函数版本：顺序固定为
// 不可用 → 学习中 → 存疑 → 过期 → 正常，与前端展示层级一致。
func metricStatusFor(d Design, snap Snapshot, now int64) string {
	if !d.HasDesign {
		return metricUnavailable
	}
	if snap.EstUAh == nil {
		return metricLearning
	}
	if snap.Quality != nil && !snap.Quality.OK {
		return metricUncertain
	}
	if snap.EstUpdated > 0 && now-snap.EstUpdated > metricStaleAfterSec {
		return metricStale
	}
	return metricReady
}

func calibrationVersion(info *CalibInfo) string {
	if info != nil && info.ScaleVer != nil && *info.ScaleVer > 0 {
		return fmt.Sprintf("v%d", *info.ScaleVer)
	}
	// 没有版本号时不做“未校准”的断言：校准状态由 quality.calibrated 表达，
	// 证据链只声明已知事实（缺失即省略）。
	return ""
}

func batteryEpochLabel(gen int64) string {
	if gen <= 0 {
		return "#1"
	}
	return fmt.Sprintf("#%d", gen)
}

// buildCapacityEvidence 把 stats() 已装配好的字段整理成证据链。没有任何设计
// 容量、估算、采样和会话时返回 nil，旧库/空库的 JSON 不额外增加噪声。
func buildCapacityEvidence(d Design, snap Snapshot, gen, since int64, sessionIDs []string, now int64) *CapacityEvidence {
	if !d.HasDesign && snap.EstUAh == nil && snap.Samples == 0 && since == 0 {
		return nil
	}
	ev := &CapacityEvidence{
		Status:             metricStatusFor(d, snap, now),
		SampleCount:        snap.Samples,
		AlgorithmVersion:   channel + "-" + capacityAlgorithmVersion,
		CalibrationVersion: calibrationVersion(snap.Calib),
		BatteryEpoch:       batteryEpochLabel(gen),
		BatterySince:       since,
	}
	if d.HasDesign {
		design := d.DesignMah
		ev.DesignMah = &design
	}
	if snap.EstUAh != nil {
		mah := *snap.EstUAh / 1000
		ev.ValueMah = &mah
		ev.Source = snap.EstSource
		ev.SessionIDs = sessionIDs
		if snap.EstUpdated > 0 {
			updated := snap.EstUpdated
			ev.UpdatedAt = &updated
		}
	}
	return ev
}

// loadCapacityEvidence 在同一份读快照中读取档案和估算依据。时间只精确到秒，
// 以档案起点之后开账的会话作为新电池证据。
func (s *Store) loadCapacityEvidence(d Design, snap *Snapshot, now int64) error {
	return s.withTx(func(tx *sql.Tx) error {
		gen, _, err := txKVInt(tx, kvBatteryGen)
		if err != nil {
			return err
		}
		since, _, err := txKVInt(tx, kvBatteryGenTs)
		if err != nil {
			return err
		}
		ids, err := readEstimateEvidence(tx, snap, since)
		if err != nil {
			return err
		}
		snap.Evidence = buildCapacityEvidence(d, *snap, gen, since, ids, now)
		return nil
	})
}

func readEstimateEvidence(tx *sql.Tx, snap *Snapshot, since int64) ([]string, error) {
	ema, _, err := txKVInt(tx, kvKeyEmaUAh)
	if err != nil || ema <= 0 {
		return nil, err
	}
	samples, _, err := txKVInt(tx, kvKeySamples)
	if err != nil || samples <= 0 {
		return nil, err
	}
	snap.EstUAh, snap.Samples = &ema, samples
	if err := tx.QueryRow(`SELECT COALESCE(MAX(ts), 0) FROM estimates WHERE ts > ?`, since).Scan(&snap.EstUpdated); err != nil {
		return nil, err
	}
	rows, err := queryAll(tx, `SELECT `+sessionColumns+` FROM sessions
		WHERE valid = 1 AND start_ts > ? AND end_ts <= ? ORDER BY end_ts DESC, id DESC LIMIT ?`,
		scanSession, since, snap.EstUpdated, recentEvidenceSessions)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	snap.EstSource = "integral"
	if rows[0].CounterUAh > 0 {
		snap.EstSource = "counter"
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, fmt.Sprintf("%d-%d", row.StartTs, row.EndTs))
	}
	return ids, nil
}
