package main

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

// 满电直供峰值电压跨重启保留：重启首拍不能把已回落的电压登记成新峰值。
func TestChargeSuppressedPeakSurvivesRestart(t *testing.T) {
	r := newPipeRig(t)
	r.put(100, 6_000_000, 4_400_000)
	r.step("Charging")
	before := kvInt(r.st, kvChargedTotal)
	r.put(100, 7_000_000, 4_310_000)
	r.step("Charging")
	if got := kvInt(r.st, kvChargedTotal); got != before {
		t.Fatalf("回落期假电流不应计入吞吐: %d → %d", before, got)
	}

	r.rebuildPipeline()
	if r.p.peakChargeUV != 4_400_000 {
		t.Fatalf("重启后峰值 = %d, want 4400000", r.p.peakChargeUV)
	}
	r.put(100, 7_000_000, 4_310_000)
	r.step("Charging")
	if got := kvInt(r.st, kvChargedTotal); got != before {
		t.Fatalf("重启后回落期假电流仍不应计入吞吐: %d → %d", before, got)
	}

	// 转入放电清零并落盘，下次插入重新建立峰值。
	r.put(100, 0, 4_000_000)
	r.step("Discharging")
	if got := kvInt(r.st, kvPeakChargeUV); got != 0 {
		t.Fatalf("转入放电后峰值应清零落盘, got %d", got)
	}
}

// 抑制解除后的边界：吞吐按真实 dt 计一次，会话积分不把上一拍假电流的平均值带进来。
func TestSuppressedBoundaryDoesNotLeakCharge(t *testing.T) {
	r := newPipeRig(t)
	r.put(99, 6_000_000, 4_400_000)
	r.step("Charging")
	accBefore := kvInt(r.st, kvSessAcc)
	totalBefore := kvInt(r.st, kvChargedTotal)

	r.put(100, 7_000_000, 4_310_000)
	r.step("Charging")
	if got := kvInt(r.st, kvSessAcc); got != accBefore {
		t.Fatalf("抑制拍不应积分: %d → %d", accBefore, got)
	}
	if got := kvInt(r.st, kvChargedTotal); got != totalBefore {
		t.Fatalf("抑制拍不应计入吞吐: %d → %d", totalBefore, got)
	}

	// 抑制解除首拍：只重建积分基线，吞吐按 3A×60s 计。
	r.put(100, 3_000_000, 4_400_000)
	r.step("Charging")
	if got := kvInt(r.st, kvSessAcc); got != accBefore {
		t.Fatalf("解除抑制首拍不应把假电流带入积分: %d → %d", accBefore, got)
	}
	if got, want := kvInt(r.st, kvChargedTotal), totalBefore+3_000_000*60; got != want {
		t.Fatalf("解除抑制首拍吞吐 = %d, want %d（只计真实 60s）", got, want)
	}

	// 下一拍恢复正常梯形积分：(3A+3A)×60s/2。
	r.put(100, 3_000_000, 4_400_000)
	r.step("Charging")
	if got, want := kvInt(r.st, kvSessAcc), accBefore+180_000_000; got != want {
		t.Fatalf("恢复后次拍积分 = %d, want %d", got, want)
	}
}

// 升级迁移必须覆盖 dis_implied_ua 与待结算放电 JSON：漏掉会让历史小 1000 倍。
func TestRepairCounterUnitsScalesDisChargeState(t *testing.T) {
	st := openTestStore(t, filepath.Join(t.TempDir(), "battery.db"))
	t.Cleanup(func() { _ = st.Close() })
	implied := int64(4000)
	pending := pendingDischarge{
		Row: DischargeRow{
			TS: 600, Secs: 60, UAh: 1200, StartCap: 80, EndCap: 70,
			Implied: &implied,
		},
		DesignUAh:  4_000_000,
		BatteryGen: 0,
	}
	data, err := json.Marshal(&pending)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.KVSetMany([][2]string{
		{kvDisImpliedUAh, "4000"},
		{kvDisImpliedTs, "500"},
		{kvDisPending, string(data)},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.RepairCounterUnits(1000, 1000); err != nil {
		t.Fatal(err)
	}
	if got := kvInt(st, kvDisImpliedUAh); got != 4_000_000 {
		t.Fatalf("dis_implied_ua = %d, want 4000000", got)
	}
	var raw string
	if err := st.db.QueryRow(`SELECT v FROM kv WHERE k = ?`, kvDisPending).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var got pendingDischarge
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	if got.Row.UAh != 1_200_000 {
		t.Fatalf("待结算放电 uah = %d, want 1200000", got.Row.UAh)
	}
	if got.Row.Implied == nil || *got.Row.Implied != 4_000_000 {
		t.Fatalf("待结算放电 implied = %v, want 4000000", got.Row.Implied)
	}
}

// 去重链式重复（A≈B、B≈C、A≉C）一趟清完；换档案后旧档案重复行不扣新档案充入。
func TestRepairDuplicateChainAndBatteryGeneration(t *testing.T) {
	st := openTestStore(t, filepath.Join(t.TempDir(), "battery.db"))
	t.Cleanup(func() { _ = st.Close() })
	mustExec(t, st, `INSERT INTO sessions(start_ts,end_ts,start_cap,end_cap,ua,valid,invalid_reason) VALUES
		(1000,2000,20,90,1000000,0,'delta_lt_20'),
		(1000,2010,20,91,2000000,0,'delta_lt_20'),
		(1000,2020,20,92,3000000,0,'delta_lt_20')`)

	const total = int64(10_000_000_000)
	if err := st.KVSet(kvChargedTotal, "10000000000"); err != nil {
		t.Fatal(err)
	}
	if err := st.KVSet(kvBatteryGenTs, "5000"); err != nil {
		t.Fatal(err)
	}
	res, err := st.RepairDuplicateRecords(1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	if res.Sessions != 2 {
		t.Fatalf("链式重复应一趟删 2 行, got %+v", res)
	}
	if got := kvInt(st, kvChargedTotal); got != total {
		t.Fatalf("建档后的新档案不应被旧档案重复行扣减: %d → %d", total, got)
	}
	if info := st.DupRepairInfo(); info == nil || info.ChargeMah != 0 {
		t.Fatalf("未扣减时 dup_repair.charge_mah 应为空, got %+v", info)
	}
	if n := countRows(t, st, "sessions"); n != 1 {
		t.Fatalf("应保留 1 行, got %d", n)
	}

	// 当前档案内的重复行仍应扣减被删行的充入。
	mustExec(t, st, `INSERT INTO sessions(start_ts,end_ts,start_cap,end_cap,ua,valid,invalid_reason) VALUES
		(6000,7000,20,40,3600000,0,'delta_lt_20'),
		(6000,7002,20,40,7200000,0,'delta_lt_20')`)
	res, err = st.RepairDuplicateRecords(1_000_300)
	if err != nil {
		t.Fatal(err)
	}
	if res.Sessions != 1 || res.ChargeUAs != 3_600_000 {
		t.Fatalf("当前档案重复清理 = %+v", res)
	}
	if got, want := kvInt(st, kvChargedTotal), total-3_600_000; got != want {
		t.Fatalf("当前档案重复行应扣回 1mAh: got %d want %d", got, want)
	}
}

// 设备自检的电量计单位判定必须用同拍显示电量，而非内核健康度；无法判定保持 unknown。
func TestDeviceInfoCounterUnitUsesDisplayedCapacity(t *testing.T) {
	fs := newTestSysFS(t)
	battery := filepath.Join(fs.Base, "battery")
	writeFile(t, filepath.Join(battery, "type"), "Battery\n")
	writeFile(t, filepath.Join(battery, "capacity"), "37\n")
	writeFile(t, filepath.Join(battery, "charge_counter"), "1874\n")
	writeFile(t, filepath.Join(battery, "charge_full"), "5226000\n")
	writeFile(t, filepath.Join(battery, "voltage_now"), "3900000\n")
	a := &app{fs: fs}
	calib := &CalibInfo{CounterNode: filepath.Join(battery, "charge_counter")}
	dev := a.deviceInfo(5_226_000, Design{Pct: 92, HasPct: true}, calib)
	if dev.CounterUnit != "mah" {
		t.Fatalf("counter_unit = %q, want mah（用显示电量 37%% 交叉校验）", dev.CounterUnit)
	}

	writeFile(t, filepath.Join(battery, "capacity"), "0\n")
	dev = a.deviceInfo(5_226_000, Design{Pct: 92, HasPct: true}, calib)
	if dev.CounterUnit != "unknown" {
		t.Fatalf("显示电量缺失时 counter_unit = %q, want unknown", dev.CounterUnit)
	}
}

// 中段校准窗口校验：越界窗口不 panic。
func TestMidImpliedRejectsInvalidWindow(t *testing.T) {
	for _, tc := range [][2]int{{-1, 90}, {30, 101}, {90, 30}, {30, 30}} {
		if _, ok := MidImplied(nil, tc[0], tc[1]); ok {
			t.Fatalf("MidImplied(lo=%d, hi=%d) 应拒绝非法窗口", tc[0], tc[1])
		}
	}
}

// 相邻平稳窗电流方向不同不能合并成伪恒流段。
func TestDetectCCSegsDoesNotMergeOppositeSigns(t *testing.T) {
	var rows []SampleRow
	ts := int64(1000)
	for i := 0; i < 10; i++ {
		rows = append(rows, SampleRow{TS: ts, UA: 500_000, UV: 4_200_000, Cap: 50})
		ts += 15
	}
	for i := 0; i < 10; i++ {
		rows = append(rows, SampleRow{TS: ts, UA: -500_000, UV: 3_900_000, Cap: 50})
		ts += 15
	}
	segs := DetectCCSegs(rows, 5)
	if len(segs) != 2 {
		t.Fatalf("正负电流段应分开, got %+v", segs)
	}
	if segs[0].MeanUA <= 0 || segs[1].MeanUA >= 0 {
		t.Fatalf("段电流符号不符: %+v", segs)
	}
}

// 结算类错误第三次失败后仍需等待 60s 再判死（5s/20s/60s 完整退避）。
func TestSettleRetryWaitsAllThreeBackoffs(t *testing.T) {
	se := &SettleError{Err: errStub{}}
	streak := 0
	for i := 1; i <= 3; i++ {
		var dead bool
		streak, dead = tickStrike(streak, se)
		if dead {
			t.Fatalf("第 %d 次失败不应判死（还要等待 %s）", i, settleRetryBackoff(i))
		}
	}
	if got := settleRetryBackoff(3); got != 60*time.Second {
		t.Fatalf("第三档退避 = %s, want 60s", got)
	}
	if _, dead := tickStrike(streak, se); !dead {
		t.Fatal("第 4 次失败应判死")
	}
}

// 会话列表读回温度区间：会话查询漏列会让历史记录的温度范围永远为空。
func TestRecentSessionsReadsTemperatureRange(t *testing.T) {
	st := openTestStore(t, filepath.Join(t.TempDir(), "battery.db"))
	defer func() { _ = st.Close() }()
	if _, err := st.InsertSession(Session{
		StartTs: 100, EndTs: 200, StartCap: 20, EndCap: 80,
		AccUAs: 2_160_000_000, TempMin: 24, TempMax: 37, TempAvg: 31, Valid: true,
	}); err != nil {
		t.Fatalf("InsertSession: %v", err)
	}
	rows, err := st.RecentSessions(1)
	if err != nil || len(rows) != 1 {
		t.Fatalf("RecentSessions = %d 条, err=%v", len(rows), err)
	}
	if rows[0].TempMin != 24 || rows[0].TempMax != 37 || rows[0].TempAvg != 31 {
		t.Fatalf("会话温度 = (%d,%d,%d), want (24,37,31)",
			rows[0].TempMin, rows[0].TempMax, rows[0].TempAvg)
	}
}

// 汇总充入电量先累计 µA·s 再统一折算：逐行整除会丢掉每条不足 1µAh 的余数。
func TestHistoryStatsKeepsIntegralRemainder(t *testing.T) {
	st := openTestStore(t, filepath.Join(t.TempDir(), "battery.db"))
	defer func() { _ = st.Close() }()
	for i, end := range []int64{200, 400} {
		if _, err := st.InsertSession(Session{
			StartTs: end - 100 - int64(i), EndTs: end, AccUAs: 3000, Valid: true,
		}); err != nil {
			t.Fatalf("InsertSession: %v", err)
		}
	}
	stats, err := (storeReader{st.db}).HistoryStats(0, 1000)
	if err != nil {
		t.Fatalf("HistoryStats: %v", err)
	}
	if stats.ChargeUAh != 1 {
		t.Fatalf("累计充入 = %dµAh, want 1（两条 3000µA·s 合计 6000µA·s）", stats.ChargeUAh)
	}
}

// 长期档案超过 120 点时先降采样再做趋势拟合，且保留换电池后的档案过滤。
func TestDailyTrendPointsDownsamplesAndFilters(t *testing.T) {
	st := openTestStore(t, filepath.Join(t.TempDir(), "battery.db"))
	defer func() { _ = st.Close() }()
	for i := 1; i <= 130; i++ {
		ts := int64(i) * 86400
		if _, err := st.db.Exec(`INSERT INTO daily(day, ts, uah, n) VALUES(?, ?, ?, 1)`,
			i, ts, 4_000_000+int64(i)); err != nil {
			t.Fatalf("insert daily: %v", err)
		}
	}
	pts, err := readDailyTrendPoints(storeReader{st.db}, 0)
	if err != nil {
		t.Fatalf("readDailyTrendPoints: %v", err)
	}
	if len(pts) != historyArchiveLimit {
		t.Fatalf("档案点数 = %d, want %d", len(pts), historyArchiveLimit)
	}
	if pts[len(pts)-1].TS != 130*86400 {
		t.Fatalf("末点时间 = %d, want %d", pts[len(pts)-1].TS, 130*86400)
	}

	filtered, err := readDailyTrendPoints(storeReader{st.db}, 100*86400)
	if err != nil {
		t.Fatalf("readDailyTrendPoints(filtered): %v", err)
	}
	if len(filtered) != 31 || filtered[0].TS != 100*86400 {
		t.Fatalf("档案过滤后 = %d 点, 首点 %d", len(filtered), filtered[0].TS)
	}
}
