// 估算器对照基准（离线、纯计算）：同一串充电会话分别喂给
//
//	legacy EMA（固定 30%/10% 权重）
//	adaptive EMA（当前 Stable 质量权重）
//	RLS（ML 实验版）
//	Kalman（随机游走容量状态 + 会话质量噪声）
//
// 并用已知真实容量的合成轨迹比较相对误差。它只回答「在同一批数据上各算法
// 的输出误差是多少」，不代表真机精度：真实轨迹需要脱敏回放（见 replay 用例与
// CRE_REPLAY_DB）才能评价。ML 仍只通过 -X main.channel=ml 的实验通道启用，
// 在真实误差证明之前不改变默认通道。
package main

import (
	"errors"
	"math"
	"math/rand"
	"strconv"
)

// estimatorScore 是一个估算器在一条轨迹上的汇总。
type estimatorScore struct {
	Name       string
	MAPct      float64 // 预热后各会话估计相对真实容量的平均绝对百分比误差
	FinalEst   int64   // 最后一次采信估计（µAh）
	FinalTruth int64   // 轨迹终点真实容量（µAh）
	Updates    int     // 实际采纳/更新的会话数
	Rejections int     // 门控拒绝或离群剔除的会话数
}

// benchEstimator 是统一驱动的估算器接口：Update 返回本次融合后的容量
// （µAh）；如返回 RejectError 表示会话被门控拒绝（保留上一次估计）。
type benchEstimator interface {
	Name() string
	Update(sr SettledSession) (int64, error)
}

// legacyEMA 是固定权重 Stable：满充 3/10、未满充 1/10。
type legacyEMA struct {
	ema     int64
	samples int64
}

func (l *legacyEMA) Name() string { return "legacy-ema" }
func (l *legacyEMA) Update(sr SettledSession) (int64, error) {
	res := evaluateStable(sr)
	if !res.Accepted {
		return 0, &RejectError{Result: res}
	}
	if l.samples == 0 {
		l.ema = res.EstUAh
		l.samples = 1
		return l.ema, nil
	}
	l.ema = emaBlend(l.ema, res.EstUAh, sr.EndCap)
	l.samples++
	return l.ema, nil
}

// stableBench 用生产 Stable（自适应质量权重）驱动。
type stableBench struct{ st *Stable }

func (s *stableBench) Name() string { return "adaptive-ema" }
func (s *stableBench) Update(sr SettledSession) (int64, error) {
	upd, err := s.st.OnSession(sr)
	if err != nil {
		return 0, err
	}
	return upd.EstUAh, nil
}

// rlsBench 用生产 ML 实验估算器驱动。
type rlsBench struct{ ml *Learning }

func (r *rlsBench) Name() string { return "rls-ml" }
func (r *rlsBench) Update(sr SettledSession) (int64, error) {
	upd, err := r.ml.OnSession(sr)
	if err != nil {
		return 0, err
	}
	return upd.EstUAh, nil
}

// kalmanBench 是一维随机游走 Kalman：状态为满容量，按会话质量给观测噪声。
// 它不使用 EMA 历史，只保留 x/P，作为「带不确定度的递推估计」对照。
type kalmanBench struct {
	x, p     float64
	seeded   bool
	updates  int
	rejected int
}

func (k *kalmanBench) Name() string { return "kalman" }
func (k *kalmanBench) Update(sr SettledSession) (int64, error) {
	res := evaluateStable(sr)
	if !res.Accepted {
		k.rejected++
		return 0, &RejectError{Result: res}
	}
	z := float64(res.EstUAh)
	rel := 0.06 // 积分口径观测噪声（真实设备积分相对电量计偏低 5~15%）
	if sr.CounterUAh > 0 {
		rel = 0.03 // 电量计差分更稳
	}
	if !sr.Calibrated {
		rel *= 1.5
	}
	if sr.CurrentStdUA > 0 && sr.AvgI > 0 {
		if cv := float64(sr.CurrentStdUA) / float64(absI64(sr.AvgI)); cv > 0.8 {
			rel *= 1.2
		}
	}
	r := math.Pow(rel*z, 2)
	if !k.seeded {
		k.x, k.p, k.seeded = z, r, true
		k.updates++
		return int64(k.x), nil
	}
	// 容量自身缓慢变化：每次会话过程噪声取当前容量的 0.5%。
	k.p += math.Pow(0.005*k.x, 2)
	gain := k.p / (k.p + r)
	k.x += gain * (z - k.x)
	k.p *= 1 - gain
	k.updates++
	return int64(k.x), nil
}

// memKV 是估算器的内存 kv（对照基准不碰数据库）。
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

// CompareEstimators 在同一串会话上并行驱动四种估算器，返回各自误差汇总。
// truths 与 sessions 等长，是每笔会话结束时的真实容量（µAh）。预热期
// benchWarmup 笔不计误差：前几笔都还在建种子/训练学习期，误差没有比较意义。
func CompareEstimators(sessions []SettledSession, truths []int64) []estimatorScore {
	if len(sessions) != len(truths) {
		return nil
	}
	estimators := []benchEstimator{
		&legacyEMA{},
		&stableBench{st: NewStable(newMemKV())},
		&rlsBench{ml: NewLearning(newMemKV(), 1)},
		&kalmanBench{},
	}
	const benchWarmup = 5
	scores := make([]estimatorScore, len(estimators))
	for ei, est := range estimators {
		var absPctSum float64
		var counted, updates, rejections int
		var last int64
		for i, sr := range sessions {
			got, err := est.Update(sr)
			if err != nil {
				var rej *RejectError
				if errors.As(err, &rej) {
					rejections++
					continue
				}
				continue
			}
			last = got
			updates++
			if i >= benchWarmup && truths[i] > 0 && got > 0 {
				absPctSum += math.Abs(float64(got-truths[i])) / float64(truths[i]) * 100
				counted++
			}
		}
		score := estimatorScore{
			Name: est.Name(), FinalEst: last, Updates: updates, Rejections: rejections,
		}
		if counted > 0 {
			score.MAPct = absPctSum / float64(counted)
		}
		if len(truths) > 0 {
			score.FinalTruth = truths[len(truths)-1]
		}
		scores[ei] = score
	}
	return scores
}

// syntheticTrajectory 生成一条已知真实容量的合成会话轨迹（µAh）。kind:
//   - healthy：缓慢线性衰减 + 1% 电量计噪声；
//   - noisy：每 9 笔有 1 笔电量计 +25% 离群，其余 1.5% 噪声；
//   - unite：第 30 笔出现一次性 ×10 单位毛刺，其余同 healthy。
//
// 固定随机种子保证测试可复现；积分口径按真机偏差取电量计值的 0.94（电流
// 积分系统性偏低），用来检验各算法对双口径差异的稳健性。
func syntheticTrajectory(kind string, n int) ([]SettledSession, []int64) {
	rng := rand.New(rand.NewSource(20261202))
	const design = int64(5_000_000)
	sessions := make([]SettledSession, 0, n)
	truths := make([]int64, 0, n)
	base := int64(1_800_000_000)
	for i := 0; i < n; i++ {
		trueCap := design - int64(i)*3_000 // 60 笔约衰减 3.6%
		start := int64(20 + rng.Intn(40))
		delta := int64(35 + rng.Intn(40))
		if start+delta > 100 {
			delta = 100 - start
		}
		counter := trueCap * delta / 100
		noise := 1 + rng.NormFloat64()*0.01
		switch kind {
		case "noisy":
			if i%9 == 4 {
				noise = 1.25
			} else {
				noise = 1 + rng.NormFloat64()*0.015
			}
		case "unite":
			if i == 30 {
				noise = 10
			}
		}
		counter = int64(float64(counter) * noise)
		integral := int64(float64(counter) * 3600 * 0.94)
		dur := int64(3600)
		tempMin := int64(27 + rng.Intn(3))
		tempMax := tempMin + int64(2+rng.Intn(5))
		sess := Session{
			StartTs: base + int64(i)*dur, EndTs: base + int64(i+1)*dur,
			StartCap: start, EndCap: start + delta,
			AccUAs: integral, AvgI: integral / dur,
			CRate:   float64(integral/dur) / 1_000_000,
			TempMin: tempMin, TempMax: tempMax, TempAvg: (tempMin + tempMax) / 2,
			VStart: 4_200_000, Duration: dur, Valid: true,
		}
		sessions = append(sessions, SettledSession{
			Session: sess, AccUAs: integral, CounterUAh: counter, DesignUAh: design,
			CounterKnown: true, Calibrated: true,
			CurrentStdUA: int64(150_000 + rng.Intn(200_000)),
		})
		truths = append(truths, trueCap)
	}
	return sessions, truths
}

// formatScoreTable 把对照结果排成便于测试日志阅读的表格。
func formatScoreTable(scores []estimatorScore) string {
	out := ""
	for _, s := range scores {
		out += "  " + s.Name +
			"  mae=" + strconv.FormatFloat(s.MAPct, 'f', 2, 64) + "%" +
			"  final=" + strconv.FormatInt(s.FinalEst/1000, 10) + "mAh" +
			"  truth=" + strconv.FormatInt(s.FinalTruth/1000, 10) + "mAh" +
			"  updates=" + strconv.Itoa(s.Updates) +
			"  rejected=" + strconv.Itoa(s.Rejections) + "\n"
	}
	return out
}
