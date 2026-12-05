package main

import (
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
)

// historyOptions 为 history 子命令的解析后参数（范围/分页/类型筛选）。
type historyOptions struct {
	Days           int
	Limit          int
	Before         int64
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
	Protocol     int            `json:"protocol"`
	Events       []historyEvent `json:"events"`
	HasMore      bool           `json:"has_more"`
	NextBefore   int64          `json:"next_before,omitempty"`
	Summary      historySummary `json:"summary"`
	Trends       historyTrends  `json:"trends"`
	BatterySince *int64         `json:"battery_since,omitempty"`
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
		case "--type":
			if val != "all" && val != "charge" && val != "discharge" {
				return opt, fmt.Errorf("history: --type 必须是 all/charge/discharge")
			}
			opt.Type = val
		default:
			return opt, fmt.Errorf("history: 未知参数 %s", arg)
		}
	}
	return opt, nil
}

// runHistory 执行 history 子命令：组装并输出历史页 JSON。
func runHistory(args []string) error {
	opt, err := parseHistoryArgs(args)
	if err != nil {
		return err
	}
	a, err := newAppReadOnly()
	if err != nil {
		return err
	}
	defer a.st.Close()

	doc, err := buildHistoryDoc(a.st, opt, localNow())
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

// buildHistoryDoc 合并充电/放电事件，按时间倒序分页并附带摘要与趋势点。
//
// 过滤、排序与游标分页全部下推到 SQLite——
//  1. HistoryEventBoundaries 只取前 limit 个「类型+时间戳」边界；
//  2. 同秒事件全部并入本页，下一页从严格小于该秒开始；
//  3. 只把本页范围内的完整行读回 Go（不再读整个 90 天范围的全量会话）；
//  4. 摘要走 SQL 聚合（HistoryStats），趋势只取最近 N 条。
func buildHistoryDoc(st *Store, opt historyOptions, now time.Time) (*historyDoc, error) {
	since := now.AddDate(0, 0, -opt.Days).Unix()
	until := now.Unix()
	if opt.CurrentBattery {
		start := batteryGenStart(st)
		trends, err := loadHistoryTrends(st, max(since, start+1), start)
		return &historyDoc{Protocol: jsonProtocolVersion, Events: []historyEvent{}, Trends: trends, BatterySince: &start}, err
	}

	stats, err := st.HistoryStats(since)
	if err != nil {
		return nil, err
	}
	summary := historySummary{
		Days: opt.Days, Since: since, Until: until,
		Sessions: int(stats.Sessions), ValidSessions: int(stats.ValidSessions),
		Discharges: int(stats.Discharges), Samples: stats.Samples,
		NewestTs: stats.NewestTs, OldestTs: stats.OldestTs,
	}
	if stats.ValidSessions > 0 {
		summary.ChargeMah = stats.ChargeUAh / 1000
		summary.AvgMah = (stats.ChargeUAh / stats.ValidSessions) / 1000
		summary.AvgSecs = stats.SecsSum / stats.ValidSessions
	}

	page := []historyEvent{}
	hasMore := false
	nextBefore := int64(0)
	bounds, err := st.HistoryEventBoundaries(since, opt.Before, opt.Type, opt.Limit)
	if err != nil {
		return nil, err
	}
	if len(bounds) > 0 {
		// 本页下界（含）就是本页第 limit 条边界的时间戳；同秒事件全部并入。
		cutoff := bounds[len(bounds)-1].TS
		if hasMore, err = st.HistoryEventBefore(since, cutoff, opt.Type); err != nil {
			return nil, err
		}
		if hasMore {
			nextBefore = cutoff
		}
		var sessRows []Session
		var disRows []DischargeRow
		if opt.Type != "discharge" {
			if sessRows, err = st.SessionsEndingBetween(cutoff, opt.Before); err != nil {
				return nil, err
			}
		}
		if opt.Type != "charge" {
			if disRows, err = st.DischargeEndingBetween(cutoff, opt.Before); err != nil {
				return nil, err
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
		// 同一秒内按 kind 固定排序，保证分页游标与展示顺序稳定。
		sort.Slice(page, func(i, j int) bool {
			if page[i].TS != page[j].TS {
				return page[i].TS > page[j].TS
			}
			return page[i].Kind < page[j].Kind
		})
	}

	trends, err := loadHistoryTrends(st, since, 0)
	if err != nil {
		return nil, err
	}
	return &historyDoc{
		Protocol:   jsonProtocolVersion,
		Events:     page,
		HasMore:    hasMore,
		NextBefore: nextBefore,
		Summary:    summary,
		Trends:     trends,
	}, nil
}

// loadHistoryTrends 读取各类趋势点并统一为时间升序；每类最多 historyTrendLimit
// 点，LIMIT 下推到 SQL（会话/放电不再先拉全量再在 Go 里截断）。
func loadHistoryTrends(st *Store, since, batteryStart int64) (historyTrends, error) {
	tr := historyTrends{}

	sessRows, err := st.SessionsSinceLimit(since, historyTrendLimit)
	if err != nil {
		return tr, err
	}
	if batteryStart > 0 {
		sessRows = slices.DeleteFunc(sessRows, func(r Session) bool { return r.StartTs <= batteryStart })
	}
	tr.Sessions = convSessions(sessRows)
	reverseInPlace(tr.Sessions)

	disRows, err := st.DischargeSinceLimit(since, historyTrendLimit)
	if err != nil {
		return tr, err
	}
	if batteryStart > 0 {
		disRows = slices.DeleteFunc(disRows, func(r DischargeRow) bool { return r.TS-r.Secs <= batteryStart })
	}
	tr.Discharge = convDischarges(disRows)
	reverseInPlace(tr.Discharge)

	restRows, err := st.RestPointsSince(since, historyTrendLimit)
	if err != nil {
		return tr, err
	}
	tr.RestPoints = convRestPoints(restRows)
	reverseInPlace(tr.RestPoints)

	ccctRows, err := st.CCCTSince(since, historyTrendLimit)
	if err != nil {
		return tr, err
	}
	tr.Ccct = convCCCT(ccctRows)
	reverseInPlace(tr.Ccct)

	icaRows, err := st.ICAPeaksSince(since, historyTrendLimit)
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

	estRows, err := st.EstimatesSince(since, historyTrendLimit)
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
		return r.TS <= batteryStart || r.UAh <= 0
	})
	for _, row := range dailyRows {
		if tr.ArchiveLatest == nil || row.TS >= tr.ArchiveLatest.TS {
			tr.ArchiveLatest = &archiveEntry{TS: row.TS, Mah: row.UAh / 1000}
		}
	}
	tr.Archive = convArchive(downsampleDaily(dailyRows, historyArchiveLimit))

	return tr, nil
}
