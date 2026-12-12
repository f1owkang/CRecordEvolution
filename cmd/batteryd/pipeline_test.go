package main

import (
	"database/sql"
	"math"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

const testDesignUAh = 4000000

const tickBaseTs = int64(1700000000)

type pipeRig struct {
	t   *testing.T
	fs  SysFS
	st  *Store
	est *Stable
	cur time.Time
	p   *Pipeline
}

func newPipeRig(t *testing.T) *pipeRig {
	t.Helper()
	base := t.TempDir()
	r := &pipeRig{
		t:   t,
		fs:  SysFS{Base: base, Devices: filepath.Join(base, "devices")},
		cur: time.Unix(tickBaseTs, 0),
	}
	r.st = openTestStore(t, filepath.Join(t.TempDir(), "battery.db"))
	t.Cleanup(func() { _ = r.st.Close() })
	r.est = NewStable(r.st)
	r.rebuildPipeline()
	return r
}

func (r *pipeRig) rebuildPipeline() {
	r.t.Helper()
	clock := func() time.Time { return r.cur }
	p, err := NewPipeline(r.fs, r.st, r.est, testDesignUAh, 1, clock)
	if err != nil {
		r.t.Fatal(err)
	}
	r.p = p
}

func fmtNode(v int64) string { return strconv.FormatInt(v, 10) + "\n" }

func (r *pipeRig) put(capV, iUA, vUV int64) {
	r.t.Helper()
	battery := filepath.Join(r.fs.Base, "battery")
	writeFile(r.t, filepath.Join(battery, "capacity"), fmtNode(capV))
	writeFile(r.t, filepath.Join(battery, "current_now"), fmtNode(iUA))
	writeFile(r.t, filepath.Join(battery, "temp"), "250\n")
	writeFile(r.t, filepath.Join(battery, "voltage_now"), fmtNode(vUV))
}

func (r *pipeRig) step(status string) TickOutcome {
	r.t.Helper()
	r.cur = r.cur.Add(time.Minute)
	out, err := r.p.Tick(status)
	if err != nil {
		r.t.Fatalf("Tick(%q): %v", status, err)
	}
	return out
}

func onlySession(t *testing.T, st *Store) Session {
	t.Helper()
	var s Session
	var reason sql.NullString
	err := st.db.QueryRow(`SELECT start_ts,end_ts,start_cap,end_cap,ua,cc,avg_i,c_rate,
		temp_min,temp_max,temp_avg,v_start,duration,valid,invalid_reason FROM sessions ORDER BY id`).Scan(
		&s.StartTs, &s.EndTs, &s.StartCap, &s.EndCap, &s.AccUAs, &s.CounterUAh, &s.AvgI, &s.CRate,
		&s.TempMin, &s.TempMax, &s.TempAvg, &s.VStart, &s.Duration, &s.Valid, &reason)
	if err != nil {
		t.Fatalf("读取会话行: %v", err)
	}
	s.InvalidReason = reason.String
	return s
}

func queryInt64(t *testing.T, st *Store, query string) int64 {
	t.Helper()
	var v int64
	if err := st.db.QueryRow(query).Scan(&v); err != nil {
		t.Fatalf("查询 %q: %v", query, err)
	}
	return v
}

func queryFloat64(t *testing.T, st *Store, query string) float64 {
	t.Helper()
	var v float64
	if err := st.db.QueryRow(query).Scan(&v); err != nil {
		t.Fatalf("查询 %q: %v", query, err)
	}
	return v
}

func wantKV(t *testing.T, st *Store, key, val string) {
	t.Helper()
	got, ok := kvString(t, st, key)
	if !ok || got != val {
		t.Fatalf("kv[%q] = (%q,%v), want %q", key, got, ok, val)
	}
}

// 满充结算语义：显示 100% 不立即结算——内核电量计报数早于真实充满，CV 尾段
// （Full 状态下电流仍 ~2A）持续累计，电流停歇后 3 拍去抖才结算；结算后浮充
// 不再开新会话。
func TestPipelineFullChargeSettlesAfterTailCurrent(t *testing.T) {
	r := newPipeRig(t)

	for k := int64(1); k <= 17; k++ {
		capV := int64(15) + 5*k
		r.put(capV, 6000000, 4200000)
		if out := r.step("Charging"); out.SessionSettled {
			t.Fatalf("第 %d tick 显示到满也不应立即结算（CV 尾段未计）", k)
		}
	}
	// CV 尾段：status=Full 但电流仍 2A → 充电延续，累计不结算
	r.put(100, 2000000, 4350000)
	if out := r.step("Full"); out.SessionSettled {
		t.Fatal("尾段电流未停不应结算")
	}
	r.put(100, 2000000, 4350000)
	if out := r.step("Full"); out.SessionSettled {
		t.Fatal("尾段电流未停不应结算")
	}
	// 电流停歇（20mA < 100mA 门限）：3 拍去抖后结算
	r.put(100, 20000, 4350000)
	if out := r.step("Full"); out.SessionSettled {
		t.Fatal("去抖第 1 拍不应结算")
	}
	if out := r.step("Full"); out.SessionSettled {
		t.Fatal("去抖第 2 拍不应结算")
	}
	if out := r.step("Full"); !out.SessionSettled {
		t.Fatal("电流停歇 3 拍应结算")
	}

	sess := onlySession(t, r.st)
	wantStart := tickBaseTs + 60
	if sess.StartTs != wantStart || sess.EndTs != tickBaseTs+1320 {
		t.Fatalf("时间戳 = (%d,%d), want (%d,%d)", sess.StartTs, sess.EndTs, wantStart, tickBaseTs+1320)
	}
	if sess.StartCap != 20 || sess.EndCap != 100 {
		t.Fatalf("cap 区间 = [%d,%d], want [20,100]", sess.StartCap, sess.EndCap)
	}
	// 17 拍 6A + 2 拍尾段 2A（各 60s）；新积分口径为「保留方向的梯形积分 + 首拍
	// 不积分」：16 个 6A 区间 + (6+2)/2 + (2+2)/2 = 6.12e9µA·s。
	// duration=墙钟差(+60→+1320)=1260
	if sess.AccUAs != 6120000000 || sess.AvgI != 4857142 || sess.Duration != 1260 {
		t.Fatalf("ua/avg_i/duration = (%d,%d,%d), want (6120000000,4857142,1260)",
			sess.AccUAs, sess.AvgI, sess.Duration)
	}
	if math.Abs(sess.CRate-1.2142855) > 1e-6 {
		t.Fatalf("c_rate = %v, want ≈1.2142855", sess.CRate)
	}
	if sess.TempMin != 25 || sess.TempMax != 25 || sess.TempAvg != 25 {
		t.Fatalf("temp 三元 = (%d,%d,%d), want 全为 25", sess.TempMin, sess.TempMax, sess.TempAvg)
	}
	// 逐点温度同样落库，供会话详情画温度曲线；本用例温度恒为 25℃。
	if n, _ := r.st.CountSamples(); n == 0 {
		t.Fatal("应有采样行")
	}
	if n := queryInt64(t, r.st, `SELECT COUNT(*) FROM samples WHERE temp_c=25`); n == 0 {
		t.Fatal("采样行应带 temp_c=25")
	}
	if sess.VStart != 4200000 || !sess.Valid {
		t.Fatalf("v_start=%d valid=%v, want 4200000/true", sess.VStart, sess.Valid)
	}
	if n := countRows(t, r.st, "sessions"); n != 1 {
		t.Fatalf("sessions 行数 = %d, want 1", n)
	}
	if n := countRows(t, r.st, "estimates"); n != 1 {
		t.Fatalf("estimates 行数 = %d, want 1", n)
	}
	if mah := queryInt64(t, r.st, `SELECT mah FROM estimates`); mah != 2125000 {
		t.Fatalf("估算值 = %d, want 2125000(含尾段电量)", mah)
	}
	if estTs := queryInt64(t, r.st, `SELECT ts FROM estimates`); estTs != tickBaseTs+1320 {
		t.Fatalf("estimates ts = %d, want %d", estTs, tickBaseTs+1320)
	}
	wantKV(t, r.st, "charged_ua_total", "6360000000")

	// 结算后浮充：不开新会话（满电门槛），但吞吐照计循环当量。
	// 电压须贴近峰值（4350000）：真浮充的电压不会较峰值回落 >30mV，
	// 回落场景由 TestChargeSuppressedOnVoltageSag 专门覆盖
	for i := 0; i < 3; i++ {
		r.put(100, 6000000, 4350000)
		if out := r.step("Charging"); out.SessionSettled {
			t.Fatal("结算后浮充不应再次结算")
		}
	}
	if n := countRows(t, r.st, "sessions"); n != 1 {
		t.Fatalf("浮充阶段 sessions 行数 = %d, want 1", n)
	}
	wantKV(t, r.st, "charged_ua_total", "7440000000")

	r.put(100, 15000, 4300000)
	if out := r.step("Discharging"); out.SessionSettled {
		t.Fatal("无活跃会话的拔出 tick 不应结算")
	}
	r.step("Discharging")
	r.step("Discharging")
	if n := countRows(t, r.st, "sessions"); n != 1 {
		t.Fatalf("拔出后 sessions 行数 = %d, want 1", n)
	}
	// 结算后静息放电走正常 tickResting 路径：第 3 拍起采集静置指纹点
	if n := countRows(t, r.st, "rest_points"); n != 1 {
		t.Fatalf("连续三拍静息应记录 1 条静息点, rows = %d", n)
	}
	if uv := queryInt64(t, r.st, `SELECT uv FROM rest_points`); uv != 4300000 {
		t.Fatalf("静息点 uv = %d, want 4300000", uv)
	}
	wantKV(t, r.st, "sess_active", "0")

	// 满电状态复插：不再开启会话（delta 恒 0 的垃圾行源头）
	r.put(100, 6000000, 4200000)
	if out := r.step("Charging"); out.SessionSettled {
		t.Fatal("满电插入不应开启会话更不应结算")
	}
	if n := countRows(t, r.st, "sessions"); n != 1 {
		t.Fatalf("满电复插后 sessions 行数 = %d, want 1", n)
	}
}

func TestPipelineSettlesOnUnplugOnce(t *testing.T) {
	r := newPipeRig(t)

	for _, capV := range []int64{39, 49, 59, 69, 79, 89, 99} {
		r.put(capV, 12000000, 4200000)
		if out := r.step("Charging"); out.SessionSettled {
			t.Fatal("未拔出且未满电不应结算")
		}
	}

	// 新语义：拔出需 3 拍去抖确认才结算，EndTs 落在第 3 拍
	r.put(99, 500000, 4300000)
	if out := r.step("Discharging"); out.SessionSettled {
		t.Fatal("单拍拔出处于去抖期, 不应立即结算")
	}
	if out := r.step("Discharging"); out.SessionSettled {
		t.Fatal("两拍拔出仍处去抖期, 不应结算")
	}
	out := r.step("Discharging")
	if !out.SessionSettled {
		t.Fatal("三拍拔出应触发结算")
	}

	sess := onlySession(t, r.st)
	if sess.StartTs != tickBaseTs+60 || sess.EndTs != tickBaseTs+600 {
		t.Fatalf("时间戳 = (%d,%d), want (%d,%d)", sess.StartTs, sess.EndTs,
			tickBaseTs+60, tickBaseTs+600)
	}
	if sess.StartCap != 39 || sess.EndCap != 99 {
		t.Fatalf("cap 区间 = [%d,%d], want [39,99]", sess.StartCap, sess.EndCap)
	}
	// 7 个充电拍 → 6 个梯形区间（首拍不积分；全为 12A）：
	// 6×12A×60s = 4.32e9µA·s；duration=墙钟差(+60→+600)=540。
	if sess.AccUAs != 4320000000 || sess.AvgI != 8000000 || sess.Duration != 540 {
		t.Fatalf("ua/avg_i/duration = (%d,%d,%d), want (4320000000,8000000,540)",
			sess.AccUAs, sess.AvgI, sess.Duration)
	}
	if math.Abs(sess.CRate-2.0) > 1e-9 {
		t.Fatalf("c_rate = %v, want 2.0", sess.CRate)
	}
	if sess.TempMin != 25 || sess.TempMax != 25 || sess.TempAvg != 25 {
		t.Fatalf("temp 三元 = (%d,%d,%d), want 全为 25", sess.TempMin, sess.TempMax, sess.TempAvg)
	}
	if sess.VStart != 4200000 || !sess.Valid {
		t.Fatalf("v_start=%d valid=%v, want 4200000/true", sess.VStart, sess.Valid)
	}
	if n := countRows(t, r.st, "estimates"); n != 1 {
		t.Fatalf("estimates 行数 = %d, want 1", n)
	}
	if mah := queryInt64(t, r.st, `SELECT mah FROM estimates`); mah != 2000000 {
		t.Fatalf("估算值 = %d, want 2000000(窗口下界恰通过)", mah)
	}
	wantKV(t, r.st, "charged_ua_total", "5040000000")
	if n := countRows(t, r.st, "rest_points"); n != 0 {
		t.Fatalf("放电大电流不应记录静息点, rows = %d", n)
	}

	r.put(98, 500000, 4310000)
	if out := r.step("Discharging"); out.SessionSettled {
		t.Fatal("无活动会话的拔出 tick 不应结算")
	}
	if n := countRows(t, r.st, "sessions"); n != 1 {
		t.Fatalf("sessions 行数 = %d, want 1", n)
	}
}

// 去抖期内回到 Charging：会话应原样继续，不结算不重置（ACC 式确认策略）。
func TestPipelineDebounceReturnsToCharging(t *testing.T) {
	r := newPipeRig(t)

	for _, capV := range []int64{10, 22, 34} {
		r.put(capV, 12000000, 4200000)
		r.step("Charging")
	}
	// 抖动 2 拍（未达 3 拍阈值）：Not charging/Full 状态下 0.5A 电流仍属
	// 充电延续（CV 尾段路径），电量照计
	r.put(34, 500000, 4300000)
	r.step("Not charging")
	r.step("Full")
	// 回到 Charging：会话继续累积
	r.put(46, 12000000, 4200000)
	if out := r.step("Charging"); out.SessionSettled {
		t.Fatal("去抖期内回到 Charging, 会话应继续不应结算")
	}
	if n := countRows(t, r.st, "sessions"); n != 0 {
		t.Fatalf("抖动不应产生会话行, rows = %d", n)
	}
	// 正常拔满 3 拍结算：合并后应为一行, 含抖动前后全部电量
	for _, capV := range []int64{58, 70} {
		r.put(capV, 12000000, 4200000)
		r.step("Charging")
	}
	r.put(70, 500000, 4300000)
	r.step("Discharging")
	r.step("Discharging")
	if out := r.step("Discharging"); !out.SessionSettled {
		t.Fatal("第三次拔出应结算")
	}
	if n := countRows(t, r.st, "sessions"); n != 1 {
		t.Fatalf("抖动+续充+拔出应合并为 1 行, rows = %d", n)
	}
	sess := onlySession(t, r.st)
	// Charging 累积拍: cap10,22,34,46,58,70 共 6 拍 + 抖动 2 拍 0.5A（尾段
	// 延续也计电量）；duration=墙钟差(+60→+660)=600，含抖动与拔出去抖期。
	// 新积分口径（首拍不积分、梯形）：5 个 12A 区间、2 个 0.5A 区间、2 个
	// 12A↔0.5A 过渡区间 ⇒ 720×5 + 375×2 + 30 = 3.66e9µA·s。
	if sess.AccUAs != 3660000000 || sess.Duration != 600 {
		t.Fatalf("ua/duration = (%d,%d), want (3660000000,600)", sess.AccUAs, sess.Duration)
	}
	if sess.StartCap != 10 || sess.EndCap != 70 {
		t.Fatalf("cap 区间 = [%d,%d], want [10,70]", sess.StartCap, sess.EndCap)
	}
}

func TestPipelineRestoresSessionAcrossRestart(t *testing.T) {
	r := newPipeRig(t)

	for _, capV := range []int64{39, 49, 59} {
		r.put(capV, 12000000, 4200000)
		r.step("Charging")
	}
	wantKV(t, r.st, "sess_active", "1")
	wantKV(t, r.st, "sess_acc_uas", "1440000000")
	wantKV(t, r.st, "sess_start_cap", "39")
	wantKV(t, r.st, "sess_ticks", "3")
	wantKV(t, r.st, "sess_last_cap", "59")

	r.rebuildPipeline()

	for _, capV := range []int64{69, 79, 89, 99} {
		r.put(capV, 12000000, 4200000)
		if out := r.step("Charging"); out.SessionSettled {
			t.Fatal("恢复后的会话不应提前结算")
		}
	}
	r.put(99, 500000, 4300000)
	r.step("Discharging")
	r.step("Discharging")
	if out := r.step("Discharging"); !out.SessionSettled {
		t.Fatal("跨重启续算后三拍拔出应结算")
	}

	if n := countRows(t, r.st, "sessions"); n != 1 {
		t.Fatalf("两段采样应合并为一行会话, rows = %d", n)
	}
	sess := onlySession(t, r.st)
	if sess.StartTs != tickBaseTs+60 || sess.EndTs != tickBaseTs+600 {
		t.Fatalf("时间戳 = (%d,%d), want (%d,%d)", sess.StartTs, sess.EndTs,
			tickBaseTs+60, tickBaseTs+600)
	}
	if sess.StartCap != 39 || sess.EndCap != 99 {
		t.Fatalf("cap 区间 = [%d,%d], want [39,99]", sess.StartCap, sess.EndCap)
	}
	// duration=墙钟差(+60→+600)=540；7 个充电拍 ⇒ 6 个 12A 梯形区间 = 4.32e9
	if sess.AccUAs != 4320000000 || sess.AvgI != 8000000 || sess.Duration != 540 {
		t.Fatalf("ua/avg_i/duration = (%d,%d,%d), want 两段合计 (4320000000,8000000,540)",
			sess.AccUAs, sess.AvgI, sess.Duration)
	}
	if !sess.Valid {
		t.Fatal("恢复续算的会话应为有效")
	}
	if mah := queryInt64(t, r.st, `SELECT mah FROM estimates`); mah != 2000000 {
		t.Fatalf("估算值 = %d, want 2000000", mah)
	}
	wantKV(t, r.st, "charged_ua_total", "5040000000")
	wantKV(t, r.st, "sess_active", "0")
}

func TestPipelineRestOCVThreeTicksAndDedup(t *testing.T) {
	r := newPipeRig(t)

	type restRow struct {
		ts, uv, cap int64
	}
	loadRestPoints := func() []restRow {
		t.Helper()
		rows, err := r.st.db.Query(`SELECT ts, uv, cap FROM rest_points ORDER BY ts`)
		if err != nil {
			t.Fatalf("查询 rest_points: %v", err)
		}
		defer rows.Close()
		var out []restRow
		for rows.Next() {
			var row restRow
			if err := rows.Scan(&row.ts, &row.uv, &row.cap); err != nil {
				t.Fatalf("扫描 rest_points: %v", err)
			}
			out = append(out, row)
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("遍历 rest_points: %v", err)
		}
		return out
	}

	lowTick := func(capV, vUV int64) {
		r.put(capV, 15000, vUV)
		r.step("Discharging")
	}

	tsOfNext := func() int64 { return r.cur.Unix() + 60 }

	lowTick(80, 4100000)
	lowTick(80, 4100000)
	firstTS := tsOfNext()
	lowTick(80, 4100000)
	rows := loadRestPoints()
	if len(rows) != 1 {
		t.Fatalf("连续三 tick 静息应记 1 条, rows = %d", len(rows))
	}
	if rows[0].ts != firstTS || rows[0].uv != 4100000 || rows[0].cap != 80 {
		t.Fatalf("首条静息点 = %+v, want {%d 4100000 80}", rows[0], firstTS)
	}

	lowTick(80, 4100000)
	lowTick(80, 4100000)
	if rows := loadRestPoints(); len(rows) != 1 {
		t.Fatalf("数值不变应去重, rows = %d", len(rows))
	}

	secondTS := tsOfNext()
	lowTick(79, 4100000)
	if rows := loadRestPoints(); len(rows) != 2 {
		t.Fatalf("cap 变化 ≥1 应再记一条, rows = %d", len(rows))
	}
	lowTick(79, 4100000)
	if rows := loadRestPoints(); len(rows) != 2 {
		t.Fatalf("cap 与电压均未变应去重, rows = %d", len(rows))
	}

	thirdTS := tsOfNext()
	lowTick(79, 4094000)
	rows = loadRestPoints()
	if len(rows) != 3 {
		t.Fatalf("电压漂移 >5000µV 应再记一条, rows = %d", len(rows))
	}
	if rows[1].ts != secondTS || rows[1].uv != 4100000 || rows[1].cap != 79 {
		t.Fatalf("第二条静息点 = %+v, want {%d 4100000 79}", rows[1], secondTS)
	}
	if rows[2].ts != thirdTS || rows[2].uv != 4094000 || rows[2].cap != 79 {
		t.Fatalf("第三条静息点 = %+v, want {%d 4094000 79}", rows[2], thirdTS)
	}

	lowTickBigCurrent := func(capV, iRaw, vUV int64) {
		r.put(capV, iRaw, vUV)
		r.step("Discharging")
	}
	lowTickBigCurrent(78, 150000, 4094000)
	lowTick(77, 4090000)
	lowTick(77, 4090000)
	if rows := loadRestPoints(); len(rows) != 3 {
		t.Fatalf("大电流打断三连计数后不足三 tick 不应记录, rows = %d", len(rows))
	}
}

func TestPipelineRestRelaxFingerprint(t *testing.T) {
	r := newPipeRig(t)

	countRest := func() int64 {
		t.Helper()
		return queryInt64(t, r.st, `SELECT COUNT(*) FROM rest_points`)
	}
	lowTick := func(capV, vUV int64) int64 {
		r.put(capV, 15000, vUV)
		r.step("Discharging")
		return r.cur.Unix()
	}

	type restRow struct {
		ts, uv, cap int64
	}
	loadRows := func(t *testing.T) []restRow {
		t.Helper()
		rows, err := r.st.db.Query(`SELECT ts, uv, cap FROM rest_points ORDER BY ts`)
		if err != nil {
			t.Fatalf("查询 rest_points: %v", err)
		}
		defer rows.Close()
		var out []restRow
		for rows.Next() {
			var row restRow
			if err := rows.Scan(&row.ts, &row.uv, &row.cap); err != nil {
				t.Fatalf("扫描 rest_points: %v", err)
			}
			out = append(out, row)
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("遍历 rest_points: %v", err)
		}
		return out
	}

	for k := 0; k < 2; k++ {
		lowTick(80, 4100000)
	}
	earlyTS := lowTick(80, 4100000)
	rows := loadRows(t)
	if len(rows) != 1 {
		t.Fatalf("连续三 tick 静息应落 1 条早期点, rows = %d", len(rows))
	}
	if rows[0].ts != earlyTS || rows[0].uv != 4100000 || rows[0].cap != 80 {
		t.Fatalf("早期点 = %+v, want {%d 4100000 80}", rows[0], earlyTS)
	}

	for k := 4; k <= 9; k++ {
		lowTick(80, 4100000)
	}
	if n := countRest(); n != 1 {
		t.Fatalf("第 4~9 tick 无漂移应被既有去重拦住, rows = %d", n)
	}

	fpTS := lowTick(80, 4100000)
	if n := countRest(); n != 2 {
		t.Fatalf("第 10 tick 应绕过去重强制落收敛指纹点, rows = %d", n)
	}
	rows = loadRows(t)
	if rows[0].ts != earlyTS || rows[1].ts != fpTS || rows[1].ts == rows[0].ts {
		t.Fatalf("两行 ts 不符: got (%d,%d), want (%d,%d)", rows[0].ts, rows[1].ts, earlyTS, fpTS)
	}
	if rows[1].uv != 4100000 || rows[1].cap != 80 {
		t.Fatalf("指纹点值 = %+v, want {%d 4100000 80}", rows[1], fpTS)
	}

	lowTick(80, 4100000)
	lowTick(80, 4100000)
	if n := countRest(); n != 2 {
		t.Fatalf("指纹点后数值不变仍应去重(最少形态 2 行), rows = %d", n)
	}
}

func TestPipelineResistanceSyntheticSlopeWithinFivePercent(t *testing.T) {
	currents := []int64{1000000, 2000000, 3000000}
	// 物理正确的充电关系：V = OCV + I·R，斜率 dV/dI 为正
	voltOf := func(iUA int64) int64 { return 4200000 + iUA/20 }
	runTicks := func(r *pipeRig, n int) {
		for k := 0; k < n; k++ {
			i := currents[k%len(currents)]
			r.put(50, i, voltOf(i))
			r.step("Charging")
		}
	}

	t.Run("不足20样本不回归", func(t *testing.T) {
		r := newPipeRig(t)
		runTicks(r, 19)
		if n := countRows(t, r.st, "resistance"); n != 0 {
			t.Fatalf("不足 20 样本不应回归, rows = %d", n)
		}
	})

	t.Run("恒流零方差跳过回归", func(t *testing.T) {
		r := newPipeRig(t)
		for k := 0; k < 24; k++ {
			r.put(50, 2000000, 4100000)
			r.step("Charging")
		}
		if n := countRows(t, r.st, "resistance"); n != 0 {
			t.Fatalf("std(I)=0 应跳过回归, rows = %d", n)
		}
	})

	t.Run("合成斜率还原±5%", func(t *testing.T) {
		r := newPipeRig(t)
		runTicks(r, 24)
		n := countRows(t, r.st, "resistance")
		if n < 5 {
			t.Fatalf("样本达标后每 tick 都应尝试回归, rows = %d, want ≥5", n)
		}
		mo := queryFloat64(t, r.st, `SELECT mo FROM resistance ORDER BY ts DESC LIMIT 1`)
		if math.Abs(mo-50) > 50*0.05 {
			t.Fatalf("还原内阻 = %.4f mΩ, 超出 50mΩ ±5%% 容差", mo)
		}
		// 显示口径 = 表中最近样本的中位数（无 kv EMA）：稳态序列应还原合成斜率
		rows, err := r.st.RecentResistance(resDisplayN)
		if err != nil || len(rows) == 0 {
			t.Fatalf("RecentResistance: %v (n=%d)", err, len(rows))
		}
		median := medianMoh(rows)
		if median == nil || math.Abs(*median-50) > 50*0.05 {
			t.Fatalf("中位数口径 = %v, 超出 50mΩ ±5%% 容差", median)
		}
		if _, ok := kvString(t, r.st, "r_ema_mo"); ok {
			t.Fatal("EMA 口径已废弃, 不应再写 kv.r_ema_mo")
		}
	})
}

func TestPipelineChargingTickWritesSampleRow(t *testing.T) {
	r := newPipeRig(t)

	r.put(50, 1200000, 4200000)
	r.step("Charging")

	n := queryInt64(t, r.st, `SELECT COUNT(*) FROM samples`)
	if n != 1 {
		t.Fatalf("samples 行数 = %d, want 1", n)
	}
	var ts, ua, uv, capVal int64
	if err := r.st.db.QueryRow(`SELECT ts, ua, uv, cap FROM samples`).Scan(&ts, &ua, &uv, &capVal); err != nil {
		t.Fatalf("读取样本行: %v", err)
	}
	wantTs := tickBaseTs + 60
	if ts != wantTs || ua != 1200000 || uv != 4200000 || capVal != 50 {
		t.Fatalf("样本行 = (%d,%d,%d,%d), want (%d,1200000,4200000,50)", ts, ua, uv, capVal, wantTs)
	}
}

func TestPipelineChargingSampleGuards(t *testing.T) {
	r := newPipeRig(t)
	battery := filepath.Join(r.fs.Base, "battery")

	writeFile(r.t, filepath.Join(battery, "capacity"), fmtNode(50))
	writeFile(r.t, filepath.Join(battery, "current_now"), fmtNode(1200000))
	writeFile(r.t, filepath.Join(battery, "temp"), "250\n")
	r.step("Charging")
	if n, _ := r.st.CountSamples(); n != 0 {
		t.Fatalf("voltage 缺失(vUV=0)时 samples 行数 = %d, want 0", n)
	}

	r.put(0, 1200000, 4200000)
	r.step("Charging")
	if n, _ := r.st.CountSamples(); n != 0 {
		t.Fatalf("capacity=0 时 samples 行数 = %d, want 0", n)
	}

	r.put(50, 1200000, 4200000)
	r.step("Charging")
	if n, _ := r.st.CountSamples(); n != 1 {
		t.Fatalf("uv/cap 恢复正常应落 1 行, rows = %d", n)
	}
}

func TestPipelineChargingSamplesThroughTail(t *testing.T) {
	r := newPipeRig(t)

	// cap=100 起步不开会话，但采样照落
	r.put(100, 1200000, 4200000)
	if out := r.step("Charging"); out.SessionSettled {
		t.Fatal("cap=100 起步不应开启会话也不应结算")
	}
	wantTS := tickBaseTs + 60
	var ts int64
	if err := r.st.db.QueryRow(`SELECT ts FROM samples`).Scan(&ts); err != nil {
		t.Fatalf("满电 tick 应落样本行: %v", err)
	}
	if ts != wantTS {
		t.Fatalf("样本 ts = %d, want %d", ts, wantTS)
	}

	// 99 起步的真实充入：到满后不立即结算（CV 尾段未计完）
	r.put(99, 1200000, 4200000)
	if out := r.step("Charging"); out.SessionSettled {
		t.Fatal("未满电不应结算")
	}
	r.put(100, 1200000, 4200000)
	if out := r.step("Charging"); out.SessionSettled {
		t.Fatal("显示到满也不应立即结算（等电流停歇）")
	}
	// Full 尾段 1.5A：充电延续，累计与采样照常
	r.put(100, 1500000, 4210000)
	if out := r.step("Full"); out.SessionSettled {
		t.Fatal("尾段电流未停不应结算")
	}
	// 电流停歇（50mA）：3 拍去抖结算
	r.put(100, 50000, 4210000)
	if out := r.step("Full"); out.SessionSettled {
		t.Fatal("去抖第 1 拍不应结算")
	}
	if out := r.step("Full"); out.SessionSettled {
		t.Fatal("去抖第 2 拍不应结算")
	}
	if out := r.step("Full"); !out.SessionSettled {
		t.Fatal("电流停歇 3 拍应结算")
	}
	if n := countRows(t, r.st, "sessions"); n != 1 {
		t.Fatalf("sessions 行数 = %d, want 1", n)
	}

	// 结算后满电浮充：不再开新会话（满电门槛）
	r.put(100, 1500000, 4210000)
	if out := r.step("Charging"); out.SessionSettled {
		t.Fatal("结算后浮充不应再次结算")
	}
	rows := queryInt64(t, r.st, `SELECT COUNT(*) FROM samples`)
	// 100(不开会话)+99+100+1×Full尾段+1 浮充 = 5 行（静息拍不落样）
	if rows != 5 {
		t.Fatalf("samples 行数 = %d, want 5(尾段与浮充 tick 也应各落一行)", rows)
	}
}

func TestPipelineRejectedSessionRecorded(t *testing.T) {
	r := newPipeRig(t)

	r.put(30, 6000000, 4200000)
	r.step("Charging")
	r.put(35, 6000000, 4200000)
	r.step("Charging")
	r.put(35, 500000, 4300000)
	r.step("Discharging")
	r.step("Discharging")
	if out := r.step("Discharging"); !out.SessionSettled {
		t.Fatal("三拍拔出后拒绝结算仍是结算事件, SessionSettled 应为 true")
	}

	if n := countRows(t, r.st, "sessions"); n != 1 {
		t.Fatalf("被拒会话也应落库, rows = %d", n)
	}
	sess := onlySession(t, r.st)
	if sess.Valid {
		t.Fatal("delta<20 会话应为 valid=0")
	}
	if sess.InvalidReason != "delta_lt_20" {
		t.Fatalf("被拒会话应落 invalid_reason=delta_lt_20, got %q", sess.InvalidReason)
	}
	if n := countRows(t, r.st, "estimates"); n != 0 {
		t.Fatalf("被拒会话不应写 estimates, rows = %d", n)
	}
	var evKind string
	if err := r.st.db.QueryRow(`SELECT kind FROM events`).Scan(&evKind); err != nil {
		t.Fatalf("读取事件: %v", err)
	}
	if evKind != "delta_lt_20" {
		t.Fatalf("event.kind = %q, want delta_lt_20", evKind)
	}
	wantKV(t, r.st, "sess_active", "0")
}

func TestPipelineValidSessionHasNoInvalidReason(t *testing.T) {
	r := newPipeRig(t)

	for _, capV := range []int64{39, 49, 59, 69, 79, 89, 99} {
		r.put(capV, 12000000, 4200000)
		r.step("Charging")
	}
	r.put(99, 500000, 4300000)
	r.step("Discharging")
	r.step("Discharging")
	if out := r.step("Discharging"); !out.SessionSettled {
		t.Fatal("三拍拔出应触发结算")
	}

	sess := onlySession(t, r.st)
	if !sess.Valid {
		t.Fatal("会话应为有效")
	}
	if sess.InvalidReason != "" {
		t.Fatalf("有效会话 invalid_reason 应为空, got %q", sess.InvalidReason)
	}
}

func TestCrRateZeroDesignUAh(t *testing.T) {
	if v := crRate(3000000, 0); v != 0 {
		t.Fatalf("designUAh=0 时 crRate 应为 0, got %v", v)
	}
	if v := crRate(3000000, 5000000); math.IsInf(v, 0) || math.IsNaN(v) {
		t.Fatalf("designUAh>0 时 crRate 应为有限值, got %v", v)
	}
}

func TestEvaluateStableAcceptsZeroDesignUAh(t *testing.T) {
	sr := SettledSession{
		Session: Session{
			StartCap: 30, EndCap: 100,
			TempMin: 20, TempMax: 30,
			AccUAs: 3600 * 70 * 2000, // ~2000mA 平均电流，70% 涨幅
		},
		AccUAs:    3600 * 70 * 2000,
		DesignUAh: 0,
	}
	res := evaluateStable(sr)
	if !res.Accepted {
		t.Fatalf("DesignUAh=0 时会话应被接受, got reason=%s", res.Reason)
	}
}

// 满电后电压回落 ⇒ 判为充电器供系统，假电流不计入会话电量与循环吞吐。
// 机制：满电后系统高负载，内核报 Charging 且电流 3~7A，但端电压较峰值回落
// 66~93mV（7A 若真充入电池端电压不可能反而下降）；这类假电流可持续数十分钟、
// 虚增 1Ah 量级，会把会话估算明显抬高。
func TestChargeSuppressedOnVoltageSag(t *testing.T) {
	r := newPipeRig(t)
	// 充电至满电：峰值电压 4.40V
	r.put(20, 6000000, 3700000)
	r.step("Charging")
	for i := 1; i <= 60; i++ {
		r.put(20+int64(i), 6000000, 3700000+int64(i)*11000) // 终值 ≈4.36V
		r.step("Charging")
	}
	r.put(100, 3000000, 4400000)
	r.step("Charging") // 峰值刷新到 4.40V
	totalBefore := kvInt(r.st, kvChargedTotal)
	accBefore := kvInt(r.st, kvSessAcc)

	// 满电后电压回落 90mV、仍报 Charging 且 7A：应停计
	for i := 0; i < 5; i++ {
		r.put(100, 7000000, 4310000)
		r.step("Charging")
	}
	if got := kvInt(r.st, kvChargedTotal); got != totalBefore {
		t.Fatalf("回落期假电流不应计入吞吐: %d → %d", totalBefore, got)
	}
	if got := kvInt(r.st, kvSessAcc); got != accBefore {
		t.Fatalf("回落期假电流不应计入会话电量: %d → %d", accBefore, got)
	}

	// 电压回到峰值附近：恢复计电
	r.put(100, 3000000, 4400000)
	r.step("Charging")
	if got := kvInt(r.st, kvChargedTotal); got <= totalBefore {
		t.Fatalf("电压恢复后应继续计电: %d", got)
	}
}

// 结算口径：电量计差分优先。构造电流积分口径落在设计容量窗口外、电量计口径
// 落在窗内的场景——若仍用积分，会话会被 out_of_window 拒收。
func TestSettleUsesCounterDeltaForEstimate(t *testing.T) {
	r := newPipeRig(t)
	r.st.KVSet(kvKeyEmaUAh, "5000000")
	r.st.KVSet(kvKeySamples, "3")

	cc := int64(6_000_000)
	putCounter(t, r, cc)
	// 61 拍 cap 40→100：电量计每拍 +40000µAh（合计 2400mAh ⇒ 隐含 4000mAh）；
	// 电流恒 1A ⇒ 积分口径隐含仅 1694mAh，低于设计容量 0.5 倍窗，必被拒收。
	for i := int64(0); i <= 60; i++ {
		r.put(40+i, 1_000_000, 3_900_000)
		if i > 0 {
			cc += 40_000
			putCounter(t, r, cc)
		}
		r.step("Charging")
	}
	r.put(100, 20_000, 4_100_000)
	for k := 0; k < 3; k++ {
		if out := r.step("Full"); out.SessionSettled {
			break
		}
	}
	if sess := onlySession(t, r.st); !sess.Valid {
		t.Fatalf("电量计口径应采信，实际被拒 reason=%s", sess.InvalidReason)
	}
	// EMA 融合：满充权重 3/10 ⇒ (5000000×7 + 4000000×3)/10 = 4700000
	if got := kvInt(r.st, kvKeyEmaUAh); got != 4_700_000 {
		t.Fatalf("EMA = %d, want 4700000（电量计隐含 4000mAh）", got)
	}
}

// 重启续记的会话：电量计增量跨死亡间隙照常计入（Δ/Δt 反推电流合理，见
// plausibleDelta）——电量计是持久计数，间隙内的真实充入不会丢。
func TestRestoredSessionKeepsCounterAccumulation(t *testing.T) {
	r := newPipeRig(t)
	r.st.KVSet(kvKeyEmaUAh, "4000000")
	r.st.KVSet(kvKeySamples, "3")

	cc := int64(6_000_000)
	putCounter(t, r, cc)
	for i := int64(0); i <= 30; i++ {
		r.put(40+i, 2_500_000, 4_100_000)
		if i > 0 {
			cc += 50_000
			putCounter(t, r, cc)
		}
		r.step("Charging")
	}
	r.rebuildPipeline() // 进程重启：会话由 restoreSession 拉起
	for i := int64(31); i <= 60; i++ {
		r.put(40+i, 2_500_000, 4_100_000)
		cc += 50_000
		putCounter(t, r, cc)
		r.step("Charging")
	}
	r.put(100, 20_000, 4_100_000)
	for k := 0; k < 3; k++ {
		if out := r.step("Full"); out.SessionSettled {
			break
		}
	}
	// 电量计净增量 60 拍 × 50000 = 3000000µAh，涨幅 60 点 ⇒ 隐含 5000000
	wantEma := (int64(4_000_000)*7 + int64(5_000_000)*3) / 10
	if got := kvInt(r.st, kvKeyEmaUAh); got != wantEma {
		t.Fatalf("重启续记会话应继续采信电量计口径: EMA = %d, want %d", got, wantEma)
	}
}

// 电量计抖动：零增量与负增量是正常抖动，净增量口径必须正负都记——只累加正
// 增量会系统性高估充入电量，把「实测」顶高。
func TestCounterDeltaToleratesGaugeJitter(t *testing.T) {
	r := newPipeRig(t)
	r.st.KVSet(kvKeyEmaUAh, "5000000")
	r.st.KVSet(kvKeySamples, "3")

	cc := int64(6_000_000)
	putCounter(t, r, cc)
	// 60 拍：40 拍 +50000、20 拍 −40000（抖动），净增量 1200000µAh
	pos, neg := 0, 0
	for i := int64(0); i <= 60; i++ {
		r.put(40+i, 2_500_000, 4_100_000)
		if i > 0 {
			if i%3 == 0 {
				cc -= 40_000
				neg++
			} else {
				cc += 50_000
				pos++
			}
			putCounter(t, r, cc)
		}
		r.step("Charging")
	}
	r.put(100, 20_000, 4_100_000)
	for k := 0; k < 3; k++ {
		if out := r.step("Full"); out.SessionSettled {
			break
		}
	}
	// 净增量 = 40×50000 − 20×40000 = 1200000µAh，涨幅 60 点 ⇒ 隐含 2000000
	// EMA = (5000000×7 + 2000000×3)/10 = 4100000；
	// 若误用「只累加正增量」（2000000µAh）则隐含 3333333 ⇒ EMA 4500000，可区分。
	wantEma := (int64(5_000_000)*7 + int64(2_000_000)*3) / 10
	if got := kvInt(r.st, kvKeyEmaUAh); got != wantEma {
		t.Fatalf("电量计抖动应按净增量口径: EMA = %d, want %d（正增量求和会给出 4500000）", got, wantEma)
	}
	if n := pos + neg; n != 60 {
		t.Fatalf("抖动用例拍数 = %d, want 60", n)
	}
}

// 刻度一致性护栏：电量计增量与电流积分相差 3 倍以上判量纲异常，回退积分口径
// 并留痕（防其它机型 charge_counter 单位不同把估算带偏量级）。
func TestSettleFallsBackOnCounterScaleMismatch(t *testing.T) {
	r := newPipeRig(t)
	r.st.KVSet(kvKeyEmaUAh, "4000000")
	r.st.KVSet(kvKeySamples, "3")

	cc := int64(6_000_000)
	putCounter(t, r, cc)
	for i := int64(0); i <= 60; i++ {
		r.put(40+i, 1_000_000, 3_900_000)
		if i > 0 {
			cc += 500 // 比积分口径小两个量级 ⇒ 越界
			putCounter(t, r, cc)
		}
		r.step("Charging")
	}
	r.put(100, 20_000, 4_100_000)
	for k := 0; k < 3; k++ {
		if out := r.step("Full"); out.SessionSettled {
			break
		}
	}
	var n int
	if err := r.st.db.QueryRow(`SELECT count(*) FROM events WHERE kind='counter_scale'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("应落 1 条 counter_scale 事件, got %d", n)
	}
	// 回退积分口径后隐含 1694mAh 出窗 ⇒ 会话被拒，而不是采信错口径
	if sess := onlySession(t, r.st); sess.Valid {
		t.Fatal("异常电量计口径不应被采信")
	}
}

// 满电后「假电流」停计只作用于电流积分；电量计增量照常累计——库仑计不会为
// 充电器直供系统的假电流计数，无需电压门控替它过滤。
func TestSuppressedTicksStillCountCounterDelta(t *testing.T) {
	r := newPipeRig(t)
	r.st.KVSet(kvKeyEmaUAh, "4000000")
	r.st.KVSet(kvKeySamples, "3")

	cc := int64(6_000_000)
	putCounter(t, r, cc)
	for i := int64(0); i <= 60; i++ {
		r.put(40+i, 2_500_000, 4_100_000)
		if i > 0 {
			cc += 50_000
			putCounter(t, r, cc)
		}
		r.step("Charging")
	}
	// 满电后电压回落 100mV ⇒ 电流积分停计；两拍仍有电量计增量
	for k := 0; k < 2; k++ {
		r.put(100, 2_500_000, 4_000_000)
		cc += 50_000
		putCounter(t, r, cc)
		r.step("Charging")
	}
	r.put(100, 20_000, 4_100_000)
	for k := 0; k < 3; k++ {
		if out := r.step("Full"); out.SessionSettled {
			break
		}
	}
	// 电量计共 62 拍 ×50000 = 3100000µAh，显示涨幅 60 点 ⇒ 隐含 5166666µAh
	wantEma := (int64(4_000_000)*7 + int64(5_166_666)*3) / 10
	if got := kvInt(r.st, kvKeyEmaUAh); got != wantEma {
		t.Fatalf("EMA = %d, want %d（停计期电量计增量应计入）", got, wantEma)
	}
}

// 采样写库同时保留原始电流、生效刻度、来源与原始电量计读数：历史修复或
// 刻度回填后仍能据此重算。
func TestPipelineSampleRetainsRawMetadata(t *testing.T) {
	r := newPipeRig(t)
	writeFile(t, filepath.Join(r.fs.Base, "battery", "charge_full"), fmtNode(5_500_000))
	r.rebuildPipeline() // 让 Pipeline 读到 charge_full，走锚点刻度
	putCounter(t, r, 3_000_000)
	r.put(50, 2_400_000, 4_100_000)
	r.step("Charging")
	rows, err := r.st.SamplesRange(r.cur.Unix(), r.cur.Unix())
	if err != nil || len(rows) != 1 {
		t.Fatalf("SamplesRange = %d, err=%v", len(rows), err)
	}
	row := rows[0]
	if row.RawUA != 2_400_000 || row.ScaleMilli != 1000 || row.Src != "anchor" || row.CalVer != 0 {
		t.Fatalf("原始电流/刻度元数据不符: %+v", row)
	}
	if row.Flags != 0 {
		t.Fatalf("正常采样不应带异常标记, flags=%d", row.Flags)
	}
	if suppressedSampleFlags(true) != sampleFlagSuppressed || suppressedSampleFlags(false) != 0 {
		t.Fatal("假充电电流门控标记映射不符")
	}
	if row.CounterRaw != 3_000_000 || row.CounterScale != 1 || row.CounterUAh != 3_000_000 {
		t.Fatalf("原始电量计读数不符: %+v", row)
	}
}
