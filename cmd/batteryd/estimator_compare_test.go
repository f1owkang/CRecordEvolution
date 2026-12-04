package main

import (
	"math"
	"math/rand"
	"strings"
	"testing"
)

// 标签先由独立的衰减轨迹确定。之后生成带噪声、偶发异常和积分系统偏差的算法输入。
func syntheticReplay(id string, seed, initialUAh int64, kind string) replayDevice {
	rng := rand.New(rand.NewSource(seed))
	d := replayDevice{ID: id, ReportCells: 1, Reference: make(map[int64]int64)}
	const design = int64(5_500_000)
	for i := range 60 {
		trueCap := initialUAh - int64(i)*3_000
		start := int64(20 + rng.Intn(40))
		delta := min(int64(35+rng.Intn(40)), 100-start)
		noise := 1 + rng.NormFloat64()*0.01
		switch {
		case kind == "noisy" && i%9 == 4:
			noise = 1.25
		case kind == "unit-spike" && i == 30:
			noise = 10
		}
		counter := int64(float64(trueCap*delta) / 100 * noise)
		integral := int64(float64(trueCap*delta) / 100 * (0.94 + rng.NormFloat64()*0.005) * 3600)
		const dur = int64(3600)
		endTs := 1_800_000_000 + int64(i+1)*dur
		sess := Session{
			StartTs: endTs - dur, EndTs: endTs, StartCap: start, EndCap: start + delta,
			AccUAs: integral, AvgI: integral / dur, CRate: float64(integral/dur) / float64(design),
			TempMin: 27, TempMax: 33, TempAvg: 30, VStart: 4_200_000, Duration: dur,
		}
		d.Sessions = append(d.Sessions, SettledSession{
			Session: sess, AccUAs: integral, CounterUAh: counter, DesignUAh: design,
			CounterKnown: true, Calibrated: true, CurrentStdUA: 200_000,
		})
		d.Reference[endTs] = trueCap
	}
	return d
}

func TestEstimatorComparisonSynthetic(t *testing.T) {
	train := []replayDevice{syntheticReplay("train", 101, 5_100_000, "noisy")}
	test := []replayDevice{
		syntheticReplay("healthy", 201, 4_900_000, "healthy"),
		syntheticReplay("unit-spike", 202, 5_000_000, "unit-spike"),
		syntheticReplay("noisy", 203, 4_700_000, "noisy"),
	}
	scores, noise, err := compareReplay(train, test)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("独立训练设备 %s；Kalman 过程噪声 %.2f%%/会话", train[0].ID, noise*100)
	for i, result := range scores {
		if len(result.Algorithms) != 4 || result.Common != 60 {
			t.Fatalf("共同计分点或算法数不符：%+v", result)
		}
		t.Log("\n" + formatReplayScores(result))
		for _, s := range result.Algorithms {
			if !isFiniteReplayScore(s.MAPct) || s.MAPct <= 0 || s.Available != 60 || s.FirstAvailable != 1 {
				t.Fatalf("%s 评分异常：%+v", test[i].ID, s)
			}
			if (test[i].ID == "unit-spike" && s.Rejections < 1) || s.Updates+s.Rejections != 60 {
				t.Fatalf("%s 更新计数异常：%+v", test[i].ID, s)
			}
		}
	}

	// 修改测试标签不得改变训练所得参数或测试轨迹上估算器的显示输出。
	for ts := range test[0].Reference {
		test[0].Reference[ts] -= 1_000_000
	}
	rescored, newNoise, err := compareReplay(train, test)
	if err != nil || noise != newNoise {
		t.Fatalf("测试标签影响训练结果：noise=%v/%v err=%v", noise, newNoise, err)
	}
	for i, score := range scores[0].Algorithms {
		changed := rescored[0].Algorithms[i]
		if score.FinalEst != changed.FinalEst || score.MAPct == changed.MAPct {
			t.Fatalf("测试标签应只影响评分：%+v / %+v", score, changed)
		}
	}
}

func isFiniteReplayScore(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func TestEstimatorReplaySplit(t *testing.T) {
	train := syntheticReplay("train", 101, 5_100_000, "healthy")
	test := syntheticReplay("test", 102, 4_900_000, "healthy")
	reject := func(t *testing.T, test replayDevice, want string) {
		t.Helper()
		_, _, err := compareReplay([]replayDevice{train}, []replayDevice{test})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("应拒绝 %q，实际 %v", want, err)
		}
	}
	t.Run("设备ID交集", func(t *testing.T) {
		test.ID = train.ID
		reject(t, test, "设备隔离")
		test.ID = "test"
	})
	t.Run("改名后的会话交集", func(t *testing.T) {
		alias := train
		alias.ID = "train-alias"
		reject(t, alias, "共享会话")
	})
	t.Run("外部参考错位", func(t *testing.T) {
		test.Reference[1] = 5_000_000
		reject(t, test, "不匹配")
	})
}

// 表驱动的假估算器用于把可用、学习中、拒绝分开，验证各算法使用同一分母。
type scriptedReplayEstimator map[int64]int64

func (e scriptedReplayEstimator) OnSession(s SettledSession) (EstUpdate, error) {
	v, ok := e[s.EndTs]
	if !ok {
		return EstUpdate{}, &RejectError{Result: SessionResult{Reason: "test_rejection"}}
	}
	return EstUpdate{EstUAh: v}, nil
}

func TestEstimatorReplayScoring(t *testing.T) {
	d := replayDevice{
		ID: "scoring", ReportCells: 1,
		Reference: map[int64]int64{1: 9000, 2: 5000, 3: 4100, 4: 4050, 5: 4000, 7: 7000},
	}
	for ts := int64(1); ts <= 7; ts++ {
		d.Sessions = append(d.Sessions, SettledSession{Session: Session{EndTs: ts}})
	}
	estimators := []replayEstimator{
		{"immediate", scriptedReplayEstimator{1: 4000, 3: 4000, 4: 4000, 5: 4000, 6: 7000}},
		{"learning", scriptedReplayEstimator{1: 0, 2: 5000, 3: 5000, 5: 4000, 6: 7000}},
	}
	result, err := scoreReplay(d, estimators)
	if err != nil {
		t.Fatal(err)
	}
	if result.Common != 5 || result.Labeled != 6 {
		t.Fatalf("共同计分点与标签数错误：%+v", result)
	}
	a, b := result.Algorithms[0], result.Algorithms[1]
	// 第 2 笔 immediate 拒收并沿用 4000，第 4 笔 learning 拒收并沿用 5000。
	if a.MAEUAh != (1000+100+50)/5.0 || b.MAEUAh != (900+950)/5.0 ||
		a.Available != 7 || b.Available != 6 || a.Rejections != 2 || b.Rejections != 2 ||
		a.Converged != 5 || b.Converged != 0 || a.FirstAvailable != 1 || b.FirstAvailable != 2 {
		t.Fatalf("拒收沿用、共同计分或收敛口径错误：%+v / %+v", a, b)
	}

	delete(d.Reference, 4)
	sparse, err := scoreReplay(d, estimators)
	if err != nil || sparse.Algorithms[0].Converged != 7 {
		t.Fatalf("稀疏参考应按相继参考时点验证，仍按实际会话数报告：%+v / %v", sparse, err)
	}

	d.Reference = nil
	unlabeled, err := scoreReplay(d, estimators)
	if err != nil {
		t.Fatal(err)
	}
	log := formatReplayScores(unlabeled)
	if unlabeled.Common != 0 || !strings.Contains(log, "平均相邻显示变化") ||
		strings.Contains(log, "MAE=") || strings.Contains(log, "MAPE=") || strings.Contains(log, "收敛=") {
		t.Fatalf("无独立参考的稳定性报告异常：%s", log)
	}
}
