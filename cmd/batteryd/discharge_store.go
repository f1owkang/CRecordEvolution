package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
)

func (s *Store) insertDischargeSample(gen int64, sample SampleRow) error {
	return s.withBatteryProfile(gen, func(tx batteryProfileTx) error {
		return insertSampleRow(tx, sample)
	})
}

func writeDischargeState(tx batteryProfileTx, gen int64, dis disState) error {
	for _, pair := range []struct {
		key   string
		value int64
	}{
		{kvDisActive, dis.active},
		{kvDisBatteryGen, gen},
		{kvDisStartTs, dis.startTs},
		{kvDisStartCap, dis.startCap},
		{kvDisAcc, dis.accUAh},
		{kvDisLastCounterUAh, dis.lastCounterUAh},
		{kvDisLastCounterTs, dis.lastCounterTs},
	} {
		if err := tx.KVSet(pair.key, strconv.FormatInt(pair.value, 10)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) saveDischargeState(gen int64, dis disState) error {
	return s.withBatteryProfile(gen, func(tx batteryProfileTx) error {
		return writeDischargeState(tx, gen, dis)
	})
}

func (s *Store) savePendingDischarge(pending *pendingDischarge) error {
	data, err := json.Marshal(pending)
	if err != nil {
		return err
	}
	return s.withBatteryProfile(pending.BatteryGen, func(tx batteryProfileTx) error {
		return tx.KVSet(kvDisPending, string(data))
	})
}

func readPendingDischarge(tx batteryProfileTx) (*pendingDischarge, error) {
	var data string
	err := tx.QueryRow(`SELECT v FROM kv WHERE k = ?`, kvDisPending).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var pending pendingDischarge
	if err := json.Unmarshal([]byte(data), &pending); err != nil {
		return nil, fmt.Errorf("解析待结算放电记录：%w", err)
	}
	return &pending, nil
}

func (s *Store) loadDischargeState(gen int64) (disState, error) {
	var dis disState
	err := s.withBatteryProfile(gen, func(tx batteryProfileTx) error {
		pending, err := readPendingDischarge(tx)
		if err != nil {
			return err
		}
		if pending != nil && pending.BatteryGen == gen {
			row := pending.Row
			dis = disState{
				active: 1, startTs: row.TS - row.Secs, startCap: row.StartCap, accUAh: row.UAh,
				pending: pending, pendingSaved: true,
			}
			return nil
		}
		active, _, err := txKVInt(tx.Tx, kvDisActive)
		if err != nil || active != 1 {
			return err
		}
		owner, tagged, err := txKVInt(tx.Tx, kvDisBatteryGen)
		if err != nil || (tagged && owner != gen) {
			return err
		}
		startTs, _, err := txKVInt(tx.Tx, kvDisStartTs)
		if err != nil {
			return err
		}
		if !tagged && gen != 0 {
			// 旧版未写档案号，以活动放电的起点与换档时间判断归属。
			profileTs, _, err := txKVInt(tx.Tx, kvBatteryGenTs)
			if err != nil || profileTs <= 0 || startTs < profileTs {
				return err
			}
		}
		dis.active, dis.startTs = active, startTs
		for _, field := range []struct {
			key string
			dst *int64
		}{
			{kvDisStartCap, &dis.startCap},
			{kvDisAcc, &dis.accUAh},
			{kvDisLastCounterUAh, &dis.lastCounterUAh},
			{kvDisLastCounterTs, &dis.lastCounterTs},
		} {
			val, _, err := txKVInt(tx.Tx, field.key)
			if err != nil {
				return err
			}
			*field.dst = val
		}
		return nil
	})
	return dis, err
}

// commitDischarge 消费已经落库的待结算记录。历史、校准以及活动状态和待结算
// 记录的清理共享事务。重试时若待结算记录已经被消费，无需再写历史或校准。
func (s *Store) commitDischarge(gen int64, settle func(batteryProfileTx, pendingDischarge) error) error {
	return s.withBatteryProfile(gen, func(tx batteryProfileTx) error {
		pending, err := readPendingDischarge(tx)
		if err != nil || pending == nil {
			return err
		}
		if pending.BatteryGen != gen {
			return errBatteryProfileChanged
		}
		if err := settle(tx, *pending); err != nil {
			return err
		}
		if err := writeDischargeState(tx, gen, disState{}); err != nil {
			return err
		}
		_, err = tx.Exec(`DELETE FROM kv WHERE k = ?`, kvDisPending)
		return err
	})
}

// calibrateDischarge 仅以通过掉幅、起点及设计容量窗口门控的电量计差分校准 EMA。
// 返回供提交后打印的日志，空字符串表示未采信。
func calibrateDischarge(tx batteryProfileTx, row DischargeRow, designUAh int64) (string, error) {
	if row.Implied == nil || row.StartCap > disCalMaxStart || row.StartCap-row.EndCap < disCalMinCap {
		return "", nil
	}
	implied := *row.Implied
	if !capacityInWindow(implied, designUAh) {
		return "", tx.InsertEvent("dis_cal_skip", fmt.Sprintf("implied=%d 超出设计容量窗口", implied))
	}
	ema, _, err := txKVInt(tx.Tx, kvKeyEmaUAh)
	if err != nil || ema <= 0 {
		return "", err
	}
	blended := emaBlend(ema, implied, 0)
	if err := saveCalibratedEstimate(tx, ema, blended, row.TS, estimateDischarge); err != nil {
		return "", err
	}
	for _, pair := range []struct {
		key   string
		value int64
	}{
		{kvDisImpliedUAh, implied},
		{kvDisImpliedTs, row.TS},
	} {
		if err := tx.KVSet(pair.key, strconv.FormatInt(pair.value, 10)); err != nil {
			return "", err
		}
	}
	if err := tx.InsertEvent("dis_cal", fmt.Sprintf("implied=%d ema=%d→%d", implied, ema, blended)); err != nil {
		return "", err
	}
	return fmt.Sprintf("[校准] 放电差分(%d→%d%%) 隐含=%dmAh，按1/10权重并入（%d→%d）",
		row.StartCap, row.EndCap, implied/1000, ema/1000, blended/1000), nil
}
