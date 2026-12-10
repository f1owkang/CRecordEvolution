// Package device 负责 power_supply 设备级节点发现与读取：先识别完整的电池
// 设备（type=Battery、电池专属属性打分），再从该设备目录读取属性；厂商兼容
// 配置 data/battery_supply 优先。纯 I/O，不依赖数据库/估算逻辑。
package device

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

var ErrNodeNotFound = errors.New("sysfs 节点未找到")

const (
	defaultPowerSupplyBase = "/sys/class/power_supply"
	defaultDevicesRoot     = "/sys/devices"
)

// SysFS 封装 power_supply sysfs 节点查找与整数读取；Base/Devices 为空时用默认路径。
// Prefer 是厂商兼容配置（data/battery_supply）：优先使用的电池设备目录名
// （相对 Base）或绝对路径，用于自动识别选错设备的机型。
type SysFS struct {
	Base    string
	Devices string
	Prefer  string
}

func (s SysFS) base() string {
	if s.Base != "" {
		return s.Base
	}
	return defaultPowerSupplyBase
}

func (s SysFS) devicesRoot() string {
	if s.Devices != "" {
		return s.Devices
	}
	return defaultDevicesRoot
}

// batteryOnlyNodes 是只有电池设备才具备的属性（充电器/USB/无线供电没有）；
// sharedNodes 是电源类设备普遍具备的属性，只作弱证据。设备级识别按「type 是
// Battery」为强证据、电池专属属性为次强证据打分，避免拿 /sys/devices 里第一个
// 同名文件去读别的电源设备。
var (
	batteryOnlyNodes = []string{
		"capacity", "charge_full", "charge_full_design", "charge_counter",
		"temp", "health", "cycle_count", "battery_cycle",
	}
	sharedPowerNodes = []string{"status", "current_now", "voltage_now", "voltage_max", "voltage_min"}
)

// batterySupply 是一个候选电池设备目录及其识别得分。
type batterySupply struct {
	Path  string
	Name  string
	Score int
}

// readTextFile 读一个 sysfs 文本节点并去掉首尾空白；失败返回空串。
func readTextFile(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// fileExists 判断 sysfs 节点是否存在（只 stat，不读内容）。
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// supplyScore 给一个 power_supply 目录打分：type=Battery 是强证据（+1000），
// 电池专属属性每个 +10，通用电源属性每个 +1，目录名 battery 额外 +100。
// 只有得分 ≥10（至少一个电池专属属性）或 type=Battery 才视为电池候选。
func (s SysFS) supplyScore(dir string) int {
	score := 0
	if strings.EqualFold(readTextFile(filepath.Join(dir, "type")), "Battery") {
		score += 1000
	}
	for _, n := range batteryOnlyNodes {
		if fileExists(filepath.Join(dir, n)) {
			score += 10
		}
	}
	for _, n := range sharedPowerNodes {
		if fileExists(filepath.Join(dir, n)) {
			score++
		}
	}
	if strings.EqualFold(filepath.Base(dir), "battery") {
		score += 100
	}
	return score
}

// batterySupplies 枚举 /sys/class/power_supply 下的电池设备，按得分从高到低
// 排序（同分按名字稳定排序）。得分 <10 的电源设备（usb/ac/wireless 等）被剔除。
func (s SysFS) batterySupplies() []batterySupply {
	entries, err := os.ReadDir(s.base())
	if err != nil {
		return nil
	}
	out := make([]batterySupply, 0, len(entries))
	for _, e := range entries {
		// /sys/class/power_supply/<name> 在真实内核上通常是指向设备目录的符号
		// 链接：DirEntry.IsDir() 对链接返回 false，必须用 os.Stat 跟随链接，
		// 否则会跳过所有电池设备。
		path := filepath.Join(s.base(), e.Name())
		info, statErr := os.Stat(path)
		if statErr != nil || !info.IsDir() {
			continue
		}
		if score := s.supplyScore(path); score >= 10 {
			out = append(out, batterySupply{Path: path, Name: e.Name(), Score: score})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// nodeDirs 返回节点解析的目录优先级：厂商配置（Prefer）→ 电池设备候选（按得分）。
func (s SysFS) nodeDirs() []string {
	var dirs []string
	if p := strings.TrimSpace(s.Prefer); p != "" {
		if !filepath.IsAbs(p) {
			p = filepath.Join(s.base(), p)
		}
		dirs = append(dirs, p)
	}
	for _, b := range s.batterySupplies() {
		if len(dirs) > 0 && dirs[len(dirs)-1] == b.Path {
			continue
		}
		dirs = append(dirs, b.Path)
	}
	return dirs
}

// BatterySupply 返回当前优先使用的电池设备目录（诊断/自检用）；无候选时为空。
func (s SysFS) BatterySupply() string {
	dirs := s.nodeDirs()
	if len(dirs) == 0 {
		return ""
	}
	return dirs[0]
}

// FindNode 按「设备级识别」解析节点：先厂商配置，再按得分排序的电池设备；
// 都未命中才回退固定 battery/<name> 与 /sys/devices 全树扫描（老内核/非常规
// 布局兜底）。全树扫描不再取第一个同名文件，而是取父目录得分最高者，避免把
// usb/ac 等电源设备的 current/voltage 当电池读数。
func (s SysFS) FindNode(name string) (string, error) {
	if name == "" || strings.ContainsAny(name, "/\x00") {
		return "", ErrNodeNotFound
	}
	if p, ok := s.findNodeLocal(name); ok {
		return p, nil
	}
	if found := s.scanNode(name); found != "" {
		return found, nil
	}
	return "", ErrNodeNotFound
}

// findNodeLocal 只在已识别的电池设备目录与固定 battery/<name> 里找，不跑全树
// 兜底：可选节点（voltage_max/min 等）缺失时避免每次都遍历 /sys/devices。
func (s SysFS) findNodeLocal(name string) (string, bool) {
	for _, dir := range s.nodeDirs() {
		if p := filepath.Join(dir, name); fileExists(p) {
			return p, true
		}
	}
	if p := filepath.Join(s.base(), "battery", name); fileExists(p) {
		return p, true
	}
	return "", false
}

// FindNodeLocal 是 findNodeLocal 的导出包装，供可选节点的探测使用。
func (s SysFS) FindNodeLocal(name string) (string, error) {
	if name == "" || strings.ContainsAny(name, "/\x00") {
		return "", ErrNodeNotFound
	}
	if p, ok := s.findNodeLocal(name); ok {
		return p, nil
	}
	return "", ErrNodeNotFound
}

// scanNode 在 /sys/devices 全树里找同名节点，按父目录的电池设备得分取最高者。
// 只在设备级识别失败时调用（老内核、非常规 power_supply 布局）。
func (s SysFS) scanNode(name string) string {
	best := ""
	bestScore := -1
	_ = filepath.WalkDir(s.devicesRoot(), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != name {
			return nil
		}
		score := s.supplyScore(filepath.Dir(path))
		if score > bestScore {
			best, bestScore = path, score
		}
		return nil
	})
	return best
}

const (
	// BatterySupplyFile 厂商兼容配置：内容为 power_supply 设备目录名（如 bms）
	// 或 /sys/ 下的绝对路径，用于自动识别选错设备的机型。空/非法内容忽略。
	BatterySupplyFile = "battery_supply"
)

// ReadBatterySupplyPref 读 <moddir>/data/battery_supply。只接受单个目录名
// （不含分隔符）或 /sys/ 下的绝对路径，其余内容按未配置处理（该文件由 root
// 手动维护，不能让任意字符串变成节点路径）。
func ReadBatterySupplyPref(dataDir string) string {
	raw, err := os.ReadFile(filepath.Join(dataDir, BatterySupplyFile))
	if err != nil {
		return ""
	}
	p := strings.TrimSpace(string(raw))
	if p == "" || strings.ContainsAny(p, "\x00\r\n") {
		return ""
	}
	if strings.HasPrefix(p, "/") {
		// sysfs 路径始终是 POSIX 形式：用 path（而非 filepath）校验，避免在
		// 非 Linux 的测试环境里被平台分隔符改写。
		clean := path.Clean(p)
		if clean == "/sys" || !strings.HasPrefix(clean, "/sys/") || strings.Contains(clean, "..") {
			return ""
		}
		return clean
	}
	if strings.ContainsAny(p, "/\\") || p == "." || p == ".." {
		return ""
	}
	return p
}

// ReadInt 读取严格非负整数节点；内容非纯数字时报错。
func (s SysFS) ReadInt(path string) (int64, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	text := strings.TrimSpace(string(data))
	if text == "" || strings.IndexFunc(text, func(r rune) bool {
		return r < '0' || r > '9'
	}) >= 0 {
		return 0, fmt.Errorf("ReadInt %q: 内容不是纯数字", path)
	}
	return strconv.ParseInt(text, 10, 64)
}

// ReadIntSigned 读取带可选正负号的整数。power_supply 规范约定放电电流为负值，
// 因此 current_now 必须走此入口；其余非负节点仍用严格校验的 ReadInt。
func (s SysFS) ReadIntSigned(path string) (int64, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("ReadIntSigned %q: %w", path, err)
	}
	text := strings.TrimSpace(string(data))
	if text == "" {
		return 0, fmt.Errorf("ReadIntSigned %q: 空内容", path)
	}
	v, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("ReadIntSigned %q: 内容不是整数", path)
	}
	return v, nil
}
