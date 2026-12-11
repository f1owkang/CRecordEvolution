package main

import (
	"charging_record/internal/calibration"
	"charging_record/internal/device"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// SysFS 节点发现由 internal/device 提供；本文件保留类型/错误别名、兼容入口
// 与仍与设计容量耦合的设备树（DTB）读取。
type SysFS = device.SysFS

var ErrNodeNotFound = device.ErrNodeNotFound

const batterySupplyFile = device.BatterySupplyFile

// readBatterySupplyPref 读取 data/battery_supply 厂商兼容配置。
func readBatterySupplyPref(dataDir string) string { return device.ReadBatterySupplyPref(dataDir) }

// readBatteryText 读取已选电池的可选文本属性。内核以 Unknown 表示未知技术。
func readBatteryText(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	value := diagClean(string(data), diagFieldMax)
	if strings.EqualFold(value, "Unknown") {
		return ""
	}
	return value
}

// batteryTechnologyLabel 把内核 technology 节点按 ABI 合法值做大小写归一。
// 内核只承认 "Unknown/NiMH/Li-ion/Li-poly/LiFe/NiCd/LiMn/PbAc/NiZn/RAM/ZnAr"
// 这几档（drivers/power/supply/power_supply_sysfs.c），厂商驱动常写成
// "li-ion"、全大写或带空格；这类值原来原样透传，同一份数据在不同机型上
// 大小写不一致。**不在这个列表里的值原样返回**——部分厂商确实会写自定义
// 化学体系（例如 "Si/C Li-Ion"），不能把它当成非法值丢掉。
func batteryTechnologyLabel(value string) string {
	value = strings.TrimSpace(value)
	for _, canonical := range batteryTechnologies {
		if strings.EqualFold(value, canonical) {
			return canonical
		}
	}
	return value
}

var batteryTechnologies = []string{
	"NiMH", "Li-ion", "Li-poly", "LiFe", "NiCd", "LiMn", "PbAc", "NiZn", "RAM", "ZnAr",
}

const (
	maxCurrentUA          = calibration.MaxCurrentUA
	microUnitChargeMinUAh = calibration.MicroUnitChargeMinUAh
)

// 量纲归一由 internal/calibration 提供，本文件保留 cmd 侧别名与薄包装。
func NormCurrentUA(raw int64) int64 { return calibration.NormCurrentUA(raw) }
func NormCurrentUAWithFull(raw, chargeFullUAh int64) int64 {
	return calibration.NormCurrentUAWithFull(raw, chargeFullUAh)
}
func normCounterUAh(raw, chargeFullUAh, capPct int64) int64 {
	return calibration.NormCounterUAh(raw, chargeFullUAh, capPct)
}
func counterUnitDecided(raw, chargeFullUAh, capPct int64) (int64, bool) {
	return calibration.CounterUnitDecided(raw, chargeFullUAh, capPct)
}
func NormTempC(raw int64) float64 { return calibration.NormTempC(raw) }

// dtbCapacityDirs 设备树根目录候选，按「真实路径优先」排列。多数内核把
// /proc/device-tree 做成指向 /sys/firmware/devicetree/base 的符号链接，而
// toybox/部分 busybox 的 find 默认不跟随起始路径的符号链接，直接搜索
// /proc/device-tree 会返回空（issue #14 在 vivo V2463A 上实测）。
var dtbCapacityDirs = []string{
	"/sys/firmware/devicetree/base",
	"/proc/device-tree",
}

// dtbFind 执行 find，可注入供测试替换。
var dtbFind = func(bin string, args ...string) ([]byte, error) {
	return exec.Command(bin, args...).Output()
}

// readDTBatteryCapacity 从设备树读取 vivo,bat-capacity-mah（µAh）。
// VIVO/iQOO 等设备不把与 charge_counter 同口径的设计容量暴露到 sysfs，
// 但设备树中有此值；部分机型 sysfs 的 charge_full_design 是电池标签容量
// （不同口径），调用方用本值做交叉校验（见 design.go）。
func readDTBatteryCapacity() (int64, error) {
	for _, dir := range dtbCapacityDirs {
		if _, err := os.Stat(dir); err != nil {
			continue // 真实目录不存在时没必要跑 find（/proc/device-tree 的链接目标缺失）
		}
		out, err := findDTBCapacity(dir)
		if err != nil {
			continue
		}
		if v, ok := readDTBCapacityPaths(parseDTBFindOutput(out)); ok {
			return v, nil
		}
	}
	return 0, fmt.Errorf("设备树中未找到 bat-capacity-mah")
}

// findDTBCapacity 用 find 搜索设备树，返回 find 的原始输出（每行一个路径）。
// find 走绝对路径优先：守护进程由 service.sh exec 启动，PATH 未必含
// /system/bin；失败再退回 PATH 查找。-H 允许起始路径是符号链接；个别 ROM 的
// find 不认 -H 时回退不带 -H 的调用，避免为了兼容反而读不到。
func findDTBCapacity(dir string) ([]byte, error) {
	var lastErr error
	for _, args := range [][]string{
		{"-H", dir, "-name", "*bat-capacity-mah"},
		{dir, "-name", "*bat-capacity-mah"},
	} {
		for _, bin := range []string{"/system/bin/find", "find"} {
			out, err := dtbFind(bin, args...)
			if err == nil {
				return out, nil
			}
			lastErr = err
		}
	}
	return nil, lastErr
}

// parseDTBFindOutput 把 find 输出拆成路径列表（跳过空行）。
func parseDTBFindOutput(out []byte) []string {
	var paths []string
	for _, line := range strings.Split(string(out), "\n") {
		if p := strings.TrimSpace(line); p != "" {
			paths = append(paths, p)
		}
	}
	return paths
}

// readDTBCapacityPaths 逐个读取设备树属性，返回首个有效值（µAh）。
// 设备树属性是 big-endian 32 位整数，单位 mAh（0x0C94 = 3220 ⇒ 3220000µAh）。
// 值必须落在合理容量范围：同名的字符串属性（"3220" 的 ASCII 会被读成
// 0x33323230）或其它脏属性一律跳过，避免把垃圾值当设计容量放大 1000 倍。
func readDTBCapacityPaths(paths []string) (int64, bool) {
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil || len(data) < 4 {
			continue
		}
		v := binary.BigEndian.Uint32(data[:4])
		if v < dtbCapacityMinMah || v > dtbCapacityMaxMah {
			continue
		}
		return int64(v) * 1000, true
	}
	return 0, false
}

const (
	// 设备树容量属性的合理范围（mAh）：手机电池，超出即视为非数值属性/脏值。
	dtbCapacityMinMah = 100
	dtbCapacityMaxMah = 30000
)
