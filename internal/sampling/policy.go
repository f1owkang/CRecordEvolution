// Package sampling 只包含采样间隔策略（纯函数），不依赖 sysfs、数据库或会话
// 状态机；daemon 与 Pipeline 通过 State 传值，便于单独演进与测试。
package sampling

import "time"

// 自适应采样间隔：按电池工作状态调整 daemon 轮询步长，降低常驻功耗。所有
// 阈值都是初始经验值，真机功耗/CCCT 窗口覆盖仍需实测校准；策略本身是纯函数，
// 便于用表驱动测试固定行为。
const (
	FastChargeUA     = 3_000_000 // 快充电流门限：≥3A 视为快充
	fastChargeStep   = 15 * time.Second
	normalChargeStep = 30 * time.Second
	tailChargeStep   = 15 * time.Second
	dischargeStep    = 60 * time.Second
	idleStep         = 60 * time.Second
	longIdleStep     = 180 * time.Second
	longIdleAfter    = 10 * time.Minute
	fullStableStep   = 300 * time.Second
	tailCurrentUA    = 1_000_000 // 尾段电流门限：<1A 视为恒压尾段
	tailCapPct       = 95        // 尾段电量门限：≥95% 视为接近满充
	fullStableCapPct = 99        // 满电稳定：≥99% 且没有进行中的会话
)

// State 是采样间隔策略需要的会话状态（由 Pipeline 在每拍结束时提供，
// 不额外读 sysfs）。
type State struct {
	Cap           int64
	CurrentUA     int64
	SessionActive bool
}

// Interval 返回下一拍应使用的轮询间隔。status 为内核 power_supply 的
// 原始 status；idle 为「既不在充电/放电、也没有进行中会话」已持续的时长。
//
// 规则：
//   - 充电中会话：接近满充或电流 <1A ⇒ 15s（尾段）；≥3A ⇒ 15s；其余 30s；
//   - 有会话但 status 已转 Full/Not charging ⇒ 60s（去抖/CV 延续，保持 3 拍≈3 分钟）；
//   - 无会话：Discharging 60s；Full/Not charging 且 ≥99% ⇒ 300s（满电稳定）；
//     其余静置满 10 分钟后 180s，否则 60s。
func Interval(status string, st State, idle time.Duration) time.Duration {
	if st.SessionActive {
		// 非 Charging 的会话延续（去抖/CV 尾段）：维持 60s。会话去抖按 3 拍
		// 计数（≈3 分钟），若这里用 15s 会把墙钟时长压缩到 45s，改变既有行为。
		if status != "Charging" {
			return idleStep
		}
		if st.Cap < tailCapPct && st.CurrentUA >= tailCurrentUA {
			if st.CurrentUA >= FastChargeUA {
				return fastChargeStep
			}
			return normalChargeStep
		}
		return tailChargeStep
	}
	switch status {
	case "Charging":
		if st.CurrentUA >= FastChargeUA {
			return fastChargeStep
		}
		return normalChargeStep
	case "Discharging":
		return dischargeStep
	case "Full", "Not charging":
		if st.Cap >= fullStableCapPct {
			return fullStableStep
		}
		if idle >= longIdleAfter {
			return longIdleStep
		}
		return idleStep
	default:
		if idle >= longIdleAfter {
			return longIdleStep
		}
		return idleStep
	}
}
