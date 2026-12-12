package main

import (
	"database/sql"
	"fmt"
	"strconv"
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

// session_ids 保留旧时间标识，session_record_ids 使用历史接口的记录 ID。
// source 是最近采信充电会话的电量来源，update_source 是当前估算的最近更新渠道。
type CapacityEvidence struct {
	ValueMah           *int64         `json:"value_mah,omitempty"`
	DesignMah          *int64         `json:"design_mah,omitempty"`
	Source             string         `json:"source,omitempty"`
	UpdateSource       estimateOrigin `json:"update_source,omitempty"`
	LastChargeAt       int64          `json:"last_charge_at,omitempty"`
	Status             string         `json:"status,omitempty"`
	UpdatedAt          *int64         `json:"updated_at,omitempty"`
	SampleCount        int64          `json:"sample_count,omitempty"`
	SessionIDs         []string       `json:"session_ids,omitempty"`
	SessionRecordIDs   []string       `json:"session_record_ids,omitempty"`
	AlgorithmVersion   string         `json:"algorithm_version,omitempty"`
	CalibrationVersion string         `json:"calibration_version,omitempty"`
	BatteryEpoch       string         `json:"battery_epoch,omitempty"`
	BatterySince       int64          `json:"battery_since"`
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
	if snap.EstUpdated <= 0 || (snap.Quality != nil && !snap.Quality.OK) {
		return metricUncertain
	}
	if now-snap.EstUpdated > metricStaleAfterSec {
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

func (s *Store) loadCapacityEvidence(d Design, snap *Snapshot, now int64) error {
	return s.withTx(func(tx *sql.Tx) error { return loadCapacityEvidence(tx, d, snap, now) })
}

func loadCapacityEvidence(tx *sql.Tx, d Design, snap *Snapshot, now int64) error {
	gen, err := readBatteryGeneration(tx)
	if err != nil {
		return err
	}
	since, err := readNonnegativeKVInt(tx, kvBatteryGenTs)
	if err != nil {
		return err
	}
	if err := readEstimateValue(tx, snap); err != nil {
		return err
	}
	var provenance estimateProvenance
	var legacyIDs, ids []string
	if snap.EstUAh != nil {
		provenance, err = loadEstimateProvenance(tx, *snap.EstUAh, since)
		if err != nil {
			return err
		}
		snap.EstUpdated = provenance.UpdatedAt
		snap.EstSource = string(provenance.ChargeSource)
		legacyIDs, ids, err = estimateSessionIDs(tx, since, provenance.ChargeAt)
		if err != nil {
			return err
		}
	}
	snap.Evidence = buildCapacityEvidence(d, *snap, gen, since, legacyIDs, now)
	if snap.Evidence != nil {
		snap.Evidence.UpdateSource = provenance.UpdateSource
		snap.Evidence.LastChargeAt = provenance.ChargeAt
		snap.Evidence.SessionRecordIDs = ids
	}
	return nil
}

func readEstimateValue(tx *sql.Tx, snap *Snapshot) error {
	ema, err := readNonnegativeKVInt(tx, kvKeyEmaUAh)
	if err != nil || ema == 0 {
		return err
	}
	samples, err := readNonnegativeKVInt(tx, kvKeySamples)
	if err != nil || samples == 0 {
		return err
	}
	snap.EstUAh, snap.Samples = &ema, samples
	return nil
}

func estimateSessionIDs(tx *sql.Tx, since, chargeAt int64) (legacy, ids []string, err error) {
	rows, err := tx.Query(`SELECT id, start_ts, end_ts FROM sessions
		WHERE valid = 1 AND start_ts > ? AND end_ts <= ? ORDER BY end_ts DESC, id DESC LIMIT ?`,
		since, chargeAt, recentEvidenceSessions)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, start, end int64
		if err := rows.Scan(&id, &start, &end); err != nil {
			return nil, nil, err
		}
		legacy = append(legacy, fmt.Sprintf("%d-%d", start, end))
		ids = append(ids, strconv.FormatInt(id, 10))
	}
	return legacy, ids, rows.Err()
}
