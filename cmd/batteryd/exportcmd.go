package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// exportDefaultDays 导出明细的默认时间窗，与 90 天保留窗口一致。
const exportDefaultDays = 90

// exportDoc 是 `batteryd export --format json` 的输出：只含会话/放电/估算/日档
// 等汇总数据；完整原始采样用 `--format sqlite`（VACUUM INTO 一致性快照）。
type exportDoc struct {
	Version    string           `json:"version,omitempty"`
	ExportedAt int64            `json:"exported_at"`
	Days       int              `json:"days"`
	DesignMah  *int64           `json:"design_mah,omitempty"`
	Sessions   []sessionEntry   `json:"sessions"`
	Discharges []dischargeEntry `json:"discharges"`
	Estimates  []recentEntry    `json:"estimates"`
	Daily      []archiveEntry   `json:"daily"`
}

// exportOptions 是 export 子命令的解析结果。
type exportOptions struct {
	Format string // csv | json | sqlite
	Out    string
	Days   int
}

func parseExportArgs(args []string) (exportOptions, error) {
	opt := exportOptions{Format: "json", Days: exportDefaultDays}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		val := ""
		if strings.Contains(arg, "=") {
			arg, val, _ = strings.Cut(arg, "=")
		} else {
			if i+1 >= len(args) {
				return opt, fmt.Errorf("export: 参数 %s 缺少取值", arg)
			}
			i++
			val = args[i]
		}
		switch arg {
		case "--format":
			if val != "csv" && val != "json" && val != "sqlite" {
				return opt, fmt.Errorf("export: --format 必须是 csv/json/sqlite")
			}
			opt.Format = val
		case "--out":
			opt.Out = val
		case "--days":
			n, err := strconv.Atoi(val)
			if err != nil || n < 1 || n > exportDefaultDays {
				return opt, fmt.Errorf("export: --days 必须是 1-%d", exportDefaultDays)
			}
			opt.Days = n
		default:
			return opt, fmt.Errorf("export: 未知参数 %s", arg)
		}
	}
	return opt, nil
}

// buildExportDoc 读取时间窗内的会话/放电/估算/日档，供 JSON 导出与测试复用。
func buildExportDoc(st *Store, version string, designUAh, since int64, days int) (*exportDoc, error) {
	sess, err := st.SessionsSince(since)
	if err != nil {
		return nil, err
	}
	dis, err := st.DischargeSince(since)
	if err != nil {
		return nil, err
	}
	ests, err := st.RecentEstimatesSince(since, 100000)
	if err != nil {
		return nil, err
	}
	dailyRows, err := st.DailyEstimates(archiveQueryLimit)
	if err != nil {
		return nil, err
	}
	daily := make([]archiveEntry, 0, len(dailyRows))
	for _, r := range dailyRows {
		if r.UAh > 0 {
			daily = append(daily, archiveEntry{TS: r.TS, Mah: r.UAh / 1000})
		}
	}
	doc := &exportDoc{
		Version: version, ExportedAt: time.Now().Unix(), Days: days,
		Sessions: convSessions(sess), Discharges: convDischarges(dis),
		Estimates: convEstimates(ests), Daily: daily,
	}
	if designUAh > 0 {
		mah := designUAh / 1000
		doc.DesignMah = &mah
	}
	return doc, nil
}

// buildExportCSV 把会话与放电记录拼成一张 CSV（kind 列区分）。单位保持原始
// µAh/µA·s/µV，列名写明量纲，便于开发者直接复算。
func buildExportCSV(st *Store, since int64) ([]byte, int, error) {
	sess, err := st.SessionsSince(since)
	if err != nil {
		return nil, 0, err
	}
	dis, err := st.DischargeSince(since)
	if err != nil {
		return nil, 0, err
	}
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	header := []string{
		"kind", "ts", "start_ts", "end_ts", "start_cap", "end_cap", "valid", "invalid_reason",
		"est_mah", "temp_avg", "temp_min", "temp_max", "c_rate", "counter_uah", "acc_uas",
		"secs", "uah_mah", "implied_mah",
	}
	if err := w.Write(header); err != nil {
		return nil, 0, err
	}
	rec := func(vals ...string) error { return w.Write(vals) }
	for _, s := range sess {
		e := convSession(s)
		row := make([]string, len(header))
		row[0] = "charge"
		row[1] = intStr(s.EndTs)
		row[2] = intStr(s.StartTs)
		row[3] = intStr(s.EndTs)
		row[4] = intStr(s.StartCap)
		row[5] = intStr(s.EndCap)
		row[6] = strconv.FormatBool(s.Valid)
		row[7] = s.InvalidReason
		row[8] = ptrStr(e.EstMah)
		row[9] = ptrStr(e.TempAvg)
		row[10] = ptrStr(e.TempMin)
		row[11] = ptrStr(e.TempMax)
		row[12] = floatPtrStr(e.CRate)
		row[13] = intStr(s.CounterUAh)
		row[14] = intStr(s.AccUAs)
		row[15] = intStr(s.EndTs - s.StartTs)
		if err := rec(row...); err != nil {
			return nil, 0, err
		}
	}
	for _, d := range dis {
		e := convDischarge(d)
		row := make([]string, len(header))
		row[0] = "discharge"
		row[1] = intStr(d.TS)
		row[3] = intStr(d.TS)
		row[4] = intStr(d.StartCap)
		row[5] = intStr(d.EndCap)
		row[7] = d.InvalidReason
		row[15] = intStr(d.Secs)
		row[16] = intStr(e.Mah)
		if e.Implied != nil {
			row[17] = intStr(*e.Implied)
		}
		if err := rec(row...); err != nil {
			return nil, 0, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, 0, err
	}
	return buf.Bytes(), len(sess) + len(dis), nil
}

func intStr(v int64) string { return strconv.FormatInt(v, 10) }

func ptrStr(v *int64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatInt(*v, 10)
}

func floatPtrStr(v *float64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatFloat(*v, 'f', -1, 64)
}

// runExport 实现 `batteryd export`：只读打开数据库，写 CSV/JSON 文件或生成
// SQLite 一致性快照。默认写到 data/export-<时间戳>.<扩展名>；成功打印路径。
func runExport(args []string) error {
	opt, err := parseExportArgs(args)
	if err != nil {
		return err
	}
	a, err := newAppReadOnly()
	if err != nil {
		return err
	}
	defer a.st.Close()
	ext := map[string]string{"csv": "csv", "json": "json", "sqlite": "db"}[opt.Format]
	out := opt.Out
	if out == "" {
		out = filepath.Join(a.moddir, "data", fmt.Sprintf("export-%d.%s", time.Now().Unix(), ext))
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return fmt.Errorf("创建导出目录失败：%w", err)
	}
	switch opt.Format {
	case "sqlite":
		n, err := backupDatabase(filepath.Join(a.moddir, "data", "battery.db"), out)
		if err != nil {
			return err
		}
		fmt.Printf("导出完成：%s（SQLite 快照，%d 条会话）\n", out, n)
	case "json":
		since := time.Now().AddDate(0, 0, -opt.Days).Unix()
		doc, err := buildExportDoc(a.st, a.version, a.designUAh, since, opt.Days)
		if err != nil {
			return err
		}
		b, err := json.Marshal(doc)
		if err != nil {
			return err
		}
		if err := atomicWriteFile(out, b, 0o644); err != nil {
			return fmt.Errorf("写入导出文件失败：%w", err)
		}
		fmt.Printf("导出完成：%s（JSON，%d 条会话，%d 条放电）\n", out, len(doc.Sessions), len(doc.Discharges))
	case "csv":
		since := time.Now().AddDate(0, 0, -opt.Days).Unix()
		b, n, err := buildExportCSV(a.st, since)
		if err != nil {
			return err
		}
		if err := atomicWriteFile(out, b, 0o644); err != nil {
			return fmt.Errorf("写入导出文件失败：%w", err)
		}
		fmt.Printf("导出完成：%s（CSV，%d 行）\n", out, n)
	}
	return nil
}

// parseRestoreArgs 解析 `restore <src> --yes`：恢复会覆盖当前库，必须显式确认。
func parseRestoreArgs(args []string) (src string, yes bool, err error) {
	for _, arg := range args {
		switch {
		case arg == "--yes":
			yes = true
		case strings.HasPrefix(arg, "-"):
			return "", false, fmt.Errorf("restore: 未知参数 %s", arg)
		case src == "":
			src = arg
		default:
			return "", false, fmt.Errorf("restore: 只接受一个数据库路径")
		}
	}
	if src == "" {
		return "", false, fmt.Errorf("用法: batteryd restore <数据库路径> --yes")
	}
	return src, yes, nil
}

// copyFile 以流式复制文件并落盘；用于恢复前把快照原子换入。
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// restoreDatabase 用已校验的快照替换目标库：先备份当前库到 .before-restore，
// 再原子换入并校验；校验失败时回滚到 before-restore。调用方必须确保 daemon
// 已停止并持有锁。
func restoreDatabase(src, dst string) (int64, error) {
	if err := verifyDatabase(src, false); err != nil {
		return 0, fmt.Errorf("源库校验失败：%w", err)
	}
	if _, err := os.Stat(dst); err == nil {
		if _, err := backupDatabase(dst, dst+".before-restore"); err != nil {
			return 0, fmt.Errorf("恢复前备份当前库失败：%w", err)
		}
	}
	tmp := dst + ".restore.tmp"
	if err := copyFile(src, tmp); err != nil {
		return 0, fmt.Errorf("复制快照失败：%w", err)
	}
	for _, p := range []string{dst + "-wal", dst + "-shm"} {
		_ = os.Remove(p)
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return 0, fmt.Errorf("替换数据库失败：%w", err)
	}
	if err := verifyDatabase(dst, false); err != nil {
		if _, serr := os.Stat(dst + ".before-restore"); serr == nil {
			_ = copyFile(dst+".before-restore", dst)
		}
		return 0, fmt.Errorf("恢复后校验失败（已尝试回滚）：%w", err)
	}
	return countSessionsIn(dst)
}

// runRestore 实现 `batteryd restore <db> --yes`。恢复期间持有 daemon 锁，
// 守护进程在运行则直接拒绝，避免两个进程同时改库。
func runRestore(args []string) error {
	src, yes, err := parseRestoreArgs(args)
	if err != nil {
		return err
	}
	if !yes {
		return fmt.Errorf("恢复会替换当前数据库，确认后加 --yes")
	}
	if _, err := os.Stat(src); err != nil {
		return fmt.Errorf("源数据库不存在：%w", err)
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("定位可执行文件失败：%w", err)
	}
	dataDir := filepath.Join(deriveModdir(exe), "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	lock, err := acquireDaemonLock(filepath.Join(dataDir, "batteryd.lock"))
	if err != nil {
		if errors.Is(err, errDaemonLocked) {
			return fmt.Errorf("守护进程仍在运行，请先停止模块后再恢复")
		}
		return err
	}
	defer lock.Close()
	dst := filepath.Join(dataDir, "battery.db")
	n, err := restoreDatabase(src, dst)
	if err != nil {
		return err
	}
	fmt.Printf("恢复完成：%s（%d 条会话；旧库备份在 %s.before-restore）\n", dst, n, dst)
	return nil
}
