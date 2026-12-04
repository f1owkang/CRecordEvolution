package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// 真机回放：将 CRE_ESTIMATOR_REPLAY 指向清单 JSON，然后运行
//
//	go test ./cmd/batteryd -run '^TestReplayEstimatorComparison$' -v
//
// 清单例（相对路径以清单所在目录为准）：
//
//	{
//	  "train": [{"device_id":"A", "db":"a/battery.db", "design_uah":5000000, "report_cells":1}],
//	  "test": [{"device_id":"B", "db":"b/battery.db", "design_uah":5000000, "report_cells":1}],
//	  "references": "measured-capacity.json"
//	}
//
// 外部实测容量 JSON 单独提供，数组元素例：
//
//	{"device_id":"B", "end_ts":1800003600, "capacity_uah":4750000, "source":"实验台恒流放电与独立电量积分，记录编号 B-01"}
//
// 每台物理设备使用同一稳定脱敏 ID，只列一次。end_ts 是参考适用的会话结束
// Unix 秒；只填写可明确配对的参考，不从相邻点插值。容量口径须与估算一致。
// 不使用设计容量、内核 full、counter 隐含容量或同源会话积分作为参考。
// references 可省略；没有外部参考时只报告稳定性/可用性。CRE_REPLAY_DB 仍
// 可单库运行该模式，此时设计容量未知并使用单芯电压口径。数据库快照包括 WAL。
// sessions 表缺当时的采样覆盖、电流离散度和全量刻度信息，无法重建完整产线输入；
// 清单可用 calibrated=true 声明已确认整段历史的积分单位，默认未知。
// 换电池的设备可指定 after_ts，只回放该时刻以后开账的会话。
func TestReplayEstimatorComparison(t *testing.T) {
	manifestPath := os.Getenv("CRE_ESTIMATOR_REPLAY")
	singleDB := os.Getenv("CRE_REPLAY_DB")
	if manifestPath == "" && singleDB == "" {
		t.Skip("未设置 CRE_ESTIMATOR_REPLAY 或 CRE_REPLAY_DB")
	}
	var train, test []replayDevice
	if manifestPath != "" {
		var err error
		train, test, err = loadReplayManifest(t.TempDir(), manifestPath)
		if err != nil {
			t.Fatal(err)
		}
	} else {
		if _, err := os.Stat(singleDB); os.IsNotExist(err) {
			t.Skipf("未找到 CRE_REPLAY_DB：%v", err)
		}
		d, err := loadReplayDevice(t.TempDir(), replayDeviceFile{ID: "单设备回放", DB: singleDB, ReportCells: 1})
		if err != nil {
			t.Fatal(err)
		}
		test = []replayDevice{d}
	}
	results, noise, err := compareReplay(train, test)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("设备隔离：训练 %d 台、测试 %d 台；Kalman 过程噪声 %.2f%%/会话；收敛需连续 %d 笔共同计分点误差 ≤%d%%",
		len(train), len(test), noise*100, replayConvergencePoints, replayConvergenceErrorPct)
	for i, scores := range results {
		t.Log("\n" + formatReplayScores(scores))
		coldStart, err := scoreReplay(test[i], []replayEstimator{
			{"first-anchor", NewStable(newMemKV())},
			{"weighted-median", &coldStartMedian{stable: NewStable(newMemKV())}},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Log("\n冷启动对照\n" + formatReplayScores(coldStart))
	}
}

func TestEstimatorReplayManifest(t *testing.T) {
	dir := t.TempDir()
	writeJSON := func(name string, doc any) string {
		t.Helper()
		path := filepath.Join(dir, name)
		data, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	dbName := "device.db"
	st := openTestStore(t, filepath.Join(dir, dbName))
	defer st.Close() // 保持连接打开，让回放快照读取已提交的 WAL。
	for _, row := range []Session{
		{StartTs: 21, EndTs: 30, StartCap: 98, EndCap: 100, InvalidReason: "delta_lt_20"},
		{StartTs: 25, EndTs: 40, StartCap: 40, EndCap: 100, CounterUAh: 3_000_000, Valid: true},
		{StartTs: 11, EndTs: 20, StartCap: 40, EndCap: 100, CounterUAh: 2_700_000, Valid: true},
	} {
		if _, err := st.InsertSession(row); err != nil {
			t.Fatal(err)
		}
	}
	writeJSON("reference.json", []replayCapacityReference{
		{DeviceID: "phone", EndTs: 20, CapacityUAh: 4_200_000, Source: "独立合成标签 01"},
		{DeviceID: "phone", EndTs: 30, CapacityUAh: 4_200_000, Source: "独立合成标签 02"},
	})
	manifest := replayManifest{
		Test:       []replayDeviceFile{{ID: "phone", DB: dbName, DesignUAh: 5_500_000, ReportCells: 1}},
		References: "reference.json",
	}
	path := writeJSON("manifest.json", manifest)
	train, test, err := loadReplayManifest(t.TempDir(), path)
	if err != nil {
		t.Fatal(err)
	}
	if rows := test[0].Sessions; len(rows) != 3 || rows[0].EndTs != 20 || rows[1].EndTs != 30 || rows[1].Valid {
		t.Fatalf("会话需按结束时间正序保留旧拒绝记录：%+v", rows)
	}
	scores, _, err := compareReplay(train, test)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range scores[0].Algorithms {
		if scores[0].Common != 2 || s.MAEUAh != 300_000 || s.Rejections != 1 || s.Available != 3 {
			t.Fatalf("外部标签或拒收后的显示值错误：%+v", scores[0])
		}
	}

	manifest.Train = []replayDeviceFile{{ID: "alias", DB: dbName, ReportCells: 1}}
	_, _, err = loadReplayManifest(t.TempDir(), writeJSON("manifest.json", manifest))
	if err == nil || !strings.Contains(err.Error(), "同一个数据库文件") {
		t.Fatalf("应拒绝重复数据库：%v", err)
	}
}

type replayManifest struct {
	Train      []replayDeviceFile `json:"train"`
	Test       []replayDeviceFile `json:"test"`
	References string             `json:"references"`
}

type replayDeviceFile struct {
	ID          string `json:"device_id"`
	DB          string `json:"db"`
	DesignUAh   int64  `json:"design_uah"`
	ReportCells int    `json:"report_cells"`
	Calibrated  bool   `json:"calibrated"`
	AfterTs     int64  `json:"after_ts"` // 可选：仅回放此时刻以后开账的会话（例如换电池后）
}

type replayCapacityReference struct {
	DeviceID    string `json:"device_id"`
	EndTs       int64  `json:"end_ts"`
	CapacityUAh int64  `json:"capacity_uah"`
	Source      string `json:"source"`
}

func loadReplayManifest(tmp, path string) (train, test []replayDevice, err error) {
	var m replayManifest
	if err := readReplayJSON(path, &m); err != nil {
		return nil, nil, err
	}
	refs, err := loadReplayReferences(filepath.Dir(path), m.References)
	if err != nil {
		return nil, nil, err
	}
	seenDB := make(map[string]os.FileInfo)
	result := [2][]replayDevice{}
	for i, cohort := range [][]replayDeviceFile{m.Train, m.Test} {
		for _, f := range cohort {
			f.ID = strings.TrimSpace(f.ID)
			if _, exists := seenDB[f.ID]; exists || f.ID == "" {
				return nil, nil, fmt.Errorf("设备 ID 为空或重复 %q，训练与测试必须按设备隔离", f.ID)
			}
			if f.DB == "" || f.DesignUAh < 0 || f.DesignUAh > 30_000_000 || f.AfterTs < 0 || (f.ReportCells != 1 && f.ReportCells != 2) {
				return nil, nil, fmt.Errorf("设备 %q 的 db、design_uah、after_ts 或 report_cells 无效", f.ID)
			}
			f.DB = replayInputPath(filepath.Dir(path), f.DB)
			info, err := os.Stat(f.DB)
			if err != nil {
				return nil, nil, fmt.Errorf("设备 %q 数据库：%w", f.ID, err)
			}
			for id, prior := range seenDB {
				if os.SameFile(info, prior) {
					return nil, nil, fmt.Errorf("设备 %q 与 %q 引用了同一个数据库文件", f.ID, id)
				}
			}
			seenDB[f.ID] = info
			d, err := loadReplayDevice(tmp, f)
			if err != nil {
				return nil, nil, err
			}
			d.Reference = refs[f.ID]
			delete(refs, f.ID)
			result[i] = append(result[i], d)
		}
	}
	if len(refs) != 0 {
		return nil, nil, fmt.Errorf("外部参考含 %d 台未列入清单的设备", len(refs))
	}
	return result[0], result[1], nil
}

func loadReplayReferences(dir, path string) (map[string]map[int64]int64, error) {
	if path == "" {
		return nil, nil
	}
	var rows []replayCapacityReference
	if err := readReplayJSON(replayInputPath(dir, path), &rows); err != nil {
		return nil, err
	}
	refs := make(map[string]map[int64]int64)
	for _, ref := range rows {
		id := strings.TrimSpace(ref.DeviceID)
		if id == "" || ref.EndTs <= 0 || ref.CapacityUAh <= 0 || strings.TrimSpace(ref.Source) == "" {
			return nil, fmt.Errorf("外部参考须包含合法的设备、结束时间、实测容量和来源（%q / %d）", id, ref.EndTs)
		}
		if refs[id] == nil {
			refs[id] = make(map[int64]int64)
		}
		if _, exists := refs[id][ref.EndTs]; exists {
			return nil, fmt.Errorf("外部参考重复标注设备 %q 的时间戳 %d", id, ref.EndTs)
		}
		refs[id][ref.EndTs] = ref.CapacityUAh
	}
	return refs, nil
}

func replayInputPath(dir, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(dir, path)
}

func readReplayJSON(path string, dst any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("读取回放 JSON %s：%w", path, err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("回放 JSON %s 含额外数据", path)
	}
	return nil
}

func loadReplayDevice(tmp string, f replayDeviceFile) (replayDevice, error) {
	dir, err := os.MkdirTemp(tmp, "device-")
	if err != nil {
		return replayDevice{}, err
	}
	defer os.RemoveAll(dir)
	dst := filepath.Join(dir, "battery.db")
	// 通过 SQLite 快照保留已提交的 WAL，再在临时副本迁移历史 schema。
	if _, err := backupDatabase(f.DB, dst); err != nil {
		return replayDevice{}, fmt.Errorf("设备 %q 的 SQLite 快照：%w", f.ID, err)
	}
	st, err := OpenStore(dst)
	if err != nil {
		return replayDevice{}, fmt.Errorf("打开设备 %q 的回放库：%w", f.ID, err)
	}
	defer st.Close()
	rows, err := st.SessionsSince(f.AfterTs)
	if err != nil {
		return replayDevice{}, fmt.Errorf("读取设备 %q 的回放会话：%w", f.ID, err)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].EndTs < rows[j].EndTs })
	d := replayDevice{ID: f.ID, ReportCells: f.ReportCells}
	for _, s := range rows {
		if f.AfterTs > 0 && s.StartTs <= f.AfterTs {
			continue
		}
		// valid 是生产估算器的旧裁决。回放所有会话，由候选算法重新裁决。
		d.Sessions = append(d.Sessions, SettledSession{
			Session: s, AccUAs: s.AccUAs, CounterUAh: s.CounterUAh, DesignUAh: f.DesignUAh,
			CounterKnown: s.CounterUAh > 0, Calibrated: f.Calibrated,
		})
	}
	return d, nil
}
