package main

import "database/sql"

// SessionsSinceLimit 返回 end_ts >= since 的最近 limit 条充电会话（新→旧），
// 供历史页趋势图使用：趋势只需要最近 N 点，不拉全量行。
func (s storeReader) SessionsSinceLimit(since, until int64, limit int) ([]Session, error) {
	return queryAll(s.db, `SELECT `+sessionColumns+` FROM sessions
		WHERE end_ts BETWEEN ? AND ? ORDER BY end_ts DESC LIMIT ?`, scanSession, since, until, limit)
}

// DischargeSinceLimit 返回 end_ts >= since 的最近 limit 条放电会话（新→旧）。
func (s storeReader) DischargeSinceLimit(since, until int64, limit int) ([]DischargeRow, error) {
	return queryAll(s.db, `SELECT `+dischargeColumns+` FROM discharge
		WHERE end_ts BETWEEN ? AND ? ORDER BY end_ts DESC LIMIT ?`, scanDischarge, since, until, limit)
}

// HistoryBoundary 是合并事件流中的一行「类型 + 时间戳」，只用于分页边界。
type HistoryBoundary struct {
	Kind string
	TS   int64
}

// HistoryEventBoundaries 把历史事件的过滤、排序、游标与 LIMIT 全部下推到
// SQLite：返回倒序合并流的前 limit 个「类型+时间戳」，调用方
// 用最后一个时间戳作为本页下界，再只取该页范围内的完整行。before<=0 表示无
// 上界；typ 为 all/charge/discharge。
func (s storeReader) HistoryEventBoundaries(since, before int64, typ string, limit int) ([]HistoryBoundary, error) {
	return queryAll(s.db, `
SELECT kind, ts FROM (
  SELECT 'charge' AS kind, end_ts AS ts FROM sessions WHERE end_ts >= ?
  UNION ALL
  SELECT 'discharge' AS kind, end_ts AS ts FROM discharge WHERE end_ts >= ?
)
WHERE (? <= 0 OR ts < ?) AND (? = 'all' OR kind = ?)
ORDER BY ts DESC, kind ASC LIMIT ?`,
		func(rows *sql.Rows) (HistoryBoundary, error) {
			var b HistoryBoundary
			err := rows.Scan(&b.Kind, &b.TS)
			return b, err
		},
		since, since, before, before, typ, typ, limit)
}

// HistoryEventBefore 判断在 cutoff 之前（严格小于）是否还有符合类型筛选的
// 事件：用于计算 has_more，不需要把下一批行读出来。
func (s storeReader) HistoryEventBefore(since, cutoff int64, typ string) (bool, error) {
	var one int
	err := s.db.QueryRow(`
SELECT EXISTS(
  SELECT 1 FROM (
    SELECT 'charge' AS kind, end_ts AS ts FROM sessions WHERE end_ts >= ?
    UNION ALL
    SELECT 'discharge' AS kind, end_ts AS ts FROM discharge WHERE end_ts >= ?
  )
  WHERE ts < ? AND (? = 'all' OR kind = ?)
)`, since, since, cutoff, typ, typ).Scan(&one)
	return one == 1, err
}

// SessionsEndingBetween 返回 end_ts ∈ [lower, before) 的充电会话（before<=0
// 表示无上界）；行数被调用方限制在「一页 + 同秒事件」范围内。
func (s storeReader) SessionsEndingBetween(lower, before int64) ([]Session, error) {
	if before > 0 {
		return queryAll(s.db, `SELECT `+sessionColumns+` FROM sessions
			WHERE end_ts >= ? AND end_ts < ? ORDER BY end_ts DESC, id DESC`,
			scanSession, lower, before)
	}
	return queryAll(s.db, `SELECT `+sessionColumns+` FROM sessions
		WHERE end_ts >= ? ORDER BY end_ts DESC, id DESC`, scanSession, lower)
}

// DischargeEndingBetween 返回 end_ts ∈ [lower, before) 的放电会话（before<=0
// 表示无上界）。discharge.end_ts 是主键，同一秒至多一行。
func (s storeReader) DischargeEndingBetween(lower, before int64) ([]DischargeRow, error) {
	if before > 0 {
		return queryAll(s.db, `SELECT `+dischargeColumns+` FROM discharge
			WHERE end_ts >= ? AND end_ts < ? ORDER BY end_ts DESC`,
			scanDischarge, lower, before)
	}
	return queryAll(s.db, `SELECT `+dischargeColumns+` FROM discharge
		WHERE end_ts >= ? ORDER BY end_ts DESC`, scanDischarge, lower)
}

// HistoryStats 是历史摘要的 SQL 聚合结果：会话/有效会话/放电/采样计数、
// 有效会话充入总量（µAh）、有效会话时长总和（秒）与范围内最新/最旧时间戳。
type HistoryStats struct {
	Sessions      int64
	ValidSessions int64
	Discharges    int64
	Samples       int64
	ChargeUAh     int64
	SecsSum       int64
	NewestTs      int64
	OldestTs      int64
}

// HistoryStats 用聚合查询计算范围内摘要，避免把全部会话行读进 Go 再累加。
func (s storeReader) HistoryStats(since, until int64) (HistoryStats, error) {
	var st HistoryStats
	var counterUAh, integralUAs int64
	err := s.db.QueryRow(`
SELECT COUNT(*),
       COALESCE(SUM(CASE WHEN valid = 1 THEN 1 ELSE 0 END), 0),
       COALESCE(SUM(CASE WHEN valid = 1 THEN end_ts - start_ts ELSE 0 END), 0),
       COALESCE(SUM(CASE WHEN valid = 1 AND cc > 0 THEN cc ELSE 0 END), 0),
       COALESCE(SUM(CASE WHEN valid = 1 AND cc <= 0 AND ua > 0 THEN ua ELSE 0 END), 0)
FROM sessions WHERE end_ts BETWEEN ? AND ?`, since, until).
		Scan(&st.Sessions, &st.ValidSessions, &st.SecsSum, &counterUAh, &integralUAs)
	if err != nil {
		return st, err
	}
	// 先求总 µA·s 再一次性折算 µAh：逐行整除会丢掉每条的不足 1µAh 余数。
	st.ChargeUAh = counterUAh + integralUAs/3600
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM discharge WHERE end_ts BETWEEN ? AND ?`, since, until).
		Scan(&st.Discharges); err != nil {
		return st, err
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM samples WHERE ts BETWEEN ? AND ?`, since, until).Scan(&st.Samples); err != nil {
		return st, err
	}
	if err := s.db.QueryRow(`
SELECT COALESCE(MAX(ts), 0), COALESCE(MIN(ts), 0) FROM (
  SELECT end_ts AS ts FROM sessions WHERE end_ts BETWEEN ? AND ?
  UNION ALL
  SELECT end_ts AS ts FROM discharge WHERE end_ts BETWEEN ? AND ?
)`, since, until, since, until).Scan(&st.NewestTs, &st.OldestTs); err != nil {
		return st, err
	}
	return st, nil
}

// RestPointsSince 返回 ts >= since 的最近 limit 条静置点（新→旧）。
func (s storeReader) RestPointsSince(since, until int64, limit int) ([]RestPoint, error) {
	return queryAll(s.db, `SELECT `+restPointColumns+` FROM rest_points
		WHERE ts BETWEEN ? AND ? ORDER BY ts DESC LIMIT ?`, scanRestPoint, since, until, limit)
}

// CCCTSince 返回 ts >= since 的最近 limit 条 CCCT 记录（新→旧）。
func (s storeReader) CCCTSince(since, until int64, limit int) ([]CcctRow, error) {
	return queryAll(s.db, `SELECT `+ccctColumns+` FROM ccct
		WHERE ts BETWEEN ? AND ? ORDER BY ts DESC LIMIT ?`, scanCCCT, since, until, limit)
}

// ICAPeaksSince 返回 session_end_ts >= since 的最近 limit 条 ICA 主峰（新→旧）。
func (s storeReader) ICAPeaksSince(since, until int64, limit int) ([]ICAPeakRow, error) {
	return queryAll(s.db, `SELECT `+icaPeakColumns+` FROM ica_peaks
		WHERE session_end_ts BETWEEN ? AND ? ORDER BY session_end_ts DESC LIMIT ?`, scanICAPeak, since, until, limit)
}

// EstimatesSince 返回 ts >= since 的最近 limit 条容量估算（新→旧）。
func (s storeReader) EstimatesSince(since, until int64, limit int) ([]TsVal, error) {
	return queryAll(s.db, `SELECT `+estimateColumns+` FROM estimates
		WHERE ts BETWEEN ? AND ? ORDER BY ts DESC LIMIT ?`, scanTsVal, since, until, limit)
}
