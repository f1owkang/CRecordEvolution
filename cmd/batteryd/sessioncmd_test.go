package main

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestParseSessionArgs(t *testing.T) {
	if ts, kind, id, err := parseSessionArgs([]string{"1800000000"}); err != nil || ts != 1_800_000_000 || kind != "" || id != 0 {
		t.Fatalf("parseSessionArgs = (%d,%v)", ts, err)
	}
	if _, kind, id, err := parseSessionArgs([]string{"1800000000", "discharge"}); err != nil || kind != "discharge" || id != 0 {
		t.Fatalf("parseSessionArgs discharge = (%q,%v)", kind, err)
	}
	if ts, kind, id, err := parseSessionArgs([]string{"1800000000", "charge", "9007199254740993"}); err != nil || ts != 1_800_000_000 || kind != "charge" || id != 9_007_199_254_740_993 {
		t.Fatalf("无法解析记录标识：(%d,%q,%d,%v)", ts, kind, id, err)
	}
	for _, args := range [][]string{nil, {"abc"}, {"0"}, {"-1"}, {"1", "2"}, {"1", "discharge", "2"}, {"1", "charge", "0"}} {
		if _, _, _, err := parseSessionArgs(args); err == nil {
			t.Fatalf("非法参数 %v 应报错", args)
		}
	}
}

func TestSessionDetailSelectsEachSameSecondCharge(t *testing.T) {
	s := openTestStore(t, filepath.Join(t.TempDir(), "session.db"))
	t.Cleanup(func() { _ = s.Close() })
	const end = int64(1_800_000_000)
	starts := map[int64]int64{}
	for _, start := range []int64{end - 3600, end - 1800} {
		id, err := s.InsertSession(Session{StartTs: start, EndTs: end, StartCap: 10, EndCap: 50})
		if err != nil {
			t.Fatal(err)
		}
		starts[id] = start
	}
	page, err := buildHistoryDoc(s, historyOptions{Days: 7, Limit: 1, Type: "charge"}, time.Unix(end+1, 0))
	if err != nil || len(page.Events) != 2 {
		t.Fatalf("同秒会话应一起返回：%+v, %v", page, err)
	}
	for _, event := range page.Events {
		id := event.Charge.ID
		doc, err := buildSessionDetailWithSampleLimit(s, event.TS, "charge", id, sessionSampleLimit)
		if err != nil || doc.Charge.ID != id || doc.Charge.StartTs != starts[id] {
			t.Fatalf("会话 #%d 详情错误：%+v, %v", id, doc, err)
		}
		if _, err := buildSessionDetailWithSampleLimit(s, event.TS-1, "charge", id, sessionSampleLimit); err == nil {
			t.Fatalf("会话 #%d 不应匹配错误的结束时刻", id)
		}
	}
	legacy, err := buildSessionDetail(s, end, "charge")
	if err != nil || legacy.Charge.StartTs != end-1800 {
		t.Fatalf("旧调用应读取最新写入的同秒会话：%+v, %v", legacy, err)
	}
}

func TestSessionDetailReadSnapshotDuringSampleBackfill(t *testing.T) {
	st := openTestStore(t, filepath.Join(t.TempDir(), "battery.db"))
	t.Cleanup(func() { _ = st.Close() })
	const end = int64(1_800_000_000)
	id, err := st.InsertSession(Session{StartTs: end - 60, EndTs: end, Valid: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.InsertSample(end, 2_000, 4_000_000, 80, 0); err != nil {
		t.Fatal(err)
	}
	if err := st.withTx(func(tx *sql.Tx) error {
		reader := storeReader{tx}
		if _, err := reader.LookupChargeSession(end, id); err != nil {
			return err
		}
		if _, err := st.ScaleSamplesUAInRange(end-60, end, 1000); err != nil {
			return err
		}
		doc, err := readSessionDetail(reader, end, "charge", id, sessionSampleLimit)
		if err != nil {
			return err
		}
		if len(doc.Samples) != 1 || doc.Samples[0].UA == nil || *doc.Samples[0].UA != 2_000 {
			t.Fatalf("读取详情途中提交的回填不应改变快照：%+v", doc.Samples)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	doc, err := buildSessionDetailWithSampleLimit(st, end, "charge", id, sessionSampleLimit)
	if err != nil || len(doc.Samples) != 1 || doc.Samples[0].UA == nil || *doc.Samples[0].UA != 2_000_000 {
		t.Fatalf("新详情请求应读到已提交的刻度回填：%+v，%v", doc, err)
	}
}

// 会话详情：充电记录 + 时段采样 + 采信/拒绝原因；放电记录同样可查。
func TestBuildSessionDetail(t *testing.T) {
	s := openTestStore(t, filepath.Join(t.TempDir(), "session.db"))
	defer func() { _ = s.Close() }()

	const end = int64(1_800_000_000)
	if _, err := s.InsertSession(Session{
		StartTs: end - 3600, EndTs: end, StartCap: 20, EndCap: 80,
		AccUAs: 2_160_000_000, CounterUAh: 3_000_000, TempAvg: 31, Valid: true,
	}); err != nil {
		t.Fatal(err)
	}
	for _, ts := range []int64{end - 3600, end - 1800, end} {
		if err := s.InsertSampleFull(SampleRow{
			TS: ts, UA: 2_400_000, UV: 4_100_000, Cap: 50, CounterUAh: 3_000_000, TempC: 31, Screen: screenOn,
		}); err != nil {
			t.Fatal(err)
		}
	}
	doc, err := buildSessionDetail(s, end, "")
	if err != nil {
		t.Fatalf("buildSessionDetail: %v", err)
	}
	if doc.Charge == nil || doc.Discharge != nil || doc.Reason != "valid" {
		t.Fatalf("充电详情不符: %+v", doc)
	}
	if len(doc.Samples) != 3 || doc.Samples[0].UA == nil || *doc.Samples[0].UA != 2_400_000 || doc.Samples[0].UV != 4_100_000 ||
		doc.Samples[0].TempC != 31 || doc.Samples[0].Screen != "on" {
		t.Fatalf("采样曲线不符: %+v", doc.Samples)
	}

	// 无效会话带拒绝原因。
	const badEnd = end + 7200
	if _, err := s.InsertSession(Session{
		StartTs: badEnd - 600, EndTs: badEnd, StartCap: 10, EndCap: 20,
		Valid: false, InvalidReason: "delta_lt_20",
	}); err != nil {
		t.Fatal(err)
	}
	bad, err := buildSessionDetail(s, badEnd, "")
	if err != nil || bad.Reason != "delta_lt_20" {
		t.Fatalf("无效会话详情 = %+v, err=%v", bad, err)
	}

	// 只有放电记录时也能查，时间范围由 secs 反推。
	const disEnd = end + 100
	if err := s.InsertDischarge(DischargeRow{
		TS: disEnd, Secs: 100, UAh: 1_000_000, StartCap: 80, EndCap: 70,
	}); err != nil {
		t.Fatal(err)
	}
	disDoc, err := buildSessionDetail(s, disEnd, "")
	if err != nil {
		t.Fatalf("buildSessionDetail(discharge): %v", err)
	}
	if disDoc.Discharge == nil || disDoc.Charge != nil || disDoc.Reason != "valid" {
		t.Fatalf("放电详情不符: %+v", disDoc)
	}
	if _, err := buildSessionDetail(s, end+999999, ""); err == nil {
		t.Fatal("不存在的会话应报错")
	}
	if err := s.InsertDischarge(DischargeRow{TS: end, Secs: 1800, UAh: 500_000}); err != nil {
		t.Fatal(err)
	}
	collision, err := buildSessionDetail(s, end, "discharge")
	if err != nil || collision.Discharge == nil || collision.Charge != nil || len(collision.Samples) != 2 {
		t.Fatalf("同秒结束的放电详情 = %+v, err=%v", collision, err)
	}
	if _, err := buildSessionDetail(s, disEnd, "charge"); err == nil {
		t.Fatal("指定充电时不能退回同时间的放电记录")
	}
}

func TestSessionScreenSummaryUsesStoredSamples(t *testing.T) {
	s := openTestStore(t, filepath.Join(t.TempDir(), "session.db"))
	defer func() { _ = s.Close() }()

	const base = int64(1_800_000_000)
	const end = base + 4035
	if _, err := s.InsertSession(Session{StartTs: base - 15, EndTs: end}); err != nil {
		t.Fatal(err)
	}
	for _, sample := range []struct {
		offset, state, uv int64
	}{
		{0, screenOn, 4_000_000},
		{60, screenOff, 4_000_000},
		{120, screenOn, 4_000_000},
		{3720, screenOn, 4_000_000}, // 两端同为亮屏、8 W，中间整整一小时缺测。
		{3780, screenDoze, 4_000_000},
		{3840, screenUnknown, 4_000_000},
		{3900, screenOn, 4_000_000},
		{3960, screenOff, 0},
		{4020, screenOff, 4_000_000},
	} {
		if err := s.InsertSampleFull(SampleRow{
			TS: base + sample.offset, UA: 2_000_000, UV: sample.uv, Screen: sample.state,
		}); err != nil {
			t.Fatal(err)
		}
	}
	full, err := buildSessionDetail(s, end, "charge")
	if err != nil {
		t.Fatal(err)
	}
	thin, err := buildSessionDetailWithSampleLimit(s, end, "charge", 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(full.Samples) != 9 || len(thin.Samples) != 2 || !reflect.DeepEqual(full.ScreenSummary, thin.ScreenSummary) {
		t.Fatalf("图点上限改变了屏幕汇总：完整 %+v，抽稀 %+v", full.ScreenSummary, thin.ScreenSummary)
	}
	want := &sessionScreenSummary{
		StartTS: base - 15, EndTS: end,
		Runs: [][2]int64{
			{sessionScreenUncovered, 15}, {screenOn, 60}, {screenOff, 60},
			{sessionScreenUncovered, 3600}, {screenOn, 60}, {screenDoze, 60},
			{screenUnknown, 60}, {sessionScreenUncovered, 135},
		},
		Totals: [sessionScreenUncovered + 1]sessionScreenTotal{
			screenOn: {Secs: 120, EnergyUWh: 266667}, screenOff: {Secs: 60, EnergyUWh: 133333},
			screenDoze: {Secs: 60, EnergyUWh: 133333}, screenUnknown: {Secs: 60},
			sessionScreenUncovered: {Secs: 3750},
		},
	}
	if !reflect.DeepEqual(full.ScreenSummary, want) {
		t.Fatalf("一小时缺口不能计入亮屏 8 Wh：得到 %+v，期望 %+v", full.ScreenSummary, want)
	}
}

func TestSessionScreenCoverageBoundaries(t *testing.T) {
	const start = int64(1_800_000_000)
	for _, gap := range []int64{sessionChargeMaxGapSecs, sessionDischargeMaxGapSecs} {
		rows := []SampleRow{
			{TS: start, UA: -1_000_000, UV: 4_000_000, Screen: screenOff},
			{TS: start + gap, UA: -2_000_000, UV: 4_000_000, Screen: screenOff},
			{TS: start + 2*gap + 1, UA: -2_000_000, UV: 4_000_000, Screen: screenOff},
		}
		end := rows[2].TS
		got := summarizeSessionScreen(rows, start, end, gap)
		wantRuns := [][2]int64{{screenOff, gap}, {sessionScreenUncovered, gap + 1}}
		wantEnergyUWh := (6_000_000*gap + 1800) / 3600 // 4 W 和 8 W 两端均值为 6 W。
		if !slices.Equal(got.Runs, wantRuns) || got.Totals[screenOff].EnergyUWh != wantEnergyUWh {
			t.Fatalf("最大间距 %d 秒：得到 %+v", gap, got)
		}
		for _, flags := range []int64{sampleFlagSuppressed, sampleFlagCurrentMissing} {
			rows[1].Flags = flags
			if got := summarizeSessionScreen(rows, start, end, gap); !slices.Equal(got.Runs, [][2]int64{{sessionScreenUncovered, end - start}}) {
				t.Fatalf("采样 flags=%d 没有有效电池功率，应未覆盖：%+v", flags, got)
			}
		}
		for _, samples := range [][]SampleRow{nil, rows[:1]} {
			empty := summarizeSessionScreen(samples, start, end, gap)
			if !slices.Equal(empty.Runs, [][2]int64{{sessionScreenUncovered, end - start}}) {
				t.Fatalf("没有相邻样本时整段应未覆盖：%+v", empty)
			}
		}
	}
}

// 设备自检与估算解释字段进入 json 出口；采样点抽稀保留首末点。
func TestDeviceInfoAndEstimateExplanationJSON(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	scale := 1000.0
	snap := Snapshot{
		EstUAh:     intPtr(4_800_000),
		EstSource:  "counter",
		EstUpdated: now.Unix() - 120,
		Device: &DeviceInfo{
			Supply: "battery", CellsReport: 2, CellsPhysical: 2,
			CurrentUnit: "ma", CurrentScale: &scale, CounterUnit: "uah",
			DesignSource: "sysfs", Calibrated: true,
			Features: []DeviceFeature{{Key: "charge_session", OK: true}},
		},
	}
	b, err := RenderJSON("stable", Design{DesignMah: 5000, HasDesign: true}, snap,
		nil, nil, nil, nil, nil, nil, nil, nil, 0, now)
	if err != nil {
		t.Fatalf("RenderJSON: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["est_source"] != "counter" || doc["est_age_sec"] != float64(120) {
		t.Fatalf("估算解释字段不符: %v/%v", doc["est_source"], doc["est_age_sec"])
	}
	dev, ok := doc["device"].(map[string]any)
	if !ok || dev["supply"] != "battery" || dev["cells_report"] != float64(2) ||
		dev["counter_unit"] != "uah" || dev["design_source"] != "sysfs" {
		t.Fatalf("设备自检字段不符: %v", doc["device"])
	}
	if feats, ok := dev["features"].([]any); !ok || len(feats) != 1 {
		t.Fatalf("功能列表不符: %v", dev["features"])
	}

	rows := make([]SampleRow, 10)
	for i := range rows {
		rows[i].TS = int64(i)
	}
	got := sessionSamplePoints(rows, 4, sessionChargeMaxGapSecs, sessionChargeMaxGapSecs)
	if len(got) != 4 || got[0].TS != 0 || got[3].TS != 9 {
		t.Fatalf("抽稀应保留首末点: %+v", got)
	}
}
