package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const powerTestLabels = "CH2[VSYS_PWR_RFFE]:Cellular\nCH3[S2M_VDD_CPUCL2]:CPU\n"

func TestParsePowerMeterJoinsEnabledChannels(t *testing.T) {
	value := "t=358400\nCH1(T=358360)[DISABLED], 600000\nCH2(T=358356)[DIFFERENT], 123\nCH3(T=358356)[S2M_VDD_CPUCL2], 761330\n"
	want := map[string]powerRailReading{
		"3": {rail: "S2M_VDD_CPUCL2", subsystem: "CPU", timestampMS: 358400, startMS: 44, energyUJ: 761330},
	}
	if got := parsePowerMeter(powerTestLabels, value); !reflect.DeepEqual(got, want) {
		t.Fatalf("readings = %+v, want %+v", got, want)
	}
}

func TestParsePowerMeterRejectsInvalidInput(t *testing.T) {
	for _, value := range []string{
		"358400\nS2M_VDD_CPUCL2, 761330",
		"t=0\nCH3(T=1)[S2M_VDD_CPUCL2], 761330",
		"t=358400\nCH3(T=358401)[S2M_VDD_CPUCL2], 761330",
		"t=358400\nCH3(T=358356)[S2M_VDD_CPUCL2], -1",
		"t=358400\nCH3(T=358356)[S2M_VDD_CPUCL2], 18446744073709551615",
		"t=358400\nCH3(T=358356)[S2M_VDD_CPUCL2], 1\nCH3(T=358356)[S2M_VDD_CPUCL2], 2",
	} {
		if got := parsePowerMeter(powerTestLabels, value); len(got) != 0 {
			t.Errorf("parsePowerMeter(%q) = %+v", value, got)
		}
	}
}

func TestComparePowerSnapshotsRejectsDiscontinuities(t *testing.T) {
	key := powerRailKey{device: "iio:device0", channel: "3"}
	start := powerRailReading{rail: "S2M_VDD_CPUCL2", subsystem: "CPU", timestampMS: 10000, startMS: 40, energyUJ: 50000}
	first := map[powerRailKey]powerRailReading{key: start}
	for name, change := range map[string]func(*powerRailReading){
		"same timestamp": func(end *powerRailReading) { end.timestampMS = start.timestampMS },
		"clock rollback": func(end *powerRailReading) { end.timestampMS = start.timestampMS - 1 },
		"gap past deadline": func(end *powerRailReading) {
			end.timestampMS = start.timestampMS + powerTimeout.Milliseconds() + 1
		},
		"counter rollback":  func(end *powerRailReading) { end.energyUJ = start.energyUJ - 1 },
		"counter restarted": func(end *powerRailReading) { end.startMS++ },
		"channel remapped":  func(end *powerRailReading) { end.rail = "VSYS_PWR_RFFE" },
		"label changed":     func(end *powerRailReading) { end.subsystem = "Cellular" },
	} {
		t.Run(name, func(t *testing.T) {
			end := start
			end.timestampMS += 2000
			end.energyUJ += 10000
			change(&end)
			if got := comparePowerSnapshots(first, map[powerRailKey]powerRailReading{key: end}); len(got) != 0 {
				t.Fatalf("observations = %+v", got)
			}
		})
	}
	end := start
	end.timestampMS += 2000
	wrongDevice := powerRailKey{device: "iio:device1", channel: "3"}
	if got := comparePowerSnapshots(first, map[powerRailKey]powerRailReading{wrongDevice: end}); len(got) != 0 {
		t.Fatalf("matched readings across IIO devices: %+v", got)
	}
	if got := comparePowerSnapshots(first, map[powerRailKey]powerRailReading{key: end}); len(got) != 1 || got[0].EnergyUJ != 0 {
		t.Fatalf("valid zero-delta observation = %+v", got)
	}
}

func TestCollectPowerObservations(t *testing.T) {
	root := t.TempDir()
	entries := []string{"iio:device0", "iio:device1", "iio:device2", "unrelated"}
	reads := 0
	read := func(_ context.Context, path string) (string, error) {
		device, file := filepath.Base(filepath.Dir(path)), filepath.Base(path)
		if device == "unrelated" {
			t.Fatalf("queried non-IIO path %s", path)
		}
		if device == "iio:device0" {
			if file == "name" {
				return "other-energy-provider\n", nil
			}
			t.Fatalf("queried unrelated IIO device at %s", path)
		}
		if device == "iio:device2" && file != "name" {
			return "", os.ErrPermission
		}
		switch file {
		case "name":
			return "s2mpg10-odpm\n", nil
		case "enabled_rails":
			return powerTestLabels, nil
		case "energy_value":
			reads++
			return fmt.Sprintf("t=%d\nCH3(T=%d)[S2M_VDD_CPUCL2], %d\n", 9000+2000*reads, 8900+2000*reads, 400000*reads), nil
		default:
			t.Fatalf("unexpected read at %s", path)
			return "", os.ErrNotExist
		}
	}
	devices := discoverPowerMeters(context.Background(), root, entries, read)
	doc := collectPowerObservations(context.Background(), devices, 0, read)
	want := powerObservationDoc{Source: powerObservationSource, Rails: []powerRailObservation{
		{Rail: "S2M_VDD_CPUCL2", Subsystem: "CPU", DurationMS: 2000, EnergyUJ: 400000},
	}}
	if reads != 2 || !reflect.DeepEqual(doc, want) {
		t.Fatalf("observed %d reads and %+v, want 2 reads and %+v", reads, doc, want)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	doc = collectPowerObservations(ctx, devices, time.Hour, read)
	out, err := json.Marshal(doc)
	if err != nil || string(out) != `{"rails":[]}` {
		t.Fatalf("cancelled result = %s (%v)", out, err)
	}
}

func TestPowerCommandOutputIsBounded(t *testing.T) {
	var out powerCommandOutput
	if n, err := out.Write([]byte(strings.Repeat("a", powerFileLimit))); err != nil || n != powerFileLimit {
		t.Fatalf("write at the limit = %d, %v", n, err)
	}
	if n, err := out.Write([]byte("b")); err == nil || n != 0 || out.buffer.Len() != powerFileLimit {
		t.Fatalf("write above the limit = %d, %v (length %d)", n, err, out.buffer.Len())
	}
}
