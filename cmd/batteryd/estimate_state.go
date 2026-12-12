package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
)

const kvEstimateProvenance = "estimate_provenance"

type estimateOrigin string

const (
	estimateCounter   estimateOrigin = "counter"
	estimateIntegral  estimateOrigin = "integral"
	estimateMid       estimateOrigin = "mid"
	estimateDischarge estimateOrigin = "discharge"
)

type estimateProvenance struct {
	ValueUAh     int64          `json:"value_uah"`
	UpdatedAt    int64          `json:"updated_at"`
	UpdateSource estimateOrigin `json:"update_source"`
	ChargeAt     int64          `json:"charge_at,omitempty"`
	ChargeSource estimateOrigin `json:"charge_source,omitempty"`
}

func sessionEstimateOrigin(counterUAh int64) estimateOrigin {
	if counterUAh > 0 {
		return estimateCounter
	}
	return estimateIntegral
}

func loadEstimateProvenance(tx *sql.Tx, valueUAh, since int64) (estimateProvenance, error) {
	var raw string
	var p estimateProvenance
	err := tx.QueryRow(`SELECT v FROM kv WHERE k = ?`, kvEstimateProvenance).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return p, err
	}
	if err == nil {
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			return estimateProvenance{}, fmt.Errorf("解析容量估算来源：%w", err)
		}
		if p.ValueUAh == valueUAh && p.UpdatedAt > since {
			return p, nil
		}
	}
	return legacyEstimateProvenance(tx, valueUAh, since)
}

func legacyEstimateProvenance(tx *sql.Tx, valueUAh, since int64) (estimateProvenance, error) {
	p := estimateProvenance{ValueUAh: valueUAh}
	if err := tx.QueryRow(`SELECT MAX(
		COALESCE((SELECT MAX(ts) FROM estimates WHERE ts > ?), 0),
		COALESCE((SELECT MAX(ts) FROM daily WHERE ts > ?), 0)
	)`, since, since).Scan(&p.ChargeAt); err != nil {
		return p, err
	}
	p.UpdatedAt = p.ChargeAt
	var counterUAh int64
	err := tx.QueryRow(`SELECT cc FROM sessions WHERE valid = 1 AND start_ts > ? AND end_ts <= ?
		ORDER BY end_ts DESC, id DESC LIMIT 1`, since, p.ChargeAt).Scan(&counterUAh)
	if err == nil {
		p.ChargeSource = sessionEstimateOrigin(counterUAh)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return p, err
	}
	return p, nil
}

func saveEstimateProvenance(tx batteryProfileTx, p estimateProvenance) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return tx.KVSet(kvEstimateProvenance, string(raw))
}

func saveCalibratedEstimate(tx batteryProfileTx, previous, value, at int64, origin estimateOrigin) error {
	since, err := readNonnegativeKVInt(tx, kvBatteryGenTs)
	if err != nil {
		return err
	}
	p, err := loadEstimateProvenance(tx.Tx, previous, since)
	if err != nil {
		return err
	}
	p.ValueUAh, p.UpdatedAt, p.UpdateSource = value, at, origin
	if err := tx.KVSet(kvKeyEmaUAh, strconv.FormatInt(value, 10)); err != nil {
		return err
	}
	return saveEstimateProvenance(tx, p)
}
