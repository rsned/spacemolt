package overmind

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/dashboard"
	"github.com/rsned/spacemolt/pkg/ovdash"

	_ "modernc.org/sqlite"
)

// Test fixtures: reuse the shapes from pkg/ovdash tests by writing files
// directly (the fixture helpers there are package-private).
func writeFixtures(t *testing.T) (kb, market, statusDir string) {
	t.Helper()
	// Smallest possible KB: one system, no lanes.
	dir := t.TempDir()
	kb = filepath.Join(dir, "kb.db")
	mustExec(t, kb, []string{
		`CREATE TABLE systems (id TEXT PRIMARY KEY, name TEXT NOT NULL,
			position_x REAL NOT NULL, position_y REAL NOT NULL,
			police_level INTEGER DEFAULT 0, empire TEXT DEFAULT '',
			is_stronghold BOOLEAN DEFAULT 0, last_visited_tick INTEGER DEFAULT 0)`,
		`CREATE TABLE connections (from_system TEXT, to_system TEXT, distance REAL)`,
		`INSERT INTO systems VALUES ('sol','Sol',0,0,10,'solarian',0,1)`,
		`CREATE TABLE pois (id TEXT PRIMARY KEY, system_id TEXT NOT NULL,
			name TEXT NOT NULL, type TEXT NOT NULL, description TEXT,
			position_x REAL NOT NULL, position_y REAL NOT NULL,
			base_id TEXT, last_updated_tick INTEGER DEFAULT 0,
			class TEXT DEFAULT '', hidden BOOLEAN NOT NULL DEFAULT 0)`,
		`INSERT INTO pois (id, system_id, name, type, position_x, position_y, class, hidden) VALUES
			('sol_star','sol','Sol','sun',0,0,'G2V',0),
			('earth','sol','Earth','planet',1,0,'terran',0)`,
	})
	market = filepath.Join(dir, "market.db")
	mustExec(t, market, []string{
		`CREATE TABLE haul_results (realized_profit REAL, sold_at TEXT)`,
		`CREATE TABLE freight_results (carrier_payout REAL, fuel_cost REAL, outcome TEXT, finished_at TEXT)`,
		`CREATE TABLE mission_results (credits_earned REAL, item_cost REAL, fuel_cost REAL, finished_at TEXT)`,
	})
	statusDir = filepath.Join(dir, "overmind")
	if err := os.MkdirAll(statusDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeJSON(t, filepath.Join(statusDir, "haul-status.json"), map[string]any{
		"captured_at": time.Now().UTC().Format(time.RFC3339),
		"workers": []map[string]any{{
			"agent_id": "hauler-0", "role": "hauler", "system": "Sol",
			"docked": true, "credits": 42.0, "healthy": true, "seen": true,
		}},
	})
	return kb, market, statusDir
}

func TestServerEndpoints(t *testing.T) {
	kb, market, statusDir := writeFixtures(t)
	srv, err := newServer(context.Background(), serverConfig{
		KBPath: kb, MarketPath: market, StatusDir: statusDir, DistDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("newServer: %v", err)
	}
	srv.refresh(context.Background(), time.Now()) // one manual loop turn

	ts := httptest.NewServer(srv.mux())
	defer ts.Close()

	var systems []map[string]any
	getJSON(t, ts.URL+"/api/overmind/systems", &systems)
	if len(systems) != 1 || systems[0]["id"] != "sol" {
		t.Fatalf("systems: %+v", systems)
	}

	var snap ovdash.Snapshot
	getJSON(t, ts.URL+"/api/overmind/agents", &snap)
	if len(snap.Agents) != 1 || snap.Agents[0].SystemID != "sol" || snap.Agents[0].Fleet != "haul" {
		t.Fatalf("agents: %+v", snap)
	}

	var acct ovdash.Accounting
	getJSON(t, ts.URL+"/api/overmind/accounting", &acct)
	if acct.TotalCredits != 42 || acct.Agents != 1 {
		t.Fatalf("accounting: %+v", acct)
	}
}

func mustExec(t *testing.T, dbPath string, stmts []string) {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open %s: %v", dbPath, err)
	}
	defer db.Close() //nolint:errcheck
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("exec %q: %v", s, err)
		}
	}
}

func writeJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestSystemPOIsEndpoint(t *testing.T) {
	kb, market, statusDir := writeFixtures(t)
	srv, err := newServer(context.Background(), serverConfig{
		KBPath: kb, MarketPath: market, StatusDir: statusDir, DistDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("newServer: %v", err)
	}
	ts := httptest.NewServer(srv.mux())
	defer ts.Close()

	var pois []map[string]any
	getJSON(t, ts.URL+"/api/overmind/system/sol/pois", &pois)
	if len(pois) != 2 || pois[0]["id"] != "sol_star" || pois[1]["class"] != "terran" {
		t.Fatalf("pois: %+v", pois)
	}

	resp, err := http.Get(ts.URL + "/api/overmind/system/atlantis/pois") //nolint:gosec,noctx
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown system: want 404, got %d", resp.StatusCode)
	}
}

func TestAdminRemoveEndpoint(t *testing.T) {
	kb, market, statusDir := writeFixtures(t)
	srv, err := newServer(context.Background(), serverConfig{
		KBPath: kb, MarketPath: market, StatusDir: statusDir, DistDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("newServer: %v", err)
	}
	ts := httptest.NewServer(srv.mux())
	defer ts.Close()

	// No haul socket listening in this fixture dir: degraded offline mode.
	resp, err := http.Post(ts.URL+"/api/overmind/fleets/haul/agents/hauler-0/remove", "application/json", nil) //nolint:noctx
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("remove: want 200, got %d", resp.StatusCode)
	}
	var res ovdash.AdminResult
	if err = json.NewDecoder(resp.Body).Decode(&res); err != nil {
		t.Fatal(err)
	}
	if res.Status != "recorded_offline" {
		t.Fatalf("status = %q, want recorded_offline", res.Status)
	}
	if _, err = os.Stat(filepath.Join(statusDir, "haul-overrides.json")); err != nil {
		t.Fatalf("overrides sidecar not created: %v", err)
	}

	// Unknown fleet label: 400.
	resp2, err := http.Post(ts.URL+"/api/overmind/fleets/nope/agents/hauler-0/remove", "application/json", nil) //nolint:noctx
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close() //nolint:errcheck
	if resp2.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown fleet: want 400, got %d", resp2.StatusCode)
	}
}

func getJSON(t *testing.T, url string, v any) {
	t.Helper()
	resp, err := http.Get(url) //nolint:gosec,noctx // test-only fixed localhost URL
	if err != nil {
		t.Fatalf("get %s: %v", url, err)
	}
	defer resp.Body.Close() //nolint:errcheck
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatalf("decode %s: %v", url, err)
	}
}

// The agent card shows an opportunity only as a prose clause ("Opportunity
// #1514259 · buying up to 1 of 1 Phase Disruptor"), which hides the figures
// that decide whether the run is worth flying. This endpoint backs the card's
// disclosure drawer, so it must serve the derived numbers -- above all the jump
// count, since the stored travel_ticks/fuel_cost columns are always 0.
func TestOpportunityEndpoint(t *testing.T) {
	kb, market, statusDir := writeFixtures(t)
	mustExec(t, kb, []string{
		`CREATE TABLE bases (id TEXT PRIMARY KEY, poi_id TEXT, name TEXT)`,
		`INSERT INTO systems VALUES ('gold_run','Gold Run',3,0,5,'outerrim',0,1)`,
		`INSERT INTO pois (id, system_id, name, type, position_x, position_y, class, hidden)
			VALUES ('gold_run_hub','gold_run','Gold Run Extraction Hub','station',0,0,'',0)`,
		`INSERT INTO bases VALUES ('base_earth','earth','Earth Spaceport')`,
		`INSERT INTO connections VALUES ('sol','gold_run',3)`,
	})
	mustExec(t, market, []string{
		`CREATE TABLE arbitrage_opportunities (
			id INTEGER PRIMARY KEY, from_station_id TEXT, to_station_id TEXT,
			item_id TEXT, action_type TEXT, buy_price REAL, sell_price REAL,
			quantity REAL, source_units REAL, gross_profit REAL,
			claimed_by TEXT, claimed_at TEXT, status TEXT, expires_at TEXT,
			discovered_at TEXT, discovered_by TEXT, notes TEXT)`,
		`INSERT INTO arbitrage_opportunities VALUES
			(4242,'base_earth','gold_run_hub','power_cell','buy_then_sell',
			 100,160,10,900,600,'hauler-0','','claimed','','','scanner','')`,
	})
	srv, err := newServer(context.Background(), serverConfig{
		KBPath: kb, MarketPath: market, StatusDir: statusDir, DistDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("newServer: %v", err)
	}
	ts := httptest.NewServer(srv.mux())
	defer ts.Close()

	var got ovdash.Opportunity
	getJSON(t, ts.URL+"/api/overmind/opportunity/4242", &got)
	if got.ID != 4242 || got.ItemID != "power_cell" {
		t.Fatalf("got %+v", got)
	}
	// base_earth resolves only through bases.poi_id -> earth -> sol.
	if got.FromName != "Earth Spaceport" || got.FromSystem != "Sol" {
		t.Errorf("buy endpoint = %q in %q, want Earth Spaceport in Sol", got.FromName, got.FromSystem)
	}
	if got.Jumps != 1 || int(got.ProfitPerJump) != 600 {
		t.Errorf("Jumps=%d ProfitPerJump=%v, want 1 and 600", got.Jumps, got.ProfitPerJump)
	}
	if int(got.UnitMargin) != 60 || int(got.MarginPct) != 60 {
		t.Errorf("margin = %v (%v%%), want 60 and 60", got.UnitMargin, got.MarginPct)
	}

	// A pruned id is a 404, never a zero-valued opportunity.
	resp, err := http.Get(ts.URL + "/api/overmind/opportunity/999999") //nolint:gosec,noctx
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("pruned id: want 404, got %d", resp.StatusCode)
	}

	// A non-numeric id is a client error, not a 500.
	resp2, err := http.Get(ts.URL + "/api/overmind/opportunity/abc") //nolint:gosec,noctx
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close() //nolint:errcheck
	if resp2.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad id: want 400, got %d", resp2.StatusCode)
	}
}

// mountLauncher mounts the module in a Launcher with the fixture databases.
func mountLauncher(t *testing.T, ctx context.Context, dist string) (http.Handler, *dashboard.Launcher) {
	t.Helper()
	kb, market, statusDir := writeFixtures(t)
	m := New()
	cfg := dashboard.DefaultConfig(":0", []dashboard.Module{m})
	ent := cfg.Modules["overmind"]
	if err := ent.Settings.Encode(map[string]any{
		"kb": kb, "market_db": market, "status_dir": statusDir, "dist": dist,
		"assets_db": filepath.Join(t.TempDir(), "missing.db"),
	}); err != nil {
		t.Fatal(err)
	}
	cfg.Modules["overmind"] = ent
	l := dashboard.NewLauncher(cfg, "", []dashboard.Module{m}, http.NotFoundHandler(), http.NotFoundHandler())
	t.Cleanup(func() { _ = l.Close() })
	return l.Handler(ctx), l
}

func TestOvermind_ServesUnderPrefix(t *testing.T) {
	dist := t.TempDir()
	if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte(`<html>overmind-index<script src="/overmind/assets/app.js"></script></html>`), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h, _ := mountLauncher(t, ctx, dist)
	ts := httptest.NewServer(h)
	defer ts.Close()

	var snap map[string]any
	getJSON(t, ts.URL+"/overmind/api/overmind/agents", &snap)
	resp, err := http.Get(ts.URL + "/overmind/") //nolint:gosec,noctx
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close() //nolint:errcheck
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(b), "overmind-index") {
		t.Fatalf("/overmind/: %d %q", resp.StatusCode, b)
	}
}

// An open SSE stream must not hold up http.Server.Shutdown once the launcher
// context is cancelled.
func TestOvermind_ShutdownWithOpenStream(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h, _ := mountLauncher(t, ctx, t.TempDir())
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()

	req, _ := http.NewRequest(http.MethodGet, "http://"+ln.Addr().String()+"/overmind/api/overmind/stream", nil) //nolint:noctx
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stream status %d", resp.StatusCode)
	}

	start := time.Now()
	cancel()
	sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer scancel()
	if err := srv.Shutdown(sctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	if d := time.Since(start); d > 6*time.Second {
		t.Fatalf("shutdown took %v", d)
	}
}

func mountErr(t *testing.T, dist string) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, l := mountLauncher(t, ctx, dist)
	for _, st := range l.Statuses() {
		if st.ID == "overmind" {
			return st.Err
		}
	}
	t.Fatal("overmind status missing")
	return ""
}

func TestOvermind_DistBuiltForWrongBaseFailsMount(t *testing.T) {
	dist := t.TempDir()
	if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte(`<script src="/assets/app.js"></script>`), 0o644); err != nil {
		t.Fatal(err)
	}
	e := mountErr(t, dist)
	if !strings.Contains(e, "different base") || !strings.Contains(e, "npm run build") {
		t.Fatalf("want wrong-base mount error, got %q", e)
	}
}

func TestOvermind_MissingIndexStillMounts(t *testing.T) {
	if e := mountErr(t, t.TempDir()); e != "" {
		t.Fatalf("missing index.html must not fail the mount: %q", e)
	}
}
