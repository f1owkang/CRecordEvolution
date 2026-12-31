// 电池生命周期隔离：更换电池后，旧电池的 EMA/RLS 参数、内阻
// 基准与衰减趋势不应继续影响新电池。
//
// 做法：换电池时只清「学习状态」，历史会话/估算/放电行原样保留：
//   - 清 EMA 基线、有效样本数、RLS θ/P、比值直方图、σ、中段/放电隐含容量、
//     互检结论、ICA 基准与设计容量锁；
//   - 重置 charged_ua_total（循环当量从 0 重新累计，旧值写进事件备查）；
//   - 记录 kv battery_gen / battery_gen_ts（本次档案起点）；
//   - 当前估算趋势与内阻显示只取 gen 起点之后的数据（store 的 *Since 查询），
//     历史页仍展示全部记录。
//
// 电流刻度 cur_scale 属于设备单位口径（不是电池属性），必须保留，否则换电池
// 后前几个会话又要重新学一遍电流单位。
package main

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	// kvBatteryGen 电池档案序号（从 1 开始；0/缺失表示从未重置过）。
	kvBatteryGen = "battery_gen"
	// kvBatteryGenTs 当前电池档案的起始时刻（Unix 秒）：趋势/内阻查询只取
	// 该时刻之后的数据，避免旧电池的衰减趋势污染新电池。
	kvBatteryGenTs = "battery_gen_ts"
	// batteryNewEvent 换电池事件类型（diag 白名单与排障用）。
	batteryNewEvent = "battery_new"
)

// errBatterySessionActive 表示正在充电会话中，拒绝切换电池档案——半场会话
// 跨电池结算会把两块电池的电量混进一条历史行。
var errBatterySessionActive = errors.New("正在充电会话中，请等会话结束（拔掉充电器）后再开启新电池档案")

// batteryResetKeys 是换电池时必须清掉的模型状态。cur_scale 不在表内（设备单位）。
var batteryResetKeys = []string{
	kvKeyEmaUAh, kvKeySamples, kvEstimateProvenance,
	kvKeyRlsTheta, kvKeyRlsPSym, kvKeyRatioHist, kvKeySFullHist,
	kvKeyRatioOutlierStreak, kvKeyEmaSigma,
	kvMidImpliedUAh, kvMidImpliedTs, kvMidCalTs,
	kvDisImpliedUAh, kvDisImpliedTs,
	kvQualityOK, kvICAPeakBase,
	designLockKV,
	kvChargedTotal,
	kvPeakChargeUV,
	// 进行中的放电累计基线（旧电池的 charge_counter 差分），不带到新档案。
	kvDisActive, kvDisStartTs, kvDisStartCap, kvDisAcc,
	kvDisLastCounterUAh, kvDisLastCounterTs, kvDisBatteryGen, kvDisPending,
}

var errBatteryProfileChanged = errors.New("写入所属电池档案已变更")

// batteryProfileTx 提供档案专属事务内的 KV 和事件读写。
type batteryProfileTx struct{ *sql.Tx }

func (tx batteryProfileTx) KVGet(key string) (string, bool) {
	var val string
	err := tx.QueryRow(`SELECT v FROM kv WHERE k = ?`, key).Scan(&val)
	return val, err == nil
}

func (tx batteryProfileTx) KVSet(key, val string) error {
	_, err := tx.Exec(`INSERT INTO kv(k, v) VALUES(?, ?)
		ON CONFLICT(k) DO UPDATE SET v = excluded.v`, key, val)
	return err
}

func (tx batteryProfileTx) InsertEvent(kind, detail string) error {
	return insertEventTx(tx.Tx, kind, detail)
}

func readBatteryGeneration(db rowExecutor) (int64, error) {
	return readNonnegativeKVInt(db, kvBatteryGen)
}

func readNonnegativeKVInt(db rowExecutor, key string) (int64, error) {
	var value int64
	err := db.QueryRow(`SELECT v FROM kv WHERE k = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("读取状态 %s：%w", key, err)
	}
	if value < 0 {
		return 0, fmt.Errorf("状态 %s 的值无效：%d", key, value)
	}
	return value, nil
}

func readChargeSessionActive(db rowExecutor) (bool, error) {
	active, err := readNonnegativeKVInt(db, kvSessActive)
	if err != nil {
		return false, err
	}
	if active > 1 {
		return false, fmt.Errorf("充电会话活动状态无效：%d", active)
	}
	return active == 1, nil
}

// withBatteryProfile 在同一 SQLite 事务里读档案号并落盘。若另一个连接在
// 读取档案号后抢先切换档案，SQLite 会拒绝旧快照升级为写事务。
func (s *Store) withBatteryProfile(gen int64, fn func(batteryProfileTx) error) error {
	return s.withTx(func(tx *sql.Tx) error {
		current, err := readBatteryGeneration(tx)
		if err != nil {
			return err
		}
		if current != gen {
			return errBatteryProfileChanged
		}
		return fn(batteryProfileTx{tx})
	})
}

// batteryGenStart 返回当前电池档案的起始时刻；0 表示从未重置（使用全部历史）。
func batteryGenStart(st KVStore) int64 {
	return kvInt(st, kvBatteryGenTs)
}

// NewBatteryProfile 开启一个新电池档案：清空学习状态并把档案序号 +1。
// 返回新档案序号。整个重置在同一个事务里完成，且拒绝在充电会话进行中执行。
// 旧会话/估算/放电行不删除（历史页仍可查看），只通过 gen 起点把它们挡在当前
// 估算趋势与内阻显示之外。
func (s *Store) NewBatteryProfile(now int64) (int64, error) {
	next := int64(0)
	err := s.withTx(func(tx *sql.Tx) error {
		if active, err := readChargeSessionActive(tx); err != nil {
			return err
		} else if active {
			return errBatterySessionActive
		}
		gen, err := readBatteryGeneration(tx)
		if err != nil {
			return err
		}
		oldTotal, _, err := txKVInt(tx, kvChargedTotal)
		if err != nil {
			return err
		}
		next = gen + 1
		for _, key := range batteryResetKeys {
			if _, err := tx.Exec(`DELETE FROM kv WHERE k = ?`, key); err != nil {
				return err
			}
		}
		for _, pair := range [][2]string{
			{kvBatteryGen, strconv.FormatInt(next, 10)},
			{kvBatteryGenTs, strconv.FormatInt(now, 10)},
		} {
			if _, err := tx.Exec(`INSERT INTO kv(k, v) VALUES(?, ?)
				ON CONFLICT(k) DO UPDATE SET v = excluded.v`, pair[0], pair[1]); err != nil {
				return err
			}
		}
		detail := fmt.Sprintf("换电池：档案 #%d→#%d，清空 EMA/RLS/内阻/趋势基线并重置循环当量（旧累计充入 %dµA·s）",
			gen, next, oldTotal)
		if _, err := tx.Exec(`INSERT INTO events(ts, kind, detail) VALUES(?, ?, ?)`,
			now, batteryNewEvent, detail); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return next, nil
}

// runBattery 实现 `batteryd battery [status|new --yes]`。status 展示当前档案
// 与学习进度；new --yes 执行重置（显式确认，避免误清学习状态）。
func runBattery(args []string) error {
	action, perr := parseBatteryAction(args)
	if perr != nil {
		return perr
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("定位可执行文件失败：%w", err)
	}
	dataDir := filepath.Join(deriveModdir(exe), "data")
	st, err := OpenStore(filepath.Join(dataDir, "battery.db"))
	if err != nil {
		return fmt.Errorf("打开数据库失败：%w", err)
	}
	defer st.Close()

	switch action {
	case "status":
		gen := kvInt(st, kvBatteryGen)
		if gen <= 0 {
			fmt.Println("当前电池档案：#1（从未重置，包含全部历史）")
		} else {
			fmt.Printf("当前电池档案：#%d（自 %s 起）\n", gen,
				time.Unix(batteryGenStart(st), 0).In(localNow().Location()).Format("2006-01-02 15:04"))
		}
		if ema, samples, ok := estimateFromKV(st); ok {
			fmt.Printf("当前估算：%d mAh（%d 次有效会话）\n", ema/1000, samples)
		} else {
			fmt.Println("当前估算：学习期（数据不足）")
		}
		fmt.Println("更换电池后运行 `batteryd battery new --yes` 重新建立学习档案；旧历史记录保留")
		return nil
	case "new":
		gen, err := st.NewBatteryProfile(time.Now().Unix())
		if err != nil {
			return err
		}
		fmt.Printf("已开启电池档案 #%d：EMA/RLS/内阻/趋势基线已清空，历史记录保留；下次充电开始重新学习\n", gen)
		return nil
	default:
		return fmt.Errorf("未知 battery 子命令 %q（status|new）", action)
	}
}

// estimateFromKV 读取已采信的容量基线；与 app.estimate 同口径，供 CLI 复用。
func estimateFromKV(st KVStore) (int64, int64, bool) {
	samples := kvInt(st, kvKeySamples)
	ema := kvInt(st, kvKeyEmaUAh)
	if samples <= 0 || ema <= 0 {
		return 0, 0, false
	}
	return ema, samples, true
}

// parseBatteryAction 校验 CLI 动作，保持错误信息可测试（不依赖 os.Executable）。
func parseBatteryAction(args []string) (string, error) {
	action := "status"
	if len(args) > 0 {
		action = args[0]
	}
	switch action {
	case "status":
		return action, nil
	case "new":
		if len(args) != 2 || args[1] != "--yes" {
			return "", fmt.Errorf("会清空当前学习状态（历史记录保留），确认请执行: batteryd battery new --yes")
		}
		return action, nil
	default:
		return "", fmt.Errorf("未知 battery 子命令 %q（status|new）", action)
	}
}

// formatBatteryGenLabel 渲染档案标签（CLI/诊断共用，空档案返回 #1）。
func formatBatteryGenLabel(gen int64) string {
	if gen <= 0 {
		return "#1"
	}
	return "#" + strconv.FormatInt(gen, 10)
}

// batteryProfileSummary 把档案状态拼成一行诊断文本（供 diag 使用，历史为空时
// 返回空串让调用方省略该行）。
func batteryProfileSummary(st KVStore, now int64) string {
	ts := batteryGenStart(st)
	if ts <= 0 {
		return ""
	}
	days := (now - ts) / 86400
	if days < 0 {
		days = 0
	}
	return fmt.Sprintf("%s since=%s(%dd)", formatBatteryGenLabel(kvInt(st, kvBatteryGen)),
		time.Unix(ts, 0).In(localNow().Location()).Format("2006-01-02"), days)
}

// trimBatteryNowText 供测试/CLI 断言使用：去掉可能影响输出的空白差异。
func trimBatteryNowText(s string) string {
	return strings.TrimSpace(s)
}
