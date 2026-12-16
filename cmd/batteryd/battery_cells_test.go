package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

// 电池拓扑识别：物理电芯数与电压上报口径分开判定。
func TestDetectCells(t *testing.T) {
	cases := []struct {
		name       string
		files      map[string]string
		design     DesignChoice
		wantReport int
		wantPhys   int
		wantEv     string
	}{
		{
			name:       "串联总电压 8.8V",
			files:      map[string]string{"voltage_max": "8800000\n"},
			wantReport: 2, wantPhys: 2, wantEv: "vmax=8800mV",
		},
		{
			name:       "当前电压 8.4V",
			files:      map[string]string{"voltage_now": "8400000\n"},
			wantReport: 2, wantPhys: 2, wantEv: "vnow=8400mV",
		},
		{
			name:       "最低电压 6.8V",
			files:      map[string]string{"voltage_min": "6800000\n"},
			wantReport: 2, wantPhys: 2, wantEv: "vmin=6800mV",
		},
		{
			name:       "高压单电芯不误判",
			files:      map[string]string{"voltage_now": "4500000\n", "voltage_max": "4600000\n"},
			wantReport: 1, wantPhys: 0, wantEv: "single_voltage",
		},
		{
			name:       "单芯电压 + 设计容量口径分歧 ⇒ 物理双电芯",
			files:      map[string]string{"voltage_now": "4200000\n"},
			design:     DesignChoice{UAh: 3_220_000, DtbUAh: 3_220_000, SysfsUAh: 4_508_000, Mismatch: true},
			wantReport: 1, wantPhys: 2, wantEv: "design_mismatch",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestSysFS(t)
			dir := filepath.Join(s.Base, "battery")
			for name, content := range tc.files {
				writeFile(t, filepath.Join(dir, name), content)
			}
			got := detectCells(s, t.TempDir(), tc.design)
			if got.Report != tc.wantReport || got.Physical != tc.wantPhys {
				t.Fatalf("detectCells = %+v, want report=%d physical=%d", got, tc.wantReport, tc.wantPhys)
			}
			if !strings.Contains(got.Evidence, tc.wantEv) {
				t.Fatalf("evidence = %q, want 包含 %q", got.Evidence, tc.wantEv)
			}
		})
	}
}

func TestIssue20PhysicalOverrideKeepsPerCellVoltage(t *testing.T) {
	s := newTestSysFS(t)
	writeFile(t, filepath.Join(s.Base, "battery", "voltage_now"), "4490000\n")
	dataDir := t.TempDir()
	design := DesignChoice{UAh: 6_500_000, SysfsUAh: 6_500_000, Mismatch: true}
	if got := detectCells(s, dataDir, design); got.Physical != 0 || got.Report != 1 {
		t.Fatalf("没有物理电芯证据时应保留未知状态，得到 %+v", got)
	}
	base := detectCells(s, dataDir, design)
	if got := base.withProduct("RMX5010", "realme"); got.DiagNote() != "cells=2/1 src=single_voltage,physical=model" {
		t.Fatalf("RMX5010 应识别为物理双电芯并保持单芯电压，得到 %+v", got)
	}
	if base.withProduct("RMX5010X", "realme") != base || base.withProduct("RMX5010", "other") != base {
		t.Fatal("其他型号或厂商不应套用 RMX5010 的物理电芯数")
	}
	writeFile(t, filepath.Join(dataDir, cellsFile), "1\n")
	if got := detectCells(s, dataDir, design).withProduct("RMX5010", "realme"); got.Physical != 1 || got.Report != 1 {
		t.Fatalf("手动指定应优先于型号，得到 %+v", got)
	}
	writeFile(t, filepath.Join(dataDir, cellsFile), "2\n")
	if got := detectCells(s, dataDir, design); got.Physical != 2 || got.Report != 1 {
		t.Fatalf("指定物理双电芯后应保留单芯电压口径，得到 %+v", got)
	}
}

// 人工配置优先于自动识别：data/voltage_cells 覆盖上报口径，data/cells 覆盖
// 物理电芯数（双电芯但只上报单芯电压的机型用 voltage 1 + cells 2）。
func TestDetectCellsManualOverrides(t *testing.T) {
	s := newTestSysFS(t)
	writeFile(t, filepath.Join(s.Base, "battery", "voltage_now"), "8400000\n")
	dataDir := t.TempDir()

	// 电压明明 >5V，人工指定上报口径为 1（该机型把双芯总电压拆开报）。
	writeFile(t, filepath.Join(dataDir, voltageCellsFile), "1\n")
	writeFile(t, filepath.Join(dataDir, cellsFile), "2\n")
	got := detectCells(s, dataDir, DesignChoice{})
	if got.Report != 1 || got.Physical != 2 {
		t.Fatalf("人工覆盖 = %+v, want report=1 physical=2", got)
	}
	if !strings.Contains(got.Evidence, "voltage=manual") || !strings.Contains(got.Evidence, "physical=manual") {
		t.Fatalf("evidence 应标记 manual, got %q", got.Evidence)
	}

	// 非法值按未配置处理（不能让任意字符串影响计算）。
	writeFile(t, filepath.Join(dataDir, voltageCellsFile), "3\n")
	if got := detectCells(s, dataDir, DesignChoice{}); got.Report != 2 {
		t.Fatalf("非法覆盖应忽略, got %+v", got)
	}
}

func TestCellInfoDiagNote(t *testing.T) {
	if note := (CellInfo{Report: 1}).DiagNote(); note != "cells=?/1" {
		t.Fatalf("未知物理电芯应显示 ?, got %q", note)
	}
	note := (CellInfo{Physical: 2, Report: 1, Evidence: "design_mismatch"}).DiagNote()
	if !strings.Contains(note, "cells=2/1") || !strings.Contains(note, "src=design_mismatch") {
		t.Fatalf("diag 描述不符: %q", note)
	}
}

// 事件去重：识别结果不变时不能随每次启动/周期重检刷 events。
func TestLogCellInfoOnceDedupes(t *testing.T) {
	st := openTestStore(t, filepath.Join(t.TempDir(), "battery.db"))
	defer st.Close()
	info := CellInfo{Physical: 2, Report: 2, Evidence: "vmax=8800mV"}
	for i := 0; i < 3; i++ {
		logCellInfoOnce(st, info, "/sys/class/power_supply/battery")
	}
	if n := countRows(t, st, "events"); n != 1 {
		t.Fatalf("结果不变应只记一条事件, got %d", n)
	}
	logCellInfoOnce(st, CellInfo{Physical: 1, Report: 1, Evidence: "single_voltage"}, "/sys/class/power_supply/battery")
	if n := countRows(t, st, "events"); n != 2 {
		t.Fatalf("识别结果变化应补记事件, got %d", n)
	}
}

// 换电池档案：只清学习状态，历史记录与电流刻度保留。
func TestNewBatteryProfileResetsLearningOnly(t *testing.T) {
	st := openTestStore(t, filepath.Join(t.TempDir(), "battery.db"))
	defer st.Close()
	seed := map[string]string{
		kvKeyEmaUAh: "4200000", kvKeySamples: "12",
		kvKeyRlsTheta: "[0,0,0,0]", kvKeyRatioHist: "[1]",
		kvKeyEmaSigma: "12.5", kvMidImpliedUAh: "4300000", kvDisImpliedUAh: "4100000",
		kvQualityOK: "1", kvICAPeakBase: "165000000", designLockKV: "v1|4200000|sysfs|5000000|0",
		kvChargedTotal: "9000000000", kvCurrentScale: "1000",
		kvDisActive: "1", kvDisAcc: "123",
	}
	for k, v := range seed {
		if err := st.KVSet(k, v); err != nil {
			t.Fatalf("预置 %s: %v", k, err)
		}
	}
	const now = int64(1_800_000_000)
	gen, err := st.NewBatteryProfile(now)
	if err != nil {
		t.Fatalf("NewBatteryProfile: %v", err)
	}
	if gen != 1 {
		t.Fatalf("首次档案号 = %d, want 1", gen)
	}
	if got := kvInt(st, kvBatteryGenTs); got != now {
		t.Fatalf("battery_gen_ts = %d, want %d", got, now)
	}
	for k := range seed {
		if k == kvCurrentScale {
			continue
		}
		if _, ok := st.KVGet(k); ok {
			t.Fatalf("模型状态 %s 应被清除", k)
		}
	}
	// 设备单位刻度不是电池属性，必须保留。
	wantKV(t, st, kvCurrentScale, "1000")
	var kind, detail string
	if err := st.db.QueryRow(`SELECT kind, detail FROM events ORDER BY rowid DESC LIMIT 1`).Scan(&kind, &detail); err != nil {
		t.Fatalf("读取事件: %v", err)
	}
	if kind != batteryNewEvent || !strings.Contains(detail, "#0→#1") || !strings.Contains(detail, "9000000000") {
		t.Fatalf("换电池事件不符: kind=%q detail=%q", kind, detail)
	}
	// 再换一次：序号递增。
	gen, err = st.NewBatteryProfile(now + 100)
	if err != nil || gen != 2 {
		t.Fatalf("第二次档案号 = (%d,%v), want (2,nil)", gen, err)
	}
}

// 充电会话进行中拒绝换档案：半场会话跨两块电池会写成一条混合历史行。
func TestNewBatteryProfileRefusesActiveSession(t *testing.T) {
	st := openTestStore(t, filepath.Join(t.TempDir(), "battery.db"))
	defer st.Close()
	if err := st.KVSet(kvSessActive, "1"); err != nil {
		t.Fatal(err)
	}
	if err := st.KVSet(kvKeyEmaUAh, "4200000"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.NewBatteryProfile(1_800_000_000); !errors.Is(err, errBatterySessionActive) {
		t.Fatalf("应返回 errBatterySessionActive, got %v", err)
	}
	wantKV(t, st, kvKeyEmaUAh, "4200000")
	if _, ok := st.KVGet(kvBatteryGenTs); ok {
		t.Fatal("拒绝时不应写入档案时间")
	}
}

// 趋势/内阻查询必须能按档案起点过滤（旧电池数据不参与当前估算）。
func TestRecentSinceFiltersOldBattery(t *testing.T) {
	st := openTestStore(t, filepath.Join(t.TempDir(), "battery.db"))
	defer st.Close()
	const genStart = int64(1_800_000_000)
	for _, ts := range []int64{genStart - 100, genStart, genStart + 100} {
		if err := st.InsertEstimate(ts, 4_000_000+ts-genStart); err != nil {
			t.Fatalf("InsertEstimate(%d): %v", ts, err)
		}
		if err := st.InsertResistance(ts, 20+float64(ts-genStart)/100); err != nil {
			t.Fatalf("InsertResistance(%d): %v", ts, err)
		}
	}
	ests, err := st.RecentEstimatesSince(genStart, 10)
	if err != nil || len(ests) != 2 {
		t.Fatalf("RecentEstimatesSince = (%d,%v), want 2 条", len(ests), err)
	}
	for _, e := range ests {
		if e.TS < genStart {
			t.Fatalf("不应返回旧电池估算点 %+v", e)
		}
	}
	mos, err := st.RecentResistanceSince(genStart, 10)
	if err != nil || len(mos) != 2 {
		t.Fatalf("RecentResistanceSince = (%d,%v), want 2 条", len(mos), err)
	}
	// since<=0 不筛选（从未换过电池的设备保持原行为）。
	if all, _ := st.RecentEstimatesSince(0, 10); len(all) != 3 {
		t.Fatalf("since=0 应返回全部, got %d", len(all))
	}
}

func TestParseBatteryAction(t *testing.T) {
	if a, err := parseBatteryAction(nil); err != nil || a != "status" {
		t.Fatalf("无参数应为 status, got (%q,%v)", a, err)
	}
	if a, err := parseBatteryAction([]string{"new", "--yes"}); err != nil || a != "new" {
		t.Fatalf("new --yes 应通过, got (%q,%v)", a, err)
	}
	if _, err := parseBatteryAction([]string{"new"}); err == nil {
		t.Fatal("new 缺 --yes 应报错")
	}
	if _, err := parseBatteryAction([]string{"wipe"}); err == nil {
		t.Fatal("未知子命令应报错")
	}
}

func TestBatteryProfileSummary(t *testing.T) {
	st := openTestStore(t, filepath.Join(t.TempDir(), "battery.db"))
	defer st.Close()
	if got := batteryProfileSummary(st, 1_800_000_000); got != "" {
		t.Fatalf("从未换电池时不应输出档案行, got %q", got)
	}
	if _, err := st.NewBatteryProfile(1_800_000_000); err != nil {
		t.Fatal(err)
	}
	got := batteryProfileSummary(st, 1_800_000_000+2*86400)
	if !strings.Contains(got, "#1 since=") || !strings.Contains(got, "(2d)") {
		t.Fatalf("档案摘要不符: %q", got)
	}
}

// 运行中换电池：daemon 检测到 battery_gen 变化后必须丢弃旧电池的半场会话，
// 不能把两块电池的电量结算进同一条历史行。
func TestPipelinePreservesActiveSessionOnInvalidBatteryGeneration(t *testing.T) {
	r := newPipeRig(t)
	if _, err := r.st.NewBatteryProfile(1_699_999_999); err != nil {
		t.Fatal(err)
	}
	r.put(30, 1_000_000, 4_000_000)
	r.step("Charging")
	uid := r.p.sess.uid
	if err := r.st.KVSet(kvBatteryGen, "invalid"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.p.Tick("Discharging"); err == nil {
		t.Fatal("档案号损坏时应返回错误")
	}
	if !r.p.sess.active || r.p.sess.uid != uid || r.p.batteryGen != 1 {
		t.Fatalf("读取档案失败后活动会话发生变化：%+v", r.p.sess)
	}
	wantKV(t, r.st, kvSessActive, "1")
	if _, err := NewPipeline(r.fs, r.st, r.est, testDesignUAh, 1, r.p.now); err == nil {
		t.Fatal("启动时应拒绝损坏的档案号")
	}
	wantKV(t, r.st, kvSessActive, "1")
	if err := r.st.KVSet(kvBatteryGen, "1"); err != nil {
		t.Fatal(err)
	}
	r.put(31, 1_000_000, 4_000_000)
	r.step("Charging")
	if r.p.sess.uid != uid {
		t.Fatal("档案恢复后应继续原会话")
	}
}

func TestPipelineResetsSessionOnBatteryProfileChange(t *testing.T) {
	r := newPipeRig(t)
	// 先完成一个会话，确保库里已有一条历史行。
	for k := int64(1); k <= 17; k++ {
		r.put(15+5*k, 6000000, 4200000)
		r.step("Charging")
	}
	r.put(100, 20000, 4350000)
	r.step("Full")
	r.step("Full")
	r.step("Full")
	if n := countRows(t, r.st, "sessions"); n != 1 {
		t.Fatalf("前置会话未结算, sessions=%d", n)
	}
	// 再开一个未结算会话。
	r.put(20, 6000000, 4200000)
	r.step("Charging")
	if !r.p.sess.active {
		t.Fatal("第二个会话应处于活跃状态")
	}
	oldUID := r.p.sess.uid

	// 模拟 battery new：直接改库（真实 CLI 会拒绝活跃会话，这里覆盖运行竞态）。
	if err := r.st.KVSet(kvBatteryGen, "1"); err != nil {
		t.Fatal(err)
	}
	if err := r.st.KVSet(kvBatteryGenTs, "1700000000"); err != nil {
		t.Fatal(err)
	}
	r.put(21, 6000000, 4200000)
	r.step("Not charging")
	if r.p.sess.active {
		t.Fatal("换电池后旧会话应被丢弃")
	}
	if n := countRows(t, r.st, "sessions"); n != 1 {
		t.Fatalf("换电池不应结算旧会话, sessions=%d", n)
	}
	wantKV(t, r.st, "sess_active", "0")

	// 下一次充电从新电池开始，uid 与旧会话不同。
	r.put(22, 6000000, 4200000)
	r.step("Charging")
	if !r.p.sess.active || r.p.sess.startCap != 22 {
		t.Fatalf("应开启新电池的新会话, got %+v", r.p.sess)
	}
	if r.p.sess.uid == oldUID {
		t.Fatal("新会话 uid 不应沿用旧会话")
	}
}
