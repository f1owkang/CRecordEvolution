package main

import (
	"encoding/json"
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
	ev := buildCapacityEvidence(d, snap, 3, ids, now)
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
	if ev := buildCapacityEvidence(Design{}, Snapshot{}, 0, nil, 1_700_000_000); ev != nil {
		t.Fatalf("空数据不应编造证据链: %+v", ev)
	}
	// 只有校准/电池档案但没有设计容量、估算、采样和会话时仍应省略。
	if ev := buildCapacityEvidence(Design{}, Snapshot{Calib: &CalibInfo{}}, 2, nil, 1_700_000_000); ev != nil {
		t.Fatalf("没有容量证据时不应输出: %+v", ev)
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
	snap.Evidence = buildCapacityEvidence(d, snap, 2, []string{"100-200"}, now.Unix())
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
