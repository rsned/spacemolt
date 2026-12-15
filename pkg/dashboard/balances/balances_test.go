package balances

import (
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, q := range []string{
		`CREATE TABLE agents (player_id TEXT PRIMARY KEY, agent_id TEXT NOT NULL DEFAULT '', username TEXT NOT NULL DEFAULT '', first_seen TEXT NOT NULL DEFAULT '', last_seen TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE action_log_events (player_id TEXT, event_id TEXT, event_type TEXT, category TEXT, created_at TEXT, data_json TEXT)`,
		`INSERT INTO agents (player_id, agent_id) VALUES ('p1','trader-1'), ('p2','miningbot_0012')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	ev := func(player, at, date, bal string) {
		t.Helper()
		if _, err := db.Exec(`INSERT INTO action_log_events VALUES (?, ?, 'session.daily_balance', 'session', ?, ?)`,
			player, player+at, at, `{"balance":"`+bal+`","date":"`+date+`"}`); err != nil {
			t.Fatal(err)
		}
	}
	ev("p1", "2026-12-12T00:59:00Z", "2026-12-12", "1000")
	ev("p1", "2026-12-14T00:59:00Z", "2026-12-14", "700")
	ev("p1", "2026-12-14T03:00:00Z", "2026-12-14", "650") // later snapshot, same day: wins
	ev("p2", "2026-12-13T00:59:00Z", "2026-12-13", "50")
	ev("p3", "2026-12-14T00:59:00Z", "2026-12-14", "9") // not in agents
	ev("p1", "2026-11-01T00:59:00Z", "2026-11-01", "5") // outside the window
	if _, err := db.Exec(`INSERT INTO action_log_events VALUES ('p1','x','trading.gift_sent','trading','2026-12-13T01:00:00Z','{}')`); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestLoad(t *testing.T) {
	db := testDB(t)
	today := time.Date(2026, 12, 14, 20, 0, 0, 0, time.UTC)
	got, err := Load(t.Context(), db, today, 3, map[string]string{"trader-1": "haul"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"2026-12-12", "2026-12-13", "2026-12-14"}; !slices.Equal(got.Dates, want) {
		t.Fatalf("dates %v, want %v", got.Dates, want)
	}
	if len(got.Agents) != 3 {
		t.Fatalf("agents %+v, want 3", got.Agents)
	}
	by := map[string]Series{}
	for _, a := range got.Agents {
		by[a.Agent] = a
	}
	tr := by["trader-1"]
	if tr.Fleet != "haul" || !slices.Equal(vals(tr.Balances), []string{"1000", "-", "650"}) {
		t.Fatalf("trader-1 = %+v", tr)
	}
	if mb := by["miningbot_0012"]; mb.Fleet != "other" || !slices.Equal(vals(mb.Balances), []string{"-", "50", "-"}) {
		t.Fatalf("miningbot_0012 = %+v", mb)
	}
	if _, ok := by["p3"]; !ok {
		t.Fatalf("an unmapped player is shown by player id, got %v", by)
	}
}

func vals(b []*float64) []string {
	out := make([]string, len(b))
	for i, v := range b {
		out[i] = "-"
		if v != nil {
			out[i] = strconv.FormatFloat(*v, 'f', -1, 64)
		}
	}
	return out
}

func TestFleetsFromDir(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("haul-fleet.yaml", "workers:\n  - { agent_id: trader-1, role: hauler }\n")
	write("crft-mining-fleet.yaml", "workers:\n  - { agent_id: miningbot_0012, role: resident }\n")
	write("roles.yaml", "roles: {}\n")
	got := FleetsFromDir(dir)
	if got["trader-1"] != "haul" || got["miningbot_0012"] != "crft-mining" || len(got) != 2 {
		t.Fatalf("FleetsFromDir = %v", got)
	}
}
