package main

import "testing"

func withScreenState(t *testing.T, v int64) {
	t.Helper()
	old := screenStateReader
	screenStateReader = func() int64 { return v }
	t.Cleanup(func() { screenStateReader = old })
}

func TestReadScreenState(t *testing.T) {
	withScreenState(t, screenOn)
	if got := readScreenState(); got != screenOn {
		t.Fatalf("屏幕状态 = %d, want %d", got, screenOn)
	}
}

func TestScreenText(t *testing.T) {
	cases := []struct {
		value int64
		want  string
	}{
		{screenOn, "on"},
		{screenOff, "off"},
		{screenDoze, "doze"},
		{screenUnknown, ""},
	}
	for _, c := range cases {
		if got := screenText(c.value); got != c.want {
			t.Fatalf("screenText(%d) = %q, want %q", c.value, got, c.want)
		}
	}
}

func TestScreenStateFromPropUnavailable(t *testing.T) {
	// 测试机通常没有 getprop；真实读取应安全降级为未知。
	if bin := screenPropBinary(); bin == "" {
		if got := readScreenStateFromProp(); got != screenUnknown {
			t.Fatalf("无 getprop 时应未知, got %d", got)
		}
	}
}

func TestParseScreenState(t *testing.T) {
	cases := map[string]int64{
		"1": screenOff, "2": screenOn, "3": screenDoze,
		"": screenUnknown, "0": screenUnknown, "on": screenUnknown,
	}
	for raw, want := range cases {
		if got := parseScreenState(raw); got != want {
			t.Fatalf("parseScreenState(%q) = %d, want %d", raw, got, want)
		}
	}
}
