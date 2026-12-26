package main

import (
	"encoding/json"
	"errors"
	"math"
	"path/filepath"
	"testing"
)

func newTestLearning(t *testing.T) (*Learning, *Store) {
	t.Helper()
	st, err := OpenStore(filepath.Join(t.TempDir(), "battery.db"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return NewLearning(st, 1), st
}

func kvFloats(t *testing.T, st *Store, key string, wantLen int) []float64 {
	t.Helper()
	v, ok := st.KVGet(key)
	if !ok {
		t.Fatalf("缺少 kv[%s]", key)
	}
	var arr []float64
	if err := json.Unmarshal([]byte(v), &arr); err != nil {
		t.Fatalf("kv[%s] 不是合法 JSON 数组: %v", key, err)
	}
	if len(arr) != wantLen {
		t.Fatalf("kv[%s] 长度 = %d, want %d", key, len(arr), wantLen)
	}
	return arr
}

func seedML(t *testing.T, est *Learning) {
	t.Helper()
	sr := SettledSession{Session: baseSession(), AccUAs: 6480000000, DesignUAh: 4000000}
	upd, err := est.OnSession(sr)
	if err != nil {
		t.Fatalf("种子会话应被接受: %v", err)
	}
	if upd.EstUAh != 3000000 || upd.Samples != 1 {
		t.Fatalf("种子会话 = (%d,%d), want (3000000,1)", upd.EstUAh, upd.Samples)
	}
}

// IQR 门必须有最小带宽：历史比值高度集中（整数化 deltaCap/固定充电习惯）时
// IQR 可收缩到 0，任何正常采样抖动都会被判离群；ratioBandMin 让 ±3% 内的
// 波动照常采信，只有真正的工况阶跃才进入离群/逃逸路径。
func TestLearningIQRHasMinimumBand(t *testing.T) {
	est, st := newTestLearning(t)
	seedML(t, est)
	feed := func(permille int64) (EstUpdate, error) {
		e := kvInt(st, kvKeyEmaUAh)
		sr := SettledSession{Session: baseSession(), AccUAs: e * 2160 * permille / 1000, DesignUAh: 4000000}
		return est.OnSession(sr)
	}
	// 比值完全一致的 8 条会话：IQR 宽度为 0。
	for i := 0; i < 8; i++ {
		if _, err := feed(1000); err != nil {
			t.Fatalf("同值会话 %d 应接受: %v", i, err)
		}
	}
	// 2% 抖动（< 6% 最小带宽的一半）应正常采信，而不是判 outlier。
	if _, err := feed(1020); err != nil {
		t.Fatalf("最小带宽内的正常抖动应接受, got %v", err)
	}
}

// 无设计容量时 ML 通道同样拒收非正隐含容量（残缺积分给出 0）；正常正值仍可
// 作为首笔会话种子写入，门控与 Stable 一致。
func TestLearningDesignMissingRejectsNonPositiveCapacity(t *testing.T) {
	est, _ := newTestLearning(t)
	zero := SettledSession{Session: baseSession(), AccUAs: 0, DesignUAh: 0}
	if _, err := est.OnSession(zero); err == nil {
		t.Fatal("无设计容量时隐含容量为 0 应被拒收")
	} else {
		var re *RejectError
		if !errors.As(err, &re) || re.Result.Reason != "out_of_window" {
			t.Fatalf("拒绝原因 = %v, want out_of_window", err)
		}
	}
	if _, ok := est.kv.KVGet(kvKeyEmaUAh); ok {
		t.Fatal("被拒会话不应写入 EMA")
	}

	positive := SettledSession{Session: baseSession(), AccUAs: 3600 * 70 * 2000, DesignUAh: 0}
	upd, err := est.OnSession(positive)
	if err != nil {
		t.Fatalf("无设计容量时正常正值应可学习: %v", err)
	}
	if upd.EstUAh <= 0 || upd.Samples != 1 {
		t.Fatalf("正值种子结果 = %+v, want EstUAh>0 Samples=1", upd)
	}
}

func TestLearningRejectsColdSeed(t *testing.T) {
	// ML 通道同样启用温度门控：种子阶段冷/热会话不得初始化 EMA
	est, _ := newTestLearning(t)

	sess := baseSession()
	sess.TempMin = 8
	sess.TempMax = 10
	sr := SettledSession{Session: sess, AccUAs: 6480000000, DesignUAh: 4000000}

	_, err := est.OnSession(sr)
	if err == nil {
		t.Fatal("越温种子会话应被拒绝")
	}
	var re *RejectError
	if !errors.As(err, &re) {
		t.Fatalf("错误类型 = %T, want *RejectError", err)
	}
	if re.Result.Reason != "temp_out_of_range" {
		t.Fatalf("Reason = %q, want temp_out_of_range", re.Result.Reason)
	}
	if _, ok := est.kv.KVGet(kvKeyEmaUAh); ok {
		t.Fatal("拒绝后 EMA 不应被写入")
	}
}

func TestLearningSeedsFirstSessionAndConverges(t *testing.T) {
	est, st := newTestLearning(t)
	seedML(t, est)

	var lastSess Session
	for i := 0; i < 60; i++ {
		e := kvInt(st, kvKeyEmaUAh)
		sess := baseSession()
		sess.StartTs += int64(i) * 10000
		sess.EndTs = sess.StartTs + 6000
		sr := SettledSession{Session: sess, AccUAs: e * 2160, DesignUAh: 4000000}

		upd, err := est.OnSession(sr)
		if err != nil {
			t.Fatalf("第 %d 次喂入应被接受: %v", i+1, err)
		}
		if upd.Samples != int64(i+2) {
			t.Fatalf("第 %d 次喂入 Samples = %d, want %d", i+1, upd.Samples, i+2)
		}
		lastSess = sess
	}

	var theta [4]float64
	copy(theta[:], kvFloats(t, st, kvKeyRlsTheta, 4))
	kvFloats(t, st, kvKeyRlsPSym, 10)
	hist := kvFloats(t, st, kvKeyRatioHist, 40)

	// P0 取 100 时 RLS 每步增益较小，60 会话对常数 y=1 的收敛精度按 1e-4
	// 量级断言（实际偏差约 4.7e-5）
	if got := dot4(mlPhi(lastSess, 1), theta); math.Abs(got-1) > 1e-4 {
		t.Fatalf("θᵀφ = %.12f, 与常数 y=1 的偏差超过 1e-4", got)
	}
	for _, r := range hist {
		if math.Abs(r-1) > 1e-9 {
			t.Fatalf("ratio_hist 中出现非 1 比值 %v", r)
		}
	}
}

func TestLearningClipsCorrectionAtUpperBound(t *testing.T) {
	est, st := newTestLearning(t)

	// 预置正式期状态（samples>30）使 θᵀφ 超过 clip 上界：学习期基线随会话
	// 移动后 r→1、θ 收敛于 ~1，clip 无法再从自然训练中触发，只能从预置
	// 病态 θ 验证钳位路径。
	if err := st.KVSet(kvKeySamples, "50"); err != nil {
		t.Fatalf("写 kv[samples]: %v", err)
	}
	if err := st.KVSet(kvKeyEmaUAh, "3000000"); err != nil {
		t.Fatalf("写 kv[ema_ua]: %v", err)
	}
	setKVJSON(t, st, kvKeyRlsTheta, []float64{2.0, 0, 0, 0})
	setKVJSON(t, st, kvKeyRlsPSym, []float64{100, 0, 0, 0, 100, 0, 0, 100, 0, 100})

	sess := baseSession()
	emaBefore := kvInt(st, kvKeyEmaUAh)
	upd, err := est.OnSession(SettledSession{Session: sess, AccUAs: 9288000000, DesignUAh: 4000000})
	if err != nil {
		t.Fatalf("探测会话应被接受: %v", err)
	}

	var post [4]float64
	copy(post[:], kvFloats(t, st, kvKeyRlsTheta, 4))
	pred := dot4(mlPhi(sess, 1), post)
	if pred <= clipHi {
		t.Fatalf("前置条件失败：更新后 θᵀφ = %v 未超过 clip 上界 %v", pred, clipHi)
	}

	w := mlWeight(50)
	corrected := float64(emaBefore) * clipRatio(pred)
	want := int64((1-w)*float64(emaBefore) + w*corrected)
	if upd.EstUAh != want {
		t.Fatalf("clip 生效时 EstUAh = %d, want %d((1-%v)*%d+%v*%v)", upd.EstUAh, want, w, emaBefore, w, corrected)
	}
	if upd.Samples != 51 {
		t.Fatalf("探测会话 Samples = %d, want 51", upd.Samples)
	}
}

func TestLearningBaselineMovesDuringLearning(t *testing.T) {
	// 学习期（samples≤30）基线必须按 stable 同式 EMA 移动：冻结在种子值会让
	// 前 5 个采信会话输出一字不变，显示信息量反而少于 stable。
	est, st := newTestLearning(t)
	seedML(t, est) // ema=3000000

	upd, err := est.OnSession(SettledSession{Session: baseSession(), AccUAs: 9288000000, DesignUAh: 4000000})
	if err != nil {
		t.Fatalf("学习期会话应被接受: %v", err)
	}
	// sFull = 9288000000×100/(60×3600) = 4300000；est = (3000000×7+4300000×3)/10
	if want := int64(3390000); upd.EstUAh != want {
		t.Fatalf("学习期 EstUAh = %d, want %d(基线应随会话移动)", upd.EstUAh, want)
	}
	if v, _ := st.KVGet(kvKeyEmaUAh); v != "3390000" {
		t.Fatalf(`学习期 kv[ema_ua] = %q, want "3390000"`, v)
	}
}

func TestLearningPartialWeightDuringLearning(t *testing.T) {
	// 学习期未满充会话同样经 emaBlend 降权 1/10
	est, st := newTestLearning(t)
	seedML(t, est) // ema=3000000

	sess := baseSession()
	sess.StartCap = 78
	sess.EndCap = 98
	upd, err := est.OnSession(SettledSession{Session: sess, AccUAs: 3096000000, DesignUAh: 4000000})
	if err != nil {
		t.Fatalf("学习期未满充会话应被接受: %v", err)
	}
	// sFull = 3096000000×100/(20×3600) = 4300000；est = (3000000*9+4300000)/10
	if want := int64(3130000); upd.EstUAh != want {
		t.Fatalf("学习期 EstUAh = %d, want %d(未满充降权 1/10)", upd.EstUAh, want)
	}
	if v, _ := st.KVGet(kvKeyEmaUAh); v != "3130000" {
		t.Fatalf(`学习期 kv[ema_ua] = %q, want "3130000"`, v)
	}
}

func TestClipRatioBounds(t *testing.T) {
	cases := []struct {
		in   float64
		want float64
	}{
		{0.69, clipLo},
		{clipLo, clipLo},
		{1.0, 1.0},
		{clipHi, clipHi},
		{1.31, clipHi},
	}
	for _, tc := range cases {
		if got := clipRatio(tc.in); got != tc.want {
			t.Fatalf("clipRatio(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestMLWeightSegments(t *testing.T) {
	cases := []struct {
		n    int64
		want float64
	}{
		{0, 0}, {10, 0}, {30, 0},
		{31, 0.005}, {80, 0.25}, {129, 0.495},
		{130, 0.5}, {200, 0.5},
	}
	for _, tc := range cases {
		if got := mlWeight(tc.n); math.Abs(got-tc.want) > 1e-12 {
			t.Fatalf("mlWeight(%d) = %v, want %v", tc.n, got, tc.want)
		}
	}
}

func TestLearningIQROnlyFromEighthRatio(t *testing.T) {
	est, st := newTestLearning(t)
	seedML(t, est)

	low := SettledSession{Session: baseSession(), AccUAs: 6480000000, DesignUAh: 4000000}
	for i := 0; i < 7; i++ {
		upd, err := est.OnSession(low)
		if err != nil {
			t.Fatalf("第 %d 条正常会话应被接受: %v", i+1, err)
		}
		if upd.Samples != int64(i+2) {
			t.Fatalf("第 %d 条正常会话 Samples = %d, want %d", i+1, upd.Samples, i+2)
		}
	}
	if v, ok := st.KVGet(kvKeyRatioHist); !ok || len(jsonToArray(t, v)) != 7 {
		t.Fatalf("7 条正常会话后 ratio_hist 应恰有 7 个元素, got %q", v)
	}

	outlier := SettledSession{Session: baseSession(), AccUAs: 9288000000, DesignUAh: 4000000}
	upd, err := est.OnSession(outlier)
	if err != nil {
		t.Fatalf("K=7 时不应做 IQR 剔除，离群会话应被接受: %v", err)
	}
	if upd.Samples != 9 {
		t.Fatalf("K=7 接受后 Samples = %d, want 9", upd.Samples)
	}
	if v, _ := st.KVGet(kvKeyRatioHist); len(jsonToArray(t, v)) != 8 {
		t.Fatalf("接受离群值后 ratio_hist 应有 8 个元素")
	}

	upd2, err := est.OnSession(outlier)
	if err == nil {
		t.Fatalf("K=8 起应做 IQR 剔除，得到 %+v", upd2)
	}
	var re *RejectError
	if !errors.As(err, &re) {
		t.Fatalf("错误类型 = %T, want *RejectError", err)
	}
	if re.Result.Reason != "outlier" {
		t.Fatalf("Reason = %q, want outlier", re.Result.Reason)
	}
	if upd2.Changed {
		t.Fatal("剔除时 Changed 应为 false")
	}
	if v, _ := st.KVGet(kvKeyRatioHist); len(jsonToArray(t, v)) != 8 {
		t.Fatal("被剔除的比值不应写入 ratio_hist")
	}
	if v, _ := st.KVGet(kvKeySamples); v != "9" {
		t.Fatalf(`剔除后 kv[samples] = %q, want "9"`, v)
	}
	// 基线在被剔除会话前已随第 8 条离群会话移动到 3390000，剔除本身不再改写
	if v, _ := st.KVGet(kvKeyEmaUAh); v != "3390000" {
		t.Fatalf(`剔除后 kv[ema_ua] = %q, want "3390000"`, v)
	}
}

func TestLearningSigma(t *testing.T) {
	est, st := newTestLearning(t)
	seedML(t, est)

	// 种子分支应把 σ 重置为 0，避免沿用上一台设备/旧数据的残留区间
	if v, _ := st.KVGet(kvKeyEmaSigma); v != "0" {
		t.Fatalf("种子后 kv[%s] = %q, want \"0\"", kvKeyEmaSigma, v)
	}

	// 种子后首批会话仍处学习期（samples≤30）且 sfull_hist 不足 8 个：
	// φᵀPφ 尚无意义、样本散布也不可用，σ 应为 0（由上层 ≤0→nil 降级隐藏 ±）
	upd, err := est.OnSession(SettledSession{Session: baseSession(), AccUAs: 6480000000, DesignUAh: 4000000})
	if err != nil {
		t.Fatalf("会话应被接受: %v", err)
	}
	if upd.SigmaMah != 0 {
		t.Fatalf("散布不足 8 个样本时 SigmaMah = %v, want 0", upd.SigmaMah)
	}
	if v, _ := st.KVGet(kvKeyEmaSigma); v != "0" {
		t.Fatalf("散布不足时 kv[%s] = %q, want \"0\"", kvKeyEmaSigma, v)
	}
}

// popRelStd 测试内独立实现：总体口径相对标准差（std/均值，除以 N），
// 与生产实现分开，避免用被测代码自证期望值
func popRelStd(xs []float64) float64 {
	var sum float64
	for _, x := range xs {
		sum += x
	}
	mean := sum / float64(len(xs))
	var ss float64
	for _, x := range xs {
		d := x - mean
		ss += d * d
	}
	return math.Sqrt(ss/float64(len(xs))) / mean
}

// correctedFromKV 从 kv 读回更新后的 θ，与 σ 计算时刻的 EMA（喂入前的 ema_ua）
// 重算校正容量（mAh 域 σ 的换算基数；persist 后 kv[ema_ua] 已是混合输出 est，不可直接用）
func correctedFromKV(t *testing.T, st *Store, sess Session, emaUAh int64) float64 {
	t.Helper()
	var theta [4]float64
	copy(theta[:], kvFloats(t, st, kvKeyRlsTheta, 4))
	return float64(emaUAh) * clipRatio(dot4(mlPhi(sess, 1), theta))
}

func setKVJSON(t *testing.T, st *Store, key string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal kv[%s]: %v", key, err)
	}
	if err := st.KVSet(key, string(b)); err != nil {
		t.Fatalf("写 kv[%s]: %v", key, err)
	}
}

func TestLearningSigmaZeroUntilSpreadReady(t *testing.T) {
	est, st := newTestLearning(t)
	seedML(t, est)

	// 学习期（samples≤30）内、hist 长度 1..7 不足 8：样本散布不可用，σ 恒为 0
	for i := 0; i < 7; i++ {
		upd, err := est.OnSession(SettledSession{Session: baseSession(), AccUAs: 6480000000, DesignUAh: 4000000})
		if err != nil {
			t.Fatalf("第 %d 条正常会话应被接受: %v", i+1, err)
		}
		if upd.SigmaMah != 0 {
			t.Fatalf("第 %d 条会话 hist 长度 %d < 8, SigmaMah = %v, want 0", i+1, i+1, upd.SigmaMah)
		}
	}

	// 第 8 条会话构造微散布（sFull/ema=1.02）：sfull_hist 恰满 8 个，学习期
	// 出口应给出 σ = sfull_hist 样本相对散布 × est/1000（est 为移动后的基线）
	sess := baseSession()
	emaBefore := kvInt(st, kvKeyEmaUAh)
	sr := SettledSession{Session: sess, AccUAs: 6609600000, DesignUAh: 4000000}
	upd, err := est.OnSession(sr)
	if err != nil {
		t.Fatalf("第 8 条会话应被接受: %v", err)
	}
	if upd.SigmaMah <= 0 {
		t.Fatalf("sfull_hist 满 8 后 SigmaMah = %v, want > 0", upd.SigmaMah)
	}
	sfull := kvFloats(t, st, kvKeySFullHist, 8)
	sFull := int64(6609600000) * 100 / (60 * 3600) // 3060000
	estWant := (emaBefore*7 + sFull*3) / 10        // 学习期基线随会话移动
	if upd.EstUAh != estWant {
		t.Fatalf("学习期 EstUAh = %d, want %d", upd.EstUAh, estWant)
	}
	want := popRelStd(sfull) * float64(estWant) / 1000
	if math.Abs(upd.SigmaMah-want) > 1e-6 {
		t.Fatalf("学习期出口 SigmaMah = %v, want 实测散布换算 %v", upd.SigmaMah, want)
	}
}

func TestLearningSigmaCappedByEmpiricalSpread(t *testing.T) {
	est, st := newTestLearning(t)

	// 预置一个「P 矩阵远未收敛」的正式期状态：samples=50（>30），
	// P 对角仍为旧量级 1e4，ratio_hist / sfull_hist 为 12 个有散布的固定比值
	if err := st.KVSet(kvKeySamples, "50"); err != nil {
		t.Fatalf("写 kv[samples]: %v", err)
	}
	if err := st.KVSet(kvKeyEmaUAh, "3000000"); err != nil {
		t.Fatalf("写 kv[ema_ua]: %v", err)
	}
	setKVJSON(t, st, kvKeyRlsPSym, []float64{1e4, 0, 0, 0, 1e4, 0, 0, 1e4, 0, 1e4})
	setKVJSON(t, st, kvKeyRatioHist, []float64{0.96, 0.97, 0.98, 0.99, 1.00, 1.01, 1.02, 1.03, 1.04, 1.05, 1.06, 1.07})
	setKVJSON(t, st, kvKeySFullHist, []float64{2880000, 2910000, 2940000, 2970000, 3000000, 3030000, 3060000, 3090000, 3120000, 3150000, 3180000, 3210000})

	sess := baseSession()
	emaBefore := kvInt(st, kvKeyEmaUAh)
	upd, err := est.OnSession(SettledSession{Session: sess, AccUAs: 6480000000, DesignUAh: 4000000})
	if err != nil {
		t.Fatalf("会话应被接受: %v", err)
	}

	// σ 不得超过 sfull_hist 样本相对散布对应的 mAh 上界
	sfull := kvFloats(t, st, kvKeySFullHist, 13)
	corrected := correctedFromKV(t, st, sess, emaBefore)
	upper := popRelStd(sfull) * corrected / 1000
	if upd.SigmaMah <= 0 || upd.SigmaMah > upper+1e-9 {
		t.Fatalf("SigmaMah = %v, want ∈ (0, 实测散布上界 %v]", upd.SigmaMah, upper)
	}

	// 且确实压低了 P 通道：封顶后的 σ_rel 应小于 √(φᵀPφ)
	var p [4][4]float64
	p = symToP(kvFloats(t, st, kvKeyRlsPSym, 10))
	sigmaRelP := math.Sqrt(quadForm(p, mlPhi(sess, 1)))
	if got := upd.SigmaMah * 1000 / corrected; got >= sigmaRelP {
		t.Fatalf("封顶后 σ_rel = %v, 应小于 P 通道 √(φᵀPφ) = %v", got, sigmaRelP)
	}
}

func TestLearningSigmaConvergesWithTighterP0(t *testing.T) {
	est, st := newTestLearning(t)
	seedML(t, est)

	// 正常收敛场景：r 围绕 1.0 以 ±2% 噪声波动（固定 5 点循环，样本相对散布
	// ≈ 0.014）。P0 收紧 + 样本散布封顶后，60 次迭代的 σ_rel 应明显小于 0.05
	// （P0=1e4 且无封顶时会到 0.15 量级）。
	pattern := []float64{1.000, 1.020, 0.980, 1.010, 0.990}
	var sess Session
	var upd EstUpdate
	var emaBefore int64
	for i := 0; i < 60; i++ {
		sess = baseSession()
		emaBefore = kvInt(st, kvKeyEmaUAh)
		var err error
		upd, err = est.OnSession(SettledSession{
			Session:   sess,
			AccUAs:    int64(math.Round(pattern[i%len(pattern)] * float64(emaBefore) * 2160)),
			DesignUAh: 4000000,
		})
		if err != nil {
			t.Fatalf("第 %d 次喂入应被接受: %v", i+1, err)
		}
	}

	corrected := correctedFromKV(t, st, sess, emaBefore)
	sigmaRel := upd.SigmaMah * 1000 / corrected
	if sigmaRel >= 0.05 {
		t.Fatalf("60 次会话后 σ_rel = %v, want < 0.05（P0 收紧后应明显收敛）", sigmaRel)
	}
	if sigmaRel <= 0 {
		t.Fatalf("60 次会话后 σ_rel = %v, want > 0（不应走 σ=0 降级路径）", sigmaRel)
	}
}

func jsonToArray(t *testing.T, s string) []float64 {
	t.Helper()
	var arr []float64
	if err := json.Unmarshal([]byte(s), &arr); err != nil {
		t.Fatalf("不是合法 JSON 数组: %v", err)
	}
	return arr
}
