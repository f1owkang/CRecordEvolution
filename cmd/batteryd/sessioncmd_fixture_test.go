package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

// The fixture consumed by WebUI tests is stdout from the real session command.
// Regenerate it with CRE_UPDATE_SESSION_FIXTURE=1 go test ./cmd/batteryd -run '^TestSessionCurveFixture$'.
func TestSessionCurveFixture(t *testing.T) {
	const start = int64(1_800_000_000)
	const end = start + 205
	modDir := t.TempDir()
	dataDir := filepath.Join(modDir, "data")
	if err := os.Mkdir(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dataDir, "battery.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE samples (ts INTEGER PRIMARY KEY, ua INTEGER NOT NULL, uv INTEGER NOT NULL, cap INTEGER NOT NULL);
		INSERT INTO samples(ts, ua, uv, cap) VALUES(?, 0, 4000000, 44)`, start+45)
	closeErr := db.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("create legacy sample schema: exec=%v close=%v", err, closeErr)
	}

	st := openTestStore(t, dbPath)
	if _, err := st.InsertSession(Session{StartTs: start, EndTs: end, StartCap: 40, EndCap: 52, Valid: true}); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct{ offset, ua, cap, flags int64 }{
		{0, 2_000_000, 40, 0},
		{15, 0, 41, sampleFlagCurrentZero},
		{30, 0, 42, sampleFlagCurrentMissing},
		{60, 1_500_000, 46, 0},
		{75, 1_700_000, 47, 0},
		{175, 1_300_000, 50, 0},
		{190, 900_000, 51, 0},
		{205, 0, 52, sampleFlagCurrentZero},
	} {
		if err := st.InsertSampleFull(SampleRow{
			TS: start + row.offset, UA: row.ua, UV: 4_000_000, Cap: row.cap, Flags: row.flags, TempC: 25, Screen: screenOn,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	// Repeated opens exercise the old-column migrations and prove measured zero
	// flags survive upgrades without having to guess or rewrite legacy zeros.
	reopened := openTestStore(t, dbPath)
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenStoreReadOnly(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	doc, err := buildSessionDetail(ro, end, "charge")
	if err != nil {
		t.Fatal(err)
	}
	actual, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}

	fixturePath := filepath.Join("..", "..", "webui", "src", "history", "fixtures", "session-current.json")
	if os.Getenv("CRE_UPDATE_SESSION_FIXTURE") == "1" {
		binDir := filepath.Join(modDir, "bin")
		if err := os.Mkdir(binDir, 0o755); err != nil {
			t.Fatal(err)
		}
		bin := filepath.Join(binDir, "batteryd")
		if runtime.GOOS == "windows" {
			bin += ".exe"
		}
		if output, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
			t.Fatalf("build batteryd: %v\n%s", err, output)
		}
		stdout, err := exec.Command(bin, "session", strconv.FormatInt(end, 10), "charge").Output()
		if err != nil {
			t.Fatalf("run batteryd session: %v", err)
		}
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, bytes.TrimSpace(stdout), "", "  "); err != nil {
			t.Fatal(err)
		}
		pretty.WriteByte('\n')
		if err := os.MkdirAll(filepath.Dir(fixturePath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fixturePath, pretty.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fixture, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatal(err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, fixture); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(actual, compact.Bytes()) {
		t.Fatalf("session command fixture drifted. Got:\n%s\nWant:\n%s", actual, compact.Bytes())
	}
}
