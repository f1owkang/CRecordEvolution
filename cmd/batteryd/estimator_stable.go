package main

import (
	"math"
	"strconv"
)

const (
	stableTempMinC = 15
	// 上界 45°C：锂电池标准充电温度窗上限，充电控制器在此之上才强制降流；
	// 夏季机身常达 41~44°C，40°C 门限会把这类会话整批拒收、白丢近三成样本，
	// 且未满充降权路径本就抑制其显示拉动，45°C 放行无碍。
	stableTempMaxC = 45
	minDeltaCap    = 20
	// fullSealCap 满充封账下沿：cap=100 封账或 status=Full 去抖结算（可落在 99）
	// 视为满充。仅作 EMA 权重分界而非门控——未满充会话的隐含容量随结束点
	// 系统性偏高（内核报数中段滞后于真实 SOC），全部拒收会饿死日常
	// 补电场景，降权采信折中显示漂移与采信量。
	fullSealCap = 99

	kvKeySamples = "samples"
	kvKeyEmaUAh  = "ema_ua"

	// 自适应权重：满充/未满充的基准权重仍为 0.30/0.10，
	// 再按 SOC 幅度、温度波动、电流稳定性、采样完整性、电量来源、单位校准
	// 与离群程度做乘性调整；最终夹到 [0.02, 0.35]。
	stableFullWeight    = 0.30
	stablePartialWeight = 0.10
	stableWeightMin     = 0.02
	stableWeightMax     = 0.35
	// stableOutlierWeight 显示值与当前 EMA 偏差超过 ±30% 时的权重上限：
	// 不直接拒收（避免 EMA 冻结），但把单次异常会话的影响压到很小。
	stableOutlierWeight = 0.05
	// stableOutlierRatio 判「明显离群」的相对偏差（0.30 ⇒ 比值 0.7~1.3）。
	stableOutlierRatio = 0.30
	// stableOutlierMinSamples 离群阻尼从第 5 个有效会话起生效：前几笔样本
	// 本身就在建立基线，过早比较没有意义。
	stableOutlierMinSamples = 5
	// stableSocFullDelta SOC 幅度达到该百分点时权重不再打折（低于时从
	// minDeltaCap 的 0.70 线性升到 1.0）。
	stableSocFullDelta = 60
)

// stableWeight 是一次会话的自适应权重结果。
type stableWeight struct {
	Weight float64
	Note   string
}

// stableSessionWeight 按会话质量计算并入 EMA 的权重。质量证据：
//   - SOC 幅度：delta 20 点 → ×0.70，≥60 点 → ×1.0（越大越可信）；
//   - 温度波动：TempMax-TempMin >10℃ 起按每度 2% 降权，最多 ×0.70；
//   - 电流稳定性：会话电流幅值 CV >0.8 起降权，最多 ×0.80（CV 尾段自然
//     下降是正常现象，阈值放宽避免误伤）；
//   - 采样完整性：缺失秒数占比 >10% 时按比例降权，最多 ×0.50；
//   - 电量来源：有电量计但本会话被拒（CounterKnown && CounterUAh<=0）×0.70；
//     设备没有电量计时不惩罚（积分是唯一可用口径）；
//   - 单位校准：电流刻度不可确定（幅值启发式）×0.80；
//   - 离群阻尼：samples ≥5 且隐含容量与当前 EMA 偏差 >30% 时权重上限 0.05。
//
// 最终权重夹到 [0.02, 0.35]。质量分项写进 Note 供结算日志追溯。
func stableSessionWeight(sr SettledSession, emaUAh, samples, estUAh int64) stableWeight {
	base := stablePartialWeight
	if sr.EndCap >= fullSealCap {
		base = stableFullWeight
	}
	w := base
	var notes []string

	// SOC 幅度。
	delta := sr.EndCap - sr.StartCap
	span := 1.0
	if delta < stableSocFullDelta {
		if delta < minDeltaCap {
			delta = minDeltaCap
		}
		span = 0.70 + 0.30*float64(delta-minDeltaCap)/float64(stableSocFullDelta-minDeltaCap)
	}
	if span < 1 {
		w *= span
		notes = append(notes, "soc")
	}

	// 温度波动。
	if spread := sr.TempMax - sr.TempMin; spread > 10 {
		f := 1 - math.Min(float64(spread-10)*0.02, 0.30)
		w *= f
		notes = append(notes, "temp")
	}

	// 电流稳定性。
	if sr.CurrentStdUA > 0 && sr.AvgI > 0 {
		cv := float64(sr.CurrentStdUA) / float64(absI64(sr.AvgI))
		if cv > 0.8 {
			f := 1 - math.Min((cv-0.8)*0.25, 0.20)
			w *= f
			notes = append(notes, "current")
		}
	}

	// 采样完整性。
	if sr.Duration > 0 && sr.MissingSecs > 0 {
		if ratio := float64(sr.MissingSecs) / float64(sr.Duration); ratio > 0.10 {
			f := 1 - math.Min(ratio, 0.50)
			w *= f
			notes = append(notes, "gap")
		}
	}

	// 电量来源：有电量计却被拒收才降权。
	if sr.CounterKnown && sr.CounterUAh <= 0 {
		w *= 0.70
		notes = append(notes, "integral")
	}

	// 电流单位未校准（幅值启发式）降权。
	if !sr.Calibrated {
		w *= 0.80
		notes = append(notes, "uncalibrated")
	}

	// 稳健离群阻尼。
	if samples >= stableOutlierMinSamples && emaUAh > 0 && estUAh > 0 {
		ratio := float64(estUAh) / float64(emaUAh)
		if ratio < 1-stableOutlierRatio || ratio > 1+stableOutlierRatio {
			if w > stableOutlierWeight {
				w = stableOutlierWeight
			}
			notes = append(notes, "outlier")
		}
	}

	w = math.Max(stableWeightMin, math.Min(stableWeightMax, w))
	return stableWeight{Weight: w, Note: joinWeightNotes(notes)}
}

// joinWeightNotes 用逗号拼接质量分项，空列表返回空串。
func joinWeightNotes(notes []string) string {
	out := ""
	for i, n := range notes {
		if i > 0 {
			out += ","
		}
		out += n
	}
	return out
}

// blendEma 按浮点权重把 est 并入 old（向零截断，与旧整数 EMA 的取整口径一致，
// 避免 µAh 级浮点尾数改变既有显示的最后一两位）。w=0 返回 old。
func blendEma(old, est int64, w float64) int64 {
	if w <= 0 {
		return old
	}
	if w >= 1 {
		return est
	}
	return int64(float64(old)*(1-w) + float64(est)*w)
}

// emaBlend 单会话向基线融合：满充会话权重 3/10，未满充会话降权至 1/10。
// ML 学习期仍用它（固定权重），Stable 走 stableSessionWeight 的自适应权重。
func emaBlend(old, est, endCap int64) int64 {
	if endCap >= fullSealCap {
		return (old*7 + est*3) / 10
	}
	return (old*9 + est) / 10
}

// Stable 是默认估算器：隐含容量按自适应权重并入 EMA 基线。
type Stable struct{ kv KVStore }

// OnSession 结算一个充电会话：门控通过后把隐含容量按质量权重并入 EMA 基线。
func (s *Stable) OnSession(sr SettledSession) (EstUpdate, error) {
	res := evaluateStable(sr)
	if !res.Accepted {
		return EstUpdate{}, &RejectError{Result: res}
	}

	samples := s.kvInt(kvKeySamples)
	old := s.kvInt(kvKeyEmaUAh)
	ema := res.EstUAh
	weight := stableWeight{}
	if samples > 0 {
		weight = stableSessionWeight(sr, old, samples, res.EstUAh)
		ema = blendEma(old, res.EstUAh, weight.Weight)
	}
	samples++

	if err := s.kv.KVSet(kvKeyEmaUAh, strconv.FormatInt(ema, 10)); err != nil {
		return EstUpdate{}, err
	}
	if err := s.kv.KVSet(kvKeySamples, strconv.FormatInt(samples, 10)); err != nil {
		return EstUpdate{}, err
	}
	return EstUpdate{
		EstUAh: ema, Samples: samples, Changed: true,
		Weight: weight.Weight, WeightNote: weight.Note,
	}, nil
}

// tempOutOfRange 判断会话温度是否越界；temp 节点缺失时 TempMin=TempMax=0
// （未知温度），不做门控。
func tempOutOfRange(sr SettledSession) bool {
	if sr.TempMin == 0 && sr.TempMax == 0 {
		return false
	}
	return sr.TempMin < stableTempMinC || sr.TempMax > stableTempMaxC
}

// capacityInWindow 判隐含满容量是否落在设计容量 0.5~1.5 倍的合理窗口内。
// designUAh 为 0（charge_full_design 缺失）时无从判定，一律放行以启动学习。
// 会话通道与中段校准通道共用本口径：两条通道都会吃到量纲误判/脏样本，门控
// 口径必须一致，否则校准通道会绕过会话通道的门。
func capacityInWindow(fullUAh, designUAh int64) bool {
	if designUAh <= 0 {
		return true
	}
	return fullUAh*2 >= designUAh && fullUAh*2 <= designUAh*3
}

func evaluateStable(sr SettledSession) SessionResult {
	if tempOutOfRange(sr) {
		return SessionResult{Reason: "temp_out_of_range"}
	}
	delta := sr.EndCap - sr.StartCap
	if delta < minDeltaCap {
		return SessionResult{Reason: "delta_lt_20"}
	}
	fullUAh := fullCapacityUAh(sr, delta)
	if !capacityInWindow(fullUAh, sr.DesignUAh) {
		return SessionResult{Reason: "out_of_window"}
	}
	return SessionResult{Accepted: true, EstUAh: fullUAh}
}

func (s *Stable) kvInt(key string) int64 {
	v, ok := s.kv.KVGet(key)
	if !ok {
		return 0
	}
	n, _ := strconv.ParseInt(v, 10, 64)
	return n
}
