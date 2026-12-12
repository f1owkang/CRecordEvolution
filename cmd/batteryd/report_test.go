package main

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestOverviewEvidenceTrendAndCountsShareSnapshot(t *testing.T) {
	st := openTestStore(t, filepath.Join(t.TempDir(), "battery.db"))
	t.Cleanup(func() { _ = st.Close() })
	now := time.Unix(1_800_000_000, 0).UTC()
	a := &app{st: st, fs: newTestSysFS(t), designUAh: 5_000_000}
	design := Design{HasDesign: true, DesignMah: 5000}
	writeSession := func(uid string, end, value, count int64) error {
		return st.withChargeSettlement(0, uid, func(tx *chargeSettlement) error {
			if err := tx.KVSet(kvKeyEmaUAh, strconv.FormatInt(value, 10)); err != nil {
				return err
			}
			if err := tx.KVSet(kvKeySamples, strconv.FormatInt(count, 10)); err != nil {
				return err
			}
			if err := tx.insertSession(Session{StartTs: end - 60, EndTs: end, Valid: true}); err != nil {
				return err
			}
			return tx.insertEstimate(end, value, estimateIntegral)
		})
	}
	oldEnd := now.Unix() - 3600
	if err := writeSession("first", oldEnd, 4_500_000, 1); err != nil {
		t.Fatal(err)
	}
	if err := st.withTx(func(tx *sql.Tx) error {
		data, err := a.readStatsSnapshot(tx, design, 5_000_000, now.Unix())
		if err != nil {
			return err
		}
		if err := writeSession("second", now.Unix(), 4_600_000, 2); err != nil {
			return err
		}
		rows, err := readOverviewRows(storeReader{tx})
		if err != nil {
			return err
		}
		if data.snap.EstUpdated != oldEnd || len(data.recent) != 1 || data.recent[0].TS != oldEnd ||
			rows.sessionsN != 1 || len(rows.sessions) != 1 || rows.sessions[0].EndTs != oldEnd {
			t.Fatalf("概览读到了不同提交的证据、趋势或会话：%+v，%+v", data, rows)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := a.renderOverviewJSON(now)
	if err != nil {
		t.Fatal(err)
	}
	var doc jsonDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.EstMah == nil || *doc.EstMah != 4600 || doc.Evidence == nil || doc.Evidence.UpdatedAt == nil ||
		*doc.Evidence.UpdatedAt != now.Unix() || doc.SessionsN != 2 || len(doc.Sessions) != 2 || len(doc.Recent) != 2 {
		t.Fatalf("下一次概览请求应包含结算的全部结果：%s", raw)
	}
}
