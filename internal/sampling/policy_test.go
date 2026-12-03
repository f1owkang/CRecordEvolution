package sampling

import (
	"testing"
	"time"
)

// 自适应采样间隔：覆盖快充/普通充电/尾段/放电/静置/满电稳定各分支，并固定
// 「有会话时绝不长时间不采样」这一安全边界。
func TestIntervalPolicy(t *testing.T) {
	longIdle := longIdleAfter + time.Minute
	cases := []struct {
		name   string
		status string
		st     State
		idle   time.Duration
		want   time.Duration
	}{
		{"充电快充", "Charging", State{Cap: 50, CurrentUA: 3_500_000}, 0, fastChargeStep},
		{"充电普通", "Charging", State{Cap: 50, CurrentUA: 1_500_000}, 0, normalChargeStep},
		{"充电未知电流", "Charging", State{Cap: 50}, 0, normalChargeStep},
		{"会话快充", "Charging", State{Cap: 50, CurrentUA: 3_500_000, SessionActive: true}, 0, fastChargeStep},
		{"会话普通充电", "Charging", State{Cap: 50, CurrentUA: 1_500_000, SessionActive: true}, 0, normalChargeStep},
		{"会话接近满充", "Charging", State{Cap: 96, CurrentUA: 1_500_000, SessionActive: true}, 0, tailChargeStep},
		{"会话尾段低电流", "Charging", State{Cap: 80, CurrentUA: 800_000, SessionActive: true}, 0, tailChargeStep},
		{"满电但会话仍在", "Full", State{Cap: 100, CurrentUA: 800_000, SessionActive: true}, 0, idleStep},
		{"去抖等待", "Discharging", State{Cap: 90, SessionActive: true}, 0, idleStep},
		{"满电稳定", "Full", State{Cap: 100}, longIdle, fullStableStep},
		{"Not charging 满电", "Not charging", State{Cap: 100}, longIdle, fullStableStep},
		{"放电", "Discharging", State{Cap: 60}, longIdle, dischargeStep},
		{"短静置", "Not charging", State{Cap: 80}, 5 * time.Minute, idleStep},
		{"长静置", "Not charging", State{Cap: 80}, longIdle, longIdleStep},
		{"未知状态长静置", "Unknown", State{Cap: 50}, longIdle, longIdleStep},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Interval(tc.status, tc.st, tc.idle); got != tc.want {
				t.Fatalf("Interval(%s,%+v,%v) = %v, want %v",
					tc.status, tc.st, tc.idle, got, tc.want)
			}
		})
	}
	// 安全边界：Charging 会话必须短步长；去抖/CV 延续不超过 60s，不能被
	// 180/300s 拖住。
	for _, status := range []string{"Charging", "Full", "Not charging", "Discharging"} {
		limit := idleStep
		if status == "Charging" {
			limit = normalChargeStep
		}
		if got := Interval(status, State{Cap: 100, CurrentUA: 500_000, SessionActive: true}, longIdle); got > limit {
			t.Fatalf("会话进行中 status=%s 步长 %v 过长（上限 %v）", status, got, limit)
		}
	}
}
