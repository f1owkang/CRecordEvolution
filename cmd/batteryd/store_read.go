package main

import "database/sql"

type storeReader struct {
	db interface {
		rowQueryer
		QueryRow(query string, args ...any) *sql.Row
	}
}

// RecentDischarge 取最近 limit 条放电会话（按 end_ts 倒序）。
func (s storeReader) RecentDischarge(limit int) ([]DischargeRow, error) {
	return queryAll(s.db, `SELECT `+dischargeColumns+` FROM discharge
		ORDER BY end_ts DESC LIMIT ?`, scanDischarge, limit)
}

func (s storeReader) RecentEstimates(limit int) ([]TsVal, error) {
	return queryAll(s.db, `SELECT `+estimateColumns+` FROM estimates ORDER BY ts DESC LIMIT ?`,
		scanTsVal, limit)
}

// RecentEstimatesSince 取 since 之后（含）的最近 limit 条估算。换电池后档案
// 起点之前的估算属于旧电池，不能参与当前趋势/剩余寿命预测；
// since<=0 表示不筛选。
func (s storeReader) RecentEstimatesSince(since int64, limit int) ([]TsVal, error) {
	if since <= 0 {
		return s.RecentEstimates(limit)
	}
	return queryAll(s.db, `SELECT `+estimateColumns+` FROM estimates
		WHERE ts >= ? ORDER BY ts DESC LIMIT ?`, scanTsVal, since, limit)
}

// RecentResistance 返回最近 limit 条内阻样本值（按 ts 降序，即最新在前），
// 供显示层做稳健统计（中位数），单条离群不影响口径。
func (s storeReader) RecentResistance(limit int) ([]float64, error) {
	return queryAll(s.db, `SELECT mo FROM resistance ORDER BY ts DESC LIMIT ?`,
		scanResistance, limit)
}

// RecentResistanceSince 取 since 之后（含）的内阻样本；换电池后旧电池的内阻
// 基准不参与当前显示。since<=0 表示不筛选。
func (s storeReader) RecentResistanceSince(since int64, limit int) ([]float64, error) {
	if since <= 0 {
		return s.RecentResistance(limit)
	}
	return queryAll(s.db, `SELECT mo FROM resistance WHERE ts >= ? ORDER BY ts DESC LIMIT ?`,
		scanResistance, since, limit)
}

// RecentSessions 取最近 limit 条充电会话（按 end_ts 倒序）。
func (s storeReader) RecentSessions(limit int) ([]Session, error) {
	return queryAll(s.db, `SELECT `+sessionColumns+` FROM sessions
		ORDER BY end_ts DESC LIMIT ?`, scanSession, limit)
}

// LookupChargeSession 以记录 ID 和结束时间核对会话。旧调用省略 ID 时取同秒最新一条。
func (s storeReader) LookupChargeSession(endTs, id int64) (*Session, error) {
	query := `SELECT ` + sessionColumns + ` FROM sessions WHERE end_ts = ?`
	args := []any{endTs}
	if id > 0 {
		query += ` AND id = ?`
		args = append(args, id)
	}
	rows, err := queryAll(s.db, query+` ORDER BY id DESC LIMIT 1`, scanSession, args...)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// DischargeByEnd 按结束时刻取一条放电会话；未找到返回 (nil, nil)。
func (s storeReader) DischargeByEnd(endTs int64) (*DischargeRow, error) {
	rows, err := queryAll(s.db, `SELECT `+dischargeColumns+` FROM discharge
		WHERE end_ts = ? LIMIT 1`, scanDischarge, endTs)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// RecentRestPoints 取最近 limit 个静置点（按 ts 倒序）。
func (s storeReader) RecentRestPoints(limit int) ([]RestPoint, error) {
	return queryAll(s.db, `SELECT `+restPointColumns+` FROM rest_points ORDER BY ts DESC LIMIT ?`,
		scanRestPoint, limit)
}

// CountSamples 统计 samples 表总行数。
func (s storeReader) CountSamples() (int64, error) {
	var n int64
	err := s.db.QueryRow(`SELECT COUNT(*) FROM samples`).Scan(&n)
	return n, err
}

// CountSessions 统计 sessions 表总行数；设置页「会话数」用它，不能用
// RecentSessions(limit) 的切片长度（否则恒等于 limit）。
func (s storeReader) CountSessions() (int64, error) {
	var n int64
	err := s.db.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&n)
	return n, err
}

// SessionSamplesRange 亦包含用来显示失败读数和充电去抖期的样本。
func (s storeReader) SessionSamplesRange(from, to int64) ([]SampleRow, error) {
	return queryAll(s.db, `SELECT `+sampleColumns+` FROM samples
		WHERE ts BETWEEN ? AND ? ORDER BY ts`, scanSample, from, to)
}

// RecentCCCT 取最近 limit 条 CCCT 记录（按 ts 倒序）。
func (s storeReader) RecentCCCT(limit int) ([]CcctRow, error) {
	return queryAll(s.db, `SELECT `+ccctColumns+` FROM ccct ORDER BY ts DESC LIMIT ?`,
		scanCCCT, limit)
}

// RecentICAPeaks 取最近 limit 条 ICA 主峰（按会话结束时刻倒序）。
func (s storeReader) RecentICAPeaks(limit int) ([]ICAPeakRow, error) {
	return queryAll(s.db, `SELECT `+icaPeakColumns+` FROM ica_peaks
		ORDER BY session_end_ts DESC LIMIT ?`, scanICAPeak, limit)
}
