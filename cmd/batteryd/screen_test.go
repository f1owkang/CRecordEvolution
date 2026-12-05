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

func TestScreenDozeSuspendInSessionDetail(t *testing.T) {
	r := newPipeRig(t)
	r.put(50, 2_000_000, 4_000_000)
	withScreenState(t, parseScreenState("4\n"))
	r.step("Charging")
	start := r.cur.Unix()
	withScreenState(t, parseScreenState("3\n"))
	r.step("Charging")
	withScreenState(t, screenOn)
	r.step("Charging")
	end := r.cur.Unix()
	if _, err := r.st.InsertSession(Session{StartTs: start, EndTs: end}); err != nil {
		t.Fatal(err)
	}

	doc, err := buildSessionDetail(r.st, end, "charge")
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Samples) != 3 || doc.Samples[0].Screen != "doze" || doc.Samples[1].Screen != "doze" || doc.Samples[2].Screen != "on" {
		t.Fatalf("会话采样屏幕状态 = %+v", doc.Samples)
	}
	summary := doc.ScreenSummary
	if summary == nil || len(summary.Runs) != 1 || summary.Runs[0] != [2]int64{screenDoze, 120} ||
		summary.Totals[screenDoze].Secs != 120 || summary.Totals[screenDoze].EnergyUWh != 266667 {
		t.Fatalf("DOZE_SUSPEND 和 DOZE 应合并计入 AOD 时长与能量，got %+v", summary)
	}
}

func TestParseScreenState(t *testing.T) {
	cases := map[string]int64{
		"1": screenOff, "2": screenOn, "3": screenDoze, " 4\n": screenDoze,
		"": screenUnknown, "0": screenUnknown, "5": screenUnknown, "on": screenUnknown,
	}
	for raw, want := range cases {
		if got := parseScreenState(raw); got != want {
			t.Fatalf("parseScreenState(%q) = %d, want %d", raw, got, want)
		}
	}
}
