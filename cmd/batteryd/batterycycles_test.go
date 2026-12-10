package main

import (
	"path/filepath"
	"testing"
)

func TestBasicsFallsBackToBatteryCycleNode(t *testing.T) {
	fs := newTestSysFS(t)
	battery := filepath.Join(fs.Base, "battery")
	fallback := filepath.Join(battery, "battery_cycle")
	// battery_cycle 本身也应足以把该目录识别为电池候选。
	writeFile(t, fallback, "287\n")

	a := &app{fs: fs, designUAh: 4_000_000}
	d := a.basics()
	if !d.HasCycles || d.Cycles != 287 {
		t.Fatalf("basics() cycles = (%d, %v), want (287, true)", d.Cycles, d.HasCycles)
	}
	if got := a.nodePaths["battery_cycle"]; got != fallback {
		t.Fatalf("fallback node path = %q, want %q", got, fallback)
	}
}

func TestBasicsPrefersStandardCycleCountNode(t *testing.T) {
	fs := newTestSysFS(t)
	battery := filepath.Join(fs.Base, "battery")
	writeFile(t, filepath.Join(battery, "type"), "Battery\n")
	writeFile(t, filepath.Join(battery, "cycle_count"), "123\n")
	writeFile(t, filepath.Join(battery, "battery_cycle"), "287\n")

	a := &app{fs: fs, designUAh: 4_000_000}
	d := a.basics()
	if !d.HasCycles || d.Cycles != 123 {
		t.Fatalf("basics() cycles = (%d, %v), want (123, true)", d.Cycles, d.HasCycles)
	}
	if _, ok := a.nodePaths["battery_cycle"]; ok {
		t.Fatal("standard cycle_count succeeded; battery_cycle fallback should not be probed")
	}
}

func TestBasicsFallsBackWhenStandardCycleCountIsUnreadable(t *testing.T) {
	fs := newTestSysFS(t)
	battery := filepath.Join(fs.Base, "battery")
	writeFile(t, filepath.Join(battery, "type"), "Battery\n")
	writeFile(t, filepath.Join(battery, "cycle_count"), "unknown\n")
	writeFile(t, filepath.Join(battery, "battery_cycle"), "287\n")

	a := &app{fs: fs, designUAh: 4_000_000}
	d := a.basics()
	if !d.HasCycles || d.Cycles != 287 {
		t.Fatalf("basics() cycles = (%d, %v), want fallback (287, true)", d.Cycles, d.HasCycles)
	}
}
