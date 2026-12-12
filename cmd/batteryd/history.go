package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// history 子命令给 WebUI 历史页提供可分页、可按时间范围/类型筛选的数据。
// 与 json 子命令分开：json 仍只输出概览所需的最近 10 条，历史页不受其限制。
const (
	historyDefaultDays  = 90
	historyDefaultLimit = 20
	historyMaxLimit     = 50
	historyMaxDays      = 90
	historyTrendLimit   = 120
	historyViewRecords  = "records"
	historyViewTrends   = "trends"
	historyViewPage     = "page"
)

// historyOptions 为 history 子命令的解析后参数（范围/分页/类型筛选）。
type historyOptions struct {
	Days           int
	Limit          int
	Before         int64
	Since          int64
	View           string
	Type           string // all | charge | discharge
	CurrentBattery bool
}

// historyEvent 为历史页时间轴的一行：充电或放电会话二选一。
type historyEvent struct {
	Kind      string          `json:"kind"`
	TS        int64           `json:"ts"`
	Charge    *sessionEntry   `json:"charge,omitempty"`
	Discharge *dischargeEntry `json:"discharge,omitempty"`
}

// historySummary 为范围内摘要统计（会话数/有效会话数/放电数/样本数，
// 以及有效会话的充入总量、平均每次充入与平均时长）。
type historySummary struct {
	Days          int   `json:"days"`
	Since         int64 `json:"since"`
	Until         int64 `json:"until"`
	Sessions      int   `json:"sessions"`
	ValidSessions int   `json:"valid_sessions"`
	Discharges    int   `json:"discharges"`
	Samples       int64 `json:"samples"`
	// ChargeMah 有效会话累计充入（mAh，电量计差分优先、缺失回退积分），
	// AvgMah 为平均每次充入，AvgSecs 为平均会话时长（秒）；无有效会话时省略。
	ChargeMah int64 `json:"charge_mah,omitempty"`
	AvgMah    int64 `json:"avg_mah,omitempty"`
	AvgSecs   int64 `json:"avg_secs,omitempty"`
	OldestTs  int64 `json:"oldest_ts,omitempty"`
	NewestTs  int64 `json:"newest_ts,omitempty"`
}

// historyTrends 为历史页趋势视图的数据集（各表最多 historyTrendLimit 点）。
// Archive 不受 --days 影响：它来自永久保留的按日档案，是 90 天以外容量的来源。
type historyTrends struct {
	Sessions      []sessionEntry   `json:"sessions"`
	Discharge     []dischargeEntry `json:"discharge"`
	RestPoints    []restEntry      `json:"rest_points"`
	Ccct          []ccctEntry      `json:"ccct"`
	IcaPeaks      []icaEntry       `json:"ica_peaks"`
	Estimates     []recentEntry    `json:"estimates"`
	Archive       []archiveEntry   `json:"archive"`
	ArchiveLatest *archiveEntry    `json:"archive_latest,omitempty"`
}

// archiveEntry 为长期容量档案的单日记录或跨日均值，TS 为该点的结束时刻。
type archiveEntry struct {
	TS          int64 `json:"ts"`
	Mah         int64 `json:"mah"`
	AverageDays int   `json:"average_days,omitempty"`
}

// historyDoc 为 `batteryd history` 的 JSON 输出结构。
type historyDoc struct {
	Protocol     int             `json:"protocol"`
	Events       []historyEvent  `json:"events"`
	HasMore      bool            `json:"has_more"`
	NextBefore   int64           `json:"next_before,omitempty"`
	Summary      *historySummary `json:"summary,omitempty"`
	Trends       *historyTrends  `json:"trends,omitempty"`
	BatterySince *int64          `json:"battery_since,omitempty"`
}

// parseHistoryArgs 解析 history 子命令参数并校验取值范围。
func parseHistoryArgs(args []string) (historyOptions, error) {
	opt := historyOptions{Days: historyDefaultDays, Limit: historyDefaultLimit, Type: "all"}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--current-battery" {
			opt.CurrentBattery = true
			continue
		}
		val := ""
		if strings.Contains(arg, "=") {
			arg, val, _ = strings.Cut(arg, "=")
		} else {
			if i+1 >= len(args) {
				return opt, fmt.Errorf("history: 参数 %s 缺少取值", arg)
			}
			i++
			val = args[i]
		}
		switch arg {
		case "--days":
			n, err := strconv.Atoi(val)
			if err != nil || n < 1 || n > historyMaxDays {
				return opt, fmt.Errorf("history: --days 必须是 1-%d", historyMaxDays)
			}
			opt.Days = n
		case "--limit":
			n, err := strconv.Atoi(val)
			if err != nil || n < 1 || n > historyMaxLimit {
				return opt, fmt.Errorf("history: --limit 必须是 1-%d", historyMaxLimit)
			}
			opt.Limit = n
		case "--before":
			n, err := strconv.ParseInt(val, 10, 64)
			if err != nil || n < 0 {
				return opt, fmt.Errorf("history: --before 必须是非负整数")
			}
			opt.Before = n
		case "--view":
			if val != historyViewRecords && val != historyViewTrends && val != historyViewPage {
				return opt, fmt.Errorf("history: --view 必须是 records/trends/page")
			}
			opt.View = val
		case "--since":
			n, err := strconv.ParseInt(val, 10, 64)
			if err != nil || n <= 0 {
				return opt, fmt.Errorf("history: --since 必须是正整数")
			}
			opt.Since = n
		case "--type":
			if val != "all" && val != "charge" && val != "discharge" {
				return opt, fmt.Errorf("history: --type 必须是 all/charge/discharge")
			}
			opt.Type = val
		default:
			return opt, fmt.Errorf("history: 未知参数 %s", arg)
		}
	}
	if opt.View == historyViewPage && opt.Before == 0 {
		return opt, fmt.Errorf("history: page 需要 --before")
	}
	if opt.Since != 0 && (opt.View != historyViewPage || opt.Since >= opt.Before) {
		return opt, fmt.Errorf("history: --since 仅用于指定更早记录页的起点，且必须小于 --before")
	}
	if opt.CurrentBattery && opt.View != "" {
		return opt, fmt.Errorf("history: --current-battery 已限定为当前电池趋势")
	}
	return opt, nil
}

// runHistory 执行 history 子命令：组装并输出历史页 JSON。
func runHistory(args []string) error {
	opt, err := parseHistoryArgs(args)
	if err != nil {
		return err
	}
	st, err := openReadOnlyModuleStore()
	if err != nil {
		return err
	}
	defer st.Close()

	doc, err := buildHistoryDoc(st, opt, localNow())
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

func buildHistoryDoc(st *Store, opt historyOptions, now time.Time) (*historyDoc, error) {
	var doc *historyDoc
	err := st.withTx(func(tx *sql.Tx) error {
		var err error
		doc, err = readHistoryDoc(tx, opt, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	return doc, nil
}

func readHistoryDoc(tx *sql.Tx, opt historyOptions, now time.Time) (*historyDoc, error) {
	since := now.AddDate(0, 0, -opt.Days).Unix()
	if opt.Since != 0 {
		since = opt.Since
	}
	until := now.Unix()
	queries := storeReader{tx}
	doc := &historyDoc{Protocol: jsonProtocolVersion, Events: []historyEvent{}}
	if opt.CurrentBattery {
		start, err := readNonnegativeKVInt(tx, kvBatteryGenTs)
		if err != nil {
			return nil, err
		}
		trends, err := loadHistoryTrends(queries, max(since, start+1), until, start)
		doc.BatterySince, doc.Summary, doc.Trends = &start, &historySummary{}, &trends
		return doc, err
	}

	if opt.View != historyViewPage {
		summary, err := buildHistorySummary(queries, opt.Days, since, until)
		if err != nil {
			return nil, err
		}
		doc.Summary = &summary
	}
	if opt.View != historyViewTrends {
		before := opt.Before
		if opt.View != historyViewPage {
			before = until + 1
			if opt.Before > 0 {
				before = min(before, opt.Before)
			}
		}
		events, nextBefore, err := readHistoryPage(queries, since, before, opt)
		if err != nil {
			return nil, err
		}
		doc.Events, doc.NextBefore, doc.HasMore = events, nextBefore, nextBefore > 0
	}
	if opt.View == "" || opt.View == historyViewTrends {
		trends, err := loadHistoryTrends(queries, since, until, 0)
		if err != nil {
			return nil, err
		}
		doc.Trends = &trends
	}
	return doc, nil
}

func buildHistorySummary(queries storeReader, days int, since, until int64) (historySummary, error) {
	stats, err := queries.HistoryStats(since, until)
	if err != nil {
		return historySummary{}, err
	}
	summary := historySummary{
		Days: days, Since: since, Until: until,
		Sessions: int(stats.Sessions), ValidSessions: int(stats.ValidSessions),
		Discharges: int(stats.Discharges), Samples: stats.Samples,
		NewestTs: stats.NewestTs, OldestTs: stats.OldestTs,
	}
	if stats.ValidSessions > 0 {
		summary.ChargeMah = stats.ChargeUAh / 1000
		summary.AvgMah = (stats.ChargeUAh / stats.ValidSessions) / 1000
		summary.AvgSecs = stats.SecsSum / stats.ValidSessions
	}
	return summary, nil
}

func readHistoryPage(st storeReader, since, before int64, opt historyOptions) ([]historyEvent, int64, error) {
	page := []historyEvent{}
	hasMore := false
	nextBefore := int64(0)
	bounds, err := st.HistoryEventBoundaries(since, before, opt.Type, opt.Limit)
	if err != nil {
		return nil, 0, err
	}
	if len(bounds) > 0 {
		// 本页下界（含）就是本页第 limit 条边界的时间戳；同秒事件全部并入。
		cutoff := bounds[len(bounds)-1].TS
		if hasMore, err = st.HistoryEventBefore(since, cutoff, opt.Type); err != nil {
			return nil, 0, err
		}
		if hasMore {
			nextBefore = cutoff
		}
		var sessRows []Session
		var disRows []DischargeRow
		if opt.Type != "discharge" {
			if sessRows, err = st.SessionsEndingBetween(cutoff, before); err != nil {
				return nil, 0, err
			}
		}
		if opt.Type != "charge" {
			if disRows, err = st.DischargeEndingBetween(cutoff, before); err != nil {
				return nil, 0, err
			}
		}
		page = make([]historyEvent, 0, len(sessRows)+len(disRows))
		for _, se := range sessRows {
			ce := convSession(se)
			page = append(page, historyEvent{Kind: "charge", TS: ce.EndTs, Charge: &ce})
		}
		for _, dr := range disRows {
			de := convDischarge(dr)
			page = append(page, historyEvent{Kind: "discharge", TS: de.TS, Discharge: &de})
		}
		// 同秒同类记录保留数据库返回的 ID 顺序。
		sort.SliceStable(page, func(i, j int) bool {
			if page[i].TS != page[j].TS {
				return page[i].TS > page[j].TS
			}
			return page[i].Kind < page[j].Kind
		})
	}

	return page, nextBefore, nil
}

// loadHistoryTrends 读取各类趋势点并统一为时间升序；每类最多 historyTrendLimit
// 点，LIMIT 下推到 SQL（会话/放电不再先拉全量再在 Go 里截断）。
func loadHistoryTrends(st storeReader, since, until, batteryStart int64) (historyTrends, error) {
	tr := historyTrends{}

	sessRows, err := st.SessionsSinceLimit(since, until, historyTrendLimit)
	if err != nil {
		return tr, err
	}
	if batteryStart > 0 {
		sessRows = slices.DeleteFunc(sessRows, func(r Session) bool { return r.StartTs <= batteryStart })
	}
	tr.Sessions = convSessions(sessRows)
	reverseInPlace(tr.Sessions)

	disRows, err := st.DischargeSinceLimit(since, until, historyTrendLimit)
	if err != nil {
		return tr, err
	}
	if batteryStart > 0 {
		disRows = slices.DeleteFunc(disRows, func(r DischargeRow) bool { return r.TS-r.Secs <= batteryStart })
	}
	tr.Discharge = convDischarges(disRows)
	reverseInPlace(tr.Discharge)

	restRows, err := st.RestPointsSince(since, until, historyTrendLimit)
	if err != nil {
		return tr, err
	}
	tr.RestPoints = convRestPoints(restRows)
	reverseInPlace(tr.RestPoints)

	ccctRows, err := st.CCCTSince(since, until, historyTrendLimit)
	if err != nil {
		return tr, err
	}
	tr.Ccct = convCCCT(ccctRows)
	reverseInPlace(tr.Ccct)

	icaRows, err := st.ICAPeaksSince(since, until, historyTrendLimit)
	if err != nil {
		return tr, err
	}
	// 趋势图只画有有限峰高的点：非有限值在条目里是「缺失即省略」，直接跳过。
	// 先显式初始化空切片：该字段无 omitempty，nil 会被序列化成 null，破坏
	// 「空数据输出 []」的既有契约（新装/长期无充电会话时必然走到这里）。
	tr.IcaPeaks = []icaEntry{}
	for _, e := range convICAPeaks(icaRows) {
		if e.PeakHRel != nil {
			tr.IcaPeaks = append(tr.IcaPeaks, e)
		}
	}
	reverseInPlace(tr.IcaPeaks)

	estRows, err := st.EstimatesSince(since, until, historyTrendLimit)
	if err != nil {
		return tr, err
	}
	tr.Estimates = convEstimates(estRows)
	reverseInPlace(tr.Estimates)

	// 长期容量档案：按本地日汇总、永久保留，按需压缩到 historyArchiveLimit 点。
	dailyRows, err := st.DailyEstimates(archiveQueryLimit)
	if err != nil {
		return tr, err
	}
	dailyRows = slices.DeleteFunc(dailyRows, func(r DailyRow) bool {
		return r.TS <= batteryStart || r.TS > until || r.UAh <= 0
	})
	for _, row := range dailyRows {
		if tr.ArchiveLatest == nil || row.TS >= tr.ArchiveLatest.TS {
			tr.ArchiveLatest = &archiveEntry{TS: row.TS, Mah: row.UAh / 1000}
		}
	}
	tr.Archive = convArchive(downsampleDaily(dailyRows, historyArchiveLimit))

	return tr, nil
}
