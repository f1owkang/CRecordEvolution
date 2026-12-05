package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	powerObservationSource = "pixel_odpm_iio"
	powerIioRoot           = "/sys/bus/iio/devices"
	powerDeviceLimit       = 64
	powerFileLimit         = 4096
	powerPollInterval      = 2 * time.Second
	powerTimeout           = 5 * time.Second
)

var (
	powerIioDevicePattern = regexp.MustCompile(`^iio:device[0-9]+$`)
	powerMeterNamePattern = regexp.MustCompile(`^s2mpg1[0-5]-odpm$`)
	powerEnabledPattern   = regexp.MustCompile(`^CH([0-9]{1,2})\[([ -~]{1,50})\]:([ -~]{1,64})$`)
	powerReadingPattern   = regexp.MustCompile(`^CH([0-9]{1,2})\(T=([0-9]+)\)\[([ -~]{1,50})\],[ \t]*([0-9]+)$`)
)

type powerObservationDoc struct {
	Source string                 `json:"source,omitempty"`
	Rails  []powerRailObservation `json:"rails"`
}

type powerRailObservation struct {
	Rail       string `json:"rail"`
	Subsystem  string `json:"subsystem"`
	DurationMS int64  `json:"duration_ms"`
	EnergyUJ   int64  `json:"energy_uj"`
}

type powerRailKey struct {
	device  string
	channel string
}

type powerRailReading struct {
	rail, subsystem string
	timestampMS     int64
	startMS         int64
	energyUJ        int64
}

type powerReadFile func(context.Context, string) (string, error)

func runPower() error {
	ctx, cancel := context.WithTimeout(context.Background(), powerTimeout)
	defer cancel()
	doc := powerObservationDoc{Rails: []powerRailObservation{}}
	out, err := readPowerCommand(ctx, "/system/bin/getprop", "ro.build.version.sdk")
	if sdk, parseErr := strconv.Atoi(strings.TrimSpace(out)); err == nil && parseErr == nil && sdk >= 35 {
		read := func(ctx context.Context, path string) (string, error) {
			return readPowerCommand(ctx, "/system/bin/cat", path)
		}
		devices := discoverPowerMeters(ctx, powerIioRoot, readPowerDeviceNames(powerIioRoot), read)
		doc = collectPowerObservations(ctx, devices, powerPollInterval, read)
	}
	return json.NewEncoder(os.Stdout).Encode(doc)
}

// Use short-lived child processes so the collection deadline can cancel slow reads.
// Callers supply fixed executables and build sysfs paths from validated names.
func readPowerCommand(ctx context.Context, program string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, program, args...)
	var output powerCommandOutput
	cmd.Stdout = &output
	cmd.WaitDelay = 100 * time.Millisecond
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return output.buffer.String(), nil
}

type powerCommandOutput struct{ buffer bytes.Buffer }

func (o *powerCommandOutput) Write(p []byte) (int, error) {
	if len(p) > powerFileLimit-o.buffer.Len() {
		return 0, errors.New("ODPM 输出超过长度上限")
	}
	return o.buffer.Write(p)
}

func collectPowerObservations(ctx context.Context, devices []string, interval time.Duration, read powerReadFile) powerObservationDoc {
	doc := powerObservationDoc{Rails: []powerRailObservation{}}
	if ctx.Err() != nil {
		return doc
	}
	first := readPowerSnapshot(ctx, devices, read)
	if len(first) == 0 {
		return doc
	}
	wait := time.NewTimer(interval)
	defer wait.Stop()
	select {
	case <-ctx.Done():
		return doc
	case <-wait.C:
	}
	second := readPowerSnapshot(ctx, devices, read)
	if ctx.Err() != nil {
		return doc
	}
	doc.Rails = comparePowerSnapshots(first, second)
	if len(doc.Rails) != 0 {
		doc.Source = powerObservationSource
	}
	return doc
}

func readPowerDeviceNames(root string) []string {
	dir, err := os.Open(root)
	if err != nil {
		return nil
	}
	defer dir.Close()
	entries, err := dir.Readdirnames(powerDeviceLimit + 1)
	if err != nil || len(entries) > powerDeviceLimit {
		return nil
	}
	return entries
}

// The Pixel HAL locates these PMICs by IIO name. Other IIO devices may expose an
// energy_value file with an unrelated schema, so require a known PMIC identity too.
func discoverPowerMeters(ctx context.Context, root string, entries []string, read powerReadFile) []string {
	var devices []string
	for _, entry := range entries {
		if ctx.Err() != nil {
			return nil
		}
		if !powerIioDevicePattern.MatchString(entry) {
			continue
		}
		path := filepath.Join(root, entry)
		name, err := read(ctx, filepath.Join(path, "name"))
		if err == nil && powerMeterNamePattern.MatchString(strings.TrimSpace(name)) {
			devices = append(devices, path)
		}
	}
	return devices
}

func readPowerSnapshot(ctx context.Context, devices []string, read powerReadFile) map[powerRailKey]powerRailReading {
	snapshot := make(map[powerRailKey]powerRailReading)
	for _, device := range devices {
		labels, err := read(ctx, filepath.Join(device, "enabled_rails"))
		if err != nil {
			continue
		}
		value, err := read(ctx, filepath.Join(device, "energy_value"))
		if err != nil {
			continue
		}
		for channel, reading := range parsePowerMeter(labels, value) {
			snapshot[powerRailKey{device, channel}] = reading
		}
	}
	return snapshot
}

// AOSP's Pixel ODPM energy_value contains t=<boot ms> and CHn(T=<duration ms>)[rail], <µWs>.
// Only use readings whose channel and schematic name also match enabled_rails.
func parsePowerMeter(labels, value string) map[string]powerRailReading {
	header, rows, ok := strings.Cut(strings.TrimSpace(value), "\n")
	timestampText, prefixed := strings.CutPrefix(header, "t=")
	timestamp, err := strconv.ParseInt(timestampText, 10, 64)
	if !ok || !prefixed || err != nil || timestamp <= 0 {
		return nil
	}
	enabled := make(map[string][2]string)
	for line := range strings.SplitSeq(strings.TrimSpace(labels), "\n") {
		parts := powerEnabledPattern.FindStringSubmatch(line)
		if parts == nil {
			return nil
		}
		channel := parts[1]
		if _, duplicate := enabled[channel]; duplicate {
			return nil
		}
		enabled[channel] = [2]string{parts[2], strings.TrimSpace(parts[3])}
	}
	readings := make(map[string]powerRailReading)
	for line := range strings.SplitSeq(rows, "\n") {
		parts := powerReadingPattern.FindStringSubmatch(line)
		if parts == nil {
			return nil
		}
		channel, rail := parts[1], parts[3]
		label, isEnabled := enabled[channel]
		if !isEnabled || rail != label[0] {
			continue
		}
		if _, duplicate := readings[channel]; duplicate {
			return nil
		}
		duration, durationErr := strconv.ParseInt(parts[2], 10, 64)
		energy, energyErr := strconv.ParseInt(parts[4], 10, 64)
		if durationErr != nil || energyErr != nil || duration <= 0 || duration > timestamp {
			continue
		}
		readings[channel] = powerRailReading{rail, label[1], timestamp, timestamp - duration, energy}
	}
	return readings
}

func comparePowerSnapshots(first, second map[powerRailKey]powerRailReading) []powerRailObservation {
	observations := []powerRailObservation{}
	for key, end := range second {
		start, ok := first[key]
		if !ok || start.rail != end.rail || start.subsystem != end.subsystem || start.startMS != end.startMS {
			continue
		}
		duration := end.timestampMS - start.timestampMS
		energy := end.energyUJ - start.energyUJ
		if duration <= 0 || duration > powerTimeout.Milliseconds() || energy < 0 || energy > 1<<53-1 {
			continue
		}
		observations = append(observations, powerRailObservation{end.rail, end.subsystem, duration, energy})
	}
	sort.Slice(observations, func(i, j int) bool {
		a, b := observations[i], observations[j]
		if a.EnergyUJ != b.EnergyUJ {
			return a.EnergyUJ > b.EnergyUJ
		}
		if a.Rail != b.Rail {
			return a.Rail < b.Rail
		}
		return a.Subsystem < b.Subsystem
	})
	return observations
}
