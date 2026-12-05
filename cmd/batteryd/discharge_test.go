package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func putCounter(t *testing.T, r *pipeRig, uah int64) {
	t.Helper()
	writeFile(t, filepath.Join(r.fs.Base, "battery", "charge_counter"), fmtNode(uah))
}

// 放电差分校准门控：掉幅 ≥30 点、中段起步（≤95%）、隐含值落在设计容量窗口内，
// 三者同时满足才按 1/10 权重并入 EMA；任一不满足只落 events 留痕不动基线。
func TestDischargeCalibrationGates(t *testing.T) {
	const base = int64(5_000_000)
	cases := []struct {
		name     string
		startCap int64
		ticks    int64
		perTick  int64
		wantCal  bool
	}{
		{"中段起步大掉幅采信", 80, 41, 56_000, true},
		{"满电起步偏高不采信", 100, 41, 56_000, false},
		{"掉幅不足不采信", 80, 21, 56_000, false},
		{"隐含超窗口不采信", 80, 41, 82_000, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newPipeRig(t)
			if err := r.st.KVSet(kvKeyEmaUAh, "5000000"); err != nil {
				t.Fatal(err)
			}
			cc := int64(5_000_000)
			for i := int64(0); i < c.ticks; i++ {
				cc -= c.perTick
				putCounter(t, r, cc)
				r.put(c.startCap-i, -500_000, 3_800_000)
				r.step("Discharging")
			}
			r.put(c.startCap-c.ticks, 3_000_000, 3_700_000)
			r.step("Charging")

			// 首拍只重定基线，差分累计 (ticks-1) 次；掉幅 = ticks
			implied := (c.ticks - 1) * c.perTick * 100 / c.ticks
			got := kvInt(r.st, kvKeyEmaUAh)
			if !c.wantCal {
				if got != base {
					t.Fatalf("未采信不应改动 EMA, got %d", got)
				}
				if v, ok := r.st.KVGet(kvDisImpliedUAh); ok {
					t.Fatalf("未采信不应写 dis_implied_ua, got %q", v)
				}
				return
			}
			want := (base*9 + implied) / 10
			if got != want {
				t.Fatalf("EMA = %d, want %d（隐含 %d）", got, want, implied)
			}
			if v := kvInt(r.st, kvDisImpliedUAh); v != implied {
				t.Fatalf("dis_implied_ua = %d, want %d", v, implied)
			}
		})
	}
}

// 回放（CRE_MIDWIN_DB 指向已导出的 battery.db）：把历史放电会话逐条过校准通道，
// EMA 应从偏低的会话积分基线收敛到放电差分口径。放电差分不经 current_now，
// 与内核 charge_full 同源（门控样本均值与内核值量级一致）。
func TestDischargeCalibrationReplayRealDeviceData(t *testing.T) {
	path := os.Getenv("CRE_MIDWIN_DB")
	if path == "" {
		t.Skip("未设 CRE_MIDWIN_DB，跳过真实数据回放")
	}
	src, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("读取 %s 失败: %v", path, err)
	}
	tmp := t.TempDir() + "/replay.db"
	if err := os.WriteFile(tmp, src, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := OpenStore(tmp)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rows, err := st.RecentDischarge(200)
	if err != nil {
		t.Fatal(err)
	}
	// 「实测」基线量级：量纲正确时会话积分通道稳定在 5100mAh 上下
	if err := st.KVSet(kvKeyEmaUAh, "5100000"); err != nil {
		t.Fatal(err)
	}
	for i := len(rows) - 1; i >= 0; i-- {
		if err := st.withTx(func(tx *sql.Tx) error {
			_, err := calibrateDischarge(batteryProfileTx{tx}, rows[i], 6_300_000)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	ema := kvInt(st, kvKeyEmaUAh)
	t.Logf("真机回放: %d 条放电会话 → EMA 5100 → %.0f mAh", len(rows), float64(ema)/1000)
	// 应收敛到放电差分口径（门控样本均值 ~6000mAh）附近，而非停在会话积分基线。
	// 下界放宽到 5400：库中含历史坏行（如隐含 3306mAh 的部分覆盖行），当前
	// 口径不会再产生它，但回放仍会吃到这段历史噪声。
	if ema < 5_400_000 || ema > 6_300_000 {
		t.Fatalf("校准后 EMA 应落在 5400~6300 mAh，got %.0f", float64(ema)/1000)
	}
}

// 正常放电会话：cc 匀速下降、电量同步回落，插入充电后结算一行并给出隐含容量。
func TestDischargeSessionSettlesOnCharge(t *testing.T) {
	r := newPipeRig(t)
	cc := int64(5_000_000)
	// 15 拍放电：每拍 -8333µAh（≈0.5A×60s），cap 80→65
	for i := 0; i < 15; i++ {
		cc -= 8333
		putCounter(t, r, cc)
		r.put(80-int64(i), -500_000, 3_800_000)
		r.step("Discharging")
	}
	if v, _ := r.st.KVGet(kvDisActive); v != "1" {
		t.Fatal("放电期间会话应活跃")
	}
	r.put(65, 3_000_000, 3_700_000)
	r.step("Charging")
	if v, _ := r.st.KVGet(kvDisActive); v == "1" {
		t.Fatal("充电插入后放电会话应结算")
	}
	rows, err := r.st.RecentDischarge(5)
	if err != nil || len(rows) != 1 {
		t.Fatalf("应落一行放电记录, rows=%d err=%v", len(rows), err)
	}
	row := rows[0]
	wantUah := int64(14 * 8333) // 首拍只定基线，其后 14 拍差分
	if row.UAh != wantUah {
		t.Fatalf("放出 = %d, want %d", row.UAh, wantUah)
	}
	if row.StartCap != 80 || row.EndCap != 65 {
		t.Fatalf("cap 80→65, got %d→%d", row.StartCap, row.EndCap)
	}
	if row.Implied == nil {
		t.Fatal("掉幅 15 应给隐含容量")
	}
	if want := wantUah * 100 / 15; *row.Implied != want {
		t.Fatalf("隐含 = %d, want %d", *row.Implied, want)
	}
}

func dischargeTestStorePath(t *testing.T, st *Store) string {
	t.Helper()
	var path string
	if err := st.db.QueryRow(`SELECT file FROM pragma_database_list WHERE name='main'`).Scan(&path); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDischargeSettlementRetriesOriginalRecordAfterRestart(t *testing.T) {
	for _, tc := range []struct {
		name    string
		trigger string
	}{
		{"历史写入失败", `BEFORE INSERT ON discharge`},
		{"校准写入失败", `BEFORE INSERT ON kv WHEN NEW.k = 'dis_implied_ts'`},
		{"清除活动失败", `BEFORE UPDATE ON kv WHEN OLD.k = 'dis_active'`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newPipeRig(t)
			const ema, usedUAh = 5_000_000, 1_200_000
			if err := r.st.KVSet(kvKeyEmaUAh, "5000000"); err != nil {
				t.Fatal(err)
			}
			putCounter(t, r, 5_000_000)
			r.put(80, -500_000, 3_800_000)
			r.step("Discharging")
			startTs := r.cur.Unix()
			r.cur = r.cur.Add(time.Hour)
			putCounter(t, r, 5_000_000-usedUAh)
			r.put(50, -500_000, 3_700_000)
			r.step("Discharging")

			if _, err := r.st.db.Exec(`CREATE TRIGGER fail_discharge ` + tc.trigger +
				` BEGIN SELECT RAISE(ABORT, '模拟放电写入失败'); END`); err != nil {
				t.Fatal(err)
			}
			r.put(50, 3_000_000, 3_700_000)
			r.step("Charging")
			endTs := r.cur.Unix()
			if n := countRows(t, r.st, "discharge"); n != 0 {
				t.Fatalf("事务失败后不应留下放电历史，got %d", n)
			}
			if got := kvInt(r.st, kvKeyEmaUAh); got != ema {
				t.Fatalf("事务失败后 EMA 应为 %d，got %d", ema, got)
			}
			if _, ok := r.st.KVGet(kvDisImpliedUAh); ok {
				t.Fatal("事务失败后不应留下隐含容量")
			}
			if r.p.dis.active != 1 || kvInt(r.st, kvDisActive) != 1 {
				t.Fatal("事务失败后内存和数据库均应保留活动状态")
			}
			if _, ok := r.st.KVGet(kvDisPending); !ok {
				t.Fatal("结算失败后应保留冻结记录")
			}
			if _, err := r.st.db.Exec(`DROP TRIGGER fail_discharge`); err != nil {
				t.Fatal(err)
			}
			dbPath := dischargeTestStorePath(t, r.st)
			if err := r.st.Close(); err != nil {
				t.Fatal(err)
			}
			r.st = openTestStore(t, dbPath)
			r.est = NewStable(r.st)
			r.cur = r.cur.Add(2 * time.Hour)
			r.put(77, 3_000_000, 3_900_000)
			r.rebuildPipeline()
			// 不论重启时的状态，第一拍都应补写已经冻结的原结算。
			r.step("Full")
			r.rebuildPipeline()
			r.step("Charging")
			rows, err := r.st.RecentDischarge(5)
			if err != nil || len(rows) != 1 {
				t.Fatalf("应恰好落一条放电记录，rows=%v err=%v", rows, err)
			}
			row := rows[0]
			if row.TS != endTs || row.Secs != endTs-startTs || row.StartCap != 80 || row.EndCap != 50 || row.UAh != usedUAh {
				t.Fatalf("重启后改写了原结算，row=%+v，起止时间 %d→%d", row, startTs, endTs)
			}
			const implied = usedUAh * 100 / (80 - 50)
			if got := kvInt(r.st, kvKeyEmaUAh); got != emaBlend(ema, implied, 0) {
				t.Fatalf("只应校准一次，EMA=%d", got)
			}
			if val, ts := kvInt(r.st, kvDisImpliedUAh), kvInt(r.st, kvDisImpliedTs); val != implied || ts != endTs {
				t.Fatalf("隐含容量应按原结算成对落盘，got %d @ %d", val, ts)
			}
			var count int64
			if err := r.st.db.QueryRow(`SELECT COUNT(*) FROM events WHERE kind='dis_cal'`).Scan(&count); err != nil || count != 1 {
				t.Fatalf("应只产生一条校准事件，count=%d err=%v", count, err)
			}
			if r.p.dis.active != 0 || kvInt(r.st, kvDisActive) != 0 {
				t.Fatal("结算成功后应清除活动状态")
			}
		})
	}
}

func TestDischargeProfileChangeBetweenSamplingAndWrite(t *testing.T) {
	for _, tc := range []struct {
		name, status string
		switchAt     int
	}{
		{"累计写入前", "Discharging", 1},
		{"冻结满电旁路结算前", "Full", 1},
		{"冻结满电旁路结算后", "Full", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newPipeRig(t)
			cli := openTestStore(t, dischargeTestStorePath(t, r.st))
			defer cli.Close()
			history := DischargeRow{TS: tickBaseTs - 600, Secs: 300, StartCap: 80, EndCap: 75, UAh: 100_000}
			if err := r.st.InsertDischarge(history); err != nil {
				t.Fatal(err)
			}
			putCounter(t, r, 5_000_000)
			r.put(80, -500_000, 3_800_000)
			r.step("Discharging")
			r.cur = r.cur.Add(time.Hour)
			putCounter(t, r, 3_800_000)
			r.put(50, -500_000, 3_700_000)
			r.step("Discharging")
			samples := countRows(t, r.st, "samples")

			// 在 Tick 的档案检查之后，用独立连接模拟 CLI 在指定步骤切换档案。
			clock := r.p.now
			clockCalls := 0
			r.p.now = func() time.Time {
				clockCalls++
				if clockCalls != tc.switchAt {
					return clock()
				}
				if tc.switchAt == 3 {
					if _, ok := cli.KVGet(kvDisPending); !ok {
						t.Fatal("最终结算事务前应已持久化待结算记录")
					}
				}
				if _, err := cli.NewBatteryProfile(r.cur.Unix()); err != nil {
					t.Fatal(err)
				}
				if err := cli.KVSet(kvKeyEmaUAh, "4500000"); err != nil {
					t.Fatal(err)
				}
				return clock()
			}
			r.cur = r.cur.Add(10 * time.Minute)
			putCounter(t, r, 3_803_000) // Full 下触发旁路放电结算。
			r.step(tc.status)
			if kvInt(r.st, kvBatteryGen) != 1 {
				t.Fatal("未执行档案切换")
			}
			if kvInt(r.st, kvDisActive) != 0 || kvInt(r.st, kvDisAcc) != 0 {
				t.Fatal("旧档案放电累计在换档后被写回")
			}
			if _, ok := r.st.KVGet(kvDisPending); ok {
				t.Fatal("旧档案待结算记录在换档后被写回")
			}
			// 同一过期档案的充电采样也不能成为新档案的正电流证据。
			r.p.writeSample(r.cur.Unix()+1, 500_000, 3_800_000, 50, 3_800_000, 25, 0, 500_000, 3_800_000, 0)
			if n := countRows(t, r.st, "samples"); n != samples {
				t.Fatalf("旧档案的在途样本不应落库，got %d want %d", n, samples)
			}
			if got := kvInt(r.st, kvKeyEmaUAh); got != 4_500_000 {
				t.Fatalf("旧档案结算改写新档案 EMA，got %d", got)
			}
			rows, err := r.st.RecentDischarge(5)
			if err != nil || len(rows) != 1 || rows[0] != history {
				t.Fatalf("换档应保留原历史且拒绝在途结算，rows=%v err=%v", rows, err)
			}
			r.rebuildPipeline()
			if r.p.dis.active != 0 || r.p.dis.accUAh != 0 {
				t.Fatalf("启动时恢复了旧档案放电 %+v", r.p.dis)
			}
		})
	}
}

func TestDischargeWriteRejectsProfileChangeAfterTransactionRead(t *testing.T) {
	r := newPipeRig(t)
	cli := openTestStore(t, dischargeTestStorePath(t, r.st))
	defer cli.Close()
	err := r.st.withBatteryProfile(0, func(tx batteryProfileTx) error {
		// WAL 允许 CLI 在放电事务读到旧档案号之后提交新档案。
		if _, err := cli.NewBatteryProfile(tickBaseTs); err != nil {
			t.Fatal(err)
		}
		return writeDischargeState(tx, 0, disState{active: 1, accUAh: 100_000})
	})
	if err == nil || kvInt(r.st, kvDisActive) != 0 || kvInt(r.st, kvBatteryGen) != 1 {
		t.Fatalf("旧事务快照不得回写放电状态，err=%v", err)
	}
}

func TestDischargeRestoreMatchesBatteryProfile(t *testing.T) {
	for _, tc := range []struct {
		name, owner, startTs string
		wantActive           bool
	}{
		{"同档案", "1", "1700000010", true},
		{"异档案", "0", "1700000010", false},
		{"升级前同档案", "", "1700000010", true},
		{"升级前异档案", "", "1699999990", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newPipeRig(t)
			if _, err := r.st.NewBatteryProfile(tickBaseTs); err != nil {
				t.Fatal(err)
			}
			if err := r.st.KVSetMany([][2]string{
				{kvDisActive, "1"}, {kvDisStartTs, tc.startTs}, {kvDisStartCap, "80"}, {kvDisAcc, "100000"},
			}); err != nil {
				t.Fatal(err)
			}
			if tc.owner != "" {
				if err := r.st.KVSet(kvDisBatteryGen, tc.owner); err != nil {
					t.Fatal(err)
				}
			}
			r.rebuildPipeline()
			if gotActive := r.p.dis.active == 1 && r.p.dis.accUAh == 100_000; gotActive != tc.wantActive {
				t.Fatalf("恢复状态不符，dis=%+v wantActive=%t", r.p.dis, tc.wantActive)
			}
		})
	}
}

// 电量计回修：单跳超 100mAh 只重置基线，不计入放出量。
func TestDischargeResyncSkipped(t *testing.T) {
	r := newPipeRig(t)
	putCounter(t, r, 5_000_000)
	r.put(80, -500_000, 3_800_000)
	r.step("Discharging")       // 定基线 5_000_000
	putCounter(t, r, 4_900_000) // 单跳 -100000，恰在界内会计入
	r.put(79, -500_000, 3_790_000)
	r.step("Discharging")
	putCounter(t, r, 4_300_000) // 单跳 -600000 超界，判回修不计数
	r.put(78, -500_000, 3_780_000)
	r.step("Discharging")
	putCounter(t, r, 4_291_667) // 正常 -8333
	r.put(77, -500_000, 3_770_000)
	r.step("Discharging")
	r.put(65, 3_000_000, 3_700_000)
	r.step("Charging")
	rows, _ := r.st.RecentDischarge(5)
	if len(rows) != 1 {
		t.Fatalf("应落一行, got %d", len(rows))
	}
	if want := int64(100_000 + 8333); rows[0].UAh != want {
		t.Fatalf("回修跳变不应计入: uah=%d want=%d", rows[0].UAh, want)
	}
}

// 重启续记：跨死亡间隙的真实放电照常计入——Δ/Δt 反推电流合理的长间隙不丢电量
// （按单拍阈值筛会整段漏掉休眠间隙，放电行隐含值会明显偏低）。
func TestDischargeCountsRealGapAcrossRestart(t *testing.T) {
	r := newPipeRig(t)
	putCounter(t, r, 5_000_000)
	r.put(80, -500_000, 3_800_000)
	r.step("Discharging")
	putCounter(t, r, 4_991_667)
	r.put(79, -500_000, 3_790_000)
	r.step("Discharging")
	// 模拟 daemon 死亡 2 小时期间又放了 400mAh（0.2A，物理可信），重启后 cc=4_591_667
	r.cur = r.cur.Add(2 * time.Hour)
	putCounter(t, r, 4_591_667)
	r.put(70, -400_000, 3_700_000)
	r.rebuildPipeline() // restoreDischarge: 增量与基线一起带回
	r.step("Discharging")
	putCounter(t, r, 4_583_334) // 正常 -8333
	r.put(69, -400_000, 3_690_000)
	r.step("Discharging")
	r.put(65, 3_000_000, 3_600_000)
	r.step("Charging")
	rows, _ := r.st.RecentDischarge(5)
	if len(rows) != 1 {
		t.Fatalf("应落一行, got %d", len(rows))
	}
	// 8333（间隙前）+ 400000（死亡间隙的真实放电）+ 8333（间隙后）
	if want := int64(8333 + 400_000 + 8333); rows[0].UAh != want {
		t.Fatalf("跨间隙的真实放电应计入: uah=%d want=%d", rows[0].UAh, want)
	}
	if rows[0].StartCap != 80 {
		t.Fatalf("重启应延续原会话起点 80, got %d", rows[0].StartCap)
	}
}

// 掉幅不足：<5 不落行；5~9 落行但不给隐含。
func TestDischargeSmallDrops(t *testing.T) {
	r := newPipeRig(t)
	putCounter(t, r, 5_000_000)
	r.put(80, -300_000, 3_800_000)
	r.step("Discharging")
	putCounter(t, r, 4_900_000)
	r.put(77, -300_000, 3_770_000) // 掉幅 3
	r.step("Discharging")
	r.step("Discharging")
	r.put(77, 3_000_000, 3_700_000)
	r.step("Charging")
	if n := countRows(t, r.st, "discharge"); n != 0 {
		t.Fatalf("掉幅 3 不应落行, got %d", n)
	}

	// 掉幅 8：落行、无隐含
	putCounter(t, r, 4_900_000)
	r.put(77, -300_000, 3_770_000)
	r.step("Charging") // 清掉旧会话（若有）
	putCounter(t, r, 4_890_000)
	r.put(77, -300_000, 3_770_000)
	r.step("Discharging")
	putCounter(t, r, 4_800_000)
	r.put(69, -300_000, 3_690_000) // 掉幅 8
	r.step("Discharging")
	r.put(69, 3_000_000, 3_600_000)
	r.step("Charging")
	rows, _ := r.st.RecentDischarge(5)
	if len(rows) != 1 || rows[0].Implied != nil {
		t.Fatalf("掉幅 8 应落行且无隐含, rows=%v", rows)
	}
	if rows[0].InvalidReason != "drop_lt_10" {
		t.Fatalf("invalid_reason = %q, want drop_lt_10", rows[0].InvalidReason)
	}
}

// charge_counter 节点缺失：静默跳过，不崩溃、不建会话。
func TestDischargeNodeAbsent(t *testing.T) {
	r := newPipeRig(t)
	r.put(80, -500_000, 3_800_000)
	r.step("Discharging")
	r.step("Discharging")
	if v, ok := r.st.KVGet(kvDisActive); ok && v == "1" {
		t.Fatal("节点缺失不应建放电会话")
	}
	if n := countRows(t, r.st, "discharge"); n != 0 {
		t.Fatalf("不应有放电行, got %d", n)
	}
}

// 放电样本降采样：60s 步长下每 5 分钟落一条，避免 samples 表膨胀
func TestDischargeSampleDownsampling(t *testing.T) {
	r := newPipeRig(t)
	cc := int64(5_000_000)
	putCounter(t, r, cc)
	r.put(80, -500_000, 3_800_000)
	r.step("Discharging") // 首拍落一条（lastDisSampleTs 初值 0）
	// 后续 20 拍，每拍 60s：应仅在满 5 分钟（第 5 拍）再落一条
	for i := 0; i < 20; i++ {
		cc -= 8333
		putCounter(t, r, cc)
		r.put(79, -500_000, 3_790_000)
		r.step("Discharging")
	}
	var n, temp int64
	if err := r.st.db.QueryRow(`SELECT COUNT(*), MIN(temp_c) FROM samples WHERE ua < 0`).Scan(&n, &temp); err != nil {
		t.Fatal(err)
	}
	// 21 拍 × 60s = 21 分钟 ⇒ 首条 + 第 5/10/15/20 分钟共 5 条
	if n != 5 || temp != 25 {
		t.Fatalf("应保留 5 条放电样本与逐点温度 25 ℃，got %d / %d", n, temp)
	}
}
