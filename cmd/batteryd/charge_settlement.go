package main

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"
)

var errSettlementCommitted = errors.New("会话已结算")

type chargeSettlement struct {
	tx       batteryProfileTx
	stateErr error
	backfill *settleBackfill
}

func (s *Store) withChargeSettlement(gen int64, uid string, fn func(*chargeSettlement) error) error {
	alreadyCommitted := false
	err := s.withBatteryProfile(gen, func(tx batteryProfileTx) error {
		var one int
		switch err := tx.QueryRow(`SELECT 1 FROM settled_sessions WHERE uid = ?`, uid).Scan(&one); {
		case err == nil:
			alreadyCommitted = true
			return clearChargeSession(tx, uid)
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}

		settlement := &chargeSettlement{tx: tx}
		if err := fn(settlement); err != nil {
			return err
		}
		if settlement.stateErr != nil {
			return settlement.stateErr
		}
		if settlement.backfill != nil {
			if err := commitBackfill(tx.Tx, settlement.backfill); err != nil {
				return err
			}
		}
		if err := clearChargeSession(tx, uid); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO settled_sessions(uid, ts) VALUES(?, ?)`, uid, time.Now().Unix())
		return err
	})
	if err == nil && alreadyCommitted {
		return errSettlementCommitted
	}
	return err
}

func clearChargeSession(tx batteryProfileTx, uid string) error {
	_, err := tx.Exec(`UPDATE kv SET v = '0' WHERE k IN (?, ?)
		AND EXISTS (SELECT 1 FROM kv WHERE k = ? AND v = ?)`,
		kvSessActive, kvSessEndTs, kvSessUid, uid)
	return err
}

func (s *chargeSettlement) KVGet(key string) (string, bool) {
	var value string
	err := s.tx.QueryRow(`SELECT v FROM kv WHERE k = ?`, key).Scan(&value)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		s.recordStateError(fmt.Errorf("读取结算状态 %s：%w", key, err))
	}
	return value, err == nil
}

func (s *chargeSettlement) KVSet(key, value string) error {
	return s.recordStateError(s.tx.KVSet(key, value))
}

func (s *chargeSettlement) InsertEvent(kind, detail string) error {
	return s.recordStateError(s.tx.InsertEvent(kind, detail))
}

func (s *chargeSettlement) recordStateError(err error) error {
	if s.stateErr == nil && err != nil {
		s.stateErr = err
	}
	return err
}

func (s *chargeSettlement) insertSession(row Session) error {
	_, err := insertSession(s.tx, row)
	return err
}

func (s *chargeSettlement) insertEstimate(ts, uah int64, origin estimateOrigin) error {
	if err := insertEstimateTx(s.tx.Tx, ts, uah); err != nil {
		return err
	}
	return saveEstimateProvenance(s.tx, estimateProvenance{
		ValueUAh: uah, UpdatedAt: ts, UpdateSource: origin, ChargeAt: ts, ChargeSource: origin,
	})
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
