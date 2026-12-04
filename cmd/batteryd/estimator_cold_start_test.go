package main

import (
	"fmt"
	"sort"
	"testing"
)

const (
	coldStartSupport    = 3
	coldStartWindow     = 5
	coldStartAgreement  = 0.05
	coldStartMinQuality = 0.85
)

type coldStartSample struct {
	capacityUAh int64
	weight      float64
}

// coldStartMedian 是回放候选。先累计质量合格的会话，近期样本加权中位数
// 得到至少三笔落在其 ±5% 内的会话支持后才公开容量，随后沿用 Stable 更新。
type coldStartMedian struct {
	stable  *Stable
	samples []coldStartSample
}

func (c *coldStartMedian) OnSession(sr SettledSession) (EstUpdate, error) {
	if c.stable.kvInt(kvKeySamples) > 0 {
		return c.stable.OnSession(sr)
	}
	res := evaluateStable(sr)
	if !res.Accepted {
		return EstUpdate{}, &RejectError{Result: res}
	}
	if res.EstUAh <= 0 || (sr.CounterUAh <= 0 && (!sr.Calibrated || sr.CounterKnown)) {
		return EstUpdate{}, nil
	}
	qualityInput := sr
	// 电量计已采信时，容量观测不依赖电流积分的单位。
	qualityInput.Calibrated = sr.Calibrated || sr.CounterUAh > 0
	weight := stableSessionWeight(qualityInput, 0, 0, res.EstUAh).Weight
	base := stablePartialWeight
	if sr.EndCap >= fullSealCap {
		base = stableFullWeight
	}
	if weight < coldStartMinQuality*base {
		return EstUpdate{}, nil
	}
	c.samples = append(c.samples, coldStartSample{capacityUAh: res.EstUAh, weight: weight})
	if len(c.samples) > coldStartWindow {
		c.samples = c.samples[1:]
	}
	if len(c.samples) < coldStartSupport {
		return EstUpdate{}, nil
	}
	anchor := coldStartWeightedMedian(c.samples)
	support := 0
	for _, sample := range c.samples {
		if float64(absI64(sample.capacityUAh-anchor)) <= coldStartAgreement*float64(anchor) {
			support++
		}
	}
	if support < coldStartSupport {
		return EstUpdate{}, nil
	}
	if err := c.stable.kv.KVSet(kvKeyEmaUAh, fmt.Sprint(anchor)); err != nil {
		return EstUpdate{}, err
	}
	if err := c.stable.kv.KVSet(kvKeySamples, fmt.Sprint(support)); err != nil {
		return EstUpdate{}, err
	}
	return EstUpdate{EstUAh: anchor, Samples: int64(support), Changed: true}, nil
}

func coldStartWeightedMedian(samples []coldStartSample) int64 {
	sorted := append([]coldStartSample(nil), samples...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].capacityUAh < sorted[j].capacityUAh })
	var total, cumulative float64
	for _, s := range sorted {
		total += s.weight
	}
	for _, s := range sorted {
		cumulative += s.weight
		if cumulative >= total/2 {
			return s.capacityUAh
		}
	}
	return sorted[len(sorted)-1].capacityUAh
}

func coldStartSession(impliedUAh, start, end int64) SettledSession {
	return SettledSession{
		Session:    Session{StartCap: start, EndCap: end, AvgI: 2_000_000, TempMin: 27, TempMax: 32, Duration: 3600},
		CounterUAh: impliedUAh * (end - start) / 100, DesignUAh: 5_500_000,
		CounterKnown: true, Calibrated: true, CurrentStdUA: 200_000,
	}
}

func TestEstimatorColdStartBiasedFirstSample(t *testing.T) {
	// 独立合成参考固定为 5000 mAh。首笔观测刻意高/低 1250 mAh，
	// 仍落在设计门内且质量合格。第三笔的 SOC 幅度只有 25 点。
	const referenceUAh = int64(5_000_000)
	for _, tc := range []struct {
		name          string
		firstUAh      int64
		wantAnchorUAh int64
	}{
		{"偏高首样本", 6_250_000, 5_005_000},
		{"偏低首样本", 3_750_000, 4_970_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sessions := []SettledSession{
				coldStartSession(tc.firstUAh, 40, 100),
				coldStartSession(4_970_000, 40, 100),
				coldStartSession(referenceUAh, 50, 75),
				coldStartSession(5_020_000, 40, 100),
				coldStartSession(5_005_000, 40, 100),
			}
			production := NewStable(newMemKV())
			candidate := &coldStartMedian{stable: NewStable(newMemKV())}
			var productionFirst, candidateFirst int
			var productionErrorSum int64
			for i, session := range sessions {
				firstAnchor, err := production.OnSession(session)
				if err != nil {
					t.Fatal(err)
				}
				medianAnchor, err := candidate.OnSession(session)
				if err != nil {
					t.Fatal(err)
				}
				absErrUAh := absI64(firstAnchor.EstUAh - referenceUAh)
				productionErrorSum += absErrUAh
				if firstAnchor.EstUAh > 0 && productionFirst == 0 {
					productionFirst = i + 1
				}
				if i < 4 {
					if medianAnchor != (EstUpdate{}) || candidate.stable.kvInt(kvKeySamples) != 0 || candidate.stable.kvInt(kvKeyEmaUAh) != 0 {
						t.Fatalf("第 %d 笔证据不足，应保持学习中：%+v", i+1, medianAnchor)
					}
					t.Logf("第 %d 笔：生产绝对误差 %.1f mAh，候选学习中", i+1, float64(absErrUAh)/1000)
					continue
				}
				if medianAnchor.EstUAh != tc.wantAnchorUAh || medianAnchor.Samples != 3 {
					t.Fatalf("候选的第四笔高质量样本应完成中位数定锚：%+v", medianAnchor)
				}
				candidateFirst = i + 1
				t.Logf("第 %d 笔：生产绝对误差 %.1f mAh，候选绝对误差 %.1f mAh",
					i+1, float64(absErrUAh)/1000, float64(absI64(medianAnchor.EstUAh-referenceUAh))/1000)
			}
			if productionFirst != 1 || candidateFirst != 5 {
				t.Fatalf("首次可用会话数错误：生产=%d，候选=%d", productionFirst, candidateFirst)
			}
			t.Logf("首次可用：生产第 %d 笔，候选第 %d 笔；生产前 5 笔 MAE %.1f mAh", productionFirst, candidateFirst,
				float64(productionErrorSum)/float64(len(sessions))/1000)
		})
	}
}

func TestEstimatorColdStartWeightedMedian(t *testing.T) {
	if got := coldStartWeightedMedian([]coldStartSample{{4_950_000, 0.1}, {5_000_000, 0.1}, {5_030_000, 0.3}}); got != 5_030_000 {
		t.Fatalf("应按会话权重定锚，got %d µAh", got)
	}
	candidate := &coldStartMedian{stable: NewStable(newMemKV())}
	for _, impliedUAh := range []int64{3_750_000, 4_450_000, 5_020_000, 5_650_000, 6_250_000} {
		upd, err := candidate.OnSession(coldStartSession(impliedUAh, 40, 100))
		if err != nil || upd != (EstUpdate{}) {
			t.Fatalf("样本数已够但相互矛盾，应保持学习中：%+v / %v", upd, err)
		}
	}
}

func TestEstimatorColdStartChargeSourceQuality(t *testing.T) {
	candidate := &coldStartMedian{stable: NewStable(newMemKV())}
	counter := coldStartSession(5_000_000, 40, 100)
	counter.Calibrated = false
	integral := counter
	integral.AccUAs, integral.CounterUAh, integral.CounterKnown = counter.CounterUAh*3600, 0, false
	for range coldStartSupport {
		if u, err := candidate.OnSession(integral); err != nil || u != (EstUpdate{}) {
			t.Fatalf("未经校准的积分仍应学习中：%+v / %v", u, err)
		}
	}
	for i := range coldStartSupport {
		u, err := candidate.OnSession(counter)
		want := int64(0)
		if i == coldStartSupport-1 {
			want = 5_000_000
		}
		if err != nil || u.EstUAh != want {
			t.Fatalf("第 %d 笔有采信电量计的结果应为 %d：%+v / %v", i+1, want, u, err)
		}
	}
}
