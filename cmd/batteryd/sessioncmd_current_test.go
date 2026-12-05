package main

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestSessionCurrentAcquisition(t *testing.T) {
	r := newPipeRig(t)
	currentPath := filepath.Join(r.fs.Base, "battery", "current_now")
	chargeTick := func(current string) error {
		r.put(40, 0, 4_000_000)
		writeFile(t, currentPath, current)
		r.cur = r.cur.Add(15 * time.Second)
		_, err := r.p.Tick("Charging")
		return err
	}
	if err := chargeTick("2000000\n"); err != nil {
		t.Fatal(err)
	}
	if err := chargeTick("0\n"); err != nil {
		t.Fatal(err)
	}
	var transient *SysfsTransient
	if err := chargeTick("unavailable\n"); !errors.As(err, &transient) {
		t.Fatalf("current read error = %v, want SysfsTransient", err)
	}
	if got := kvInt(r.st, kvSessAcc); got != 15_000_000 {
		t.Fatalf("failed read advanced charge integral: %d", got)
	}
	if err := chargeTick("2000000\n"); err != nil {
		t.Fatal(err)
	}
	if got := kvInt(r.st, kvSessAcc); got != 45_000_000 {
		t.Fatalf("chart observation changed the existing charge integral: %d", got)
	}
	for _, raw := range []string{"unavailable\n", "0\n"} {
		writeFile(t, currentPath, raw)
		r.cur = r.cur.Add(15 * time.Second)
		if out, err := r.p.Tick("Full"); err != nil || out.SessionSettled {
			t.Fatalf("tail debounce changed: outcome=%+v error=%v", out, err)
		}
	}
	for _, raw := range []string{"unavailable\n", "0\n"} {
		writeFile(t, currentPath, raw)
		r.cur = r.cur.Add(5 * time.Minute)
		r.p.sampleDischarge(r.cur.Unix(), 40, 2_000_000)
	}
	// 一个非零原始值经刻度舍入成零，不能被标作实测零。
	r.p.curScale = 0.1
	writeFile(t, currentPath, "1\n")
	r.cur = r.cur.Add(5 * time.Minute)
	r.p.sampleDischarge(r.cur.Unix(), 40, 2_000_000)

	rows, err := r.st.SessionSamplesRange(tickBaseTs, r.cur.Unix())
	if err != nil || len(rows) != 9 {
		t.Fatalf("session sample rows = %+v, error=%v", rows, err)
	}
	analysis, err := r.st.SamplesRange(tickBaseTs, r.cur.Unix())
	if err != nil || len(analysis) != 6 {
		t.Fatalf("analysis sample rows = %+v, error=%v", analysis, err)
	}
	got := make([]int64, len(rows))
	for i, row := range rows {
		got[i] = row.Flags
	}
	want := []int64{
		0, sampleFlagCurrentZero, sampleFlagDetailOnly | sampleFlagCurrentMissing, 0,
		sampleFlagDetailOnly | sampleFlagCurrentMissing, sampleFlagDetailOnly | sampleFlagCurrentZero,
		sampleFlagCurrentMissing, sampleFlagCurrentZero, sampleFlagCurrentMissing,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("acquisition flags = %v, want %v", got, want)
	}
}

func TestSessionSampleThinningKeepsContinuity(t *testing.T) {
	const ts = int64(1_800_000_000)
	rows := []SampleRow{
		{TS: ts, UA: 1, UV: 4_000_000, TempC: 25},
		{TS: ts + 60, Flags: sampleFlagCurrentMissing, UV: 4_000_000, TempC: 25},
		{TS: ts + 120, UA: 1, UV: 4_000_000, TempC: 25},
		{TS: ts + 180, Flags: sampleFlagCurrentZero, UV: 4_000_000, TempC: 25},
		{TS: ts + 240, UA: 1, UV: 4_000_000, TempC: 25},
		{TS: ts + 360, UA: 1, UV: 4_000_000, TempC: 25},
		{TS: ts + 420, UA: 1, UV: 4_000_000, TempC: 25},
	}
	got := sessionSamplePoints(rows, 4, sessionChargeMaxGapSecs)
	want := [][]string{nil, {"power_w", "current_ua"}, nil, {"power_w", "current_ua", "voltage_uv", "temp_c", "cap"}}
	if len(got) != len(want) {
		t.Fatalf("thinned samples = %+v", got)
	}
	for i := range want {
		if !slices.Equal(got[i].GapsBefore, want[i]) {
			t.Errorf("thinned sample %d gaps = %v, want %v", i, got[i].GapsBefore, want[i])
		}
	}
}

func TestSessionScreenSummaryMeasuredZero(t *testing.T) {
	const ts = int64(1_800_000_000)
	rows := []SampleRow{
		{TS: ts, UA: 2_000_000, UV: 4_000_000, Screen: screenOn},
		{TS: ts + 60, UV: 4_000_000, Flags: sampleFlagCurrentZero, Screen: screenOff},
		{TS: ts + 120, UV: 4_000_000, Flags: sampleFlagCurrentZero, Screen: screenOff},
		{TS: ts + 180, UV: 4_000_000, Screen: screenOff}, // legacy unqualified zero
	}
	got := summarizeSessionScreen(rows, ts, ts+180, sessionChargeMaxGapSecs)
	wantRuns := [][2]int64{{screenOn, 60}, {screenOff, 60}, {sessionScreenUncovered, 60}}
	if !slices.Equal(got.Runs, wantRuns) || got.Totals[screenOn].EnergyUWh != 66_667 || got.Totals[screenOff].EnergyUWh != 0 {
		t.Fatalf("measured and legacy zeros were conflated: %+v", got)
	}
}
