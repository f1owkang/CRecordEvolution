package main

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// schemaDDL 是建表 DDL。DB 列名是历史遗留，不代表单位，每列实际单位见行尾注释；
// 时间戳列一律为 Unix 秒。
const schemaDDL = `
CREATE TABLE IF NOT EXISTS kv(k TEXT PRIMARY KEY, v TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS sessions(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  start_ts INTEGER NOT NULL, end_ts INTEGER NOT NULL, -- 会话起止（Unix 秒）
  start_cap INTEGER, end_cap INTEGER,                 -- 起止显示电量（%）
  ua INTEGER, avg_i INTEGER, c_rate REAL,             -- ua=电流积分累计电量（µA·s，非电流）；avg_i=平均电流（µA）；c_rate=倍率
  cc INTEGER NOT NULL DEFAULT 0,                      -- cc=会话期电量计差分电量（µAh，0=无电量计/未采信）
  temp_min INTEGER, temp_max INTEGER, temp_avg INTEGER, -- 温度（℃）
  v_start INTEGER, duration INTEGER,                  -- v_start=起始电压（µV）；duration=时长（秒）
  valid INTEGER NOT NULL,                             -- 0/1
  invalid_reason TEXT);
CREATE TABLE IF NOT EXISTS estimates(ts INTEGER PRIMARY KEY, mah INTEGER NOT NULL); -- mah 为历史列名，实为 µAh
CREATE TABLE IF NOT EXISTS daily(
  day INTEGER PRIMARY KEY,   -- 本地日 yyyymmdd（长期档案，不进 90 天清理）
  ts INTEGER NOT NULL,       -- 当日最后一次采信估算的时刻（Unix 秒）
  uah INTEGER NOT NULL,      -- 当日最后一次采信估算（µAh）
  n INTEGER NOT NULL);       -- 当日估算点数量
CREATE TABLE IF NOT EXISTS resistance(ts INTEGER PRIMARY KEY, mo REAL NOT NULL);   -- 内阻（mΩ）
CREATE TABLE IF NOT EXISTS rest_points(ts INTEGER PRIMARY KEY, uv INTEGER NOT NULL, cap INTEGER NOT NULL); -- uv=静置电压（µV）；cap=显示电量（%）
CREATE TABLE IF NOT EXISTS events(ts INTEGER NOT NULL, kind TEXT NOT NULL, detail TEXT); -- ts=Unix 秒
CREATE TABLE IF NOT EXISTS samples(ts INTEGER PRIMARY KEY, ua INTEGER NOT NULL, uv INTEGER NOT NULL, cap INTEGER NOT NULL, cc INTEGER NOT NULL DEFAULT 0, raw_ua INTEGER NOT NULL DEFAULT 0, scale_milli INTEGER NOT NULL DEFAULT 0, src TEXT NOT NULL DEFAULT '', flags INTEGER NOT NULL DEFAULT 0, cal_ver INTEGER NOT NULL DEFAULT 0, cc_raw INTEGER NOT NULL DEFAULT 0, cc_scale INTEGER NOT NULL DEFAULT 1, temp_c INTEGER NOT NULL DEFAULT 0, screen INTEGER NOT NULL DEFAULT 0); -- ua=归一后电流（µA，幅值）；raw_ua=原始 current_now 幅值；scale_milli=生效刻度×1000；src=刻度来源；flags=采样与修复标记；cal_ver=写入时刻度版本；cc=归一后电量计（µAh）；cc_raw=原始读数；cc_scale=1/1000；temp_c=采样点温度（℃，0=未读到）；screen=屏幕状态（0=未知/1=灭/2=亮/3=Doze/AOD，来自 debug.tracing.screen_state）
CREATE TABLE IF NOT EXISTS ccct(ts INTEGER PRIMARY KEY, vw_lo INTEGER NOT NULL, vw_hi INTEGER NOT NULL, secs INTEGER NOT NULL); -- vw_lo/vw_hi=穿窗电压（µV）；secs=耗时（秒）
CREATE TABLE IF NOT EXISTS ica_peaks(session_end_ts INTEGER PRIMARY KEY, peak_uv INTEGER NOT NULL, peak_h_rel REAL NOT NULL); -- peak_uv=主峰电压（µV）；peak_h_rel=相对峰高
CREATE TABLE IF NOT EXISTS discharge(
  end_ts INTEGER PRIMARY KEY,   -- 结束时刻（Unix 秒）
  secs INTEGER NOT NULL,        -- 持续时长（秒）
  uah INTEGER NOT NULL,         -- 放出电量（µAh）
  start_cap INTEGER NOT NULL,   -- 起始显示电量（%）
  end_cap INTEGER NOT NULL,     -- 结束显示电量（%）
  implied INTEGER,              -- 隐含满容量（µAh）
  invalid_reason TEXT);
CREATE TABLE IF NOT EXISTS settled_sessions(
  uid TEXT PRIMARY KEY,         -- 会话唯一标识（充放电会话结算幂等键）
  ts INTEGER NOT NULL);         -- 结算提交时刻（Unix 秒）
CREATE INDEX IF NOT EXISTS idx_sessions_end ON sessions(end_ts);
`

// DischargeRow 放电会话一行：UAh 为 charge_counter 差分累计的放出电量（µAh，
// DB 列名 uah），Implied 为按显示电量掉幅反推的隐含满容量（µAh，掉幅
// < disMinEstCap 时为 NULL）。
type DischargeRow struct {
	TS, Secs, UAh    int64
	StartCap, EndCap int64
	Implied          *int64
	InvalidReason    string
}

// InsertDischarge 写入一条放电会话（end_ts 为主键，重复时覆盖）。
func (s *Store) InsertDischarge(r DischargeRow) error {
	return insertDischargeRow(s.db, r)
}

func insertDischargeRow(db execer, r DischargeRow) error {
	var implied any
	if r.Implied != nil {
		implied = *r.Implied
	}
	_, err := db.Exec(`INSERT OR REPLACE INTO discharge
		(end_ts, secs, uah, start_cap, end_cap, implied, invalid_reason)
		VALUES(?, ?, ?, ?, ?, ?, ?)`,
		r.TS, r.Secs, r.UAh, r.StartCap, r.EndCap, implied, reasonOrNull(r.InvalidReason))
	return err
}

// RecentDischarge 取最近 limit 条放电会话（按 end_ts 倒序）。
func (s *Store) RecentDischarge(limit int) ([]DischargeRow, error) {
	return queryAll(s.db, `SELECT `+dischargeColumns+` FROM discharge
		ORDER BY end_ts DESC LIMIT ?`, scanDischarge, limit)
}

func reasonOrNull(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// rowQueryer 是 queryAll 接受的查询入口：*sql.DB 与 *sql.Tx 都满足。
type rowQueryer interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

// queryAll 执行查询，把每行经 scan 映射成 T；调用方只写 SQL 与单行映射。
// 返回的切片恒非 nil（空结果输出 []，与各查询原有契约一致）。
// 接受 *sql.DB 与 *sql.Tx：去重迁移需要在一个事务里读→删→落标记。
func queryAll[T any](q rowQueryer, query string, scan func(*sql.Rows) (T, error), args ...any) ([]T, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// 各表的查询列定义只在这里写一次：Recent*/Since* 共用同一份 SELECT 列表，
// 避免同一张表的两条查询各写一份列名、后续加列时只改一处造成 scan 错位。
// 列顺序必须与对应的 scan* 函数一致。
const (
	sessionColumns = `start_ts,end_ts,start_cap,end_cap,ua,cc,avg_i,c_rate,
		temp_avg,valid,invalid_reason`
	dischargeColumns = `end_ts, secs, uah, start_cap, end_cap, implied, invalid_reason`
	restPointColumns = `ts, uv, cap`
	ccctColumns      = `ts, vw_lo, vw_hi, secs`
	icaPeakColumns   = `session_end_ts, peak_uv, peak_h_rel`
	estimateColumns  = `ts, mah`
	sampleColumns    = `ts, ua, uv, cap, cc, raw_ua, scale_milli, src, flags, cal_ver, cc_raw, cc_scale, temp_c, screen`
	dailyColumns     = `day,ts,uah,n`
)

// scanTsVal 把一行「时间戳→数值」序列映射为 TsVal（estimates 等表）。
func scanTsVal(rows *sql.Rows) (TsVal, error) {
	var tv TsVal
	err := rows.Scan(&tv.TS, &tv.V)
	return tv, err
}

// scanResistance 把一行内阻样本映射为 mΩ 数值。
func scanResistance(rows *sql.Rows) (float64, error) {
	var mo float64
	err := rows.Scan(&mo)
	return mo, err
}

// scanRestPoint 把一行静置点映射为 RestPoint。
func scanRestPoint(rows *sql.Rows) (RestPoint, error) {
	var rp RestPoint
	err := rows.Scan(&rp.TS, &rp.UV, &rp.Cap)
	return rp, err
}

// scanCCCT 把一行 CCCT 特征映射为 CcctRow。
func scanCCCT(rows *sql.Rows) (CcctRow, error) {
	var c CcctRow
	err := rows.Scan(&c.TS, &c.VwLo, &c.VwHi, &c.Secs)
	return c, err
}

// scanICAPeak 把一行 ICA 主峰映射为 ICAPeakRow。
func scanICAPeak(rows *sql.Rows) (ICAPeakRow, error) {
	var r ICAPeakRow
	err := rows.Scan(&r.TS, &r.PeakUV, &r.PeakHRel)
	return r, err
}

// scanSample 把一行采样映射为 SampleRow。
func scanSample(rows *sql.Rows) (SampleRow, error) {
	var r SampleRow
	err := rows.Scan(&r.TS, &r.UA, &r.UV, &r.Cap, &r.CounterUAh,
		&r.RawUA, &r.ScaleMilli, &r.Src, &r.Flags, &r.CalVer, &r.CounterRaw, &r.CounterScale,
		&r.TempC, &r.Screen)
	return r, err
}

// scanDaily 把一行长期档案映射为 DailyRow。
func scanDaily(rows *sql.Rows) (DailyRow, error) {
	var d DailyRow
	err := rows.Scan(&d.Day, &d.TS, &d.UAh, &d.N)
	return d, err
}

// scanDischarge 把一行 discharge 记录映射为 DischargeRow：implied 为 NULL 时
// 保持 nil（缺失即省略），invalid_reason 为 NULL 时留空。
func scanDischarge(rows *sql.Rows) (DischargeRow, error) {
	var r DischargeRow
	var implied sql.NullInt64
	var reason sql.NullString
	if err := rows.Scan(&r.TS, &r.Secs, &r.UAh, &r.StartCap, &r.EndCap, &implied, &reason); err != nil {
		return DischargeRow{}, err
	}
	if implied.Valid {
		v := implied.Int64
		r.Implied = &v
	}
	if reason.Valid {
		r.InvalidReason = reason.String
	}
	return r, nil
}

// scanSession 把一行 sessions 记录映射为 Session（valid 列 0/1 → bool）。
func scanSession(rows *sql.Rows) (Session, error) {
	var se Session
	var v int64
	var reason sql.NullString
	if err := rows.Scan(&se.StartTs, &se.EndTs, &se.StartCap, &se.EndCap,
		&se.AccUAs, &se.CounterUAh, &se.AvgI, &se.CRate, &se.TempAvg, &v, &reason); err != nil {
		return Session{}, err
	}
	se.Valid = v == 1
	se.InvalidReason = reason.String
	return se, nil
}

// Store 封装 SQLite 引擎：schema 初始化、幂等迁移与各表读写。
type Store struct {
	db *sql.DB
	// pending 非 nil 时处于一次会话结算中：kv/事件/会话行/估算点/样本回填先
	// 暂存在内存，由 CommitSettlement 在同一个事务里一次性落盘。
	// 结算中途进程被杀时事务未开始，库仍是「会话未结算」的一致状态，重启后
	// 按持久化的会话状态重新结算；不会出现「模型学了、历史行没写」的分叉。
	pending *settleBuffer
}

// settleBuffer 暂存一次结算的全部写入，直到 CommitSettlement 统一提交。
type settleBuffer struct {
	uid      string
	kv       map[string]string
	kvOrder  []string
	events   []bufferedEvent
	session  *Session
	estimate *TsVal
	backfill *settleBackfill
}

// bufferedEvent 是结算期暂存的事件（诊断用，随结算事务一起落库）。
type bufferedEvent struct {
	Kind, Detail string
	TS           int64
}

// settleBackfill 是电流刻度自校准后的区间回填：样本/内阻按 factor 缩放，
// 与结算同事务提交，避免「样本回填了、会话行没写」或重复缩放。
type settleBackfill struct {
	OldScale, NewScale float64
	From, To           int64
	Factor             float64
	// CalVer 回填后写进 samples.cal_ver 的校准版本（0=未知，保留原值）。
	CalVer int64
	// BaseNext/BaseValid/BaseNote：ica_peak_base 的缩放结论，提交时按样本回填
	// 是否成功决定是否落盘。
	BaseNext  float64
	BaseValid bool
	BaseNote  string
}

// errSettlementCommitted 表示该会话唯一标识已经结算过（事务内幂等判定）：
// 调用方按「已落库」处理，不重复学习、不报错。
var errSettlementCommitted = errors.New("会话已结算")

// beginSettlement 进入结算暂存模式。uid 为本次会话唯一标识；空 uid 表示不做
// 幂等判定（仅测试/旧调用路径），但仍然保证写入的原子性。
func (s *Store) beginSettlement(uid string) {
	s.pending = &settleBuffer{uid: uid, kv: map[string]string{}}
}

// abortSettlement 丢弃暂存（结算失败/被上层放弃时使用），保证不留下部分写入。
func (s *Store) abortSettlement() { s.pending = nil }

// execer 是 *sql.DB 与 *sql.Tx 共有的单语句执行入口，供多语句写复用同一段 SQL。
type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

// withTx 在一个写事务里执行 fn：fn 返回错误则整体回滚（不留下部分写入），
// 成功才提交。多语句写（estimates + daily、逐表 prune、迁移 + 标记）必须全有
// 或全无——「明细写进去、档案没写」这类分叉在 SQLite 里没有其它机制可修。
func (s *Store) withTx(fn func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// Session 为充电会话的落库/查询结构：AccUAs 为电流积分累计电量（µA·s），
// CounterUAh 为会话期电量计差分电量（µAh，0=无电量计或未采信），AvgI 为平均电流（µA）。
type Session struct {
	StartTs, EndTs            int64
	StartCap, EndCap          int64
	AccUAs, CounterUAh        int64
	AvgI                      int64
	CRate                     float64
	TempMin, TempMax, TempAvg int64
	VStart, Duration          int64
	Valid                     bool
	InvalidReason             string
}

// TsVal 为「时间戳 → 数值」二元组，供 estimates 等单值时间序列查询。
type TsVal struct {
	TS int64
	V  int64
}

// currentSchemaVersion 是当前二进制期望的 SQLite schema 版本（PRAGMA
// user_version）。版本化迁移只在 < 该值时执行，且每步都幂等（hasColumn），
// 升级中断后重试安全；DB 版本高于程序时拒绝启动，避免旧二进制误读新 schema。
//
// v1: sessions.invalid_reason
// v2: sessions.cc（会话期电量计差分）
// v3: samples.cc + settled_sessions（结算幂等表）
// v4: samples 原始读数与刻度元数据（raw_ua/scale_milli/src/flags/cal_ver/
// cc_raw/cc_scale）
// v5: samples.temp_c（逐点温度，℃）
// v6: samples.screen（屏幕状态，来自 debug.tracing.screen_state）
const currentSchemaVersion = 6

// errStoreNewerSchema 表示数据库由更新版本的模块写入，当前二进制不应打开它。
var errStoreNewerSchema = errors.New("数据库 schema 版本高于当前程序")

// readUserVersion 读取 SQLite 的 PRAGMA user_version。
func readUserVersion(db *sql.DB) (int, error) {
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return 0, err
	}
	return v, nil
}

// setUserVersion 写入 schema 版本（PRAGMA 不接受参数，版本号是常量/整数）。
func setUserVersion(db *sql.DB, v int) error {
	_, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d", v))
	return err
}

// applySchemaMigrations 按版本号执行幂等迁移。旧库（user_version=0，甚至没有
// 任何业务表）会补齐列；新库的列已由 schemaDDL 建好，迁移步骤全部 no-op。
//
// 现有三步都是幂等列检查，所以即使 from 已是当前版本也重跑一遍：可自愈
// 「版本号已写、迁移未完成」的半迁移库（例如手工删列/升级中断的异常库）。
// 未来的非幂等迁移必须显式用 from < N 门控，不能无条件重跑。
func applySchemaMigrations(db *sql.DB, from int) error {
	_ = from
	if err := migrateSessionsReason(db); err != nil {
		return fmt.Errorf("schema v1 迁移失败：%w", err)
	}
	if err := migrateSessionsCounter(db); err != nil {
		return fmt.Errorf("schema v2 迁移失败：%w", err)
	}
	if err := migrateSamplesCounter(db); err != nil {
		return fmt.Errorf("schema v3 迁移失败：%w", err)
	}
	if err := migrateSamplesRaw(db); err != nil {
		return fmt.Errorf("schema v4 迁移失败：%w", err)
	}
	if err := migrateSamplesTemp(db); err != nil {
		return fmt.Errorf("schema v5 迁移失败：%w", err)
	}
	if err := migrateSamplesScreen(db); err != nil {
		return fmt.Errorf("schema v6 迁移失败：%w", err)
	}
	return nil
}

// SchemaVersion 返回库的 schema 版本（诊断/测试用；读失败返回 -1）。
func (s *Store) SchemaVersion() int {
	v, err := readUserVersion(s.db)
	if err != nil {
		return -1
	}
	return v
}

// OpenStore 打开（必要时创建）数据库，建表、执行幂等迁移并启用 WAL。
// 只有写路径（daemon/once/design 等维护命令）可以调用它：建表、迁移与历史修复
// 都会写库，查询进程（WebUI 的 json/history/diag）必须走 OpenStoreReadOnly。
func OpenStore(path string) (*Store, error) {
	// wal_autocheckpoint(256)：默认 1000 页（≈4MB）才做检查点，低写入量下
	// 最近数周数据几乎全躺在 -wal 里，任何「只复制 .db 主文件」的场景（用户
	// 提取数据库报障、备份工具）都会拿到缺 WAL 的旧数据。降到 256 页（≈1MB），
	// 连接池每个连接都生效（Exec 单发只作用于当时那条连接）。
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?_busy_timeout=5000&_pragma=wal_autocheckpoint(256)")
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(schemaDDL); err != nil {
		_ = db.Close()
		return nil, err
	}
	// 显式 schema 版本：旧库补齐列后写入当前版本；比程序新的库直接拒绝，
	// 避免旧二进制把新列/新语义当旧数据读写。
	version, err := readUserVersion(db)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("读取 schema 版本失败：%w", err)
	}
	if version > currentSchemaVersion {
		_ = db.Close()
		return nil, fmt.Errorf("%w：库 v%d > 程序 v%d，请升级模块", errStoreNewerSchema, version, currentSchemaVersion)
	}
	if err := applySchemaMigrations(db, version); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := setUserVersion(db, currentSchemaVersion); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("写入 schema 版本失败：%w", err)
	}
	// WAL：daemon 与 WebUI 的 batteryd json 并发读写同一库，WAL 显著降低锁竞争。
	// 失败仅告警不阻断（回退默认 journal）。
	_, _ = db.Exec("PRAGMA journal_mode=WAL;")
	st := &Store{db: db}
	// 旧库在线迁移：历史样本的电流量纲误判遗留一次性修正（幂等）
	if err := st.repairSampleUnits(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return st, nil
}

// errStoreUninitialized 表示库文件存在但 schema 还不完整（安装后 daemon 尚未
// 建完库）。只读查询据此回退到一次 bootstrap，而不是把「尚未初始化」当故障。
var errStoreUninitialized = errors.New("数据库尚未初始化")

// OpenStoreReadOnly 打开已有数据库的只读连接：不建表、不迁移、不修复、不落
// 任何 kv。WebUI 的 json/history/diag 与 daemon 并发运行时，查询进程绝不能
// 参与写事务——旧实现每次轮询都会跑迁移/回填/重复清理，既与 daemon 抢写锁，
// 也可能在 daemon 正在结算时触发一次意料之外的历史改写。
//
// mode=ro 由 SQLite 强制拒绝写语句；query_only 是第二道保险。DB 不存在时返回
// 包装了 fs.ErrNotExist 的错误，调用方按「尚未建库」处理（首次查询可 bootstrap
// 一次空库，之后仍只读）。WAL 库的 -shm/-wal 由 SQLite 按需映射，属连接级临时
// 文件，不写业务数据。
func OpenStoreReadOnly(path string) (*Store, error) {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s", fs.ErrNotExist, path)
		}
		return nil, err
	}
	db, err := sql.Open("sqlite",
		"file:"+filepath.ToSlash(path)+"?mode=ro&_busy_timeout=5000&_pragma=query_only(1)")
	if err != nil {
		return nil, err
	}
	// 业务表共 11 张（含 sqlite_sequence 等内部表时只会更多）：数量不足说明
	// 库还没建好（例如安装后 daemon 尚未启动），把错误提前到打开阶段。
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master
		WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`).Scan(&n); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("只读打开数据库失败：%w", err)
	}
	if n < 11 {
		_ = db.Close()
		return nil, fmt.Errorf("%w（%d/11 张表）", errStoreUninitialized, n)
	}
	// schema 版本：旧库（升级后 daemon 还没跑过）返回「尚未初始化」，由调用方
	// bootstrap 一次受控迁移；比程序新的库拒绝读取，避免误读未知语义。
	version, verr := readUserVersion(db)
	if verr != nil {
		_ = db.Close()
		return nil, fmt.Errorf("读取 schema 版本失败：%w", verr)
	}
	if version > currentSchemaVersion {
		_ = db.Close()
		return nil, fmt.Errorf("%w：库 v%d > 程序 v%d，请升级模块", errStoreNewerSchema, version, currentSchemaVersion)
	}
	if version < currentSchemaVersion {
		_ = db.Close()
		return nil, fmt.Errorf("%w（schema v%d < v%d）", errStoreUninitialized, version, currentSchemaVersion)
	}
	return &Store{db: db}, nil
}

// IsReadOnly 供测试/诊断判断连接是否只读（query_only 生效）。
func (s *Store) IsReadOnly() bool {
	var v int
	if err := s.db.QueryRow(`PRAGMA query_only`).Scan(&v); err != nil {
		return false
	}
	return v == 1
}

// kvSamplesUnitRepair 一次性数据修复标记：历史样本的电流量纲误判遗留已修正。
const kvSamplesUnitRepair = "samples_unit_repair"

// repairSampleUnits 修正历史样本里被量纲误判放大的电流行：按
// |current_now| < charge_full/10 判成 mA 的阈值会把 0.6A 以下的真实 µA 读数
// ×1000 落库；这些行会一路污染中段校准与 CCCT/ICA 倍率门控（中段隐含值可被推到
// 15075mAh，基准应为 5289mAh）。手机电池瞬时电流不可能超过 maxCurrentUA，越界行
// 必是 1000 倍误乘，除以 1000 即原值；以 charge_counter 差分为真值校验，修正后
// 积分误差 < 6%。幂等：修正后的行不再越界，重复执行不产生二次改写。
func (s *Store) repairSampleUnits() error {
	if v, ok := s.KVGet(kvSamplesUnitRepair); ok && v == "1" {
		return nil
	}
	res, err := s.db.Exec(`UPDATE samples SET
		raw_ua = CASE WHEN raw_ua = 0 THEN ua / 1000 ELSE raw_ua END,
		scale_milli = CASE WHEN scale_milli = 0 THEN 1000 ELSE scale_milli END,
		ua = ua / 1000,
		flags = flags | ?
		WHERE abs(ua) > ?`, sampleFlagCurrentRepaired, maxCurrentUA)
	if err != nil {
		return err
	}
	if n, err2 := res.RowsAffected(); err2 == nil && n > 0 {
		_ = s.InsertEvent("unit_repair", fmt.Sprintf("修正 %d 条电流量纲误判样本（÷1000）", n))
	}
	return s.KVSet(kvSamplesUnitRepair, "1")
}

// kvCounterUnitRepair 一次性数据修复标记：charge_counter 的历史 cc 数据已按
// ×1000 迁移完毕，或已确认本机口径正常无需迁移。
const kvCounterUnitRepair = "counter_unit_repair"

// kvCounterUnitEpoch 新二进制首次启动时刻（Unix 秒）：迁移只处理该时刻之前写入
// 的行——之后的 cc 已是归一值，再乘会二次放大。时间戳同时把迁移变成可安全重试的
// 幂等操作（跨启动重复执行也只覆盖旧行）。
const kvCounterUnitEpoch = "counter_unit_epoch"

// txKVInt 读事务内 kv 的整数值。键缺失返回 ok=false 且 err=nil；读库错误必须
// 上抛——迁移完成标记一旦在「读失败」时静默落盘，进行中会话的 cc 会永久停在
// 小 1000 倍的口径（违反「影响结算/存储的错误不得静默吞掉」）。
func txKVInt(tx *sql.Tx, key string) (n int64, ok bool, err error) {
	var txt string
	if err := tx.QueryRow(`SELECT v FROM kv WHERE k = ?`, key).Scan(&txt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, false, nil
		}
		return 0, false, err
	}
	v, perr := strconv.ParseInt(txt, 10, 64)
	if perr != nil {
		// 历史值非法：按缺失处理（跳过该键的迁移），不阻断整次迁移。
		return 0, false, nil
	}
	return v, true, nil
}

// txScaleKV 把 kv 整数值 ×1000 写回；缺失/非正值跳过。
func txScaleKV(tx *sql.Tx, key string) error {
	n, ok, err := txKVInt(tx, key)
	if err != nil {
		return err
	}
	if !ok || n <= 0 {
		return nil
	}
	_, err = tx.Exec(`INSERT OR REPLACE INTO kv(k, v) VALUES(?, ?)`, key, strconv.FormatInt(n*1000, 10))
	return err
}

// RepairCounterUnits 按 charge_counter 的原始单位迁移历史 cc 数据。scale=1000
// 表示该机 charge_counter 以 mAh 报数（不守 ABI）：历史数据把读数当 µAh 直落库，
// samples.cc / sessions.cc / discharge.uah / discharge.implied 与进行中会话的 kv
// 全都小 1000 倍，此处换算；scale=1 表示本机口径正常，只落标记不动数据。
// epoch 为「新代码首次启动」时刻：只迁移 epoch 之前写入的行，之后的行已归一。
//
// 只迁移「电量计专用」数据：estimates / ema_ua / mid_implied_ua 可能来自电流
// 积分通道（口径不同，电流与电量计可能不同步缩小），按 1000 倍改会制造新的
// 口径错误，宁可保留旧值。
//
// 幂等与并发：daemon 启动与 WebUI 的 json/diag 子进程都会走这里，迁移不是幂等
// 乘法（重复执行会连乘 1000），因此标记检查、数据迁移与标记写入放在同一个写事务
// 里；同时用 epoch 截断保证即使重试也不会碰到新行。后到的事务要么读到标记直接
// 返回，要么在升级写锁时失败、由下次启动用同一 epoch 重试。
func (s *Store) RepairCounterUnits(scale, epoch int64) error {
	if v, ok := s.KVGet(kvCounterUnitRepair); ok && v == "1" {
		return nil
	}
	if epoch <= 0 {
		return fmt.Errorf("迁移截止时间无效：%d", epoch)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var flag string
	switch err := tx.QueryRow(`SELECT v FROM kv WHERE k = ?`, kvCounterUnitRepair).Scan(&flag); {
	case err == nil && flag == "1":
		return nil
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		return err
	}

	detail := ""
	if scale == 1000 {
		var moved []string
		for _, u := range []struct{ query, name string }{
			{fmt.Sprintf(`UPDATE samples SET
				cc_raw = CASE WHEN cc_raw = 0 THEN cc ELSE cc_raw END,
				cc_scale = 1000,
				cc = cc * 1000,
				flags = flags | %d
				WHERE cc > 0 AND ts < ? AND cc_scale <> 1000`, sampleFlagCounterRepaired), "samples"},
			{`UPDATE sessions SET cc = cc * 1000 WHERE cc > 0 AND start_ts < ?`, "sessions"},
			{`UPDATE discharge SET uah = uah * 1000 WHERE uah > 0 AND end_ts < ?`, "discharge"},
			// implied 是由 uah 反推的隐含满容量（µAh），与 uah 同源必须同步换算，
			// 否则历史行会出现 uah=1Ah、implied=5mAh 的自相矛盾展示。
			{`UPDATE discharge SET implied = implied * 1000 WHERE implied > 0 AND end_ts < ?`, "discharge.implied"},
		} {
			res, err := tx.Exec(u.query, epoch)
			if err != nil {
				return err
			}
			if n, rerr := res.RowsAffected(); rerr == nil && n > 0 {
				moved = append(moved, fmt.Sprintf("%s %d 行", u.name, n))
			}
		}
		// 进行中的充电/放电会话状态以 kv 保存，同样是小 1000 倍的口径。只换算
		// epoch 之前已开始的会话：跨 epoch 的会话在下次启动后才可能混入新口径。
		if start, ok, rerr := txKVInt(tx, kvSessStartTs); rerr != nil {
			return rerr
		} else if ok && start > 0 && start < epoch {
			for _, k := range []string{kvSessCounterAccUAh, kvSessCounterLastUAh} {
				if err := txScaleKV(tx, k); err != nil {
					return err
				}
			}
		}
		if start, ok, rerr := txKVInt(tx, kvDisStartTs); rerr != nil {
			return rerr
		} else if ok && start > 0 && start < epoch {
			for _, k := range []string{kvDisAcc, kvDisLastCounterUAh} {
				if err := txScaleKV(tx, k); err != nil {
					return err
				}
			}
		}
		detail = "charge_counter 原始单位 mAh，历史 cc 数据按 ×1000 迁移"
		if len(moved) > 0 {
			detail += "（" + strings.Join(moved, "、") + "）"
		}
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO kv(k, v) VALUES(?, '1')`, kvCounterUnitRepair); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if detail != "" {
		_ = s.InsertEvent("cc_unit_repair", detail)
	}
	return nil
}

// Checkpoint 主动做 TRUNCATE 检查点：把 WAL 落进主库并把 -wal 清零。有并发
// 读者（WebUI json）占用时可能不完整，失败静默——自动检查点兜底，次日再试。
func (s *Store) Checkpoint() {
	_, _ = s.db.Exec("PRAGMA wal_checkpoint(TRUNCATE);")
}

// migrateSessionsReason 检查 sessions 表是否缺 invalid_reason 列（升级前旧库），
// 缺则 ALTER TABLE 补列；已存在时不动，幂等。
func migrateSessionsReason(db *sql.DB) error {
	has, err := hasColumn(db, "sessions", "invalid_reason")
	if err != nil || has {
		return err
	}
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN invalid_reason TEXT`)
	return err
}

// migrateSessionsCounter 检查 sessions 表是否缺 cc 列，缺则补列；已存在时不动（幂等）。
// cc 存会话期电量计差分电量（µAh），补列后的历史行 cc=0，展示时回退电流积分口径。
func migrateSessionsCounter(db *sql.DB) error {
	has, err := hasColumn(db, "sessions", "cc")
	if err != nil || has {
		return err
	}
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN cc INTEGER NOT NULL DEFAULT 0`)
	return err
}

// migrateSamplesCounter 检查 samples 表是否缺 cc 列（DB 列名 cc，存电量计
// charge_counter 读数，µAh），缺则补列；已存在时不动，幂等。补列后历史行 cc=0；
// 有电量计时消费方跳过该区间（仅整批无读数才回退电流积分）。
func migrateSamplesCounter(db *sql.DB) error {
	has, err := hasColumn(db, "samples", "cc")
	if err != nil || has {
		return err
	}
	_, err = db.Exec(`ALTER TABLE samples ADD COLUMN cc INTEGER NOT NULL DEFAULT 0`)
	return err
}

// migrateSamplesRaw 给旧 samples 表补原始读数/刻度元数据列（schema v4）。
// 旧行默认 raw_ua=0、scale_milli=0、src=”、flags=0、cal_ver=0、cc_raw=0、
// cc_scale=1：表示「未记录原始读数」，归一化值仍按原样使用、不做推断改写。
func migrateSamplesRaw(db *sql.DB) error {
	cols := []struct{ name, ddl string }{
		{"raw_ua", `raw_ua INTEGER NOT NULL DEFAULT 0`},
		{"scale_milli", `scale_milli INTEGER NOT NULL DEFAULT 0`},
		{"src", `src TEXT NOT NULL DEFAULT ''`},
		{"flags", `flags INTEGER NOT NULL DEFAULT 0`},
		{"cal_ver", `cal_ver INTEGER NOT NULL DEFAULT 0`},
		{"cc_raw", `cc_raw INTEGER NOT NULL DEFAULT 0`},
		{"cc_scale", `cc_scale INTEGER NOT NULL DEFAULT 1`},
	}
	for _, c := range cols {
		has, err := hasColumn(db, "samples", c.name)
		if err != nil {
			return err
		}
		if has {
			continue
		}
		if _, err := db.Exec(`ALTER TABLE samples ADD COLUMN ` + c.ddl); err != nil {
			return err
		}
	}
	return nil
}

// migrateSamplesTemp 给旧 samples 表补逐点温度列（schema v5）。旧行默认 0，
// 表示当时没有记录温度；前端按缺失跳过，不回填会话均值以免伪造观测。
func migrateSamplesTemp(db *sql.DB) error {
	has, err := hasColumn(db, "samples", "temp_c")
	if err != nil || has {
		return err
	}
	_, err = db.Exec(`ALTER TABLE samples ADD COLUMN temp_c INTEGER NOT NULL DEFAULT 0`)
	return err
}

// migrateSamplesScreen 给旧 samples 表补屏幕状态列（schema v6）。0=未知，
// 1=亮屏，2=息屏；旧行一律未知，前端不显示屏幕行。
func migrateSamplesScreen(db *sql.DB) error {
	has, err := hasColumn(db, "samples", "screen")
	if err != nil || has {
		return err
	}
	_, err = db.Exec(`ALTER TABLE samples ADD COLUMN screen INTEGER NOT NULL DEFAULT 0`)
	return err
}

// hasColumn 查 PRAGMA table_info 判断表是否已有某列，供各幂等迁移复用。
func hasColumn(db *sql.DB, table, col string) (bool, error) {
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int64
		var name, typ string
		var notNull, pk int64
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == col {
			return true, nil
		}
	}
	return false, rows.Err()
}

// Close 关闭底层数据库连接。
func (s *Store) Close() error {
	return s.db.Close()
}

// KVGet 读取 kv 表字符串值；键不存在或出错时 ok=false。结算暂存期的写入
// 先于库可见（同一结算内读到自己刚写的值）。
func (s *Store) KVGet(key string) (string, bool) {
	if s.pending != nil {
		if v, ok := s.pending.kv[key]; ok {
			return v, true
		}
	}
	var v string
	if err := s.db.QueryRow(`SELECT v FROM kv WHERE k = ?`, key).Scan(&v); err != nil {
		return "", false
	}
	return v, true
}

// KVSet 写入或覆盖 kv 表字符串值；结算暂存期只写内存，提交时随事务落盘。
func (s *Store) KVSet(key, val string) error {
	if s.pending != nil {
		if _, seen := s.pending.kv[key]; !seen {
			s.pending.kvOrder = append(s.pending.kvOrder, key)
		}
		s.pending.kv[key] = val
		return nil
	}
	_, err := s.db.Exec(`INSERT INTO kv(k, v) VALUES(?, ?)
		ON CONFLICT(k) DO UPDATE SET v = excluded.v`, key, val)
	return err
}

// KVDel 删除一个 kv 键；键本来不存在视为成功。
func (s *Store) KVDel(key string) error {
	_, err := s.db.Exec(`DELETE FROM kv WHERE k = ?`, key)
	return err
}

// KVSetMany 在一个事务里写多组 kv。会话/放电状态是多个键一起恢复的：逐键
// KVSet 在两次写之间被杀会留下「电量已更新、时间基线没更新」的混合态，下一拍
// 会把同一区间重复计一次。批量写要么全成、要么全不成（失败时旧状态仍自洽）。
func (s *Store) KVSetMany(pairs [][2]string) error {
	return s.withTx(func(tx *sql.Tx) error {
		for _, kv := range pairs {
			if _, err := tx.Exec(`INSERT INTO kv(k, v) VALUES(?, ?)
				ON CONFLICT(k) DO UPDATE SET v = excluded.v`, kv[0], kv[1]); err != nil {
				return err
			}
		}
		return nil
	})
}

func boolToInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// InsertSession 写入一条充电会话，返回自增 id。结算暂存期只记录行，由
// CommitSettlement 在事务里落盘（返回 id=0）。
func (s *Store) InsertSession(sess Session) (int64, error) {
	if s.pending != nil {
		row := sess
		s.pending.session = &row
		return 0, nil
	}
	res, err := s.db.Exec(`INSERT INTO sessions(
		start_ts,end_ts,start_cap,end_cap,ua,cc,avg_i,c_rate,
		temp_min,temp_max,temp_avg,v_start,duration,valid,invalid_reason
	) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		sess.StartTs, sess.EndTs, sess.StartCap, sess.EndCap, sess.AccUAs, sess.CounterUAh, sess.AvgI, sess.CRate,
		sess.TempMin, sess.TempMax, sess.TempAvg, sess.VStart, sess.Duration, boolToInt(sess.Valid),
		sql.NullString{String: sess.InvalidReason, Valid: sess.InvalidReason != ""})
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// InsertEstimate 写入一条容量估算点（estUAh 单位 µAh，DB 列名历史遗留为 mah），
// 同时并入当天的长期档案（daily）。两条写在同一个事务里：任何一条失败都整体
// 回滚，避免「明细有、档案缺」的分叉（调用方会按结算失败处理）。
// 结算暂存期只记录点，由 CommitSettlement 与模型/会话同事务落盘。
func (s *Store) InsertEstimate(ts, estUAh int64) error {
	if s.pending != nil {
		s.pending.estimate = &TsVal{TS: ts, V: estUAh}
		return nil
	}
	return s.withTx(func(tx *sql.Tx) error {
		return insertEstimateTx(tx, ts, estUAh)
	})
}

// insertEstimateTx 在给定事务内写 estimates + daily（结算事务也复用它）。
func insertEstimateTx(tx *sql.Tx, ts, estUAh int64) error {
	if _, err := tx.Exec(`INSERT OR REPLACE INTO estimates(ts, mah) VALUES(?, ?)`, ts, estUAh); err != nil {
		return err
	}
	return upsertDaily(tx, localDayKey(ts), ts, estUAh)
}

// scheduleBackfill 记录一次结算期样本回填（与结算同事务提交）。返回 false
// 表示当前不在结算暂存期，调用方退回「立即写入」的老路径。
func (s *Store) scheduleBackfill(oldScale, newScale float64, from, to int64, factor float64) bool {
	if s.pending == nil {
		return false
	}
	s.pending.backfill = &settleBackfill{
		OldScale: oldScale, NewScale: newScale, From: from, To: to, Factor: factor,
		CalVer: kvInt(s, kvCurrentScaleVer),
	}
	return true
}

// setBackfillBase 记录 ica_peak_base 的缩放结论（是否修正、新值与备注）。
// 真正写库推迟到 CommitSettlement：只有样本回填成功才应修正基准（否则基准
// 与样本不同刻度，rel 失真）。
func (s *Store) setBackfillBase(next float64, ok bool, note string) {
	if s.pending == nil || s.pending.backfill == nil {
		return
	}
	s.pending.backfill.BaseNext = next
	s.pending.backfill.BaseValid = ok
	s.pending.backfill.BaseNote = note
}

// CommitSettlement 把一次会话结算的全部写入放在同一个事务里提交：会话行
// （有效/被拒）、估算点 + 日档案、估算器与自校准的 kv、样本/内阻回填、事件、
// 会话唯一标识。任何一条失败整体回滚，调用方收到错误并按结算失败处理，重启后
// 会话仍是「未结算」状态、可安全重算——不会出现前面描述的
// 「模型学了、历史行没写」的分叉，也不会重复学习。
//
// uid 已存在时返回 errSettlementCommitted（事务回滚，不写任何数据）。
func (s *Store) CommitSettlement() error {
	buf := s.pending
	if buf == nil {
		return errors.New("没有待提交的结算")
	}
	s.pending = nil
	return s.withTx(func(tx *sql.Tx) error {
		if buf.uid != "" {
			var one int
			err := tx.QueryRow(`SELECT 1 FROM settled_sessions WHERE uid = ?`, buf.uid).Scan(&one)
			if err == nil {
				return errSettlementCommitted
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		if buf.session != nil {
			if err := insertSessionTx(tx, *buf.session); err != nil {
				return err
			}
		}
		if buf.estimate != nil {
			if err := insertEstimateTx(tx, buf.estimate.TS, buf.estimate.V); err != nil {
				return err
			}
		}
		for _, key := range buf.kvOrder {
			if _, err := tx.Exec(`INSERT INTO kv(k, v) VALUES(?, ?)
				ON CONFLICT(k) DO UPDATE SET v = excluded.v`, key, buf.kv[key]); err != nil {
				return err
			}
		}
		if b := buf.backfill; b != nil {
			if err := commitBackfill(tx, b); err != nil {
				return err
			}
		}
		for _, ev := range buf.events {
			if _, err := tx.Exec(`INSERT INTO events(ts, kind, detail) VALUES(?, ?, ?)`,
				ev.TS, ev.Kind, ev.Detail); err != nil {
				return err
			}
		}
		if buf.uid != "" {
			if _, err := tx.Exec(`INSERT INTO settled_sessions(uid, ts) VALUES(?, ?)`,
				buf.uid, time.Now().Unix()); err != nil {
				return err
			}
		}
		return nil
	})
}

// commitBackfill 在结算事务内回填电流刻度：样本失败即跳过内阻与基准修正（与
// 旧实现一致：基准必须与样本同刻度），但只记事件、不回滚会话本身——丢记录
// 比回填不完整严重得多。
func commitBackfill(tx *sql.Tx, b *settleBackfill) error {
	nSamples, err := scaleSamplesWithMeta(tx, b.From, b.To, b.Factor, b.OldScale, b.NewScale, b.CalVer)
	if err != nil {
		return insertEventTx(tx, "cur_backfill_fail", "samples 回填失败："+err.Error())
	}
	nRes, rerr := scaleResistanceIn(tx, b.From, b.To, 1/b.Factor)
	if rerr != nil {
		if err := insertEventTx(tx, "cur_backfill_fail", "resistance 回填失败："+rerr.Error()); err != nil {
			return err
		}
	}
	note := b.BaseNote
	if b.BaseValid {
		if _, err := tx.Exec(`INSERT INTO kv(k, v) VALUES(?, ?)
			ON CONFLICT(k) DO UPDATE SET v = excluded.v`,
			kvICAPeakBase, strconv.FormatFloat(b.BaseNext, 'f', -1, 64)); err != nil {
			note = "ica_peak_base 回填失败"
		}
	}
	detail := fmt.Sprintf("刻度 %g→%g 回填本会话 samples %d 条、resistance %d 条；%s",
		b.OldScale, b.NewScale, nSamples, nRes, note)
	return insertEventTx(tx, "cur_backfill", detail)
}

// insertEventTx 在给定事务内写一条事件（结算事务内复用）。
func insertEventTx(tx *sql.Tx, kind, detail string) error {
	_, err := tx.Exec(`INSERT INTO events(ts, kind, detail) VALUES(?, ?, ?)`,
		time.Now().Unix(), kind, detail)
	return err
}

// insertSessionTx 在给定事务内插入会话行（结算事务也复用它）。
func insertSessionTx(tx *sql.Tx, sess Session) error {
	_, err := tx.Exec(`INSERT INTO sessions(
		start_ts,end_ts,start_cap,end_cap,ua,cc,avg_i,c_rate,
		temp_min,temp_max,temp_avg,v_start,duration,valid,invalid_reason
	) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		sess.StartTs, sess.EndTs, sess.StartCap, sess.EndCap, sess.AccUAs, sess.CounterUAh, sess.AvgI, sess.CRate,
		sess.TempMin, sess.TempMax, sess.TempAvg, sess.VStart, sess.Duration, boolToInt(sess.Valid),
		sql.NullString{String: sess.InvalidReason, Valid: sess.InvalidReason != ""})
	return err
}

// RecentEstimates 取最近 limit 条容量估算（值单位 µAh，按 ts 倒序）。
func (s *Store) RecentEstimates(limit int) ([]TsVal, error) {
	return queryAll(s.db, `SELECT `+estimateColumns+` FROM estimates ORDER BY ts DESC LIMIT ?`,
		scanTsVal, limit)
}

// RecentEstimatesSince 取 since 之后（含）的最近 limit 条估算。换电池后档案
// 起点之前的估算属于旧电池，不能参与当前趋势/剩余寿命预测；
// since<=0 表示不筛选。
func (s *Store) RecentEstimatesSince(since int64, limit int) ([]TsVal, error) {
	if since <= 0 {
		return s.RecentEstimates(limit)
	}
	return queryAll(s.db, `SELECT `+estimateColumns+` FROM estimates
		WHERE ts >= ? ORDER BY ts DESC LIMIT ?`, scanTsVal, since, limit)
}

// InsertResistance 写入一条内阻回归样本（mo 单位 mΩ）。
func (s *Store) InsertResistance(ts int64, mo float64) error {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO resistance(ts, mo) VALUES(?, ?)`, ts, mo)
	return err
}

// RecentResistance 返回最近 limit 条内阻样本值（按 ts 降序，即最新在前），
// 供显示层做稳健统计（中位数），单条离群不影响口径。
func (s *Store) RecentResistance(limit int) ([]float64, error) {
	return queryAll(s.db, `SELECT mo FROM resistance ORDER BY ts DESC LIMIT ?`,
		scanResistance, limit)
}

// RecentResistanceSince 取 since 之后（含）的内阻样本；换电池后旧电池的内阻
// 基准不参与当前显示。since<=0 表示不筛选。
func (s *Store) RecentResistanceSince(since int64, limit int) ([]float64, error) {
	if since <= 0 {
		return s.RecentResistance(limit)
	}
	return queryAll(s.db, `SELECT mo FROM resistance WHERE ts >= ? ORDER BY ts DESC LIMIT ?`,
		scanResistance, since, limit)
}

// InsertRestPoint 写入一个静置点（uv 单位 µV，cap 为显示电量 %）。
func (s *Store) InsertRestPoint(ts, uv, cap int64) error {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO rest_points(ts, uv, cap) VALUES(?, ?, ?)`, ts, uv, cap)
	return err
}

// RestPoint 为静置点一行：UV 为静置电压（µV），Cap 为显示电量（%）。
type RestPoint struct {
	TS, UV, Cap int64
}

// RecentSessions 取最近 limit 条充电会话（按 end_ts 倒序）。
func (s *Store) RecentSessions(limit int) ([]Session, error) {
	return queryAll(s.db, `SELECT `+sessionColumns+` FROM sessions
		ORDER BY end_ts DESC LIMIT ?`, scanSession, limit)
}

// SessionByEnd 按结束时刻取一条充电会话；同秒多条重复行时取最后写入的一条。
// 未找到返回 (nil, nil)。
func (s *Store) SessionByEnd(endTs int64) (*Session, error) {
	rows, err := queryAll(s.db, `SELECT `+sessionColumns+` FROM sessions
		WHERE end_ts = ? ORDER BY id DESC LIMIT 1`, scanSession, endTs)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// DischargeByEnd 按结束时刻取一条放电会话；未找到返回 (nil, nil)。
func (s *Store) DischargeByEnd(endTs int64) (*DischargeRow, error) {
	rows, err := queryAll(s.db, `SELECT `+dischargeColumns+` FROM discharge
		WHERE end_ts = ? LIMIT 1`, scanDischarge, endTs)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// LatestValidSession 取最近一条有效充电会话（估算来源/最近更新时间展示用）。
func (s *Store) LatestValidSession() (*Session, error) {
	rows, err := queryAll(s.db, `SELECT `+sessionColumns+` FROM sessions
		WHERE valid = 1 ORDER BY end_ts DESC LIMIT 1`, scanSession)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// LatestEstimateTs 返回最近一条容量估算的时刻；没有估算时返回 0。
func (s *Store) LatestEstimateTs() (int64, error) {
	var ts int64
	err := s.db.QueryRow(`SELECT COALESCE(MAX(ts), 0) FROM estimates`).Scan(&ts)
	return ts, err
}

// RecentRestPoints 取最近 limit 个静置点（按 ts 倒序）。
func (s *Store) RecentRestPoints(limit int) ([]RestPoint, error) {
	return queryAll(s.db, `SELECT `+restPointColumns+` FROM rest_points ORDER BY ts DESC LIMIT ?`,
		scanRestPoint, limit)
}

// InsertEvent 写入一条内部事件（detail 为中文排障明细）。结算暂存期只记录，
// 随结算事务一起落盘。
func (s *Store) InsertEvent(kind, detail string) error {
	if s.pending != nil {
		s.pending.events = append(s.pending.events, bufferedEvent{Kind: kind, Detail: detail, TS: time.Now().Unix()})
		return nil
	}
	_, err := s.db.Exec(`INSERT INTO events(ts, kind, detail) VALUES(?, ?, ?)`,
		time.Now().Unix(), kind, detail)
	return err
}

// EventCountsSince 按 kind 统计 ts >= since 的事件数，供诊断摘要展示（不含
// detail 正文，避免把可能较长的排障明细带进粘贴文本）。
func (s *Store) EventCountsSince(since int64) (map[string]int64, error) {
	rows, err := s.db.Query(`SELECT kind, COUNT(*) FROM events WHERE ts >= ? GROUP BY kind`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var kind string
		var n int64
		if err := rows.Scan(&kind, &n); err != nil {
			return nil, err
		}
		out[kind] = n
	}
	return out, rows.Err()
}

// LatestSampleTS 返回 samples 表最新样本时间戳；无样本返回 0。诊断用它判断
// 数据是否新鲜（daemon 是否还在采样）。
func (s *Store) LatestSampleTS() (int64, error) {
	var ts int64
	err := s.db.QueryRow(`SELECT COALESCE(MAX(ts), 0) FROM samples`).Scan(&ts)
	return ts, err
}

// LatestEvent 返回指定 kind 中最新一条事件（kind/detail/ts）。诊断只带这一条
// detail 用于说明最近一次校准/裁决/互检结论；detail 由调用方清洗并限长。
func (s *Store) LatestEvent(kinds []string) (kind, detail string, ts int64, ok bool, err error) {
	if len(kinds) == 0 {
		return "", "", 0, false, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(kinds)), ",")
	args := make([]any, 0, len(kinds))
	for _, k := range kinds {
		args = append(args, k)
	}
	row := s.db.QueryRow(`SELECT kind, COALESCE(detail,''), COALESCE(ts,0)
		FROM events WHERE kind IN (`+ph+`) ORDER BY ts DESC LIMIT 1`, args...)
	err = row.Scan(&kind, &detail, &ts)
	if err == sql.ErrNoRows {
		return "", "", 0, false, nil
	}
	if err != nil {
		return "", "", 0, false, err
	}
	return kind, detail, ts, true, nil
}

// InsertSample 写入一条充电样本。ts 为秒级主键：60s tick 下同一秒只写一次、
// 天然唯一；若未来缩短采样周期或出现多写路径，INSERT OR REPLACE 会静默覆盖
// 同 ts 旧行（幂等而非追加），属已知约束。counterUAh 为电量计 charge_counter
// 读数（µAh，0=未采到）。
// InsertSample 写入一条充电样本；counterUAh 为电量计读数（µAh，0=未采到）。
// 采样行修复标记（samples.flags）：历史数据被就地修正过时置位，原始读数
// 仍保留在 raw_ua/cc_raw，可据此重新归一化。
const (
	sampleFlagCurrentRepaired = 1 << 0
	sampleFlagCounterRepaired = 1 << 1
	// sampleFlagSuppressed 该拍是满电旁路/高负载假充电电流（不计入会话积分，
	// 但保留为原始观测供回放复算）。
	sampleFlagSuppressed = 1 << 2
	// sampleFlagCurrentMissing 表示读不到可用电流，或非零原始值归一后为零。
	sampleFlagCurrentMissing = 1 << 3
	// sampleFlagCurrentZero 证明 0 µA 来自成功读取；旧行没有此标记的零值无法还原。
	sampleFlagCurrentZero = 1 << 4
	// sampleFlagDetailOnly 标记按原有采信路径不会写入的充电拍，只用于会话详情。
	sampleFlagDetailOnly = 1 << 5
)

func observedSampleCurrentFlags(raw, ua int64) int64 {
	if raw == 0 {
		return sampleFlagCurrentZero
	}
	if ua == 0 {
		return sampleFlagCurrentMissing
	}
	return 0
}

// InsertSample 是只写归一化值的兼容入口（旧测试/调用方）：不携带原始读数与
// 刻度元数据。生产采样必须走 InsertSampleFull。
func (s *Store) InsertSample(ts, ua, uv, cap, counterUAh int64) error {
	return s.InsertSampleFull(SampleRow{
		TS: ts, UA: ua, UV: uv, Cap: cap, CounterUAh: counterUAh,
	})
}

// InsertSampleFull 写入一行采样，同时保留原始电流、生效刻度、来源、校准版本
// 与原始电量计读数。ts 是主键，重复写同秒会整行覆盖。
func (s *Store) InsertSampleFull(r SampleRow) error {
	return insertSampleRow(s.db, r)
}

func insertSampleRow(db execer, r SampleRow) error {
	_, err := db.Exec(`INSERT OR REPLACE INTO samples(
		ts, ua, uv, cap, cc, raw_ua, scale_milli, src, flags, cal_ver, cc_raw, cc_scale, temp_c, screen)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.TS, r.UA, r.UV, r.Cap, r.CounterUAh,
		r.RawUA, r.ScaleMilli, r.Src, r.Flags, r.CalVer, r.CounterRaw, r.CounterScale,
		r.TempC, r.Screen)
	return err
}

// CountSamples 统计 samples 表总行数。
func (s *Store) CountSamples() (int64, error) {
	var n int64
	err := s.db.QueryRow(`SELECT COUNT(*) FROM samples`).Scan(&n)
	return n, err
}

// CountSessions 统计 sessions 表总行数；设置页「会话数」用它，不能用
// RecentSessions(limit) 的切片长度（否则恒等于 limit）。
func (s *Store) CountSessions() (int64, error) {
	var n int64
	err := s.db.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&n)
	return n, err
}

// SamplesRange 返回 [from, to] 内原有采信路径写入的采样，按 ts 升序。
func (s *Store) SamplesRange(from, to int64) ([]SampleRow, error) {
	return queryAll(s.db, `SELECT `+sampleColumns+` FROM samples
		WHERE ts BETWEEN ? AND ? AND (flags & ?) = 0 ORDER BY ts`,
		scanSample, from, to, sampleFlagDetailOnly)
}

// SessionSamplesRange 亦包含用来显示失败读数和充电去抖期的样本。
func (s *Store) SessionSamplesRange(from, to int64) ([]SampleRow, error) {
	return queryAll(s.db, `SELECT `+sampleColumns+` FROM samples
		WHERE ts BETWEEN ? AND ? ORDER BY ts`, scanSample, from, to)
}

// checkScaleFactor 校验按区间缩放的比例：必须为正的有限值，否则拒绝执行
// （NaN/Inf/0 都会把整段数据写成垃圾）。
func checkScaleFactor(factor float64) error {
	if !(factor > 0) || math.IsNaN(factor) || math.IsInf(factor, 0) {
		return fmt.Errorf("缩放比例非法：%v", factor)
	}
	return nil
}

// rowExecutor 是 *sql.DB 与 *sql.Tx 共有的「查询单行 + 执行写」入口，供区间
// 缩放逻辑在普通连接与结算事务里复用。
type rowExecutor interface {
	QueryRow(query string, args ...any) *sql.Row
	Exec(query string, args ...any) (sql.Result, error)
}

// ScaleSamplesUAInRange 把 [from,to] 闭区间内样本的电流 ua 乘以 factor，用于
// 电流刻度自校准后回填本会话样本（见 Pipeline.backfillSessionCurrentScale）。
// cap/uv/cc 不动。factor 非法、区间非法或缩放后可能超出 int64 时返回错误且不做
// 修改；返回实际更新行数。
func (s *Store) ScaleSamplesUAInRange(from, to int64, factor float64) (int64, error) {
	return scaleSamplesIn(s.db, from, to, factor)
}

func scaleSamplesIn(q rowExecutor, from, to int64, factor float64) (int64, error) {
	if err := checkScaleFactor(factor); err != nil {
		return 0, err
	}
	if from > to {
		return 0, fmt.Errorf("缩放区间非法：[%d,%d]", from, to)
	}
	// 先查区间内最大幅值：SQLite 的整数乘法溢出会静默转成 REAL，CAST 回
	// INTEGER 时再静默饱和，事后无法与正常数据区分，必须提前拦截。
	var maxAbs int64
	if err := q.QueryRow(`SELECT COALESCE(MAX(ABS(ua)), 0) FROM samples WHERE ts BETWEEN ? AND ?`,
		from, to).Scan(&maxAbs); err != nil {
		return 0, err
	}
	if float64(maxAbs)*factor > float64(math.MaxInt64) {
		return 0, fmt.Errorf("缩放溢出：区间最大 |ua|=%d × %g 超出 int64", maxAbs, factor)
	}
	res, err := q.Exec(`UPDATE samples SET ua = CAST(ROUND(ua * ?) AS INTEGER)
		WHERE ts BETWEEN ? AND ?`, factor, from, to)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// scaleSamplesWithMeta 在刻度变化回填时同时维护原始读数与刻度元数据：优先用
// raw_ua × newScale 重算归一值（原始读数不变，可反复重放）；旧行没有原始读数
// 时按 oldScale 反推 raw_ua、再用 factor 缩放归一值。scale_milli 统一写成新
// 刻度，cal_ver 写成本次校准版本。
func scaleSamplesWithMeta(q rowExecutor, from, to int64, factor, oldScale, newScale float64, calVer int64) (int64, error) {
	if err := checkScaleFactor(factor); err != nil {
		return 0, err
	}
	if from > to {
		return 0, fmt.Errorf("缩放区间非法：[%d,%d]", from, to)
	}
	if !(newScale > 0) {
		return scaleSamplesIn(q, from, to, factor)
	}
	var maxUa, maxRaw int64
	if err := q.QueryRow(`SELECT COALESCE(MAX(ABS(ua)), 0), COALESCE(MAX(ABS(raw_ua)), 0)
		FROM samples WHERE ts BETWEEN ? AND ?`, from, to).Scan(&maxUa, &maxRaw); err != nil {
		return 0, err
	}
	if float64(maxUa)*factor > float64(math.MaxInt64) ||
		float64(maxRaw)*newScale > float64(math.MaxInt64) {
		return 0, fmt.Errorf("缩放溢出：区间 ua=%d×%g / raw=%d×%g 超出 int64",
			maxUa, factor, maxRaw, newScale)
	}
	newMilli := int64(math.Round(newScale * 1000))
	res, err := q.Exec(`UPDATE samples SET
		raw_ua = CASE WHEN raw_ua = 0 AND ? > 0 THEN CAST(ROUND(ua / ?) AS INTEGER) ELSE raw_ua END,
		scale_milli = ?,
		ua = CASE WHEN raw_ua > 0 AND scale_milli > 0 THEN CAST(ROUND(raw_ua * ?) AS INTEGER)
		          ELSE CAST(ROUND(ua * ?) AS INTEGER) END,
		cal_ver = CASE WHEN ? > 0 THEN ? ELSE cal_ver END
		WHERE ts BETWEEN ? AND ?`,
		oldScale, oldScale, newMilli, newScale, factor, calVer, calVer, from, to)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ScaleResistanceInRange 把 [from,to] 闭区间内内阻样本的 mo（mΩ）乘以 factor。
// 内阻来自 R=ΔU/ΔI，电流刻度放大 k 倍时内阻应缩小 k 倍，故调用方传 1/k。
// factor 非法、区间非法或结果非有限时返回错误且不做修改；返回实际更新行数。
func (s *Store) ScaleResistanceInRange(from, to int64, factor float64) (int64, error) {
	return scaleResistanceIn(s.db, from, to, factor)
}

func scaleResistanceIn(q rowExecutor, from, to int64, factor float64) (int64, error) {
	if err := checkScaleFactor(factor); err != nil {
		return 0, err
	}
	if from > to {
		return 0, fmt.Errorf("缩放区间非法：[%d,%d]", from, to)
	}
	var maxAbs float64
	if err := q.QueryRow(`SELECT COALESCE(MAX(ABS(mo)), 0) FROM resistance WHERE ts BETWEEN ? AND ?`,
		from, to).Scan(&maxAbs); err != nil {
		return 0, err
	}
	if v := maxAbs * factor; math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("缩放结果非有限：区间最大 |mo|=%g × %g", maxAbs, factor)
	}
	res, err := q.Exec(`UPDATE resistance SET mo = mo * ? WHERE ts BETWEEN ? AND ?`, factor, from, to)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// CcctRow 为 ccct 表一行：穿窗上沿时刻、窗下/上沿电压与穿窗耗时。
type CcctRow struct {
	TS, VwLo, VwHi, Secs int64
}

// InsertCCCT 写入一条 CCCT 特征（电压单位 µV，secs 为穿窗耗时）。
func (s *Store) InsertCCCT(ts, vwLo, vwHi, secs int64) error {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO ccct(ts, vw_lo, vw_hi, secs) VALUES(?, ?, ?, ?)`,
		ts, vwLo, vwHi, secs)
	return err
}

// RecentCCCT 取最近 limit 条 CCCT 记录（按 ts 倒序）。
func (s *Store) RecentCCCT(limit int) ([]CcctRow, error) {
	return queryAll(s.db, `SELECT `+ccctColumns+` FROM ccct ORDER BY ts DESC LIMIT ?`,
		scanCCCT, limit)
}

// ICAPeakRow 为 ica_peaks 表一行：会话结束时刻、主峰位置（µV）与相对峰高。
type ICAPeakRow struct {
	TS, PeakUV int64
	PeakHRel   float64
}

// InsertICAPeak 写入一条 ICA 主峰（peakUV 单位 µV）。
func (s *Store) InsertICAPeak(ts, peakUV int64, peakHRel float64) error {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO ica_peaks(session_end_ts, peak_uv, peak_h_rel) VALUES(?, ?, ?)`,
		ts, peakUV, peakHRel)
	return err
}

// RecentICAPeaks 取最近 limit 条 ICA 主峰（按会话结束时刻倒序）。
func (s *Store) RecentICAPeaks(limit int) ([]ICAPeakRow, error) {
	return queryAll(s.db, `SELECT `+icaPeakColumns+` FROM ica_peaks
		ORDER BY session_end_ts DESC LIMIT ?`, scanICAPeak, limit)
}

// SessionsSince 返回 end_ts >= since 的全部充电会话（新→旧）。
func (s *Store) SessionsSince(since int64) ([]Session, error) {
	return queryAll(s.db, `SELECT `+sessionColumns+` FROM sessions
		WHERE end_ts >= ? ORDER BY end_ts DESC`, scanSession, since)
}

// DischargeSince 返回 end_ts >= since 的全部放电会话（新→旧）。
func (s *Store) DischargeSince(since int64) ([]DischargeRow, error) {
	return queryAll(s.db, `SELECT `+dischargeColumns+` FROM discharge
		WHERE end_ts >= ? ORDER BY end_ts DESC`, scanDischarge, since)
}

// SessionsSinceLimit 返回 end_ts >= since 的最近 limit 条充电会话（新→旧），
// 供历史页趋势图使用：趋势只需要最近 N 点，不拉全量行。
func (s *Store) SessionsSinceLimit(since int64, limit int) ([]Session, error) {
	return queryAll(s.db, `SELECT `+sessionColumns+` FROM sessions
		WHERE end_ts >= ? ORDER BY end_ts DESC LIMIT ?`, scanSession, since, limit)
}

// DischargeSinceLimit 返回 end_ts >= since 的最近 limit 条放电会话（新→旧）。
func (s *Store) DischargeSinceLimit(since int64, limit int) ([]DischargeRow, error) {
	return queryAll(s.db, `SELECT `+dischargeColumns+` FROM discharge
		WHERE end_ts >= ? ORDER BY end_ts DESC LIMIT ?`, scanDischarge, since, limit)
}

// HistoryBoundary 是合并事件流中的一行「类型 + 时间戳」，只用于分页边界。
type HistoryBoundary struct {
	Kind string
	TS   int64
}

// HistoryEventBoundaries 把历史事件的过滤、排序、游标与 LIMIT 全部下推到
// SQLite：返回倒序合并流的前 limit 个「类型+时间戳」，调用方
// 用最后一个时间戳作为本页下界，再只取该页范围内的完整行。before<=0 表示无
// 上界；typ 为 all/charge/discharge。
func (s *Store) HistoryEventBoundaries(since, before int64, typ string, limit int) ([]HistoryBoundary, error) {
	return queryAll(s.db, `
SELECT kind, ts FROM (
  SELECT 'charge' AS kind, end_ts AS ts FROM sessions WHERE end_ts >= ?
  UNION ALL
  SELECT 'discharge' AS kind, end_ts AS ts FROM discharge WHERE end_ts >= ?
)
WHERE (? <= 0 OR ts < ?) AND (? = 'all' OR kind = ?)
ORDER BY ts DESC, kind ASC LIMIT ?`,
		func(rows *sql.Rows) (HistoryBoundary, error) {
			var b HistoryBoundary
			err := rows.Scan(&b.Kind, &b.TS)
			return b, err
		},
		since, since, before, before, typ, typ, limit)
}

// HistoryEventBefore 判断在 cutoff 之前（严格小于）是否还有符合类型筛选的
// 事件：用于计算 has_more，不需要把下一批行读出来。
func (s *Store) HistoryEventBefore(since, cutoff int64, typ string) (bool, error) {
	var one int
	err := s.db.QueryRow(`
SELECT EXISTS(
  SELECT 1 FROM (
    SELECT 'charge' AS kind, end_ts AS ts FROM sessions WHERE end_ts >= ?
    UNION ALL
    SELECT 'discharge' AS kind, end_ts AS ts FROM discharge WHERE end_ts >= ?
  )
  WHERE ts < ? AND (? = 'all' OR kind = ?)
)`, since, since, cutoff, typ, typ).Scan(&one)
	return one == 1, err
}

// SessionsEndingBetween 返回 end_ts ∈ [lower, before) 的充电会话（before<=0
// 表示无上界）；行数被调用方限制在「一页 + 同秒事件」范围内。
func (s *Store) SessionsEndingBetween(lower, before int64) ([]Session, error) {
	if before > 0 {
		return queryAll(s.db, `SELECT `+sessionColumns+` FROM sessions
			WHERE end_ts >= ? AND end_ts < ? ORDER BY end_ts DESC, id DESC`,
			scanSession, lower, before)
	}
	return queryAll(s.db, `SELECT `+sessionColumns+` FROM sessions
		WHERE end_ts >= ? ORDER BY end_ts DESC, id DESC`, scanSession, lower)
}

// DischargeEndingBetween 返回 end_ts ∈ [lower, before) 的放电会话（before<=0
// 表示无上界）。discharge.end_ts 是主键，同一秒至多一行。
func (s *Store) DischargeEndingBetween(lower, before int64) ([]DischargeRow, error) {
	if before > 0 {
		return queryAll(s.db, `SELECT `+dischargeColumns+` FROM discharge
			WHERE end_ts >= ? AND end_ts < ? ORDER BY end_ts DESC`,
			scanDischarge, lower, before)
	}
	return queryAll(s.db, `SELECT `+dischargeColumns+` FROM discharge
		WHERE end_ts >= ? ORDER BY end_ts DESC`, scanDischarge, lower)
}

// HistoryStats 是历史摘要的 SQL 聚合结果：会话/有效会话/放电/采样计数、
// 有效会话充入总量（µAh）、有效会话时长总和（秒）与范围内最新/最旧时间戳。
type HistoryStats struct {
	Sessions      int64
	ValidSessions int64
	Discharges    int64
	Samples       int64
	ChargeUAh     int64
	SecsSum       int64
	NewestTs      int64
	OldestTs      int64
}

// HistoryStats 用聚合查询计算范围内摘要，避免把全部会话行读进 Go 再累加。
func (s *Store) HistoryStats(since int64) (HistoryStats, error) {
	var st HistoryStats
	err := s.db.QueryRow(`
SELECT COUNT(*),
       COALESCE(SUM(CASE WHEN valid = 1 THEN 1 ELSE 0 END), 0),
       COALESCE(SUM(CASE WHEN valid = 1 THEN end_ts - start_ts ELSE 0 END), 0),
       COALESCE(SUM(CASE WHEN valid = 1 THEN
           CASE WHEN cc > 0 THEN cc
                WHEN ua / 3600 > 0 THEN ua / 3600
                ELSE 0 END
         ELSE 0 END), 0)
FROM sessions WHERE end_ts >= ?`, since).
		Scan(&st.Sessions, &st.ValidSessions, &st.SecsSum, &st.ChargeUAh)
	if err != nil {
		return st, err
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM discharge WHERE end_ts >= ?`, since).
		Scan(&st.Discharges); err != nil {
		return st, err
	}
	if st.Samples, err = s.CountSamplesSince(since); err != nil {
		return st, err
	}
	if err := s.db.QueryRow(`
SELECT COALESCE(MAX(ts), 0), COALESCE(MIN(ts), 0) FROM (
  SELECT end_ts AS ts FROM sessions WHERE end_ts >= ?
  UNION ALL
  SELECT end_ts AS ts FROM discharge WHERE end_ts >= ?
)`, since, since).Scan(&st.NewestTs, &st.OldestTs); err != nil {
		return st, err
	}
	return st, nil
}

// RestPointsSince 返回 ts >= since 的最近 limit 条静置点（新→旧）。
func (s *Store) RestPointsSince(since int64, limit int) ([]RestPoint, error) {
	return queryAll(s.db, `SELECT `+restPointColumns+` FROM rest_points
		WHERE ts >= ? ORDER BY ts DESC LIMIT ?`, scanRestPoint, since, limit)
}

// CCCTSince 返回 ts >= since 的最近 limit 条 CCCT 记录（新→旧）。
func (s *Store) CCCTSince(since int64, limit int) ([]CcctRow, error) {
	return queryAll(s.db, `SELECT `+ccctColumns+` FROM ccct
		WHERE ts >= ? ORDER BY ts DESC LIMIT ?`, scanCCCT, since, limit)
}

// ICAPeaksSince 返回 session_end_ts >= since 的最近 limit 条 ICA 主峰（新→旧）。
func (s *Store) ICAPeaksSince(since int64, limit int) ([]ICAPeakRow, error) {
	return queryAll(s.db, `SELECT `+icaPeakColumns+` FROM ica_peaks
		WHERE session_end_ts >= ? ORDER BY session_end_ts DESC LIMIT ?`, scanICAPeak, since, limit)
}

// EstimatesSince 返回 ts >= since 的最近 limit 条容量估算（新→旧）。
func (s *Store) EstimatesSince(since int64, limit int) ([]TsVal, error) {
	return queryAll(s.db, `SELECT `+estimateColumns+` FROM estimates
		WHERE ts >= ? ORDER BY ts DESC LIMIT ?`, scanTsVal, since, limit)
}

// CountSamplesSince 统计 ts >= since 的采样行数。
func (s *Store) CountSamplesSince(since int64) (int64, error) {
	var n int64
	err := s.db.QueryRow(`SELECT COUNT(*) FROM samples WHERE ts >= ?`, since).Scan(&n)
	return n, err
}

// PruneBefore 删除各表早于 cutoffTs 的行，实现 90 天明细保留窗口。
// daily（长期容量档案）不在清理范围内：它按天汇总且体量恒定，是 90 天以外
// 容量的唯一来源。九条 DELETE 放在同一事务里：中途失败不会留下只清了一部分
// 表的半清理窗口。
func (s *Store) PruneBefore(cutoffTs int64) error {
	return s.withTx(func(tx *sql.Tx) error {
		for _, table := range []struct {
			name  string
			tsCol string
		}{
			{"sessions", "end_ts"},
			{"estimates", "ts"},
			{"resistance", "ts"},
			{"rest_points", "ts"},
			{"events", "ts"},
			{"samples", "ts"},
			{"ccct", "ts"},
			{"ica_peaks", "session_end_ts"},
			{"discharge", "end_ts"},
		} {
			if _, err := tx.Exec("DELETE FROM "+table.name+" WHERE "+table.tsCol+" < ?", cutoffTs); err != nil {
				return err
			}
		}
		return nil
	})
}
