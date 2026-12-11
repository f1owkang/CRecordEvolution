package main

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

// 内核 ABI 里的 technology 合法值大小写不一（厂商驱动常写 li-ion / LI-POLY），
// 原来原样透传，同一化学体系在不同机型上显示不一致。见 issue #18 的电池技术反馈。
func TestBatteryTechnologyLabel(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"Li-ion", "Li-ion"},
		{"li-ion", "Li-ion"},
		{"LI-POLY", "Li-poly"},
		{"  liFe \n", "LiFe"},
		{"lipoly", "lipoly"},           // 非合法值不猜
		{"Si/C Li-Ion", "Si/C Li-Ion"}, // 厂商自定义化学体系原样保留
		{"Vendor chemistry", "Vendor chemistry"},
		{"", ""},
	} {
		if got := batteryTechnologyLabel(tc.in); got != tc.want {
			t.Errorf("batteryTechnologyLabel(%q) = %q，期望 %q", tc.in, got, tc.want)
		}
	}
}

// 端到端：非合法值（Si/C 类化学体系）必须原样出现在 json 的 device.battery_technology，
// 合法值的大小写变体则归一到 ABI 写法。
func TestRenderJSONBatteryTechnologyNormalized(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"li-ion\n", "Li-ion"},
		{"Sic Li-ion\n", "Sic Li-ion"},
	} {
		fs := newTestSysFS(t)
		writeFile(t, filepath.Join(fs.Base, "battery", "type"), "Battery\n")
		writeFile(t, filepath.Join(fs.Base, "battery", "voltage_now"), "4000000\n")
		writeFile(t, filepath.Join(fs.Base, "battery", "technology"), tc.raw)

		a := &app{fs: fs}
		device := a.deviceInfo(0, Design{}, nil)
		b, err := RenderJSON("stable", Design{}, Snapshot{Device: device}, nil, nil, nil, nil, nil, nil, nil, nil, 0, time.Unix(0, 0))
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Device map[string]json.RawMessage `json:"device"`
		}
		if err := json.Unmarshal(b, &doc); err != nil {
			t.Fatal(err)
		}
		var got string
		if err := json.Unmarshal(doc.Device["battery_technology"], &got); err != nil {
			t.Fatalf("device.battery_technology 缺失或不是字符串：%s", b)
		}
		if got != tc.want {
			t.Errorf("device.battery_technology = %q，期望 %q", got, tc.want)
		}
	}
}
