package market

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func buildAssetsDB(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "assets.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	stmts := []string{
		`CREATE TABLE agents(player_id TEXT, agent_id TEXT, username TEXT, first_seen TEXT, last_seen TEXT)`,
		`CREATE TABLE agent_storage_items(player_id TEXT, base_id TEXT, item_id TEXT, name TEXT, quantity INTEGER, size REAL, captured_at TEXT)`,
		`CREATE TABLE faction_storage_items(faction_id TEXT, base_id TEXT, item_id TEXT, name TEXT, quantity INTEGER, size REAL, captured_at TEXT)`,
		`CREATE TABLE agent_cargo(player_id TEXT, ship_id TEXT, item_id TEXT, name TEXT, quantity INTEGER, unit_size REAL, captured_at TEXT)`,
		`INSERT INTO agents VALUES('p1','craftsman-1','c1','',''),('p2','explorer-3','e3','','')`,
		`INSERT INTO agent_storage_items VALUES
			('p1','gold_run_extraction_hub','x','x',101,1,''),
			('p1','treasure_cache_trading_post','x','x',832,1,''),
			('p1','zero_base','x','x',0,1,''),
			('p2','somewhere','x','x',101,1,''),
			('p9','unknown_base','x','x',5,1,''),
			('p1','other','y','y',999,1,'')`,
		`INSERT INTO faction_storage_items VALUES('f','crft_base','x','x',86,1,'')`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func TestLoadSpikeHoldingsSplitsOperator(t *testing.T) {
	path := buildAssetsDB(t)
	got, err := LoadSpikeHoldings(context.Background(), path, []string{"x"})
	if err != nil {
		t.Fatal(err)
	}
	h := got["x"]
	if h.Operator != 933 || h.OperatorLocs != "832 @ treasure_cache_trading_post, 101 @ gold_run_extraction_hub" {
		t.Errorf("operator = %v %q", h.Operator, h.OperatorLocs)
	}
	if h.Fleet != 192 {
		t.Errorf("fleet = %v, want 192", h.Fleet)
	}
	if h.FleetLocs != "101 @ somewhere, 86 @ CRFT@crft_base, 5 @ unknown_base" {
		t.Errorf("fleet locs = %q", h.FleetLocs)
	}
}

func TestLoadSpikeHoldingsCargoAndFormatting(t *testing.T) {
	path := buildAssetsDB(t)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO agent_cargo VALUES('p1','s','z','z',1802,1,''),('p2','s','z','z',3,1,'')`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	got, err := LoadSpikeHoldings(context.Background(), path, []string{"z", "none"})
	if err != nil {
		t.Fatal(err)
	}
	if h := got["z"]; h.Operator != 1802 || h.OperatorLocs != "1,802 @ cargo:craftsman-1" || h.FleetLocs != "3 @ cargo:explorer-3" {
		t.Errorf("z = %+v", h)
	}
	if h := got["none"]; h != (SpikeHoldings{}) {
		t.Errorf("none = %+v", h)
	}
}

// The scanner passes the relative default "data/assets.db". Built straight
// into a file: URL that became "file://data/assets.db", whose "data" SQLite
// reads as a URI authority and refuses ("out of memory" from the driver), so
// every spike pass failed from 2026-12-04.
func TestLoadSpikeHoldingsRelativePath(t *testing.T) {
	path := buildAssetsDB(t)
	dir := filepath.Dir(path)
	t.Chdir(filepath.Dir(dir))
	rel := filepath.Join(filepath.Base(dir), "assets.db")
	got, err := LoadSpikeHoldings(context.Background(), rel, []string{"x"})
	if err != nil {
		t.Fatalf("relative path %q: %v", rel, err)
	}
	if got["x"].Operator != 933 {
		t.Errorf("operator = %v, want 933", got["x"].Operator)
	}
}

func TestLoadSpikeHoldingsMissingFileErrors(t *testing.T) {
	got, err := LoadSpikeHoldings(context.Background(), filepath.Join(t.TempDir(), "nope.db"), []string{"x"})
	if err == nil || got != nil {
		t.Fatalf("got %v, %v; want nil map and error", got, err)
	}
}
