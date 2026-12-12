package main

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func TestHistoryArchiveKeepsLatestOutsideAggregation(t *testing.T) {
	s := openTestStore(t, filepath.Join(t.TempDir(), "battery.db"))
	defer s.Close()
	base := localTestBase(t)
	lastTS := base + 120*86400
	for day := 0; day < 121; day++ {
		uah := int64(5_000_000)
		if day == 120 {
			uah = 4_000_000
		}
		if err := s.InsertEstimate(base+int64(day)*86400, uah); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Unix(lastTS+1, 0)
	opt := historyOptions{Days: 90, CurrentBattery: true}
	doc, err := buildHistoryDoc(s, opt, now)
	if err != nil {
		t.Fatal(err)
	}
	tr := doc.Trends
	want := archiveEntry{TS: lastTS, Mah: 4000}
	if tr.ArchiveLatest == nil || *tr.ArchiveLatest != want {
		t.Fatalf("原始最新档案 = %+v，期望 %+v", tr.ArchiveLatest, want)
	}
	if len(tr.Archive) != 120 {
		t.Fatalf("图表点数 %d，期望 120", len(tr.Archive))
	}
	if got := tr.Archive[119]; got != (archiveEntry{TS: lastTS, Mah: 4500, AverageDays: 2}) {
		t.Fatalf("聚合末点 = %+v", got)
	}
	if _, err := s.NewBatteryProfile(lastTS + 1); err != nil {
		t.Fatal(err)
	}
	doc, err = buildHistoryDoc(s, opt, now)
	if err != nil || doc.Trends.ArchiveLatest != nil || len(doc.Trends.Archive) != 0 {
		t.Fatalf("换档后不应沿用旧档案：%+v，%v", doc, err)
	}
}

func TestParseHistoryArgs(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		want    historyOptions
		wantErr bool
	}{
		{"默认", nil, historyOptions{Days: 90, Limit: 20, Type: "all"}, false},
		{"完整参数", []string{"--days", "30", "--limit", "50", "--before", "123", "--type", "charge"},
			historyOptions{Days: 30, Limit: 50, Before: 123, Type: "charge"}, false},
		{"等号参数", []string{"--days=7", "--type=discharge"}, historyOptions{Days: 7, Limit: 20, Type: "discharge"}, false},
		{"天数越界", []string{"--days", "91"}, historyOptions{}, true},
		{"limit 越界", []string{"--limit", "51"}, historyOptions{}, true},
		{"before 负数", []string{"--before", "-1"}, historyOptions{}, true},
		{"非法类型", []string{"--type", "rest"}, historyOptions{}, true},
		{"缺值", []string{"--days"}, historyOptions{}, true},
		{"追加分页", []string{"--view", "page", "--before", "123", "--since", "100"},
			historyOptions{Days: 90, Limit: 20, Type: "all", View: historyViewPage, Before: 123, Since: 100}, false},
		{"分页缺游标", []string{"--view", "page"}, historyOptions{}, true},
		{"趋势传入分页起点", []string{"--view", "trends", "--since", "100"}, historyOptions{}, true},
		{"未知参数", []string{"--foo", "1"}, historyOptions{}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseHistoryArgs(tc.args)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("期望错误，实际 %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseHistoryArgs: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %+v want %+v", got, tc.want)
			}
		})
	}
}

// 摘要聚合下推到 SQL：计数/充入/时长/最新最旧时间戳与旧 Go 汇总口径一致。
func TestHistoryStats(t *testing.T) {
	s := openTestStore(t, t.TempDir()+"/battery.db")
	defer func() { _ = s.Close() }()

	mustSession := func(start, end int64, cc, ua int64, valid bool) {
		t.Helper()
		if _, err := s.InsertSession(Session{StartTs: start, EndTs: end, CounterUAh: cc, AccUAs: ua, Valid: valid}); err != nil {
			t.Fatalf("InsertSession: %v", err)
		}
	}
	mustSession(1000, 4600, 900_000, 0, true)       // 电量计口径 900000µAh
	mustSession(2000, 3800, 0, 3_600_000_000, true) // 积分回退 1_000_000µAh
	mustSession(0, 9999, 123, 9_999_999, false)     // 无效会话只计数
	if err := s.InsertDischarge(DischargeRow{TS: 5000, Secs: 60, UAh: 1_000_000}); err != nil {
		t.Fatal(err)
	}
	for _, ts := range []int64{1000, 2000} {
		if err := s.InsertSample(ts, 100_000, 3_800_000, 50, 0); err != nil {
			t.Fatal(err)
		}
	}

	stats, err := (storeReader{s.db}).HistoryStats(0, 10_000)
	if err != nil {
		t.Fatalf("HistoryStats: %v", err)
	}
	if stats.Sessions != 3 || stats.ValidSessions != 2 || stats.Discharges != 1 || stats.Samples != 2 {
		t.Fatalf("计数 = %+v", stats)
	}
	if stats.ChargeUAh != 1_900_000 || stats.SecsSum != 5400 {
		t.Fatalf("充入/时长 = (%d,%d), want (1900000,5400)", stats.ChargeUAh, stats.SecsSum)
	}
	if stats.NewestTs != 9999 || stats.OldestTs != 3800 {
		t.Fatalf("时间戳范围 = (%d,%d), want (9999,3800)", stats.NewestTs, stats.OldestTs)
	}
}

// 分页边界下推：类型筛选、--before 游标与 LIMIT 都由 SQL 完成。
func TestHistoryEventBoundaries(t *testing.T) {
	s := openTestStore(t, t.TempDir()+"/battery.db")
	defer func() { _ = s.Close() }()
	queries := storeReader{s.db}
	mustSession := func(end int64) {
		t.Helper()
		if _, err := s.InsertSession(Session{StartTs: end - 100, EndTs: end, Valid: true}); err != nil {
			t.Fatal(err)
		}
	}
	mustSession(100)
	mustSession(90)
	for _, ts := range []int64{90, 80} {
		if err := s.InsertDischarge(DischargeRow{TS: ts, Secs: 60, UAh: 1}); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct {
		name   string
		before int64
		typ    string
		limit  int
		want   []HistoryBoundary
	}{
		{"all 前两条", 0, "all", 2, []HistoryBoundary{{"charge", 100}, {"charge", 90}}},
		{"all 游标严格小于", 90, "all", 10, []HistoryBoundary{{"discharge", 80}}},
		{"仅放电", 0, "discharge", 10, []HistoryBoundary{{"discharge", 90}, {"discharge", 80}}},
		{"仅充电", 0, "charge", 10, []HistoryBoundary{{"charge", 100}, {"charge", 90}}},
	}
	for _, tc := range cases {
		got, err := queries.HistoryEventBoundaries(0, tc.before, tc.typ, tc.limit)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if len(got) != len(tc.want) {
			t.Fatalf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("%s: got %+v, want %+v", tc.name, got, tc.want)
			}
		}
	}
	if more, err := queries.HistoryEventBefore(0, 90, "all"); err != nil || !more {
		t.Fatalf("90 之前应有事件, got (%v,%v)", more, err)
	}
	if more, err := queries.HistoryEventBefore(0, 80, "all"); err != nil || more {
		t.Fatalf("80 之前不应有事件, got (%v,%v)", more, err)
	}
	if more, err := queries.HistoryEventBefore(0, 100, "discharge"); err != nil || !more {
		t.Fatalf("放电的事件应早于 100, got (%v,%v)", more, err)
	}
}

// 同秒事件全部并入本页，下一页从严格更小的游标开始（SQL 分页语义）。
func TestBuildHistoryDocSameSecondPagination(t *testing.T) {
	s := openTestStore(t, t.TempDir()+"/battery.db")
	defer func() { _ = s.Close() }()
	now := time.Unix(1_800_000_000, 0)
	inRange := now.Unix() - 3600
	for i := 0; i < 2; i++ {
		if _, err := s.InsertSession(Session{
			StartTs: inRange - int64(600*(i+1)), EndTs: inRange,
			StartCap: 20, EndCap: 80, AccUAs: 2_160_000_000, Valid: true,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.InsertDischarge(DischargeRow{TS: inRange, Secs: 60, UAh: 1_000_000, StartCap: 80, EndCap: 70}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InsertSession(Session{
		StartTs: inRange - 7200, EndTs: inRange - 1000, StartCap: 10, EndCap: 20, AccUAs: 360_000_000, Valid: true,
	}); err != nil {
		t.Fatal(err)
	}

	doc, err := buildHistoryDoc(s, historyOptions{Days: 30, Limit: 1, Type: "all"}, now)
	if err != nil {
		t.Fatalf("buildHistoryDoc: %v", err)
	}
	if len(doc.Events) != 3 {
		t.Fatalf("同秒 3 个事件应全部进第一页, got %d: %+v", len(doc.Events), doc.Events)
	}
	for _, ev := range doc.Events {
		if ev.TS != inRange {
			t.Fatalf("第一页不应包含更早事件: %+v", ev)
		}
	}
	if !doc.HasMore || doc.NextBefore != inRange {
		t.Fatalf("has_more/next_before = %v/%d, want true/%d", doc.HasMore, doc.NextBefore, inRange)
	}

	next, err := buildHistoryDoc(s, historyOptions{Days: 30, Limit: 20, Before: doc.NextBefore, Type: "all"}, now)
	if err != nil {
		t.Fatalf("buildHistoryDoc(next): %v", err)
	}
	if len(next.Events) != 1 || next.Events[0].TS != inRange-1000 || next.HasMore {
		t.Fatalf("下一页 = %+v has_more=%v", next.Events, next.HasMore)
	}
}

func TestHistoryDocUsesOneSnapshotAcrossConcurrentSettlement(t *testing.T) {
	st := openTestStore(t, filepath.Join(t.TempDir(), "battery.db"))
	t.Cleanup(func() { _ = st.Close() })
	now := time.Unix(1_800_000_000, 0).UTC()
	if err := st.withTx(func(tx *sql.Tx) error {
		queries := storeReader{tx}
		if _, err := queries.HistoryStats(0, now.Unix()); err != nil {
			return err
		}
		if err := st.withChargeSettlement(0, "concurrent", func(writer *chargeSettlement) error {
			if err := writer.insertSession(Session{StartTs: now.Unix() - 60, EndTs: now.Unix(), Valid: true}); err != nil {
				return err
			}
			return writer.insertEstimate(now.Unix(), 4_000_000, estimateIntegral)
		}); err != nil {
			return err
		}
		doc, err := readHistoryDoc(tx, historyOptions{Days: 7, Limit: 20, Type: "all"}, now)
		if err != nil {
			return err
		}
		if doc.Summary.Sessions != 0 || len(doc.Events) != 0 || len(doc.Trends.Estimates) != 0 {
			t.Fatalf("查询途中提交的估算不应混入读快照：%+v", doc)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	fresh, err := buildHistoryDoc(st, historyOptions{Days: 7, Limit: 20, Type: "all"}, now)
	if err != nil || fresh.Summary.Sessions != 1 || len(fresh.Events) != 1 || len(fresh.Trends.Estimates) != 1 {
		t.Fatalf("新请求应读取已提交的全部结果：%+v，%v", fresh, err)
	}
}

func TestHistoryPageReusesFirstWindowWithoutSummaryOrTrends(t *testing.T) {
	s := openTestStore(t, filepath.Join(t.TempDir(), "battery.db"))
	t.Cleanup(func() { _ = s.Close() })
	now := time.Unix(1_800_000_000, 0).UTC()
	since := now.AddDate(0, 0, -7).Unix()
	for _, end := range []int64{now.Unix(), since + 1, now.Unix() + 1} {
		if _, err := s.InsertSession(Session{StartTs: end - 60, EndTs: end, Valid: true}); err != nil {
			t.Fatal(err)
		}
	}
	opt := historyOptions{Days: 7, Limit: 1, Type: "all", View: historyViewRecords}
	first, err := buildHistoryDoc(s, opt, now)
	if err != nil {
		t.Fatal(err)
	}
	if first.Summary.Sessions != 2 || first.Summary.Since != since || first.Trends != nil ||
		first.NextBefore != now.Unix() || len(first.Events) != 1 || first.Events[0].TS != now.Unix() {
		t.Fatalf("首屏查询范围不正确：%+v", first)
	}
	trendDoc, err := buildHistoryDoc(s, historyOptions{Days: 7, Type: "all", View: historyViewTrends}, now)
	if err != nil || len(trendDoc.Events) != 0 || trendDoc.Trends == nil || len(trendDoc.Trends.Sessions) != 2 || trendDoc.HasMore {
		t.Fatalf("趋势响应应不包含事件分页：%+v，%v", trendDoc, err)
	}
	mustExec(t, s, `DROP TABLE samples`)
	mustExec(t, s, `DROP TABLE daily`)
	opt.View, opt.Before, opt.Since = historyViewPage, first.NextBefore, first.Summary.Since
	for _, nextNow := range []time.Time{now.AddDate(0, 0, 1), time.Unix(since-1, 0)} {
		page, err := buildHistoryDoc(s, opt, nextNow)
		if err != nil {
			t.Fatal(err)
		}
		if page.Summary != nil || page.Trends != nil || page.HasMore || len(page.Events) != 1 || page.Events[0].TS != since+1 {
			t.Fatalf("加载更早应沿用首屏时间范围，只返回事件及游标：%+v", page)
		}
	}
}

func TestBuildHistoryDocSummaryFilterAndTrends(t *testing.T) {
	s := openTestStore(t, t.TempDir()+"/battery.db")
	defer func() { _ = s.Close() }()

	now := time.Unix(1_800_000_000, 0)
	day := int64(24 * 3600)
	inRange := now.Unix() - day
	older := now.Unix() - 40*day

	mustInsertSession := func(end int64, valid bool, reason string) {
		t.Helper()
		if _, err := s.InsertSession(Session{
			StartTs: end - 3600, EndTs: end, StartCap: 20, EndCap: 80,
			AccUAs: 2_160_000_000, TempAvg: 30, CRate: 0.5, Valid: valid, InvalidReason: reason,
		}); err != nil {
			t.Fatalf("InsertSession: %v", err)
		}
	}
	mustInsertSession(inRange, true, "")
	mustInsertSession(inRange-3600, false, "delta_lt_20")
	mustInsertSession(older, true, "") // 超出 30 天范围

	if err := s.InsertDischarge(DischargeRow{
		TS: inRange - 1800, Secs: 5400, UAh: 2_100_000,
		StartCap: 80, EndCap: 58,
	}); err != nil {
		t.Fatalf("InsertDischarge: %v", err)
	}
	if err := s.InsertRestPoint(inRange-7200, 3_890_000, 55); err != nil {
		t.Fatalf("InsertRestPoint: %v", err)
	}
	if err := s.InsertCCCT(inRange-7200, 4_200_000, 4_300_000, 820); err != nil {
		t.Fatalf("InsertCCCT: %v", err)
	}
	if err := s.InsertICAPeak(inRange-7200, 4_200_000, 1.12); err != nil {
		t.Fatalf("InsertICAPeak: %v", err)
	}
	if err := s.InsertEstimate(inRange-600, 4_400_000); err != nil { // µAh
		t.Fatalf("InsertEstimate: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := s.InsertSample(inRange-int64(i*60), 100_000, 3_800_000, 50, 0); err != nil {
			t.Fatalf("InsertSample: %v", err)
		}
	}

	doc, err := buildHistoryDoc(s, historyOptions{Days: 30, Limit: 20, Type: "all"}, now)
	if err != nil {
		t.Fatalf("buildHistoryDoc: %v", err)
	}
	if doc.Summary.Sessions != 2 || doc.Summary.ValidSessions != 1 || doc.Summary.Discharges != 1 {
		t.Fatalf("summary=%+v", doc.Summary)
	}
	if doc.Summary.Samples != 2 {
		t.Fatalf("samples=%d，期望 2", doc.Summary.Samples)
	}
	if len(doc.Events) != 3 {
		t.Fatalf("events=%d，期望 3", len(doc.Events))
	}
	if doc.Events[0].TS < doc.Events[1].TS || doc.Events[1].TS < doc.Events[2].TS {
		t.Fatalf("events 不是时间倒序: %+v", doc.Events)
	}
	if len(doc.Trends.Sessions) != 2 {
		t.Fatalf("trend sessions=%d，期望 2（范围外应排除）", len(doc.Trends.Sessions))
	}
	if doc.Trends.Sessions[0].EndTs > doc.Trends.Sessions[1].EndTs {
		t.Fatalf("趋势会话应升序: %+v", doc.Trends.Sessions)
	}
	if len(doc.Trends.Estimates) != 1 || doc.Trends.Estimates[0].Mah != 4400 {
		t.Fatalf("estimates=%+v，期望 4400 mAh", doc.Trends.Estimates)
	}
	// 长期档案不受范围筛选影响（来自永久保留的 daily 表）。
	if len(doc.Trends.Archive) != 1 || doc.Trends.Archive[0].Mah != 4400 {
		t.Fatalf("archive=%+v，期望 4400 mAh", doc.Trends.Archive)
	}
	// 摘要的充入统计只计有效会话：积分 600000µAh、时长 1 小时。
	if doc.Summary.ChargeMah != 600 || doc.Summary.AvgMah != 600 || doc.Summary.AvgSecs != 3600 {
		t.Fatalf("充入摘要=%+v，期望 600/600/3600", doc.Summary)
	}
	if len(doc.Trends.RestPoints) != 1 || len(doc.Trends.Ccct) != 1 || len(doc.Trends.IcaPeaks) != 1 {
		t.Fatalf("趋势点数不对: rest=%d ccct=%d ica=%d",
			len(doc.Trends.RestPoints), len(doc.Trends.Ccct), len(doc.Trends.IcaPeaks))
	}

	// 类型筛选只影响事件，不影响 summary/trends。
	chargeDoc, err := buildHistoryDoc(s, historyOptions{Days: 30, Limit: 20, Type: "charge"}, now)
	if err != nil {
		t.Fatalf("buildHistoryDoc(charge): %v", err)
	}
	if len(chargeDoc.Events) != 2 || chargeDoc.Events[0].Kind != "charge" {
		t.Fatalf("charge events=%+v", chargeDoc.Events)
	}
	if chargeDoc.Summary.Discharges != 1 {
		t.Fatalf("summary 不应受类型筛选影响: %+v", chargeDoc.Summary)
	}

	// 分页：limit=1 时 next_before 指向下一页起点，且没有重复。
	page1, err := buildHistoryDoc(s, historyOptions{Days: 30, Limit: 1, Type: "all"}, now)
	if err != nil {
		t.Fatalf("buildHistoryDoc(page1): %v", err)
	}
	if !page1.HasMore || page1.NextBefore == 0 || len(page1.Events) != 1 {
		t.Fatalf("page1=%+v", page1)
	}
	page2, err := buildHistoryDoc(s, historyOptions{Days: 30, Limit: 1, Type: "all", Before: page1.NextBefore}, now)
	if err != nil {
		t.Fatalf("buildHistoryDoc(page2): %v", err)
	}
	if len(page2.Events) != 1 || page2.Events[0].TS >= page1.Events[0].TS {
		t.Fatalf("page2=%+v page1=%+v", page2.Events, page1.Events)
	}
}
