package main

import (
	"database/sql"
	"fmt"
	"time"
)

type overviewRows struct {
	sessions  []Session
	rest      []RestPoint
	ccct      []CcctRow
	ica       []ICAPeakRow
	discharge []DischargeRow
	samplesN  int64
	sessionsN int64
}

func readOverviewRows(reader storeReader) (overviewRows, error) {
	var rows overviewRows
	var err error
	if rows.sessions, err = reader.RecentSessions(jsonRecentLimit); err != nil {
		return rows, err
	}
	if rows.rest, err = reader.RecentRestPoints(jsonRecentLimit); err != nil {
		return rows, err
	}
	if rows.ccct, err = reader.RecentCCCT(jsonRecentLimit); err != nil {
		return rows, err
	}
	if rows.ica, err = reader.RecentICAPeaks(jsonRecentLimit); err != nil {
		return rows, err
	}
	if rows.discharge, err = reader.RecentDischarge(jsonRecentLimit); err != nil {
		return rows, err
	}
	if rows.samplesN, err = reader.CountSamples(); err != nil {
		return rows, err
	}
	rows.sessionsN, err = reader.CountSessions()
	return rows, err
}

func (a *app) renderOverviewJSON(now time.Time) ([]byte, error) {
	d := a.basics()
	full, _ := a.readIntNode("charge_full")
	var data statsSnapshot
	var rows overviewRows
	var live *liveInfo
	err := a.st.withTx(func(tx *sql.Tx) error {
		var err error
		data, err = a.readStatsSnapshot(tx, d, full, now.Unix())
		if err != nil {
			return err
		}
		rows, err = readOverviewRows(storeReader{tx})
		if err != nil {
			return err
		}
		live = a.buildLiveInfoFor(batteryProfileTx{tx}, now.Unix())
		return nil
	})
	if err != nil {
		return nil, err
	}
	a.finishStatsSnapshot(&data, d, full)
	data.snap.SessionsN = rows.sessionsN
	data.snap.Device.Model = productModel()
	return RenderJSON(channel, d, data.snap, data.recent,
		convSessions(rows.sessions), convRestPoints(rows.rest), convCCCT(rows.ccct),
		convICAPeaks(rows.ica), convDischarges(rows.discharge), live,
		a.daemonStatus(now.Unix()), rows.samplesN, now)
}

type statsSnapshot struct {
	snap   Snapshot
	recent []TsVal
	daily  []TsVal
}

func (a *app) stats() (Design, Snapshot, error) {
	d := a.basics()
	full, _ := a.readIntNode("charge_full")
	now := time.Now().Unix()
	var data statsSnapshot
	err := a.st.withTx(func(tx *sql.Tx) error {
		var err error
		data, err = a.readStatsSnapshot(tx, d, full, now)
		return err
	})
	if err != nil {
		return d, data.snap, err
	}
	a.finishStatsSnapshot(&data, d, full)
	return d, data.snap, nil
}

func (a *app) readStatsSnapshot(tx *sql.Tx, d Design, full, now int64) (statsSnapshot, error) {
	state := batteryProfileTx{tx}
	reader := storeReader{tx}
	data := statsSnapshot{snap: Snapshot{
		Version:    a.version,
		CycleEquiv: cycleEquiv(kvInt(state, kvChargedTotal), a.designUAh),
		DupRepair:  readDupRepairInfo(state),
	}}
	if err := a.readHealthSnapshot(tx, d, &data.snap, full, now); err != nil {
		return data, fmt.Errorf("读取容量证据失败：%w", err)
	}
	since, err := readNonnegativeKVInt(tx, kvBatteryGenTs)
	if err != nil {
		return data, err
	}
	mos, err := reader.RecentResistanceSince(since, resDisplayN)
	if err != nil {
		return data, fmt.Errorf("读取内阻样本失败：%w", err)
	}
	data.snap.RMoh = medianMoh(mos)
	data.recent, err = reader.RecentEstimatesSince(since, jsonEstimateLimit)
	if err != nil {
		return data, err
	}
	data.daily, err = readDailyTrendPoints(reader, since)
	if err != nil {
		return data, fmt.Errorf("读取长期容量档案失败：%w", err)
	}
	return data, nil
}

func (a *app) finishStatsSnapshot(data *statsSnapshot, d Design, full int64) {
	snap := &data.snap
	snap.Device = a.deviceInfo(full, d, snap.Calib)
	if raw, err := a.readIntNode("temp"); err == nil {
		temp := NormTempC(raw)
		snap.TempC = &temp
	}
	applyCapacityTrend(snap, data.daily, data.recent)
}

func applyCapacityTrend(snap *Snapshot, trendPts, recentDesc []TsVal) {
	recent := append([]TsVal(nil), recentDesc...)
	reverseInPlace(recent)
	tr, trendOK := FitTrend(trendPts)
	if len(trendPts) < trendMinPts || tr.State == TrendInsufficient {
		tr, trendOK = FitTrend(recent)
	}
	if len(trendPts) > 0 || len(recent) > 0 {
		snap.TrendState = string(tr.State)
		if tr.State == TrendInsufficient {
			span := tr.SpanDay
			snap.TrendSpanDay = &span
		}
		if trendOK {
			// FitTrend 斜率与 estimates/daily 同单位（µAh/周），换算为 mAh/周
			v := tr.MahPerWeek / 1000
			snap.TrendMahPerWeek = &v
			// 趋势线投影到概览图表的时间轴（recent 首/末点），与图表共用
			// 同一时间窗；日级趋势窗口更长时按长斜率外推，虚线不再与文字
			// 显示的每周衰减量矛盾。
			if len(recent) > 0 {
				from := int64(tr.ValueAt(recent[0].TS)) / 1000
				to := int64(tr.ValueAt(recent[len(recent)-1].TS)) / 1000
				snap.TrendFromMah, snap.TrendToMah = &from, &to
			}
		}
	}
}

func (a *app) readHealthSnapshot(tx *sql.Tx, d Design, snap *Snapshot, fullUAh, now int64) error {
	state := batteryProfileTx{tx}
	mid := impliedFreshnessFor(state, kvMidImpliedUAh, kvMidImpliedTs, now)
	discharge := impliedFreshnessFor(state, kvDisImpliedUAh, kvDisImpliedTs, now)
	sigma := 0.0
	if channel == "ml" {
		snap.SigmaMah = sigmaMahFor(state)
		if snap.SigmaMah != nil {
			sigma = *snap.SigmaMah
		}
	}
	snap.Quality = AssessQuality(QualityInput{
		EmaUAh:     kvInt(state, kvKeyEmaUAh),
		MidUAh:     mid.ValueUAh,
		DisUAh:     discharge.ValueUAh,
		FullUAh:    fullUAh,
		MidStale:   mid.Stale,
		DisStale:   discharge.Stale,
		Calibrated: anchorScaleUA(fullUAh) != 0 || parseCurrentScale(kvText(state, kvCurrentScale)) > 0,
		Samples:    kvInt(state, kvKeySamples),
		SigmaMah:   sigma,
	})
	snap.Calib = a.calibInfoFor(state, fullUAh)
	return loadCapacityEvidence(tx, d, snap, now)
}

// dailyTrendPoints 把永久保留的日级容量档案转成趋势拟合点（µAh，旧→新）。
// daily 每个本地日最多一行，日间依赖仍由趋势检验修正。
// 只取当前电池档案起点之后的行：换电池后的趋势不能带旧电池的衰减。
func (a *app) dailyTrendPoints() []TsVal {
	pts, _ := readDailyTrendPoints(a.st.storeReader, batteryGenStart(a.st))
	return pts
}

// 超过 historyArchiveLimit 点时先降采样：Theil–Sen 斜率数组为 O(n²) 内存，
// 长期设备把 4000 个日点直接交给 FitTrend 会占用数十 MB 并拖慢每次 json。
func readDailyTrendPoints(reader storeReader, genStart int64) ([]TsVal, error) {
	rows, err := reader.DailyEstimates(archiveQueryLimit)
	if err != nil {
		return nil, err
	}
	kept := make([]DailyRow, 0, len(rows))
	for _, r := range rows {
		if r.UAh > 0 && r.TS >= genStart {
			kept = append(kept, r)
		}
	}
	kept = downsampleDaily(kept, historyArchiveLimit)
	pts := make([]TsVal, 0, len(kept))
	for _, r := range kept {
		pts = append(pts, TsVal{TS: r.TS, V: r.UAh})
	}
	return pts, nil
}
