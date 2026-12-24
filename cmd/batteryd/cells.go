// 电池拓扑识别：区分「物理电芯数量」与「内核电压上报口径」。
//
// 现有实现只看 voltage_now 是否 >5V，覆盖不到两类设备：
//   - 串联双电芯但内核只上报单芯电压（voltage_now≈4.2V）：不能被判成 2 串，
//     否则 CCCT/ICA 电压窗翻倍、尾段压降门限翻倍，特征采集全哑；
//   - 单电芯但电压长期贴近 4.5V 的高压电芯：不能被误判成 2 串。
//
// 三种证据分开使用：
//   - Report（上报口径）：决定所有电压阈值该不该乘倍数。依据 voltage_max /
//     voltage_min / voltage_now > 5V；可由 data/voltage_cells 人工覆盖。
//   - Physical（物理电芯数）：只用于展示/诊断，不能拿去缩放单芯电压阈值。
//     依据 data/cells 人工指定、上报口径为串联、或设计容量口径分歧（标签容量
//     vs 单芯电荷量，见 design.go）。
//   - 厂商兼容配置：data/battery_supply 指定电池设备目录（sysfs.go）。
//
// 阈值沿用 5V：单芯截止 4.45~4.53V，串联最低 ≈2×3.4V=6.8V，两侧余量充足。
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// cellsFile 人工指定物理电芯数（1/2），只影响展示与诊断。
	cellsFile = "cells"
	// voltageCellsFile 人工指定电压上报口径（1=单芯电压，2=串联总电压），
	// 影响 CCCT/ICA 电压窗、尾段压降与 ML 电压归一化。用于自动识别错误的机型。
	voltageCellsFile = "voltage_cells"
	// cellSeriesThresholdUV 判「电压上报的是串联总电压」的阈值（5V，勿改：
	// 4.5V 会误伤高压单电芯）。
	cellSeriesThresholdUV int64 = 5_000_000
	// kvCellInfoLog 上次落 cell 事件的识别结果：json/once 每次启动都会重检，
	// 只在变化时写事件，避免 events 表随 WebUI 轮询膨胀。
	kvCellInfoLog = "cell_info_log"

	// 物理电芯数的依据取值（进 diag/事件/JSON，前端按 key 映射文案）。
	cellSrcManual         = "manual"
	cellSrcSerialVoltage  = "serial_voltage"
	cellSrcDesignMismatch = "design_mismatch"
	cellSrcModel          = "model"
	cellSrcUnknown        = "unknown"
	// 电压上报口径的依据取值。
	cellSrcVMax          = "vmax"
	cellSrcVMin          = "vmin"
	cellSrcVNow          = "vnow"
	cellSrcSingleVoltage = "single_voltage"
)

// CellInfo 是电池拓扑识别结果：Physical 为物理电芯数（0=未知），Report 为
// 电压上报口径的串联倍数（1 或 2）。PhysicalSrc/VoltageSrc 分别是两项的依据
// （人工指定或具体证据），VoltageNote 保留判定口径时的节点读数。
// AutoPhysical/AutoReport 是排除人工覆盖后的自动识别结果，与手动指定结果
// 分别记录：设置页要显示「自动识别（当前为 X）」，诊断要能看出自动识别是否有效。
type CellInfo struct {
	Physical     int
	Report       int
	PhysicalSrc  string
	VoltageSrc   string
	VoltageNote  string
	AutoPhysical int
	AutoReport   int
}

// String 返回稳定的识别指纹，用于事件去重与日志。
func (c CellInfo) String() string {
	return fmt.Sprintf("%d/%d/%s/%s/%d/%d",
		c.Physical, c.Report, c.physicalSrc(), c.voltageSrc(), c.AutoPhysical, c.AutoReport)
}

func (c CellInfo) physicalSrc() string {
	if c.PhysicalSrc == "" {
		return cellSrcUnknown
	}
	return c.PhysicalSrc
}

func (c CellInfo) voltageSrc() string {
	if c.VoltageSrc == "" {
		return cellSrcUnknown
	}
	return c.VoltageSrc
}

// DiagNote 返回 diag 用的紧凑描述；Physical 未知时显示 ?。两项依据分开给出，
// 收到反馈时可直接判断物理电芯数与电压口径各自来自哪里。
func (c CellInfo) DiagNote() string {
	phys := "?"
	if c.Physical > 0 {
		phys = strconv.Itoa(c.Physical)
	}
	report := c.Report
	if report <= 0 {
		report = 1
	}
	note := fmt.Sprintf("cells=%s/%d physical_src=%s voltage_src=%s",
		phys, report, c.physicalSrc(), c.voltageSrc())
	if c.PhysicalSrc == cellSrcManual || c.VoltageSrc == cellSrcManual {
		autoPhys := "?"
		if c.AutoPhysical > 0 {
			autoPhys = strconv.Itoa(c.AutoPhysical)
		}
		note += fmt.Sprintf(" physical_auto=%s voltage_auto=%d", autoPhys, c.AutoReport)
	}
	if c.VoltageNote != "" {
		note += " " + c.VoltageNote
	}
	return note
}

// readCellOverride 读 data/cells 或 data/voltage_cells（只接受 1 或 2）。
// 文件缺失/内容非法时 ok=false（按未配置处理，不阻断启动）。
func readCellOverride(dataDir, name string) (int, bool) {
	data, err := os.ReadFile(filepath.Join(dataDir, name))
	if err != nil {
		return 0, false
	}
	v, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || (v != 1 && v != 2) {
		return 0, false
	}
	return v, true
}

// readOptionalCellNode 只在本机电池设备里读可选节点（voltage_max/min 等），
// 缺失时返回 ok=false：不走全树兜底，避免每次拓扑检测都遍历 /sys/devices。
func readOptionalCellNode(fs SysFS, name string) (int64, bool) {
	path, err := fs.FindNodeLocal(name)
	if err != nil {
		return 0, false
	}
	v, err := fs.ReadInt(path)
	if err != nil {
		return 0, false
	}
	return v, true
}

var productModel = sync.OnceValue(func() string { return diagGetprop("ro.product.model") })

// 真我 GT7 Pro 的 6500 mAh 为两颗 3250 mAh 的等效容量，电压口径仍由节点决定。
func (c CellInfo) withProduct(model, manufacturer string) CellInfo {
	if c.Physical == 0 && strings.EqualFold(model, "RMX5010") && strings.EqualFold(manufacturer, "realme") {
		c.Physical, c.PhysicalSrc = 2, cellSrcModel
	}
	return c
}

// voltageEvidence 按节点读数判定电压上报口径（不含人工覆盖）：返回串联倍数、
// 依据与读数备注。
func voltageEvidence(fs SysFS) (report int, src, note string) {
	// 优先以 voltage_now 所在设备目录为锚点，一次性读三个电压节点：
	// 每次 json 轮询都要跑检测，避免为每个可选节点各枚举一遍 power_supply。
	vmax, okMax := int64(0), false
	vmin, okMin := int64(0), false
	vnow, okNow := int64(0), false
	if p, err := fs.FindNodeLocal("voltage_now"); err == nil {
		if v, e := fs.ReadInt(p); e == nil {
			vnow, okNow = v, true
		}
		dir := filepath.Dir(p)
		if v, e := fs.ReadInt(filepath.Join(dir, "voltage_max")); e == nil {
			vmax, okMax = v, true
		}
		if v, e := fs.ReadInt(filepath.Join(dir, "voltage_min")); e == nil {
			vmin, okMin = v, true
		}
	} else {
		// 没有 voltage_now 的非常规布局：退回逐节点探测（仍不走全树兜底）。
		vmax, okMax = readOptionalCellNode(fs, "voltage_max")
		vmin, okMin = readOptionalCellNode(fs, "voltage_min")
		vnow, okNow = readOptionalCellNode(fs, "voltage_now")
	}
	switch {
	case okMax && vmax > cellSeriesThresholdUV:
		return 2, cellSrcVMax, fmt.Sprintf("vmax=%dmV", vmax/1000)
	case okMin && vmin > cellSeriesThresholdUV:
		return 2, cellSrcVMin, fmt.Sprintf("vmin=%dmV", vmin/1000)
	case okNow && vnow > cellSeriesThresholdUV:
		return 2, cellSrcVNow, fmt.Sprintf("vnow=%dmV", vnow/1000)
	default:
		return 1, cellSrcSingleVoltage, ""
	}
}

// physicalCells 按「上报口径 > 设计容量口径分歧」推导物理电芯数（不含机型
// 补充与人工覆盖）。report 为串联倍数，design 传入已裁决的设计容量结果。
func physicalCells(report int, design DesignChoice) (int, string) {
	switch {
	case report > 1:
		return report, cellSrcSerialVoltage
	case design.Mismatch && design.DtbUAh > 0:
		// vivo/iQOO 现场：sysfs 报电池标签容量、设备树给出单芯电荷量，
		// 只有双电芯整包才会出现这种 1.x 倍的分歧。
		return 2, cellSrcDesignMismatch
	default:
		return 0, cellSrcUnknown
	}
}

// applyProductModel 在缺少其它证据时用已确认机型补全物理电芯数；getprop 只在
// 型号命中时才跑，避免每次 json 轮询都起进程。
func applyProductModel(info CellInfo) CellInfo {
	if info.Physical != 0 || !strings.EqualFold(productModel(), "RMX5010") {
		return info
	}
	return info.withProduct(productModel(), diagGetprop("ro.product.manufacturer"))
}

// detectCells 综合电压节点、设计容量口径与人工配置识别电池拓扑。design 传入
// 已裁决的设计容量结果（可为零值）：sysfs 与设备树分歧说明本机是「标签容量 +
// 单芯电荷量」的双电芯机型，可作为物理电芯数的弱证据。
func detectCells(fs SysFS, dataDir string, design DesignChoice) CellInfo {
	report, vsrc, vnote := voltageEvidence(fs)
	info := CellInfo{Report: report, VoltageSrc: vsrc, VoltageNote: vnote}
	info.Physical, info.PhysicalSrc = physicalCells(report, design)
	info = applyProductModel(info)
	info.AutoReport, info.AutoPhysical = info.Report, info.Physical

	// 人工覆盖最后生效：电压口径被改写时物理电芯按新口径重新推导（保持
	// 「口径 > 设计分歧 > 机型」的优先级），物理电芯的人工指定优先级最高。
	if v, ok := readCellOverride(dataDir, voltageCellsFile); ok {
		info.Report, info.VoltageSrc, info.VoltageNote = v, cellSrcManual, ""
		if _, manual := readCellOverride(dataDir, cellsFile); !manual {
			info.Physical, info.PhysicalSrc = physicalCells(v, design)
			info = applyProductModel(info)
		}
	}
	if v, ok := readCellOverride(dataDir, cellsFile); ok {
		info.Physical, info.PhysicalSrc = v, cellSrcManual
	}
	return info
}

// logCellInfoOnce 只在识别结果变化时落一条 dual_cell 事件（读取/诊断进程不
// 调用；daemon 启动与周期重检调用）。写库失败静默。
func logCellInfoOnce(st *Store, info CellInfo, supply string) {
	want := info.String() + "|" + supply
	if cur, ok := st.KVGet(kvCellInfoLog); ok && cur == want {
		return
	}
	if err := st.KVSet(kvCellInfoLog, want); err != nil {
		return
	}
	detail := fmt.Sprintf("物理电芯=%s 依据=%s 上报口径=%d 依据=%s",
		cellPhysText(info.Physical), info.physicalSrc(), info.Report, info.voltageSrc())
	if info.PhysicalSrc == cellSrcManual || info.VoltageSrc == cellSrcManual {
		detail += fmt.Sprintf(" 自动识别=物理%s/上报%d", cellPhysText(info.AutoPhysical), info.AutoReport)
	}
	if info.VoltageNote != "" {
		detail += " " + info.VoltageNote
	}
	if supply != "" {
		detail += " 设备=" + filepath.Base(supply)
	}
	_ = st.InsertEvent("dual_cell", detail)
}

// cellPhysText 把物理电芯数渲染为诊断文本（0=未知）。
func cellPhysText(n int) string {
	if n <= 0 {
		return "未知"
	}
	return strconv.Itoa(n)
}

// cellsClearTargets 把 `cells clear` 的目标映射成要删除的配置文件；纯函数。
// 物理电芯与电压口径必须能分别恢复自动识别，只清一项时另一项保留。
func cellsClearTargets(target string) ([]string, error) {
	switch target {
	case "all":
		return []string{cellsFile, voltageCellsFile}, nil
	case "physical":
		return []string{cellsFile}, nil
	case "voltage":
		return []string{voltageCellsFile}, nil
	default:
		return nil, fmt.Errorf("未知清除目标 %q（physical|voltage|all）", target)
	}
}

// clearCellOverrides 删除指定的人工配置文件；文件本来不存在视为成功。
func clearCellOverrides(dataDir string, names []string) error {
	var errs []string
	for _, name := range names {
		if err := os.Remove(filepath.Join(dataDir, name)); err != nil && !os.IsNotExist(err) {
			errs = append(errs, err.Error())
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("清除电芯配置失败：%s", strings.Join(errs, "；"))
	}
	return nil
}

// statusDesign 为 `cells status` 解析设计容量裁决：与 json/diag 走同一套只读
// 口径（手动覆盖 > 持久化裁决 > sysfs/设备树缓存），否则 status 会在
// vivo/iQOO 上把「设计容量分歧」证据判成未知，与 json 的物理电芯数不一致。
// 库打不开（未安装/未初始化）时返回零值，status 退化为只看电压与人工配置。
func statusDesign(fs SysFS, dataDir string) DesignChoice {
	st, err := OpenStoreReadOnly(filepath.Join(dataDir, "battery.db"))
	if err != nil {
		return DesignChoice{}
	}
	defer st.Close()
	sysfsUAh := int64(0)
	if node, err := fs.FindNode("charge_full_design"); err == nil {
		if v, rerr := fs.ReadInt(node); rerr == nil {
			sysfsUAh = v
		}
	}
	anchorUAh := int64(0)
	if v, ok := readRawNodeValue(fs, "charge_full"); ok {
		anchorUAh = v
	}
	if anchorUAh <= 0 {
		anchorUAh = kvInt(st, kvKeyEmaUAh)
	}
	return resolveDesignCapacity(st, dataDir, sysfsUAh, anchorUAh, time.Now().Unix(), false)
}

// runCells 实现 `batteryd cells [status|set <1|2>|voltage <1|2>|clear [physical|voltage|all]]`：
// 查看/修改电池拓扑配置（data/cells 物理电芯数、data/voltage_cells 上报口径）。
func runCells(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("定位可执行文件失败：%w", err)
	}
	dataDir := filepath.Join(deriveModdir(exe), "data")
	fs := SysFS{Prefer: readBatterySupplyPref(dataDir)}

	writeCellFile := func(name string, v int) error {
		if err := os.MkdirAll(dataDir, 0o755); err != nil {
			return fmt.Errorf("创建数据目录失败：%w", err)
		}
		if err := atomicWriteFile(filepath.Join(dataDir, name), []byte(strconv.Itoa(v)+"\n"), 0o644); err != nil {
			return fmt.Errorf("写入 %s 失败：%w", name, err)
		}
		return nil
	}
	parse12 := func(text string) (int, error) {
		v, err := strconv.Atoi(strings.TrimSpace(text))
		if err != nil || (v != 1 && v != 2) {
			return 0, fmt.Errorf("电芯数必须是 1 或 2，收到 %q", text)
		}
		return v, nil
	}

	if len(args) == 0 || args[0] == "status" {
		info := detectCells(fs, dataDir, statusDesign(fs, dataDir))
		fmt.Printf("物理电芯=%s  依据=%s  自动识别=%s\n",
			cellPhysText(info.Physical), info.physicalSrc(), cellPhysText(info.AutoPhysical))
		fmt.Printf("电压上报口径=%d  依据=%s  自动识别=%d\n",
			info.Report, info.voltageSrc(), info.AutoReport)
		if supply := fs.BatterySupply(); supply != "" {
			fmt.Printf("电池设备=%s\n", supply)
		}
		fmt.Println("修改：cells set <1|2>（物理电芯）/ cells voltage <1|2>（上报口径）/ cells clear [physical|voltage|all]")
		return nil
	}
	switch args[0] {
	case "set", "voltage":
		if len(args) != 2 {
			return fmt.Errorf("用法: batteryd cells set <1|2> | voltage <1|2>")
		}
		v, err := parse12(args[1])
		if err != nil {
			return err
		}
		name := cellsFile
		if args[0] == "voltage" {
			name = voltageCellsFile
		}
		if err := writeCellFile(name, v); err != nil {
			return err
		}
		fmt.Printf("已把 %s 设为 %d（once 立即生效；daemon 在下次状态变化/周期重检时采用）\n", name, v)
		return nil
	case "clear":
		target := "all"
		if len(args) == 2 {
			target = args[1]
		} else if len(args) > 2 {
			return fmt.Errorf("用法: batteryd cells clear [physical|voltage|all]")
		}
		names, err := cellsClearTargets(target)
		if err != nil {
			return err
		}
		if err := clearCellOverrides(dataDir, names); err != nil {
			return err
		}
		switch target {
		case "physical":
			fmt.Println("已恢复物理电芯数的自动识别（电压上报口径保持不变）")
		case "voltage":
			fmt.Println("已恢复电压上报口径的自动识别（物理电芯数保持不变）")
		default:
			fmt.Println("已恢复自动识别电芯拓扑")
		}
		return nil
	default:
		return fmt.Errorf("未知 cells 子命令 %q（status|set|voltage|clear）", args[0])
	}
}
