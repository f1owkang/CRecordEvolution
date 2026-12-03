package main

import (
	"encoding/csv"
	"encoding/json"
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
	if len(rows[0]) != 18 || rows[1][0] != "charge" || rows[2][0] != "discharge" {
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
	b, err := json.Marshal(doc)
	if err != nil || !strings.Contains(string(b), `"sessions":[`) {
		t.Fatalf("JSON 序列化失败: %v %s", err, b)
	}
}

// 恢复：源库校验后替换目标库，并保留 .before-restore；坏源直接拒绝。
func TestRestoreDatabase(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.db")
	dst := filepath.Join(dir, "dst.db")
	srcStore := openTestStore(t, src)
	if _, err := srcStore.InsertSession(Session{StartTs: 1000, EndTs: 2000, Valid: true}); err != nil {
		t.Fatal(err)
	}
	_ = srcStore.Close()
	dstStore := openTestStore(t, dst)
	if _, err := dstStore.InsertSession(Session{StartTs: 3000, EndTs: 4000, Valid: true}); err != nil {
		t.Fatal(err)
	}
	_ = dstStore.Close()

	n, err := restoreDatabase(src, dst)
	if err != nil || n != 1 {
		t.Fatalf("restoreDatabase = (%d,%v), want (1,nil)", n, err)
	}
	if got, err := countSessionsIn(dst); err != nil || got != 1 {
		t.Fatalf("恢复后会话数 = %d, err=%v", got, err)
	}
	if st := openTestStore(t, dst); st == nil {
		t.Fatal("恢复后的库不可打开")
	} else {
		_ = st.Close()
	}
	if _, err := restoreDatabase(filepath.Join(dir, "missing.db"), dst); err == nil {
		t.Fatal("不存在的源库应报错")
	}
}
