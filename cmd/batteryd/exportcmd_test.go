package main

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseExportArgs(t *testing.T) {
	opt, err := parseExportArgs(nil)
	if err != nil || opt.Format != "json" || opt.Days != exportDefaultDays || opt.Out != "" {
		t.Fatalf("默认参数 = %+v, err=%v", opt, err)
	}
	opt, err = parseExportArgs([]string{"--format", "csv", "--days=30", "--out", "/tmp/x.csv"})
	if err != nil || opt.Format != "csv" || opt.Days != 30 || opt.Out != "/tmp/x.csv" {
		t.Fatalf("显式参数 = %+v, err=%v", opt, err)
	}
	for _, args := range [][]string{
		{"--format", "xml"}, {"--days", "0"}, {"--days", "91"}, {"--format"},
		{"--out"}, {"--foo", "1"},
	} {
		if _, err := parseExportArgs(args); err == nil {
			t.Fatalf("非法参数 %v 应报错", args)
		}
	}
}

func TestTextExportRejectsDatabasePathsBeforeBootstrap(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "data", "battery.db")
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if err := checkTextExportTarget(src, src+suffix); err == nil {
			t.Fatalf("应拒绝文本导出到 %s", src+suffix)
		}
		if _, err := os.Lstat(src + suffix); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("拒绝前创建了数据库或辅助文件，err=%v", err)
		}
	}
	if err := checkTextExportTarget(src, filepath.Join(dir, "export.csv")); err != nil {
		t.Fatalf("正常导出目标应允许首次建库：%v", err)
	}
}

func TestParseRestoreArgs(t *testing.T) {
	src, yes, err := parseRestoreArgs([]string{"/tmp/a.db", "--yes"})
	if err != nil || src != "/tmp/a.db" || !yes {
		t.Fatalf("parseRestoreArgs = (%q,%v,%v)", src, yes, err)
	}
	if _, yes, err := parseRestoreArgs([]string{"/tmp/a.db"}); err != nil || yes {
		t.Fatalf("未确认时应解析成功但 yes=false, got (%v,%v)", yes, err)
	}
	for _, args := range [][]string{{}, {"--yes"}, {"a", "b"}, {"a", "--force"}} {
		if _, _, err := parseRestoreArgs(args); err == nil {
			t.Fatalf("非法参数 %v 应报错", args)
		}
	}
}

// 导出内容：CSV 表头/两种行、JSON 计数字段，均来自同一份只读查询。
func TestBuildExportCSVAndJSON(t *testing.T) {
	st := openTestStore(t, filepath.Join(t.TempDir(), "export.db"))
	defer func() { _ = st.Close() }()
	const end = int64(1_800_000_000)
	if _, err := st.InsertSession(Session{
		StartTs: end - 3600, EndTs: end, StartCap: 20, EndCap: 80, AccUAs: 2_160_000_000,
		CounterUAh: 3_000_000, TempMin: 28, TempMax: 34, TempAvg: 31,
		CRate: 0.5, Valid: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertDischarge(DischargeRow{
		TS: end + 60, Secs: 600, UAh: 1_000_000, StartCap: 80, EndCap: 70,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertEstimate(end, 4_800_000); err != nil {
		t.Fatal(err)
	}

	csvBytes, n, err := buildExportCSV(st, 0)
	if err != nil || n != 2 {
		t.Fatalf("buildExportCSV = %d, err=%v", n, err)
	}
	rows, err := csv.NewReader(strings.NewReader(string(csvBytes))).ReadAll()
	if err != nil || len(rows) != 3 {
		t.Fatalf("CSV 行数 = %d, err=%v", len(rows), err)
	}
	if len(rows[0]) != 19 || rows[0][18] != "record_id" || rows[1][0] != "charge" || rows[2][0] != "discharge" {
		t.Fatalf("CSV 结构不符: header=%v rows=%v", rows[0], rows[1:])
	}
	if rows[1][13] != "3000000" || rows[1][14] != "2160000000" {
		t.Fatalf("CSV 原始单位列不符: %v", rows[1])
	}

	doc, err := buildExportDoc(st, "1.4.0(40)", 5_000_000, 0, 90)
	if err != nil {
		t.Fatalf("buildExportDoc: %v", err)
	}
	if doc.Version == "" || doc.DesignMah == nil || *doc.DesignMah != 5000 {
		t.Fatalf("导出元数据不符: %+v", doc)
	}
	if len(doc.Sessions) != 1 || len(doc.Discharges) != 1 || len(doc.Estimates) != 1 || len(doc.Daily) != 1 {
		t.Fatalf("导出计数不符: %d/%d/%d/%d",
			len(doc.Sessions), len(doc.Discharges), len(doc.Estimates), len(doc.Daily))
	}
	if rows[1][18] != intStr(doc.Sessions[0].ID) || rows[2][18] != intStr(doc.Discharges[0].TS) {
		t.Fatalf("CSV 记录标识应与 JSON 一致：%v", rows[1:])
	}
	b, err := json.Marshal(doc)
	if err != nil || !strings.Contains(string(b), `"sessions":[`) {
		t.Fatalf("JSON 序列化失败: %v %s", err, b)
	}
}
