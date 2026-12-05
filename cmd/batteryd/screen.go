package main

import (
	"os/exec"
	"strings"
	"sync"
)

// 屏幕状态取 Android 的 debug.tracing.screen_state：1=off、2=on，
// 3=DOZE 和 4=DOZE_SUSPEND 均记为 doze（AOD）。
// 这是系统自己维护的屏幕状态，不是用背光亮度反推；属性缺失（旧系统/重启后未
// 初始化）时返回未知。getprop 每次只查一个属性，成本远低于 dumpsys。
const (
	screenUnknown int64 = 0
	screenOff     int64 = 1
	screenOn      int64 = 2
	screenDoze    int64 = 3
)

var (
	getpropOnce sync.Once
	getpropBin  string
)

func screenPropBinary() string {
	getpropOnce.Do(func() {
		if p, err := exec.LookPath("getprop"); err == nil {
			getpropBin = p
			return
		}
		for _, p := range []string{"/system/bin/getprop", "/vendor/bin/getprop"} {
			if _, err := exec.LookPath(p); err == nil {
				getpropBin = p
				return
			}
		}
	})
	return getpropBin
}

// screenStateReader 可在测试中替换，避免真的执行 getprop。
var screenStateReader = readScreenStateFromProp

func readScreenStateFromProp() int64 {
	bin := screenPropBinary()
	if bin == "" {
		return screenUnknown
	}
	out, err := exec.Command(bin, "debug.tracing.screen_state").Output()
	if err != nil {
		return screenUnknown
	}
	return parseScreenState(string(out))
}

// parseScreenState 解析 debug.tracing.screen_state 的值。
func parseScreenState(raw string) int64 {
	switch strings.TrimSpace(raw) {
	case "1":
		return screenOff
	case "2":
		return screenOn
	case "3", "4":
		return screenDoze
	default:
		return screenUnknown
	}
}

func readScreenState() int64 {
	return screenStateReader()
}

// screenText 把采样列值映射成前端消费的稳定枚举；未知时不输出字段。
func screenText(v int64) string {
	switch v {
	case screenOn:
		return "on"
	case screenOff:
		return "off"
	case screenDoze:
		return "doze"
	default:
		return ""
	}
}
