package main

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// 真实设备轨迹回放（需显式提供脱敏导出的 battery.db）：
//
//	CRE_REPLAY_DB=/path/to/battery.db go test ./cmd/batteryd -run TestReplayEstimatorComparison -v
//
// 数据库会先复制到临时目录再迁移/打开，原文件只读不改。对照同一串有效会话上
// legacy EMA、质量权重 EMA、RLS 与 Kalman 的误差；参考值优先取导出目录旁的
// data/design_mah，缺失时取最后 10 笔会话隐含容量的中位数（收敛参考，不是
// 电池真实容量）。没有真实标签时它只用于比较算法稳定性，不能当成精度结论。
func TestReplayEstimatorComparison(t *testing.T) {
	src := os.Getenv("CRE_REPLAY_DB")
	if src == "" {
		t.Skip("未设 CRE_REPLAY_DB，跳过真实数据回放")
	}
	dir := t.TempDir()
	dst := filepath.Join(dir, "battery.db")
	if err := copyFile(src, dst); err != nil {
		t.Skipf("复制 %s 失败: %v", src, err)
	}
	st, err := OpenStore(dst)
	if err != nil {
		t.Fatalf("打开回放库: %v", err)
	}
	defer func() { _ = st.Close() }()

	rows, err := st.SessionsSince(0)
	if err != nil {
		t.Fatal(err)
	}
	var sessions []SettledSession
	var truths []int64
	for _, s := range rows {
		if !s.Valid {
			continue
		}
		delta := s.EndCap - s.StartCap
		if delta < minDeltaCap {
			continue
		}
		sr := SettledSession{
			Session: s, AccUAs: s.AccUAs, CounterUAh: s.CounterUAh,
			CounterKnown: s.CounterUAh > 0, Calibrated: true,
		}
		sessions = append(sessions, sr)
		truths = append(truths, fullCapacityUAh(sr, delta))
	}
	if len(sessions) < trendMinPts {
		t.Skipf("有效会话仅 %d 笔（< %d），不足以对照", len(sessions), trendMinPts)
	}

	scores := CompareEstimators(sessions, truths)
	if len(scores) != 4 {
		t.Fatalf("应返回 4 个估算器结果，got %d", len(scores))
	}
	ref := replayReferenceUAh(src, truths)
	t.Logf("回放 %d 笔有效会话（参考容量 %d mAh，来源 %s）", len(sessions), ref/1000, replayRefSource)
	t.Logf("逐会话相对每次 counter 隐含容量的误差:\n%s", formatScoreTable(scores))
	for _, sc := range scores {
		if sc.FinalEst <= 0 {
			t.Fatalf("%s 未产生有效最终估计", sc.Name)
		}
		if ref > 0 {
			errPct := float64(sc.FinalEst-ref) / float64(ref) * 100
			t.Logf("%-12s final=%d mAh  相对参考=%+.1f%%", sc.Name, sc.FinalEst/1000, errPct)
		}
	}
}

// replayRefSource 记录参考值的来源，便于日志区分「真实设计容量」与「收敛参考」。
var replayRefSource = "late-session consensus"

// replayReferenceUAh 优先读导出目录旁的 data/design_mah；否则取最后 10 笔
// counter 隐含容量的中位数，作为「稳定收敛参考」。
func replayReferenceUAh(dbPath string, truths []int64) int64 {
	override := filepath.Join(filepath.Dir(dbPath), "design_mah")
	if b, err := os.ReadFile(override); err == nil {
		if v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil && v > 0 {
			replayRefSource = "design_mah"
			return v * 1000
		}
	}
	n := len(truths)
	if n == 0 {
		return 0
	}
	start := n - 10
	if start < 0 {
		start = 0
	}
	tail := append([]int64(nil), truths[start:]...)
	sort.Slice(tail, func(i, j int) bool { return tail[i] < tail[j] })
	replayRefSource = "late-session consensus"
	return tail[len(tail)/2]
}

// 参考值优先用导出目录旁的 data/design_mah；缺失时用尾部中位数。
func TestReplayReferenceFallback(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "battery.db")
	truths := []int64{4_000_000, 4_100_000, 4_200_000, 4_300_000}
	if got := replayReferenceUAh(db, truths); got != 4_200_000 || replayRefSource != "late-session consensus" {
		t.Fatalf("无 design_mah 时参考 = %d/%s, want 4_200_000/consensus", got, replayRefSource)
	}
	if err := os.WriteFile(filepath.Join(dir, "design_mah"), []byte("5000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := replayReferenceUAh(db, truths); got != 5_000_000 || replayRefSource != "design_mah" {
		t.Fatalf("有 design_mah 时参考 = %d/%s, want 5000000/design_mah", got, replayRefSource)
	}
}
