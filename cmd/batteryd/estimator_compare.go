// 离线估算器对照。真实设备的输入和独立参考由 replay 用例提供。
package main

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

const (
	defaultKalmanProcessNoise = 0.005
	replayConvergenceErrorPct = 5
	replayConvergencePoints   = 3
)

// replayDevice 的会话按结束时间正序排列。标签按结束时间记录，允许缺失。
// 标签只交给评分器，设计容量仍由每笔会话单独提供。
type replayDevice struct {
	ID          string
	ReportCells int
	Sessions    []SettledSession
	Reference   map[int64]int64 // Unix 秒 → 外部实测容量（µAh）
}

type replayScores struct {
	Device                    string
	Sessions, Labeled, Common int
	Algorithms                []estimatorScore
}

type estimatorScore struct {
	Name                           string
	FinalEst                       int64 // µAh
	Available, Updates, Rejections int
	FirstAvailable, Converged      int // 1 基会话序号；0 表示未达到
	MAEUAh, MAPct                  float64
	MeanAbsChangeUAh               float64
}

type replayEstimator struct {
	name string
	impl Estimator
}

func newReplayEstimators(cells int, kalmanNoise float64) []replayEstimator {
	return []replayEstimator{
		{"legacy-ema", &legacyEMA{}},
		{"adaptive-ema", NewStable(newMemKV())},
		{"rls-ml", NewLearning(newMemKV(), cells)},
		{"kalman", &kalmanBench{processNoise: kalmanNoise}},
	}
}

// legacyEMA 是固定权重 Stable：满充 3/10、未满充 1/10。
type legacyEMA struct{ ema int64 }

func (l *legacyEMA) OnSession(sr SettledSession) (EstUpdate, error) {
	res := evaluateStable(sr)
	if !res.Accepted {
		return EstUpdate{}, &RejectError{Result: res}
	}
	if l.ema > 0 {
		l.ema = emaBlend(l.ema, res.EstUAh, sr.EndCap)
	} else {
		l.ema = res.EstUAh
	}
	return EstUpdate{EstUAh: l.ema}, nil
}

// kalmanBench 是一维随机游走 Kalman，按会话质量给观测噪声。
type kalmanBench struct {
	x, p         float64
	processNoise float64
}

func (k *kalmanBench) OnSession(sr SettledSession) (EstUpdate, error) {
	// 每个会话观测时点都推进过程方差；观测拒收时容量显示仍保持。
	k.p += math.Pow(k.processNoise*k.x, 2)
	res := evaluateStable(sr)
	if !res.Accepted {
		return EstUpdate{}, &RejectError{Result: res}
	}
	z := float64(res.EstUAh)
	rel := 0.06
	if sr.CounterUAh > 0 {
		rel = 0.03
	}
	if !sr.Calibrated {
		rel *= 1.5
	}
	if sr.CurrentStdUA > 0 && sr.AvgI > 0 && float64(sr.CurrentStdUA)/float64(sr.AvgI) > 0.8 {
		rel *= 1.2
	}
	r := math.Pow(rel*z, 2)
	if k.x == 0 {
		k.x, k.p = z, r
	} else {
		gain := k.p / (k.p + r)
		k.x += gain * (z - k.x)
		k.p *= 1 - gain
	}
	return EstUpdate{EstUAh: int64(k.x)}, nil
}

// 对照基准的估算器状态按设备重建，只写入内存。
type memKV struct{ m map[string]string }

func newMemKV() *memKV { return &memKV{m: make(map[string]string)} }

func (m *memKV) KVGet(k string) (string, bool) {
	v, ok := m.m[k]
	return v, ok
}

func (m *memKV) KVSet(k, v string) error {
	m.m[k] = v
	return nil
}

func validateReplaySplit(train, test []replayDevice) error {
	if len(test) == 0 {
		return errors.New("回放需要至少一台测试设备")
	}
	type sessionIdentity struct{ startTs, endTs, startCap, endCap, accUAs, counterUAh int64 }
	trainSessions := make(map[sessionIdentity]string)
	seen := make(map[string]bool)
	for split, cohort := range [][]replayDevice{train, test} {
		for _, d := range cohort {
			if d.ID == "" || seen[d.ID] {
				return fmt.Errorf("设备 ID 为空或重复 %q，训练与测试必须按设备隔离", d.ID)
			}
			seen[d.ID] = true
			if (d.ReportCells != 1 && d.ReportCells != 2) || len(d.Sessions) == 0 {
				return fmt.Errorf("设备 %q 缺有效电芯口径或会话", d.ID)
			}
			var previousEnd int64
			matched := 0
			for _, s := range d.Sessions {
				if s.EndTs <= previousEnd {
					return fmt.Errorf("设备 %q 的会话结束时间未严格递增，时间戳 %d", d.ID, s.EndTs)
				}
				previousEnd = s.EndTs
				// 除设备 ID 外，检查换名导出时仍共享的会话记录。
				identity := sessionIdentity{s.StartTs, s.EndTs, s.StartCap, s.EndCap, s.AccUAs, s.CounterUAh}
				if split == 0 {
					trainSessions[identity] = d.ID
				} else if id, exists := trainSessions[identity]; exists {
					return fmt.Errorf("测试设备 %q 和训练设备 %q 共享会话（%d）", d.ID, id, s.EndTs)
				}
				if ref, ok := d.Reference[s.EndTs]; ok {
					if ref <= 0 {
						return fmt.Errorf("设备 %q 在 %d 的外部参考容量必须为正", d.ID, s.EndTs)
					}
					matched++
				}
			}
			if matched != len(d.Reference) {
				return fmt.Errorf("设备 %q 的 %d 个外部参考时间戳与会话结束时间不匹配", d.ID, len(d.Reference)-matched)
			}
		}
	}
	return nil
}

// compareReplay 只在有标签的训练设备上选择 Kalman 过程噪声。测试设备的
// 状态从零开始，按时间在线更新，EMA 和 RLS 使用既有参数。
func compareReplay(train, test []replayDevice) ([]replayScores, float64, error) {
	if err := validateReplaySplit(train, test); err != nil {
		return nil, 0, err
	}
	noise, err := tuneReplayKalman(train)
	if err != nil {
		return nil, 0, err
	}
	results := make([]replayScores, 0, len(test))
	for _, d := range test {
		scores, err := scoreReplay(d, newReplayEstimators(d.ReportCells, noise))
		if err != nil {
			return nil, 0, err
		}
		results = append(results, scores)
	}
	return results, noise, nil
}

func tuneReplayKalman(train []replayDevice) (float64, error) {
	bestNoise, bestError := defaultKalmanProcessNoise, math.Inf(1)
	// 默认值先试；误差相同保留先尝试的值。每台有可计分点的设备等权。
	for _, noise := range []float64{defaultKalmanProcessNoise, 0.002, 0.01} {
		var sum float64
		var devices int
		for _, d := range train {
			if len(d.Reference) == 0 {
				continue
			}
			scores, err := scoreReplay(d, []replayEstimator{{"kalman", &kalmanBench{processNoise: noise}}})
			if err != nil {
				return 0, err
			}
			if scores.Common > 0 {
				sum += scores.Algorithms[0].MAPct
				devices++
			}
		}
		if devices > 0 && sum/float64(devices) < bestError {
			bestNoise, bestError = noise, sum/float64(devices)
		}
	}
	return bestNoise, nil
}

// scoreReplay 以测试会话结束为共同计分时点，算更新后的容量值。门控拒绝
// 保持上次可显示的容量，所以拒收本身无法剔除困难点。误差采用有独立参考且
// 所有算法都有容量值的交集；同时报告全时点可用率，显式反映学习期的代价。
// 收敛按相继的共同计分点验证，耗时以经过的所有会话数计。
func scoreReplay(d replayDevice, estimators []replayEstimator) (replayScores, error) {
	result := replayScores{Device: d.ID, Sessions: len(d.Sessions), Labeled: len(d.Reference),
		Algorithms: make([]estimatorScore, len(estimators))}
	streaks := make([]int, len(estimators))
	for i, est := range estimators {
		result.Algorithms[i].Name = est.name
	}
	for i, sr := range d.Sessions {
		ref := d.Reference[sr.EndTs]
		common := ref > 0
		for j, est := range estimators {
			score := &result.Algorithms[j]
			previous := score.FinalEst
			update, err := est.impl.OnSession(sr)
			if err != nil {
				var rejected *RejectError
				if !errors.As(err, &rejected) {
					return replayScores{}, fmt.Errorf("设备 %q 会话 %d %s 更新失败：%w", d.ID, sr.EndTs, est.name, err)
				}
				score.Rejections++
			} else if update.EstUAh > 0 {
				score.Updates++
				score.FinalEst = update.EstUAh
			}
			if score.FinalEst > 0 {
				score.Available++
				if score.FirstAvailable == 0 {
					score.FirstAvailable = i + 1
				}
				if previous > 0 {
					score.MeanAbsChangeUAh += math.Abs(float64(score.FinalEst - previous))
				}
			} else {
				common = false
			}
		}
		if !common {
			continue
		}
		result.Common++
		for j := range result.Algorithms {
			score := &result.Algorithms[j]
			absErr := math.Abs(float64(score.FinalEst - ref))
			errPct := absErr / float64(ref) * 100
			score.MAEUAh += absErr
			score.MAPct += errPct
			if errPct > replayConvergenceErrorPct {
				streaks[j] = 0
			} else {
				streaks[j]++
				if streaks[j] == replayConvergencePoints && score.Converged == 0 {
					score.Converged = i + 1
				}
			}
		}
	}
	for j := range result.Algorithms {
		score := &result.Algorithms[j]
		if result.Common > 0 {
			score.MAEUAh /= float64(result.Common)
			score.MAPct /= float64(result.Common)
		}
		if score.Available > 1 {
			score.MeanAbsChangeUAh /= float64(score.Available - 1)
		}
	}
	return result, nil
}

func formatReplayScores(scores replayScores) string {
	var out strings.Builder
	fmt.Fprintf(&out, "%s：%d 笔会话，%d 个独立参考时点，%d 个共同计分时点\n",
		scores.Device, scores.Sessions, scores.Labeled, scores.Common)
	if scores.Common == 0 {
		out.WriteString("  无共同独立参考计分点，仅报告稳定性与可用性\n")
	}
	for _, s := range scores.Algorithms {
		fmt.Fprintf(&out, "  %-12s 可用=%d/%d (%.1f%%) 首次可用=%s 更新=%d 拒收=%d",
			s.Name, s.Available, scores.Sessions, 100*float64(s.Available)/float64(scores.Sessions),
			replaySessionNumber(s.FirstAvailable), s.Updates, s.Rejections)
		if s.Available > 1 {
			fmt.Fprintf(&out, " 平均相邻显示变化=%.1f mAh", s.MeanAbsChangeUAh/1000)
		}
		if scores.Common > 0 {
			fmt.Fprintf(&out, " MAE=%.1f mAh MAPE=%.2f%% 收敛=%s", s.MAEUAh/1000, s.MAPct,
				replaySessionNumber(s.Converged))
		}
		out.WriteByte('\n')
	}
	return out.String()
}

func replaySessionNumber(n int) string {
	if n == 0 {
		return "未达到"
	}
	return fmt.Sprintf("第 %d 笔", n)
}
