package main

import (
	"math"
	"testing"
)

// 估算器对照（离线合成轨迹）：同一串会话分别驱动 legacy EMA、质量权重 EMA、
// RLS 与 Kalman，比较相对真实容量的平均绝对误差。合成轨迹只用于验证方法学与
// 相对趋势，不能当作真机精度；ML 仍只走 -X main.channel=ml 实验通道。
func TestEstimatorComparisonSynthetic(t *testing.T) {
	cases := []struct {
		kind string
		// 质量权重 EMA 允许相对 legacy 的最大误差比（healthy/unite 允许轻微
		// 滞后，noisy 要求不差于 legacy，检验离群阻尼）。
		maxRatio float64
	}{
		{"healthy", 1.25},
		{"unite", 1.25},
		{"noisy", 1.05},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			sessions, truths := syntheticTrajectory(tc.kind, 60)
			scores := CompareEstimators(sessions, truths)
			if len(scores) != 4 {
				t.Fatalf("应返回 4 个估算器结果，got %d", len(scores))
			}
			t.Logf("%s:\n%s", tc.kind, formatScoreTable(scores))
			byName := make(map[string]estimatorScore, len(scores))
			for _, s := range scores {
				if math.IsNaN(s.MAPct) || math.IsInf(s.MAPct, 0) {
					t.Fatalf("%s 误差非有限值: %+v", s.Name, s)
				}
				if s.FinalEst <= 0 {
					t.Fatalf("%s 未产生有效估计: %+v", s.Name, s)
				}
				byName[s.Name] = s
			}
			legacy, adaptive := byName["legacy-ema"], byName["adaptive-ema"]
			if legacy.MAPct <= 0 || adaptive.MAPct <= 0 {
				t.Fatalf("基准误差应为正: legacy=%v adaptive=%v", legacy.MAPct, adaptive.MAPct)
			}
			if adaptive.MAPct > legacy.MAPct*tc.maxRatio {
				t.Fatalf("质量权重 EMA 误差 %.2f%% 超过 legacy %.2f%% 的 %.2f 倍",
					adaptive.MAPct, legacy.MAPct, tc.maxRatio)
			}
			if _, ok := byName["rls-ml"]; !ok {
				t.Fatal("对照必须包含 RLS（ML 实验版）")
			}
			if _, ok := byName["kalman"]; !ok {
				t.Fatal("对照必须包含 Kalman")
			}
		})
	}
}
