package pnl

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/rsned/spacemolt/pkg/dashboard"
	"github.com/rsned/spacemolt/pkg/pnl"
)

const (
	facA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	facB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// fixedNow is a Monday: 2026-W53 is the current, unfinished week.
var fixedNow = time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

type fixture struct {
	dir, pnlDB, assetsDB, statements string
}

func sale(day, player, faction, fleet string, amount float64) pnl.Row {
	return pnl.Row{Day: day, PlayerID: player, AgentID: player, FactionID: faction, Fleet: fleet,
		Account: pnl.AccountWallet, Bucket: pnl.BucketSales, Counterparty: pnl.CounterpartyExternal,
		Amount: amount, Events: 1}
}

// newFixture writes a ledger with sales in 2026-W51 and 2026-W52 for factions
// A, B and the No faction group, and an assets db naming A and B.
func newFixture(t *testing.T, lastDay string) fixture {
	t.Helper()
	dir := t.TempDir()
	f := fixture{dir: dir, pnlDB: filepath.Join(dir, "pnl.db"), assetsDB: filepath.Join(dir, "assets.db"),
		statements: filepath.Join(dir, "statements")}
	ctx := context.Background()
	st, err := pnl.Open(f.pnlDB)
	if err != nil {
		t.Fatal(err)
	}
	days := map[string][]pnl.Row{
		"2026-12-14": {sale("2026-12-14", "p1", facA, "haul", 100)},
		"2026-12-22": {
			sale("2026-12-22", "p1", facA, "haul", 1000),
			sale("2026-12-22", "p2", facB, "mb", 500),
			sale("2026-12-22", "p3", "", "haul", 200),
		},
	}
	for day, rows := range days {
		if err = st.ReplaceDay(ctx, day, pnl.DayData{Rows: rows}); err != nil {
			t.Fatal(err)
		}
	}
	if err = st.SetState(ctx, pnl.State{LastDay: lastDay, RulesVersion: 3,
		FirstRun: time.Date(2026, 12, 28, 1, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatal(err)
	}
	if err = st.Close(); err != nil {
		t.Fatal(err)
	}

	adb, err := sql.Open("sqlite", f.assetsDB)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = adb.Close() }()
	if _, err = adb.Exec(`CREATE TABLE faction_profile (faction_id TEXT PRIMARY KEY, name TEXT NOT NULL DEFAULT '',
  tag TEXT NOT NULL DEFAULT '');
INSERT INTO faction_profile VALUES ('` + facA + `', 'Alpha Guild', 'AAA'), ('` + facB + `', 'Beta Corp', 'BB');`); err != nil {
		t.Fatal(err)
	}
	return f
}

func settingsNode(t *testing.T, kv map[string]any) yaml.Node {
	t.Helper()
	var n yaml.Node
	b, err := yaml.Marshal(kv)
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(b, &n); err != nil {
		t.Fatal(err)
	}
	return *n.Content[0]
}

func mount(t *testing.T, f fixture, now time.Time) *http.ServeMux {
	t.Helper()
	m := New().(*Module)
	m.now = func() time.Time { return now }
	mux := http.NewServeMux()
	cfg := dashboard.ModuleConfig{Base: "/pnl/", Settings: settingsNode(t, map[string]any{
		"pnl_db": f.pnlDB, "assets_db": f.assetsDB, "statements": f.statements,
		"market_db": filepath.Join(f.dir, "missing-market.db"), "kb_db": filepath.Join(f.dir, "missing-kb.db"),
	})}
	if err := m.Mount(context.Background(), mux, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	return mux
}

func get(t *testing.T, mux *http.ServeMux, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	return rec
}

func getJSON(t *testing.T, mux *http.ServeMux, path string, v any) {
	t.Helper()
	rec := get(t, mux, path)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
}

func TestModuleIdentity(t *testing.T) {
	m := New()
	if m.ID() != "pnl" || m.Title() != "P&L" || m.FullBleed() {
		t.Fatalf("identity: %s %s %v", m.ID(), m.Title(), m.FullBleed())
	}
	ds := m.(dashboard.DefaultSettingser).DefaultSettings()
	for k, want := range map[string]any{"pnl_db": "data/pnl.db", "assets_db": "data/assets.db",
		"market_db": "data/market.db", "kb_db": "data/spacemolt-knowledge.db",
		"statements": "data/pnl/statements", "cache": 300} {
		if ds[k] != want {
			t.Errorf("default %s = %v, want %v", k, ds[k], want)
		}
	}
}

func TestMetaListsWeeksAndFactions(t *testing.T) {
	mux := mount(t, newFixture(t, "2026-12-27"), fixedNow)
	var meta metaResponse
	getJSON(t, mux, "/api/meta", &meta)
	var ids []string
	for _, w := range meta.Weeks {
		ids = append(ids, w.ID)
	}
	if want := "2026-W53 2026-W52 2026-W51"; strings.Join(ids, " ") != want {
		t.Fatalf("weeks = %v, want %s", ids, want)
	}
	if w := meta.Weeks[0]; !w.Provisional || w.Frozen || w.From != "2026-12-28" || w.To != "2027-01-04" {
		t.Errorf("current week = %+v, want provisional", w)
	}
	if len(meta.Factions) != 4 {
		t.Fatalf("factions = %+v", meta.Factions)
	}
	if f := meta.Factions[0]; f.ID != "" || f.Tag != "All" {
		t.Errorf("first faction = %+v, want All", f)
	}
	if f := meta.Factions[1]; f.ID != facA || f.Tag != "AAA" || f.Name != "Alpha Guild" {
		t.Errorf("second faction = %+v, want AAA", f)
	}
	if f := meta.Factions[3]; f.ID != "none" || f.Tag != "No faction" {
		t.Errorf("last faction = %+v, want No faction", f)
	}
	if meta.LastDay != "2026-12-27" || meta.Stale || meta.RulesVersion != 3 {
		t.Errorf("meta = %+v", meta)
	}
}

type statementResponse struct {
	Statement pnl.Statement `json:"statement"`
	Previous  pnl.Statement `json:"previous"`
}

func TestStatementGlobalAndFaction(t *testing.T) {
	mux := mount(t, newFixture(t, "2026-12-27"), fixedNow)
	for _, c := range []struct {
		faction string
		revenue float64
		prev    float64
	}{{"", 1700, 100}, {facA, 1000, 100}, {facB, 500, 0}, {"none", 200, 0}} {
		var r statementResponse
		getJSON(t, mux, "/api/statement?week=2026-W52&faction="+c.faction, &r)
		if r.Statement.TotalRevenue != c.revenue || r.Previous.TotalRevenue != c.prev {
			t.Errorf("faction %q: revenue %v previous %v, want %v %v", c.faction,
				r.Statement.TotalRevenue, r.Previous.TotalRevenue, c.revenue, c.prev)
		}
		if r.Statement.WeekID != "2026-W52" || r.Previous.WeekID != "2026-W51" {
			t.Errorf("faction %q: weeks %s %s", c.faction, r.Statement.WeekID, r.Previous.WeekID)
		}
		if !r.Statement.Provisional {
			t.Errorf("faction %q: a week built from the ledger must be provisional", c.faction)
		}
		if !slicesContain(r.Statement.Notes, noteBackfilled) {
			t.Errorf("faction %q: notes %v lack the backfill note", c.faction, r.Statement.Notes)
		}
	}
	var rr struct {
		Day  pnl.RunRate `json:"day"`
		Avg7 pnl.RunRate `json:"avg7"`
		Date string      `json:"date"`
	}
	getJSON(t, mux, "/api/runrate?faction="+facA, &rr)
	if rr.Date != "2026-12-27" || rr.Avg7.Income != 1000.0/7 {
		t.Errorf("runrate = %+v", rr)
	}
	var tr []pnl.TrendPoint
	getJSON(t, mux, "/api/trend?mode=weekly", &tr)
	if len(tr) != 26 || tr[25].Start != "2026-12-21" || tr[25].Revenue != 1700 {
		t.Errorf("weekly trend: %d points, last %+v", len(tr), tr[len(tr)-1])
	}
	getJSON(t, mux, "/api/trend?mode=daily&faction=none", &tr)
	if len(tr) != 60 || tr[59].Start != "2026-12-27" {
		t.Errorf("daily trend: %d points, last %+v", len(tr), tr[len(tr)-1])
	}
}

func slicesContain(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func TestStatementBadParams(t *testing.T) {
	mux := mount(t, newFixture(t, "2026-12-27"), fixedNow)
	for _, p := range []string{
		"/api/statement?week=nope",
		"/api/statement?week=2026-W40", // before the first ledger week
		"/api/statement?week=2027-W05", // after the current week
		"/api/statement?week=2026-W52&faction=unknown",
		"/api/runrate?faction=unknown",
		"/api/trend?mode=x",
		"/api/trend?mode=weekly&faction=unknown",
	} {
		if rec := get(t, mux, p); rec.Code != http.StatusBadRequest || rec.Body.Len() == 0 {
			t.Errorf("%s: %d %q, want 400 with a reason", p, rec.Code, rec.Body.String())
		}
	}
}

func TestStatementServesFrozenWeek(t *testing.T) {
	f := newFixture(t, "2026-12-27")
	fz := pnl.Frozen{WeekID: "2026-W52", Global: pnl.Statement{WeekID: "2026-W52", TotalRevenue: 42},
		Factions: map[string]pnl.Statement{facA: {WeekID: "2026-W52", TotalRevenue: 7}}}
	b, err := json.Marshal(fz)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(f.statements, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.statements, "2026-W52.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	mux := mount(t, f, fixedNow)
	var r statementResponse
	getJSON(t, mux, "/api/statement?week=2026-W52", &r)
	if r.Statement.TotalRevenue != 42 || r.Statement.Provisional {
		t.Errorf("global: revenue %v provisional %v, want the frozen 42, not provisional",
			r.Statement.TotalRevenue, r.Statement.Provisional)
	}
	getJSON(t, mux, "/api/statement?week=2026-W52&faction="+facA, &r)
	if r.Statement.TotalRevenue != 7 || r.Statement.Provisional {
		t.Errorf("faction: revenue %v provisional %v", r.Statement.TotalRevenue, r.Statement.Provisional)
	}
	var meta metaResponse
	getJSON(t, mux, "/api/meta", &meta)
	if w := meta.Weeks[1]; w.ID != "2026-W52" || !w.Frozen || w.Provisional {
		t.Errorf("frozen week in meta = %+v", w)
	}
}

func TestStaleFlag(t *testing.T) {
	// last_day 2026-12-26 ended 39 hours before now.
	mux := mount(t, newFixture(t, "2026-12-26"), time.Date(2026, 12, 28, 15, 0, 0, 0, time.UTC))
	var meta metaResponse
	getJSON(t, mux, "/api/meta", &meta)
	if !meta.Stale {
		t.Errorf("stale = false for last_day %s", meta.LastDay)
	}
}

func TestNoLedgerYet(t *testing.T) {
	f := newFixture(t, "2026-12-27")
	f.pnlDB = filepath.Join(f.dir, "absent.db")
	mux := mount(t, f, fixedNow)
	for _, p := range []string{"/api/meta", "/api/statement?week=2026-W52", "/api/runrate", "/api/trend?mode=daily"} {
		rec := get(t, mux, p)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "no ledger yet") {
			t.Errorf("%s: %d %q, want 503 no ledger yet", p, rec.Code, rec.Body.String())
		}
	}
	if rec := get(t, mux, "/"); rec.Code != http.StatusOK {
		t.Errorf("page: %d", rec.Code)
	}
}

func TestStatementsFileNameGuard(t *testing.T) {
	f := newFixture(t, "2026-12-27")
	if err := os.MkdirAll(f.statements, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"2026-W52-aaa.html": "<p>saved</p>", "a.txt": "secret"} {
		if err := os.WriteFile(filepath.Join(f.statements, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(f.dir, "x"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	mux := mount(t, f, fixedNow)
	for _, p := range []string{"/statements/../x", "/statements/..%2fx", "/statements/a.txt", "/statements/2026-W51.json"} {
		rec := get(t, mux, p)
		if rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "secret") {
			t.Errorf("%s: %d %q, want not served", p, rec.Code, rec.Body.String())
		}
	}
	if rec := get(t, mux, "/statements/a.txt"); rec.Code != http.StatusNotFound {
		t.Errorf("a.txt: %d, want 404", rec.Code)
	}
	if rec := get(t, mux, "/statements/2026-W52-aaa.html"); rec.Code != http.StatusOK || rec.Body.String() != "<p>saved</p>" {
		t.Errorf("saved statement: %d %q", rec.Code, rec.Body.String())
	}
}

func TestStaticFiles(t *testing.T) {
	mux := mount(t, newFixture(t, "2026-12-27"), fixedNow)
	for _, p := range []string{"/", "/pnl.js", "/pnl.css", "/charts.js"} {
		if rec := get(t, mux, p); rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
}

func TestJSNodeTests(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not on PATH")
	}
	files, err := filepath.Glob(filepath.Join("jstest", "*.test.js"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no js tests: %v", err)
	}
	out, err := exec.Command(node, append([]string{"--test"}, files...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("node --test: %v\n%s", err, out)
	}
}

func TestTrendParallelMatchesTrend(t *testing.T) {
	f := newFixture(t, "2026-12-27")
	st, err := pnl.OpenReadOnly(f.pnlDB)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	ctx := context.Background()
	last := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		weekly bool
		points int
	}{{true, 26}, {false, 60}, {false, 7}, {true, 3}} {
		want, err := pnl.Trend(ctx, st, pnl.Scope{All: true}, c.weekly, c.points, last)
		if err != nil {
			t.Fatal(err)
		}
		got, err := trendParallel(ctx, st, pnl.Scope{All: true}, c.weekly, c.points, last)
		if err != nil {
			t.Fatal(err)
		}
		gb, _ := json.Marshal(got)
		wb, _ := json.Marshal(want)
		if string(gb) != string(wb) {
			t.Errorf("weekly=%v points=%d:\n got %s\nwant %s", c.weekly, c.points, gb, wb)
		}
	}
}
