package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	// 内嵌 IANA 时区库：Android 上无系统 tzdata 可读（/etc/localtime、
	// /data/misc/zoneinfo 均不存在），不内嵌则 LoadLocation 必然失败。
	_ "time/tzdata"

	"charging_record/internal/sampling"
)

// 本地时区解析：守护进程以 root 运行，Go 运行时读不到系统时区（TZ 未导出、
// 无 tzdata 路径），time.Now() 回退 UTC，导致日志与 JSON 的时间戳慢 8 小时。
// 解析顺序：① getprop persist.sys.timezone（Android 权威源，任何 ROM 均可，
// 属性服务数据源即 /dev/__properties__ 的 timezone_prop 上下文）
// ② /data/property/persist.sys.timezone 文件直读（AOSP 系兜底，MIUI 等无此
// 文件）③ 保持 time.Local（UTC）——宁可诚实显示 UTC，也不硬编码某个时区。
var (
	localZoneOnce sync.Once
	localZone     *time.Location
)

// tzPropSource / tzFileSource 可注入，供单元测试替换；默认读设备节点。
var (
	tzPropSource = func() (string, bool) {
		out, err := exec.Command("/system/bin/getprop", "persist.sys.timezone").Output()
		if err != nil {
			return "", false
		}
		if s := strings.TrimSpace(string(out)); s != "" {
			return s, true
		}
		return "", false
	}
	tzFileSource = func() (string, bool) {
		b, err := os.ReadFile("/data/property/persist.sys.timezone")
		if err != nil {
			return "", false
		}
		if s := strings.TrimSpace(string(b)); s != "" {
			return s, true
		}
		return "", false
	}
)

func resolveLocalZone() *time.Location {
	for _, src := range []func() (string, bool){tzPropSource, tzFileSource} {
		name, ok := src()
		if !ok {
			continue
		}
		// 非法/非 IANA 名由 LoadLocation 拒绝，顺延下一来源
		if loc, err := time.LoadLocation(name); err == nil {
			return loc
		}
	}
	return time.Local
}

func localNow() time.Time {
	localZoneOnce.Do(func() { localZone = resolveLocalZone() })
	return time.Now().In(localZone)
}

// channel 由构建注入：CI 对 ML 变体使用 -ldflags "-X main.channel=ml"
var channel = "stable"

const (
	usageText = "用法: batteryd <daemon|once|json|history|session|diag|design|cells|battery|backup|check|export|restore> [options]\n"

	refreshRetryMax   = 10
	refreshRetryWait  = 30 * time.Second
	tickInterval      = 60 * time.Second
	refreshEveryTicks = 1440
	// refreshDescEvery 描述刷新上限：空闲期采样步长可到 300s，若仍只按
	// refreshEveryTicks 计数，温度等展示可能数天不更新；改为最多 30 分钟
	// 用轻量快照刷一次（不做趋势/历史查询）。
	refreshDescEvery = 30 * time.Minute
	retainDays       = 90
	jsonRecentLimit  = 10
	// jsonEstimateLimit 概览趋势图的估算点上限：与 stats() 的趋势拟合窗口
	// （RecentEstimates(200)）保持一致，否则图只画最近 10 点、虚线却用 90 天
	// 斜率外推，两者时间窗不同会显示成「虚线方向与数据相反」。
	jsonEstimateLimit = 200
	tickFailMax       = 5

	logFile       = "batteryd.log"
	maxLogBytes   = 256 << 10 // 约 6h 错误量上限，超限保尾 128KB
	keepTailBytes = 128 << 10
)

func printUsage(w io.Writer) {
	fmt.Fprint(w, usageText)
}

func main() {
	cmd := "daemon"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}

	var err error
	switch cmd {
	case "daemon":
		err = runDaemon()
	case "once":
		err = runOnce()
	case "json":
		err = runJson()
	case "history":
		err = runHistory(os.Args[2:])
	case "session":
		err = runSession(os.Args[2:])
	case "diag":
		err = runDiag()
	case "design":
		err = runDesign(os.Args[2:])
	case "cells":
		err = runCells(os.Args[2:])
	case "battery":
		err = runBattery(os.Args[2:])
	case "backup":
		err = runBackup(os.Args[2:])
	case "check":
		err = runCheck(os.Args[2:])
	case "export":
		err = runExport(os.Args[2:])
	case "restore":
		err = runRestore(os.Args[2:])
	default:
		printUsage(os.Stderr)
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type app struct {
	moddir    string
	propPath  string
	version   string
	fs        SysFS
	st        *Store
	est       Estimator
	designUAh int64
	// designInfo 记录可信设计容量的来源与裁决明细（issue #14），仅 diag 输出。
	designInfo DesignChoice
	// cellCount 是电压上报口径的串联倍数（1/2），用于 CCCT/ICA 电压窗、尾段
	// 压降与 ML 归一化；cellPhysical 是物理电芯数（0=未知），只作展示/诊断。
	cellCount    int
	cellPhysical int
	cellEvidence string

	nodePaths    map[string]string
	lastPruneDay int64
	// startedTs/lastSampleTs 只用于心跳：分别记录「进程已存活多久」与「最近一次
	// 成功采样/结算的时刻」，让 WebUI 能区分进程已死与进程在但采样卡住。
	startedTs    int64
	lastSampleTs int64
}

// readModuleVersion 从 module.prop 读取版本号，返回 "version(versionCode)" 形式；
// 读不到/缺 version 时返回错误（调用方按未知版本降级）。
func readModuleVersion(propPath string) (string, error) {
	data, err := os.ReadFile(propPath)
	if err != nil {
		return "", err
	}
	version, code := "", ""
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "version="):
			version = strings.TrimSpace(strings.TrimPrefix(line, "version="))
		case strings.HasPrefix(line, "versionCode="):
			code = strings.TrimSpace(strings.TrimPrefix(line, "versionCode="))
		}
	}
	if version == "" {
		return "", fmt.Errorf("module.prop 缺少 version")
	}
	if code != "" {
		return version + "(" + code + ")", nil
	}
	return version, nil
}

func deriveModdir(exePath string) string {
	return filepath.Dir(filepath.Dir(exePath))
}

// openMode 决定 newApp 打开数据库的方式与允许的副作用：
//   - openWrite：daemon/once 等维护路径。建表、跑幂等迁移、回填档案、修复历史、
//     写设计容量锁定与事件。
//   - openRead：WebUI 的 json/history/diag。只读连接，不迁移、不修复、不落 kv，
//     设备树探测也只消费缓存（见「查询不得修改数据库」）。
//
// 迁移与历史修复必须集中在 daemon 启动或 once/design 这类受控维护流程里。
type openMode int

const (
	openWrite openMode = iota
	openRead
)

func newApp() (*app, error) { return newAppMode(openWrite) }

// newAppReadOnly 供 WebUI 的只读查询命令使用。
func newAppReadOnly() (*app, error) { return newAppMode(openRead) }

func newAppMode(mode openMode) (*app, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("定位可执行文件失败：%w", err)
	}
	moddir := deriveModdir(exe)
	dataDir := filepath.Join(moddir, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建数据目录失败：%w", err)
	}
	// 语言偏好文件（安装器/WebUI 写入 zh/en）；存在时优先于系统语言，
	// 让安装时的选择也作用于模块描述与 once 输出。
	setUILangPrefFile(filepath.Join(dataDir, "lang"))
	dbPath := filepath.Join(dataDir, "battery.db")
	var st *Store
	if mode == openRead {
		st, err = OpenStoreReadOnly(dbPath)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errStoreUninitialized) {
			// 首次查询时 daemon 可能还没建库：bootstrap 一次空库，此后仍只读。
			// 建库只发生在文件不存在/schema 不完整时，不会与 daemon 的写事务重叠。
			st, err = OpenStore(dbPath)
		}
	} else {
		st, err = OpenStore(dbPath)
	}
	if err != nil {
		return nil, fmt.Errorf("打开数据库失败：%w", err)
	}
	allowWrite := mode == openWrite
	if allowWrite {
		// ICA 相对峰高基准跨版本迁移：旧口径把恒流段之间的长间隙计入主峰，基准
		// 虚高；升级后第一次启动删除旧基准，下一笔合格会话用段内口径重建。
		migrateICAPeakBase(st)
		// 长期容量档案回填：升级后把仍在 90 天窗口内的 estimates 折进 daily，
		// 只跑一次（kv daily_backfill 标记）。档案是派生只读视图，失败只告警，
		// 不阻断采样：下次启动会重试（标记未落）。
		if err := st.BackfillDaily(); err != nil {
			fmt.Fprintf(os.Stderr, "batteryd: 长期容量档案回填失败：%v\n", err)
		}
	}
	fs := SysFS{Prefer: readBatterySupplyPref(dataDir)}
	if allowWrite {
		// 历史数据量纲修复：charge_counter 按 mAh 报数的机型升级后把旧库的 cc 列
		// 一次性迁移到 µAh；节点读数不齐时不做猜测，留待下次启动再判。
		repairCounterUnitsOnUpgrade(st, fs)
	}
	// 出厂设计容量缺失/为 0 时不阻断启动：描述省略相应段，实测估算会因无法计算
	// 设计容量窗口而保持「学习期」，但内核读数（满充容量/循环次数）仍可正常展示。
	sysfsDesignUAh := int64(0)
	if node, err := fs.FindNode("charge_full_design"); err == nil {
		if v, rerr := fs.ReadInt(node); rerr == nil {
			sysfsDesignUAh = v
		}
	}
	// 实测锚：charge_full 与设计容量、各路估算同为「单芯电荷量」口径，是
	// sysfs 与设备树设计容量口径分歧时唯一可定向的观测证据；读不到时退回
	// 已采信的实测估算（见 design.go）。
	anchorUAh := int64(0)
	if v, ok := readRawNodeValue(fs, "charge_full"); ok {
		anchorUAh = v
	}
	if anchorUAh <= 0 {
		anchorUAh = kvInt(st, kvKeyEmaUAh)
	}
	// 部分机型（vivo/iQOO 双电芯）的 charge_full_design 是电池标签容量，与
	// charge_full/charge_counter 不同口径（issue #14），必须与设备树的
	// vivo,bat-capacity-mah 交叉校验后才能当健康度分母，否则会打出 ~60% 这类
	// 假健康度；data/design_mah 可手动覆盖。裁决结果首次确认后持久化，不随
	// 电池老化（实测锚下降）反复改判（见 design.go 的 designLockKV）。
	design := resolveDesignCapacity(st, dataDir, sysfsDesignUAh, anchorUAh, time.Now().Unix(), allowWrite)
	if allowWrite {
		logDesignChoice(st, design)
	}
	designUAh := design.UAh
	// 电池拓扑识别：区分物理电芯数与电压上报口径。所有基于
	// 单芯电压的阈值只能用 Report（上报口径），不能用物理电芯数——双电芯
	// 设备可能只上报单芯电压。人工配置见 data/cells、data/voltage_cells。
	cells := detectCells(fs, dataDir, design)
	cellCount := cells.Report
	if allowWrite {
		logCellInfoOnce(st, cells, fs.BatterySupply())
	}
	// 双电芯设备的电压上报口径为串联总电压（如 8.4V）时，所有基于单电芯
	// 电压的阈值（CCCT 窗口、ICA 搜索域、ML 归一化）需相应缩放。
	initCCCTVoltage(cellCount)
	initICAVoltage(cellCount)
	var est Estimator = NewStable(st)
	if channel == "ml" {
		est = NewLearning(st, cellCount)
	}
	propPath := filepath.Join(moddir, "module.prop")
	version, _ := readModuleVersion(propPath)
	return &app{
		moddir:       moddir,
		propPath:     propPath,
		version:      version,
		fs:           fs,
		st:           st,
		est:          est,
		designUAh:    designUAh,
		designInfo:   design,
		cellCount:    cellCount,
		cellPhysical: cells.Physical,
		cellEvidence: cells.Evidence,
	}, nil
}

// redetectCellCount 周期性重检电池拓扑：启动时可能因电池深度放电（voltage_now
// 低于 5V）导致误判，或用户在运行中写入 data/cells / data/voltage_cells。
// 仅在电压上报口径（Report）变化时重新初始化 CCCT/ICA 阈值并重建 ML 估算器；
// 物理电芯数变化只更新展示与事件。
func (a *app) redetectCellCount(p *Pipeline) {
	// 刷新 charge_full（满充后会更新）
	if full, err := a.readIntNode("charge_full"); err == nil {
		p.setFullUAh(full)
	}
	cells := detectCells(a.fs, filepath.Join(a.moddir, "data"), a.designInfo)
	prev := CellInfo{Physical: a.cellPhysical, Report: a.cellCount, Evidence: a.cellEvidence}
	if cells.String() != prev.String() {
		a.cellPhysical, a.cellEvidence = cells.Physical, cells.Evidence
		logCellInfoOnce(a.st, cells, a.fs.BatterySupply())
		a.appendLog("[电芯] 拓扑 %s→%s", prev.String(), cells.String())
	}
	if cells.Report == a.cellCount {
		return
	}
	a.cellCount = cells.Report
	p.SetCellCount(cells.Report)
	initCCCTVoltage(cells.Report)
	initICAVoltage(cells.Report)
	// 重新初始化 ML 估算器（Report 影响 VStart 归一化），并同步给正在采样的
	// Pipeline——接口值是启动时复制进去的，不覆盖会让结算一直用旧口径。
	if old, ok := a.est.(*Learning); ok {
		old.ResetModel()
		a.est = NewLearning(a.st, cells.Report)
		p.SetEstimator(a.est)
	}
}

// reloadDesign 在运行中重新裁决设计容量：data/design_mah 手动覆盖、sysfs 节点与
// 设备树缓存都可能在进程启动后变化（design set 子命令、启动瞬间节点未就绪、
// OTA 改设备树）。启动时只裁决一次的话，designUAh=0 会让 capacityInWindow 的
// 窗口门控一直放行，design set 也会与 once 的临时描述来回跳。只在状态翻转/
// 周期刷新时调用（几次小文件/kv 读）；结果变化由 logDesignChoice 去重后落事件。
func (a *app) reloadDesign(p *Pipeline) {
	sysfsDesignUAh := int64(0)
	if node, err := a.fs.FindNode("charge_full_design"); err == nil {
		if v, rerr := a.fs.ReadInt(node); rerr == nil {
			sysfsDesignUAh = v
		}
	}
	anchor := int64(0)
	if v, ok := readRawNodeValue(a.fs, "charge_full"); ok {
		anchor = v
	}
	if anchor <= 0 {
		anchor = kvInt(a.st, kvKeyEmaUAh)
	}
	design := resolveDesignCapacity(a.st, filepath.Join(a.moddir, "data"), sysfsDesignUAh, anchor, time.Now().Unix(), true)
	a.designUAh = design.UAh
	a.designInfo = design
	p.SetDesignUAh(design.UAh)
	logDesignChoice(a.st, design)
}

// readRawNodeValue 读节点原始整数；节点缺失或内容非法时返回 ok=false。
// 仅供启动期的一次性判定（不缓存路径），失败只降级不阻断启动。
func readRawNodeValue(fs SysFS, name string) (int64, bool) {
	node, err := fs.FindNode(name)
	if err != nil {
		return 0, false
	}
	v, err := fs.ReadInt(node)
	if err != nil {
		return 0, false
	}
	return v, true
}

// repairCounterUnitsOnUpgrade 判定 charge_counter 的原始单位，并在需要时把历史
// cc 数据从 mAh 迁移到 µAh（部分机型不守 ABI）。三个读数缺失或量纲无法确定时
// 本次不迁移、也不落终态标记：下次启动再判。迁移按 kv `counter_unit_epoch`
// （新代码首次启动时刻）截断，只处理该时刻之前的行，所以重试永远不会把已归一
// 的新行二次 ×1000。
func repairCounterUnitsOnUpgrade(st *Store, fs SysFS) {
	if v, ok := st.KVGet(kvCounterUnitRepair); ok && v == "1" {
		return
	}
	epoch, hasEpoch := int64(0), false
	if txt, ok := st.KVGet(kvCounterUnitEpoch); ok {
		if v, err := strconv.ParseInt(txt, 10, 64); err == nil && v > 0 {
			epoch, hasEpoch = v, true
		}
	}
	if !hasEpoch {
		epoch = time.Now().Unix()
		if err := st.KVSet(kvCounterUnitEpoch, strconv.FormatInt(epoch, 10)); err != nil {
			// 截止时间落不了盘就不迁移：否则下次启动可能把本次已写的新行当旧行。
			return
		}
	}

	full, okFull := readRawNodeValue(fs, "charge_full")
	counter, okCounter := readRawNodeValue(fs, "charge_counter")
	capPct, okCap := readRawNodeValue(fs, "capacity")
	if !okFull || !okCounter || !okCap {
		return // 读数不齐：不猜，下次启动再判（epoch 截断保证重试安全）
	}
	scale, decided := counterUnitDecided(counter, full, capPct)
	if !decided {
		return // 读数与显示电量对不上（刚开机 0% 等）：下次启动再判
	}
	if err := st.RepairCounterUnits(scale, epoch); err != nil {
		_ = st.InsertEvent("cc_unit_repair_fail", err.Error())
	}
}

func (a *app) readIntNode(name string) (int64, error) {
	// 节点路径按进程缓存一次（固定路径未命中才全树扫描），避免每次刷新重复遍历 /sys/devices
	node, err := a.nodePath(name)
	if err != nil {
		return 0, err
	}
	return a.fs.ReadInt(node)
}

// nodePath 仅缓存成功解析的结果；失败不落缓存，下次调用会重新探测，
// 避免把开机瞬间未就绪的节点「永久屏蔽」成假重试。
func (a *app) nodePath(name string) (string, error) {
	if a.nodePaths == nil {
		a.nodePaths = make(map[string]string)
	}
	if p, ok := a.nodePaths[name]; ok {
		return p, nil
	}
	p, err := a.fs.FindNode(name)
	if err != nil {
		return "", err
	}
	a.nodePaths[name] = p
	return p, nil
}

// deviceInfo 汇总设备适配自检信息。只读：节点选择复用缓存、电量计单位用一次
// 原始读数交叉判断；任何字段读不到都按缺失省略，不阻塞 JSON。
func (a *app) deviceInfo(fullUAh int64, d Design, calib *CalibInfo) *DeviceInfo {
	dev := &DeviceInfo{
		CellsPhysical:  a.cellPhysical,
		CellsReport:    a.cellCount,
		CellEvidence:   a.cellEvidence,
		DesignSource:   a.designInfo.Source,
		DesignMismatch: a.designInfo.Mismatch,
	}
	if supply := a.fs.BatterySupply(); supply != "" {
		dev.Supply = path.Base(supply)
	}
	if calib != nil {
		dev.CurrentUnit = calib.Unit
		dev.CurrentScale = calib.Scale
		dev.CurrentNode = calib.CurrentNode
		dev.CounterNode = calib.CounterNode
	}
	// 已学刻度或 charge_full 锚点可判都算已校准。
	dev.Calibrated = (calib != nil && calib.Scale != nil) || anchorScaleUA(fullUAh) != 0
	dev.CounterUnit = "unknown"
	if dev.CounterNode != "" && fullUAh > 0 {
		if raw, err := a.readIntNode("charge_counter"); err == nil && raw > 0 {
			capPct := int64(0)
			if d.HasPct {
				capPct = d.Pct
			}
			switch norm := normCounterUAh(raw, fullUAh, capPct); {
			case norm == raw:
				dev.CounterUnit = "uah"
			case raw <= math.MaxInt64/1000 && norm == raw*1000:
				dev.CounterUnit = "mah"
			}
		}
	}
	_, vErr := a.nodePath("voltage_now")
	hasVolt := vErr == nil
	hasCurrent := dev.CurrentNode != ""
	hasCounter := dev.CounterNode != ""
	dev.Features = []DeviceFeature{
		{Key: "charge_session", OK: hasCurrent || hasCounter},
		{Key: "counter", OK: hasCounter},
		{Key: "discharge", OK: hasCounter},
		{Key: "mid_calibration", OK: hasCounter},
		{Key: "ccct", OK: hasCurrent && hasVolt},
		{Key: "ica", OK: hasCurrent && hasVolt},
	}
	return dev
}

func healthPct(fullUAh, designUAh int64) int64 {
	if designUAh <= 0 {
		return 0
	}
	return fullUAh * 100 / designUAh
}

// cycleEquiv 循环当量：累计充入电量 ÷ 设计容量。charged_ua_total 单位 µA·s，
// 须先 ÷3600 折算 µAh 再与 designUAh（µAh）同纲相除，否则差 3600 倍；
// designUAh 缺失时返回 +Inf，由出口按非有限值降级省略。
func cycleEquiv(totalUAs, designUAh int64) float64 {
	if designUAh <= 0 {
		return math.Inf(1)
	}
	return float64(totalUAs) / (float64(designUAh) * 3600)
}

func (a *app) basics() Design {
	// 内核 charge_full / charge_full_design 按原值展示，不乘电芯数：
	// charge_full 在双电芯机上已是整包值（以 charge_counter/charge_full ≈
	// capacity% 校验），再乘会翻倍；而 healthPct 两侧同乘 cellCount 属分子分母
	// 约掉、结果不变（no-op），并不能修 200% 之类口径不一致。
	// 双电芯口径差异只落到「设计容量」一个量上：a.designUAh 已是裁决后的
	// 可信值（design.go），健康度/窗口/循环当量全部共用它。
	d := Design{DesignMah: a.designUAh / 1000, HasDesign: a.designUAh > 0}
	if full, err := a.readIntNode("charge_full"); err == nil {
		d.FullMah = full / 1000
		d.HasFull = true
		if d.HasDesign {
			d.Pct = healthPct(full, a.designUAh)
			d.HasPct = true
		}
	}
	if cycles, err := a.readIntNode("cycle_count"); err == nil {
		d.Cycles = cycles
		d.HasCycles = true
	}
	return d
}

func (a *app) refresh() error {
	// 描述只需要设计容量与实测/温度等少量字段：走轻量快照，避免每次状态翻转
	// 都算一遍日级趋势、质量互检和最近 200 条估算（那些只供 WebUI 的 json）。
	d := a.basics()
	return a.refreshWith(d, a.descriptionSnapshot())
}

// descriptionSnapshot 组装 module.prop 描述所需的最小字段集，不做趋势/历史
// 查询；与 stats() 的口径（估算、循环当量、内阻、温度、σ）保持一致。
func (a *app) descriptionSnapshot() Snapshot {
	snap := Snapshot{
		Version:    a.version,
		CycleEquiv: cycleEquiv(kvInt(a.st, kvChargedTotal), a.designUAh),
		RMoh:       a.rMoh(),
	}
	if ema, samples, ok := a.estimate(); ok {
		snap.EstUAh = &ema
		snap.Samples = samples
	}
	if channel == "ml" {
		snap.SigmaMah = a.sigmaMah()
	}
	if tRaw, err := a.readIntNode("temp"); err == nil {
		tempC := NormTempC(tRaw)
		snap.TempC = &tempC
	}
	return snap
}

func (a *app) refreshWith(d Design, snap Snapshot) error {
	desc, err := BuildDescription(d, snap)
	if err != nil {
		return err
	}
	return WriteModuleProp(a.propPath, desc)
}

func (a *app) refreshPruned() error {
	// 只用 epoch，时区无关；避免在此路径触发 getprop 时区解析
	now := time.Now()
	day := now.Unix() / 86400
	if day != a.lastPruneDay {
		if err := a.st.PruneBefore(now.Unix() - retainDays*86400); err != nil {
			return err
		}
		// 每日顺手做一次 TRUNCATE 检查点：把 WAL 落进主库清零，主库文件
		// 始终接近自包含（复制单个 .db 不再缺最近数周数据）
		a.st.Checkpoint()
		a.lastPruneDay = day
	}
	return a.refresh()
}

func (a *app) stats() (Design, Snapshot, error) {
	d := a.basics()
	snap := Snapshot{
		Version:    a.version,
		CycleEquiv: cycleEquiv(kvInt(a.st, kvChargedTotal), a.designUAh),
		RMoh:       a.rMoh(),
	}
	// 通道互检：分维度质量评价。mid/dis 隐含容量先按保留窗口
	// 过滤；校准状态取已学刻度或 charge_full 锚点，σ 仅 ML 通道有效。
	fullUAh := int64(0)
	if v, err := a.readIntNode("charge_full"); err == nil {
		fullUAh = v
	}
	now := time.Now().Unix()
	midF := impliedFreshnessFor(a.st, kvMidImpliedUAh, kvMidImpliedTs, now)
	disF := impliedFreshnessFor(a.st, kvDisImpliedUAh, kvDisImpliedTs, now)
	sigma := 0.0
	if channel == "ml" {
		if s := a.sigmaMah(); s != nil {
			sigma = *s
		}
	}
	calibrated := anchorScaleUA(fullUAh) != 0
	if !calibrated {
		if v, ok := a.st.KVGet(kvCurrentScale); ok {
			calibrated = parseCurrentScale(v) > 0
		}
	}
	snap.Quality = AssessQuality(QualityInput{
		EmaUAh:     kvInt(a.st, kvKeyEmaUAh),
		MidUAh:     midF.ValueUAh,
		DisUAh:     disF.ValueUAh,
		FullUAh:    fullUAh,
		MidStale:   midF.Stale,
		DisStale:   disF.Stale,
		Calibrated: calibrated,
		Samples:    kvInt(a.st, kvKeySamples),
		SigmaMah:   sigma,
	})
	// 电流刻度校准诊断：采样节点、学习刻度、当前读数原始/归一值（设置页展示）
	snap.Calib = a.calibInfo()
	// 设备适配自检：节点、电芯拓扑、单位、设计容量来源与功能支持
	snap.Device = a.deviceInfo(fullUAh, d, snap.Calib)
	// 估算来源与最近更新时间：来源按最近一条有效会话是否采信电量计判定。
	if ts, err := a.st.LatestEstimateTs(); err == nil && ts > 0 {
		snap.EstUpdated = ts
	}
	if latest, err := a.st.LatestValidSession(); err == nil && latest != nil {
		if latest.CounterUAh > 0 {
			snap.EstSource = "counter"
		} else {
			snap.EstSource = "integral"
		}
	}
	// 重复记录清理结果（issue #12）：从未清理过为 nil，设置页不显示。
	snap.DupRepair = a.st.DupRepairInfo()
	if ema, samples, ok := a.estimate(); ok {
		snap.EstUAh = &ema
		snap.Samples = samples
	}
	// σ 仅 ML 通道有效：stable 读到残留 kv 值会污染 once/json 出口（describe 另有硬 gate）
	if channel == "ml" {
		snap.SigmaMah = a.sigmaMah()
	}
	if tRaw, err := a.readIntNode("temp"); err == nil {
		tempC := NormTempC(tRaw)
		snap.TempC = &tempC
	}
	// 趋势三态：insufficient（数据不足）/stable（无显著变化）/significant（显著变化），判定见 trend.go。
	// 优先用长期日级档案（daily，每天一点、永久保留）做分析，
	// 降低 EMA 平滑带来的自相关；点数/跨度不足时退回最近估算点。
	var recent []TsVal
	if rows, err := a.st.RecentEstimatesSince(batteryGenStart(a.st), 200); err == nil {
		recent = rows
		reverseInPlace(recent) // 旧→新
	}
	trendPts := a.dailyTrendPoints()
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
			// 终点预测只在趋势显著、且当前已有采信估算时给出；前端只展示
			// 后端算好的周数/区间，不自行外推。设计容量用原始 µAh。
			if a.designUAh > 0 && snap.EstUAh != nil {
				if weeks, lo, hi, ok := WeeksTo80Bounds(*snap.EstUAh, a.designUAh, tr); ok {
					snap.WeeksTo80 = &weeks
					if hi > lo {
						snap.WeeksTo80Lo, snap.WeeksTo80Hi = &lo, &hi
					}
				}
			}
		}
	}
	// 证据链最后装配：依赖上面的质量、估算、更新时间与校准字段。
	snap.Evidence = buildCapacityEvidence(
		d, snap, kvInt(a.st, kvBatteryGen), a.recentValidSessionIDs(recentEvidenceSessions), now)
	return d, snap, nil
}

// dailyTrendPoints 把永久保留的日级容量档案转成趋势拟合点（µAh，旧→新）。
// daily 每天最多一行，比逐会话估算点更平滑、自相关更低。
// 只取当前电池档案起点之后的行：换电池后的趋势不能带旧电池的衰减。
func (a *app) dailyTrendPoints() []TsVal {
	rows, err := a.st.DailyEstimates(archiveQueryLimit)
	if err != nil {
		return nil
	}
	genStart := batteryGenStart(a.st)
	pts := make([]TsVal, 0, len(rows))
	for _, r := range rows {
		if r.UAh > 0 && r.TS >= genStart {
			pts = append(pts, TsVal{TS: r.TS, V: r.UAh})
		}
	}
	return pts
}

// calibInfo 组装电流刻度校准诊断：采样节点路径、学习刻度（kv cur_scale）、
// 单位标签与当前读数的原始/归一值，供 WebUI 设置页展示。
// 节点全缺失且未校准时返回 nil（JSON 省略 calib）。
func (a *app) calibInfo() *CalibInfo {
	info := &CalibInfo{}
	curPath, curErr := a.nodePath("current_now")
	if curErr == nil {
		info.CurrentNode = curPath
	}
	if p, err := a.nodePath("charge_counter"); err == nil {
		info.CounterNode = p
	}
	scale := 0.0
	if txt, ok := a.st.KVGet(kvCurrentScale); ok {
		scale = parseCurrentScale(txt)
	}
	if scale > 0 {
		info.Scale = &scale
	}
	// 校准版本与待确认候选：诊断展示，不参与归一计算。
	if ver := kvInt(a.st, kvCurrentScaleVer); ver > 0 {
		info.ScaleVer = &ver
	}
	if cand := parseCurrentScale(kvText(a.st, kvCurrentScaleCand)); cand > 0 {
		info.CandScale = &cand
		n := kvInt(a.st, kvCurrentScaleCandN)
		info.CandN = &n
	}
	fullUAh := int64(0)
	if v, err := a.readIntNode("charge_full"); err == nil {
		fullUAh = v
	}
	if anchor := anchorScaleUA(fullUAh); anchor > 0 {
		info.AnchorScale = &anchor
	}
	info.Unit = currentUnitLabel(fullUAh, scale)
	if curErr == nil {
		if raw, err := a.fs.ReadIntSigned(curPath); err == nil {
			ua := normalizeCurrentUA(raw, fullUAh, scale)
			info.Raw = &raw
			info.UA = &ua
		}
	}
	if info.CurrentNode == "" && info.CounterNode == "" && info.Scale == nil {
		return nil
	}
	return info
}

func (a *app) estimate() (int64, int64, bool) {
	samples := kvInt(a.st, kvKeySamples)
	ema := kvInt(a.st, kvKeyEmaUAh)
	if samples <= 0 || ema <= 0 {
		return 0, 0, false
	}
	return ema, samples, true
}

// resDisplayN 内阻显示取最近 N 条样本的中位数：单窗回归值受电流阶跃污染可达
// 真值的 5~10 倍，在线 EMA（α=0.2、无稳健机制）会被持续踢高，中位数口径
// 无状态且自愈；样本不足（含 90 天清理后无近期充电）按缺失省略。
const resDisplayN = 16

func (a *app) rMoh() *float64 {
	mos, err := a.st.RecentResistanceSince(batteryGenStart(a.st), resDisplayN)
	if err != nil || len(mos) == 0 {
		return nil
	}
	return medianMoh(mos)
}

// medianMoh 取中位内阻（偶数个取中间两值均值）；无正值返回 nil。
func medianMoh(mos []float64) *float64 {
	if len(mos) == 0 {
		return nil
	}
	sorted := append([]float64(nil), mos...)
	sort.Float64s(sorted)
	n := len(sorted)
	var median float64
	if n%2 == 1 {
		median = sorted[n/2]
	} else {
		median = (sorted[n/2-1] + sorted[n/2]) / 2
	}
	if median <= 0 {
		return nil
	}
	return &median
}

// sigmaMah 从 kv 读置信区间；解析失败、≤0 或非有限值（学习期/种子重置）⇒ nil
func (a *app) sigmaMah() *float64 {
	v, ok := a.st.KVGet(kvKeyEmaSigma)
	if !ok {
		return nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f <= 0 || math.IsNaN(f) || math.IsInf(f, 0) {
		return nil
	}
	return &f
}

// repairDuplicates 清理多 daemon 并发写库遗留的重复会话/放电行。daemon 启动时
// 强制扫一次；WebUI/action 检测到旧 daemon（心跳 stale）时按 5 分钟节流重扫——
// 一次性清理跑完之后旧 daemon 仍可能继续写进新的重复行（issue #12 的升级场景），
// 必须能再次自愈。失败只记事件 + stderr，绝不阻断主链路。
func (a *app) repairDuplicates(force bool) {
	now := time.Now().Unix()
	if !a.st.DuplicatesScanDue(now, force) {
		return
	}
	res, err := a.st.RepairDuplicateRecords(now)
	if err != nil {
		_ = a.st.InsertEvent("dup_repair_fail", err.Error())
		fmt.Fprintf(os.Stderr, "batteryd: 重复记录清理失败：%v\n", err)
		return
	}
	if res.Removed() {
		a.appendLog("[清理] 重复记录：会话 %d 条 / 放电 %d 条", res.Sessions, res.Discharges)
	}
}

// repairDuplicatesIfStale 在心跳显示旧 daemon 仍在运行、或本机从未扫描过时触发
// 节流重扫；其余情况（版本一致且已扫过）不扫，避免 WebUI 每次轮询都开写事务。
func (a *app) repairDuplicatesIfStale() {
	now := time.Now().Unix()
	st := a.daemonStatus(now)
	if (st != nil && st.Stale) || !a.st.DuplicatesScanned() {
		a.repairDuplicates(false)
	}
}

func runDaemon() error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("定位可执行文件失败：%w", err)
	}
	moddir := deriveModdir(exe)
	// 入口先抢单实例锁，且必须早于 newApp：否则第二个进程也会跑库迁移/回填，
	// 并与持有者抢写。服务被重复拉起（升级后新旧并存、管理器重跑 service.sh、
	// 手动执行）都会走到这里，拿不到锁就安静退出，由已在跑的那个继续采样。
	lock, err := acquireDaemonLock(filepath.Join(moddir, "data", daemonLockFile))
	if err != nil {
		if errors.Is(err, errDaemonLocked) {
			appendDaemonLog(moddir, "[守护] 已有 daemon 在运行，本进程退出（pid=%d）", os.Getpid())
			fmt.Fprintln(os.Stderr, "batteryd: 已有守护进程在运行，本次启动跳过")
			return nil
		}
		return err
	}
	defer lock.Close()
	// 旧版本没有这把锁（issue #12）：把仍在内存里的旧 daemon 结束掉，避免新旧
	// 两套口径同时写库。已持有的锁保证不会误伤本次进程。
	if pids := reclaimOtherDaemons(exe); len(pids) > 0 {
		appendDaemonLog(moddir, "[守护] 已回收旧 daemon 进程 %v", pids)
	}

	a, err := newApp()
	if err != nil {
		return err
	}
	defer a.st.Close()
	a.startedTs = time.Now().Unix()

	// 启动即扫一遍：升级前旧 daemon 留下的重复行，以及回收旧进程前后可能写入的
	// 重复行都在这里一次性收干净。
	a.repairDuplicates(true)
	// 旧版本可能在首次回填失败后误落完成标记：daemon 启动时按 estimates 全量
	// 重算一次档案（独立修复标记，幂等）。失败只告警，下次启动重试。
	if err := a.st.RepairDailyBackfill(); err != nil {
		fmt.Fprintf(os.Stderr, "batteryd: 长期容量档案修复失败：%v\n", err)
		_ = a.st.InsertEvent("daily_repair_fail", err.Error())
	}

	a.appendLog("启动 channel=%s", channel)

	var lastErr error
	for i := 0; i < refreshRetryMax; i++ {
		if lastErr = a.refreshPruned(); lastErr == nil {
			break
		}
		time.Sleep(refreshRetryWait)
	}
	if lastErr != nil {
		_ = a.st.InsertEvent("boot_fail", "首次刷新连续失败："+lastErr.Error())
		return fmt.Errorf("首次刷新连续 %d 次失败：%w", refreshRetryMax, lastErr)
	}

	statusNode, err := a.fs.FindNode("status")
	if err != nil {
		return fmt.Errorf("找不到 status 节点：%w", err)
	}

	// 心跳进入循环前先写一次，让升级后旧 daemon 立即暴露版本落后（stale 提示）
	a.persistHeartbeat(time.Now().Unix())

	// 注入 localNow 而非 time.Now：Pipeline 用 p.now().Format 打决策点日志
	// （如「[会话] 开始于」），time.Now 在设备上返回 UTC，会与 appendLog 的
	// 本地时间戳差 8 小时；p.now().Unix() 取值不受影响
	p := NewPipeline(a.fs, a.st, a.est, a.designUAh, a.cellCount, localNow)
	p.Logf(a.appendLog)
	lastStatus := ""
	count := 0
	failStreak := 0
	ticker := time.NewTicker(tickInterval)
	defer ticker.Stop()
	curStep := tickInterval
	var idleSince time.Time
	lastRefresh := time.Now()
	for range ticker.C {
		a.persistHeartbeat(time.Now().Unix())
		raw, err := os.ReadFile(statusNode)
		if err != nil {
			// status 读取抖动属于瞬态故障，走连败计数而非直接退出
			failStreak = a.reportTickFailure(failStreak, "读取 status 失败："+err.Error(), err)
			continue
		}
		status := strings.TrimSpace(string(raw))

		// 状态翻转/周期到点先把设计容量、电芯数重检同步给 Pipeline，再跑本拍：
		// 否则翻转这一拍仍用启动时的电芯数判满电门控、用旧设计容量判容量窗口。
		// 先 reloadDesign 再 redetectCellCount：后者的物理电芯数启发式会参考
		// 设计容量口径分歧（designInfo），必须拿到本次重检结果。
		changed := status != lastStatus
		periodic := count+1 >= refreshEveryTicks
		if changed || periodic {
			a.reloadDesign(p)
			a.redetectCellCount(p)
		}

		outcome, err := p.Tick(status)
		if err != nil {
			failStreak = a.reportTickFailure(failStreak,
				fmt.Sprintf("Tick(status=%s) 失败：%v", status, err), err)
			continue
		}
		failStreak = 0
		lastStatus = status
		count++
		a.lastSampleTs = time.Now().Unix()

		// 自适应采样间隔：用本拍已有的电量/电流/会话状态（不额外读 sysfs）决定
		// 下一拍步长。满电稳定/长时间静置降到 180~300s，快充与 CV 尾段保持
		// 15s；静置计时在充电/放电/会话进行中清零。
		st := p.SampleState()
		if status == "Charging" || status == "Discharging" || st.SessionActive {
			idleSince = time.Time{}
		} else if idleSince.IsZero() {
			idleSince = time.Now()
		}
		var idle time.Duration
		if !idleSince.IsZero() {
			idle = time.Since(idleSince)
		}
		step := sampling.Interval(status, st, idle)
		if step != curStep {
			ticker.Reset(step)
			a.appendLog("[采样] 步长 %s→%s（status=%s cap=%d%% I=%dmA 会话=%d）",
				curStep, step, status, st.Cap, st.CurrentUA/1000, boolToInt(st.SessionActive))
			curStep = step
		}

		// 结算发生在状态翻转后的去抖拍（Tick 用 SessionSettled 标记），那一拍
		// status 早已稳定；不在这里补一次刷新，模块描述里的「实测」会落后一整个
		// 充放电周期（要等下次插拔或 refreshEveryTicks 拍）。
		if changed || count >= refreshEveryTicks || outcome.SessionSettled ||
			time.Since(lastRefresh) >= refreshDescEvery {
			if err := a.refreshPruned(); err != nil {
				a.reportFailure("refresh_fail", "刷新描述失败："+err.Error(), err.Error())
			}
			lastRefresh = time.Now()
			count = 0
		}
	}
	return nil
}

// reportFailure 把一次失败同时落 events、日志与 stderr：eventDetail 是 events
// 表的排障明细，logMsg 是日志与 stderr 的完整文案。上报自身不返回错误——
// 日志与 events 永远不影响主链路。
func (a *app) reportFailure(kind, logMsg, eventDetail string) {
	_ = a.st.InsertEvent(kind, eventDetail)
	a.appendLog("%s", logMsg)
	fmt.Fprintln(os.Stderr, logMsg)
}

// reportTickFailure 处理一次 tick 连败并返回新的连败数：tickStrike 判死（结算类
// 错误连败到 settleRetryMax，或普通错误连败到 tickFailMax）时经 fatalf 落
// tick_fatal 事件并退出（码 1，由 service.sh 的监督循环按退避重启）；结算类
// 错误在判死前先按 5s/20s 退避原地重试——数据库瞬时锁冲突/磁盘抖动不需要把
// 进程杀掉重来。
func (a *app) reportTickFailure(prev int, msg string, err error) int {
	streak, dead := tickStrike(prev, err)
	if dead {
		fatalf(a, "%s，连续 %d 次", msg, streak)
	}
	a.reportFailure("tick_error", msg, msg)
	var se *SettleError
	if errors.As(err, &se) {
		delay := settleRetryBackoff(streak)
		_ = a.st.InsertEvent("settle_retry", fmt.Sprintf(
			"结算失败第 %d 次，%s 后重试：%s", streak, delay, msg))
		time.Sleep(delay)
	}
	return streak
}

// settleRetryMax 是结算类错误在退出前的最大尝试次数：配合 settleRetryBackoff
// 覆盖约 85 秒的瞬时故障窗口；仍失败说明是持久故障（磁盘满/库损坏），交给
// service.sh 的监督循环按退避重启并留下 tick_fatal 事件。
const settleRetryMax = 3

// settleRetryBackoff 返回第 n 次结算失败后的等待时长（5s/20s/60s 递增）。
func settleRetryBackoff(n int) time.Duration {
	switch {
	case n <= 1:
		return 5 * time.Second
	case n == 2:
		return 20 * time.Second
	default:
		return 60 * time.Second
	}
}

func tickStrike(prev int, err error) (int, bool) {
	var se *SettleError
	if errors.As(err, &se) {
		n := prev + 1
		return n, n >= settleRetryMax
	}
	// sysfs 暂时性错误不计入连续失败（suspend/resume 竞态等瞬态问题）
	var st *SysfsTransient
	if errors.As(err, &st) {
		return prev, false
	}
	n := prev + 1
	return n, n >= tickFailMax
}

// appendLog 向 <moddir>/data/batteryd.log 追加一行带时间戳的排障日志；
// 超过 maxLogBytes 时收敛为保尾 128KB 的环形语义。日志永远不影响主链路，
// 任何内部错误均静默吞掉。
func (a *app) appendLog(format string, args ...any) {
	appendDaemonLog(a.moddir, format, args...)
}

// appendDaemonLog 是 appendLog 的包级实现：daemon 入口在 newApp 之前（抢锁、
// 回收旧进程）就需要写日志，那时还没有 app。
func appendDaemonLog(moddir, format string, args ...any) {
	path := filepath.Join(moddir, "data", logFile)
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return // 日志永远不影响主链路
	}
	st, _ := f.Stat()
	if st != nil && st.Size() > maxLogBytes {
		f.Close()
		trimLog(path)
		f, err = os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return
		}
	}
	defer f.Close()
	fmt.Fprintf(f, "[%s] %s\n", localNow().Format("01-02 15:04:05"), fmt.Sprintf(format, args...))
}

func trimLog(path string) {
	data, err := os.ReadFile(path)
	if err != nil || len(data) <= keepTailBytes {
		return
	}
	idx := bytes.IndexByte(data[len(data)-keepTailBytes:], '\n')
	if idx < 0 {
		idx = 0
	}
	tail := data[len(data)-keepTailBytes+idx:]
	_ = os.WriteFile(path, append([]byte("[truncated]\n"), tail...), 0o644)
}

func fatalf(a *app, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	_ = a.st.InsertEvent("tick_fatal", msg)
	a.appendLog("%s", msg)
	fmt.Fprintln(os.Stderr, msg)
	os.Exit(1)
}

func runOnce() error {
	a, err := newApp()
	if err != nil {
		return err
	}
	defer a.st.Close()
	a.repairDuplicatesIfStale()

	d, snap, err := a.stats()
	if err != nil {
		return err
	}
	if err := a.refreshWith(d, snap); err != nil {
		return err
	}

	// 放电记录摘要（初步观测通道）：取最近一次会话
	var dis *DischargeRow
	if disRows, derr := a.st.RecentDischarge(1); derr == nil && len(disRows) > 0 {
		dis = &disRows[0]
	}
	fmt.Print(onceText(d, snap, dis))
	return nil
}

// onceText 生成 `batteryd once` 的面向用户输出（按界面语言本地化）。
// 抽成不碰设备的纯函数便于单测；dis 为最近一次放电会话，可为 nil。
// 内部日志/events/stderr 不经过这里，保持中文。
func onceText(d Design, snap Snapshot, dis *DischargeRow) string {
	var b strings.Builder
	if d.HasDesign {
		fmt.Fprintln(&b, uiKV("出厂设计容量", "Design capacity", fmt.Sprintf("%d mAh", d.DesignMah)))
	}
	if d.HasFull {
		fmt.Fprintln(&b, uiKV("满充容量", "Full charge capacity", fmt.Sprintf("%d mAh", d.FullMah)))
	}
	if d.HasCycles {
		fmt.Fprintln(&b, uiKV("循环次数", "Cycle count", fmt.Sprintf("%d", d.Cycles)))
	}
	if d.HasPct {
		fmt.Fprintln(&b, uiKV("内核健康", "Kernel health", fmt.Sprintf("%d%%", d.Pct)))
	}
	estText := uiText("学习期", "Learning period")
	if snap.EstUAh != nil {
		estText = fmt.Sprintf("%d mAh", *snap.EstUAh/1000)
		if uiLang() == langEn {
			// 英文单复数：1 次有效会话时不能写 "1 valid sessions"
			noun := "valid sessions"
			if snap.Samples == 1 {
				noun = "valid session"
			}
			estText += fmt.Sprintf(" (%d %s)", snap.Samples, noun)
		} else {
			estText += fmt.Sprintf("（%d次有效会话）", snap.Samples)
		}
	}
	fmt.Fprintln(&b, uiKV("实测估算", "Measured estimate", estText))
	if snap.SigmaMah != nil {
		fmt.Fprintln(&b, uiKV("估计不确定度", "Estimate uncertainty", fmt.Sprintf("±%.0f mAh", *snap.SigmaMah)))
	}
	if math.IsNaN(snap.CycleEquiv) || math.IsInf(snap.CycleEquiv, 0) {
		fmt.Fprintln(&b, uiKV("循环当量", "Cycle equivalent", "--"))
	} else {
		fmt.Fprintln(&b, uiKV("循环当量", "Cycle equivalent", fmt.Sprintf("%.2f", snap.CycleEquiv)))
	}
	resText := uiText("采集中", "Collecting")
	if snap.RMoh != nil {
		resText = fmt.Sprintf("%.1f mΩ", *snap.RMoh)
	}
	fmt.Fprintln(&b, uiKV("内阻", "Internal resistance", resText))
	if dis != nil {
		body := uiText(
			fmt.Sprintf("%d→%d%% 放出 %d mAh", dis.StartCap, dis.EndCap, dis.UAh/1000),
			fmt.Sprintf("%d→%d%% released %d mAh", dis.StartCap, dis.EndCap, dis.UAh/1000),
		)
		if dis.Implied != nil {
			body += uiText(
				fmt.Sprintf("（隐含 %d mAh）", *dis.Implied/1000),
				fmt.Sprintf(" (implied %d mAh)", *dis.Implied/1000),
			)
		}
		fmt.Fprintln(&b, uiKV("放电记录", "Discharge record", body))
	}
	if snap.TempC != nil {
		tempText := fmt.Sprintf("%.1f℃", *snap.TempC)
		if uiLang() == langEn {
			tempText = fmt.Sprintf("%.1f°C", *snap.TempC)
		}
		fmt.Fprintln(&b, uiKV("电池温度", "Battery temperature", tempText))
	}
	return b.String()
}

func runJson() error {
	a, err := newAppReadOnly()
	if err != nil {
		return err
	}
	defer a.st.Close()

	d, snap, err := a.stats()
	if err != nil {
		return err
	}
	recent, err := a.st.RecentEstimatesSince(batteryGenStart(a.st), jsonEstimateLimit)
	if err != nil {
		return err
	}
	sessRows, err := a.st.RecentSessions(jsonRecentLimit)
	if err != nil {
		return err
	}
	restRows, err := a.st.RecentRestPoints(jsonRecentLimit)
	if err != nil {
		return err
	}
	ccctRows, err := a.st.RecentCCCT(jsonRecentLimit)
	if err != nil {
		return err
	}
	icaRows, err := a.st.RecentICAPeaks(jsonRecentLimit)
	if err != nil {
		return err
	}
	disRows, err := a.st.RecentDischarge(jsonRecentLimit)
	if err != nil {
		return err
	}
	sess := convSessions(sessRows)
	rests := convRestPoints(restRows)
	ccct := convCCCT(ccctRows)
	icaPeaks := convICAPeaks(icaRows)
	disch := convDischarges(disRows)
	n, err := a.st.CountSamples()
	if err != nil {
		return err
	}
	sessN, err := a.st.CountSessions()
	if err != nil {
		return err
	}
	snap.SessionsN = sessN
	now := localNow()
	// live：实时节点 + 进行中会话；daemon：守护进程心跳。两者读不到时各自省略
	live := a.buildLiveInfo(now.Unix())
	daemon := a.daemonStatus(now.Unix())
	b, err := RenderJSON(channel, d, snap, recent, sess, rests, ccct, icaPeaks, disch, live, daemon, n, now)
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}
