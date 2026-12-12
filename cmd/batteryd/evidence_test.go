package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestMetricStatusFor(t *testing.T) {
	now := int64(1_700_000_000)
	est := int64(4_500_000)
	design := Design{DesignMah: 5000, HasDesign: true}
	fresh := Snapshot{EstUAh: &est, EstUpdated: now - 100, Quality: &Quality{OK: true}}
	old := Snapshot{EstUAh: &est, EstUpdated: now - metricStaleAfterSec - 1, Quality: &Quality{OK: true}}
	bad := Snapshot{EstUAh: &est, EstUpdated: now - 100, Quality: &Quality{OK: false}}
	cases := []struct {
		name string
		d    Design
		snap Snapshot
		want string
	}{
		{"缺设计容量", Design{}, Snapshot{EstUAh: &est}, metricUnavailable},
		{"有设计无采信估算", design, Snapshot{}, metricLearning},
		{"四路互检不一致", design, bad, metricUncertain},
		{"估算超过两周未更新", design, old, metricStale},
		{"估算更新时间缺失", design, Snapshot{EstUAh: &est}, metricUncertain},
		{"正常", design, fresh, metricReady},
	}
	for _, c := range cases {
		if got := metricStatusFor(c.d, c.snap, now); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestBuildCapacityEvidenceFields(t *testing.T) {
	oldChannel := channel
	channel = "ml"
	defer func() { channel = oldChannel }()

	now := int64(1_700_000_000)
	est := int64(4_500_000)
	ver := int64(7)
	d := Design{DesignMah: 5000, HasDesign: true}
	snap := Snapshot{
		EstUAh: &est, EstSource: "counter", Samples: 46,
		EstUpdated: now - 120, Quality: &Quality{OK: true},
		Calib: &CalibInfo{ScaleVer: &ver},
	}
	ids := []string{"100-200", "300-400"}
	ev := buildCapacityEvidence(d, snap, 3, 0, ids, now)
	if ev == nil {
		t.Fatal("有数据时应生成证据链")
	}
	if ev.Status != metricReady || ev.AlgorithmVersion != "ml-1" ||
		ev.CalibrationVersion != "v7" || ev.BatteryEpoch != "#3" {
		t.Fatalf("证据链版本字段不符: %+v", ev)
	}
	if ev.ValueMah == nil || *ev.ValueMah != 4500 || ev.DesignMah == nil || *ev.DesignMah != 5000 {
		t.Fatalf("容量字段不符: %+v", ev)
	}
	if ev.Source != "counter" || ev.SampleCount != 46 || ev.UpdatedAt == nil || *ev.UpdatedAt != now-120 {
		t.Fatalf("来源/样本/更新时间不符: %+v", ev)
	}
	if len(ev.SessionIDs) != 2 || ev.SessionIDs[0] != "100-200" {
		t.Fatalf("会话证据不符: %+v", ev.SessionIDs)
	}
}

func TestBuildCapacityEvidenceEmpty(t *testing.T) {
	if ev := buildCapacityEvidence(Design{}, Snapshot{}, 0, 0, nil, 1_700_000_000); ev != nil {
		t.Fatalf("空数据不应编造证据链: %+v", ev)
	}
	// 只有校准/电池档案但没有设计容量、估算、采样和会话时仍应省略。
	if ev := buildCapacityEvidence(Design{}, Snapshot{Calib: &CalibInfo{}}, 2, 0, nil, 1_700_000_000); ev != nil {
		t.Fatalf("没有容量证据时不应输出: %+v", ev)
	}
}

func TestCapacityEvidenceAfterBatteryReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "battery.db")
	st := openTestStore(t, path)
	t.Cleanup(func() { _ = st.Close() })
	const replacedAt = int64(1_800_000_000)
	design := Design{DesignMah: 5000, HasDesign: true}
	seed := func(row Session, emaText string) {
		t.Helper()
		if _, err := st.InsertSession(row); err != nil {
			t.Fatal(err)
		}
		if err := st.InsertEstimate(row.EndTs, fullCapacityUAh(SettledSession{
			AccUAs: row.AccUAs, CounterUAh: row.CounterUAh,
		}, row.EndCap-row.StartCap)); err != nil {
			t.Fatal(err)
		}
		if err := st.KVSetMany([][2]string{{kvKeyEmaUAh, emaText}, {kvKeySamples, "1"}}); err != nil {
			t.Fatal(err)
		}
	}
	oldRow := Session{StartTs: replacedAt - 90000, EndTs: replacedAt, StartCap: 20, EndCap: 60,
		CounterUAh: 2_000_000, Valid: true}
	seed(oldRow, "5000000")
	if _, err := st.NewBatteryProfile(replacedAt); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenStoreReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ro.Close() })
	read := func() CapacityEvidence {
		t.Helper()
		var snap Snapshot
		if err := ro.loadCapacityEvidence(design, &snap, replacedAt+10000); err != nil {
			t.Fatal(err)
		}
		if snap.Evidence == nil || snap.Evidence.BatterySince != replacedAt {
			t.Fatalf("应标识当前档案，实际 %+v", snap.Evidence)
		}
		return *snap.Evidence
	}
	learning := read()
	if learning.Status != metricLearning || learning.Source != "" || learning.UpdatedAt != nil || len(learning.SessionIDs) != 0 {
		t.Fatalf("学习中不得携带旧证据：%+v", learning)
	}
	newRow := Session{StartTs: replacedAt + 60, EndTs: replacedAt + 3660, StartCap: 20, EndCap: 60,
		AccUAs: 1_600_000 * 3600, Valid: true}
	seed(newRow, "4000000")
	ready := read()
	wantID := fmt.Sprintf("%d-%d", newRow.StartTs, newRow.EndTs)
	if ready.Status != metricReady || ready.Source != "integral" || ready.UpdatedAt == nil ||
		*ready.UpdatedAt != newRow.EndTs || !slices.Equal(ready.SessionIDs, []string{wantID}) {
		t.Fatalf("只应返回新电池估算和会话：%+v", ready)
	}
	args := historyOptions{Days: 7, Limit: 20, Type: "all"}
	now := time.Unix(replacedAt+10000, 0)
	history, err := buildHistoryDoc(ro, args, now)
	if err != nil || len(history.Events) != 2 || history.Events[1].Charge.StartTs != oldRow.StartTs {
		t.Fatalf("历史仍应含旧会话：%+v，%v", history, err)
	}
	args.CurrentBattery = true
	health, err := buildHistoryDoc(ro, args, now)
	if err != nil || len(health.Trends.Sessions) != 1 || health.Trends.Sessions[0].StartTs != newRow.StartTs ||
		len(health.Trends.Archive) != 1 || health.Trends.Archive[0].TS != newRow.EndTs {
		t.Fatalf("健康观测只应含当前档案：%+v，%v", health, err)
	}
}

func TestCapacityEvidenceSurvivesPruning(t *testing.T) {
	st := openTestStore(t, filepath.Join(t.TempDir(), "battery.db"))
	t.Cleanup(func() { _ = st.Close() })
	const ts = int64(1_800_000_000)
	const now = ts + 91*86400
	if err := st.InsertEstimate(ts, 5_000_000); err != nil {
		t.Fatal(err)
	}
	if err := st.KVSetMany([][2]string{{kvKeyEmaUAh, "5000000"}, {kvKeySamples, "1"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.PruneBefore(now - 90*86400); err != nil {
		t.Fatal(err)
	}
	var snap Snapshot
	if err := st.loadCapacityEvidence(Design{HasDesign: true, DesignMah: 5000}, &snap, now); err != nil {
		t.Fatal(err)
	}
	if snap.Evidence.Status != metricStale || snap.EstUpdated != ts {
		t.Fatalf("清理明细后仍应保留原估算时间及过期状态：%+v", snap.Evidence)
	}
}

func TestCapacityEvidenceTracksCalibratedValue(t *testing.T) {
	st := openTestStore(t, filepath.Join(t.TempDir(), "battery.db"))
	t.Cleanup(func() { _ = st.Close() })
	const chargeAt = int64(1_800_000_000)
	const dischargeAt = chargeAt + 85*86400
	const now = chargeAt + 91*86400
	if err := st.withChargeSettlement(0, "charge", func(tx *chargeSettlement) error {
		if err := tx.KVSet(kvKeyEmaUAh, "5000000"); err != nil {
			return err
		}
		if err := tx.KVSet(kvKeySamples, "1"); err != nil {
			return err
		}
		if err := tx.insertSession(Session{StartTs: chargeAt - 3600, EndTs: chargeAt, CounterUAh: 2_000_000, Valid: true}); err != nil {
			return err
		}
		return tx.insertEstimate(chargeAt, 5_000_000, estimateCounter)
	}); err != nil {
		t.Fatal(err)
	}
	const designUAh = int64(5_000_000)
	implied := int64(4_000_000)
	if err := st.withBatteryProfile(0, func(tx batteryProfileTx) error {
		_, err := calibrateDischarge(tx, DischargeRow{TS: dischargeAt, StartCap: 90, EndCap: 50, Implied: &implied}, designUAh)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	check := func(wantIDs []string) {
		t.Helper()
		var snap Snapshot
		if err := st.loadCapacityEvidence(Design{HasDesign: true, DesignMah: designUAh / 1000}, &snap, now); err != nil {
			t.Fatal(err)
		}
		ev := snap.Evidence
		if ev == nil || ev.ValueMah == nil || *ev.ValueMah != 4900 || ev.UpdateSource != estimateDischarge ||
			ev.Source != "counter" || ev.LastChargeAt != chargeAt || snap.EstUpdated != dischargeAt ||
			ev.Status != metricReady || !slices.Equal(ev.SessionRecordIDs, wantIDs) {
			t.Fatalf("容量、更新来源和充电证据不匹配：%+v", ev)
		}
	}
	check([]string{"1"})
	if err := st.PruneBefore(now - 90*86400); err != nil {
		t.Fatal(err)
	}
	check(nil)
	if _, err := st.NewBatteryProfile(now); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.KVGet(kvEstimateProvenance); ok {
		t.Fatal("换档后应清除旧估算出处")
	}
}

func TestRenderJSONEvidence(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	est := int64(4_500_000)
	ver := int64(2)
	d := Design{DesignMah: 5000, HasDesign: true}
	snap := Snapshot{
		EstUAh: &est, EstSource: "counter", Samples: 12,
		EstUpdated: now.Unix() - 60, Quality: &Quality{OK: true},
		Calib: &CalibInfo{ScaleVer: &ver},
	}
	snap.Evidence = buildCapacityEvidence(d, snap, 2, 0, []string{"100-200"}, now.Unix())
	b, err := RenderJSON("stable", d, snap, nil, nil, nil, nil, nil, nil, nil, nil, 0, now)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Evidence *CapacityEvidence `json:"evidence"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Evidence == nil || doc.Evidence.Status != metricReady ||
		doc.Evidence.SessionIDs[0] != "100-200" {
		t.Fatalf("evidence 序列化不符: %s", b)
	}
	// 空证据链省略；旧前端完全不受影响。
	b2, err := RenderJSON("stable", Design{}, Snapshot{}, nil, nil, nil, nil, nil, nil, nil, nil, 0, now)
	if err != nil {
		t.Fatal(err)
	}
	var empty struct {
		Evidence *CapacityEvidence `json:"evidence"`
	}
	if err := json.Unmarshal(b2, &empty); err != nil {
		t.Fatal(err)
	}
	if empty.Evidence != nil {
		t.Fatalf("空数据不应输出 evidence: %s", b2)
	}
}
