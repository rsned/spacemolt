package resources

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

const fixtureTS = "2026-12-12T00:06:40Z"

func execAll(t *testing.T, db *sql.DB, stmts ...string) {
	t.Helper()
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("exec %q: %v", s, err)
		}
	}
}

// newFixtureDBs creates empty assets and knowledge DBs with the real
// column names and returns open handles.
func newFixtureDBs(t *testing.T) (assets, kb *sql.DB) {
	t.Helper()
	dir := t.TempDir()
	open := func(name string) *sql.DB {
		db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	assets, kb = open("assets.db"), open("kb.db")
	execAll(t, assets,
		`CREATE TABLE faction_storage_items(faction_id TEXT, base_id TEXT, item_id TEXT, name TEXT, quantity REAL, size REAL, captured_at TEXT)`,
		`CREATE TABLE agent_storage_items(player_id TEXT, base_id TEXT, item_id TEXT, name TEXT, quantity REAL, size REAL, captured_at TEXT)`,
		`CREATE TABLE agent_cargo(player_id TEXT, ship_id TEXT, item_id TEXT, name TEXT, quantity REAL, unit_size REAL, captured_at TEXT)`,
		`CREATE TABLE agent_hulls(player_id TEXT, ship_id TEXT, class_id TEXT, class_name TEXT, is_active INTEGER, location_base_id TEXT, captured_at TEXT)`,
		`CREATE TABLE faction_profile(faction_id TEXT, name TEXT, tag TEXT)`,
		`CREATE TABLE agents(player_id TEXT, agent_id TEXT, username TEXT, first_seen TEXT, last_seen TEXT)`,
		`CREATE TABLE agent_profile(player_id TEXT, username TEXT, empire TEXT, credits REAL, home_base TEXT, docked_at_base TEXT, current_system TEXT, current_poi TEXT, active_ship_id TEXT, faction_id TEXT, faction_rank TEXT, experience REAL, captured_at TEXT)`,
	)
	execAll(t, kb,
		`CREATE TABLE items(id TEXT, name TEXT, category TEXT)`,
		`CREATE TABLE item_modules(item_id TEXT, type TEXT)`,
		`CREATE TABLE bases(id TEXT, name TEXT)`,
	)
	return assets, kb
}

func TestSectionFor(t *testing.T) {
	cases := []struct{ cat, mod, id, want string }{
		{"refined", "", "steel_plate", "Refined"},
		{"", "mining", "mining_laser_i", "Module - Mining"},
		{"", "", "package:81e7", "Packages"},
		{"", "", "echo_cell", "Uncategorized"},
	}
	for _, c := range cases {
		if got := sectionFor(c.cat, c.mod, c.id); got != c.want {
			t.Errorf("sectionFor(%q,%q,%q)=%q want %q", c.cat, c.mod, c.id, got, c.want)
		}
	}
}

func seedFactions(t *testing.T, a *sql.DB) {
	execAll(t, a,
		`INSERT INTO faction_profile VALUES('f-crft','Cloverfield Craft','CRFT')`,
		`INSERT INTO faction_profile VALUES('f-db','Dust Bowl','DB')`,
		`INSERT INTO agents VALUES('p1','trucker-117','u1','','')`,
		`INSERT INTO agents VALUES('p2','loner-1','u2','','')`,
		`INSERT INTO agents VALUES('p3','db-1','u3','','')`,
		`INSERT INTO agent_profile(player_id,faction_id) VALUES('p1','f-crft')`,
		`INSERT INTO agent_profile(player_id,faction_id) VALUES('p2','')`,
		`INSERT INTO agent_profile(player_id,faction_id) VALUES('p3','f-db')`,
	)
}

func find(rows []Row, pred func(Row) bool) (Row, bool) {
	for _, r := range rows {
		if pred(r) {
			return r, true
		}
	}
	return Row{}, false
}

func TestLoadRows_FactionAndAgentTiers(t *testing.T) {
	a, kb := newFixtureDBs(t)
	seedFactions(t, a)
	execAll(t, kb,
		`INSERT INTO items VALUES('steel_plate','Steel Plate','refined')`,
		`INSERT INTO bases VALUES('b1','Conjunction Junction')`,
	)
	execAll(t, a,
		`INSERT INTO faction_storage_items VALUES('f-crft','b1','steel_plate','Steel',10,1,'`+fixtureTS+`')`,
		`INSERT INTO agent_storage_items VALUES('p1','b1','steel_plate','Steel',5,1,'`+fixtureTS+`')`,
		`INSERT INTO agent_storage_items VALUES('p2','b1','steel_plate','Steel',4,1,'`+fixtureTS+`')`,
		`INSERT INTO agent_storage_items VALUES('p3','b1','steel_plate','Steel',3,1,'`+fixtureTS+`')`,
	)
	rows, err := LoadRows(context.Background(), a, kb)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 4 {
		t.Fatalf("rows=%d want 4", len(rows))
	}
	want := map[string]Row{
		"faction": {Faction: "CRFT", Tier: "Faction Storage", Source: "faction", Agent: ""},
		"p1":      {Faction: "CRFT", Tier: "Faction Agents Storage", Source: "agent", Agent: "trucker-117"},
		"p2":      {Faction: "Independent", Tier: "Agents Storage", Source: "agent", Agent: "loner-1"},
		"p3":      {Faction: "DB", Tier: "Faction Agents Storage", Source: "agent", Agent: "db-1"},
	}
	for k, w := range want {
		r, ok := find(rows, func(r Row) bool {
			return r.Faction == w.Faction && r.Tier == w.Tier && r.Source == w.Source && r.Agent == w.Agent
		})
		if !ok {
			t.Errorf("%s: no row matching %+v in %+v", k, w, rows)
			continue
		}
		if r.Name != "Steel Plate" || r.Section != "Refined" || r.Station != "Conjunction Junction" || r.Item != "steel_plate" {
			t.Errorf("%s: bad row %+v", k, r)
		}
		if r.CapturedAt.IsZero() || r.CapturedAt.Year() != 2026 {
			t.Errorf("%s: captured_at %v", k, r.CapturedAt)
		}
	}
}

func TestLoadRows_CargoRow(t *testing.T) {
	a, kb := newFixtureDBs(t)
	seedFactions(t, a)
	execAll(t, a, `INSERT INTO agent_cargo VALUES('p1','s1','echo_cell','Echo Cell',7,1,'`+fixtureTS+`')`)
	rows, err := LoadRows(context.Background(), a, kb)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows=%d", len(rows))
	}
	r := rows[0]
	if r.Source != "cargo" || r.Station != "" || r.Agent != "trucker-117" || r.Qty != 7 ||
		r.Name != "Echo Cell" || r.Section != "Uncategorized" || r.Tier != "Faction Agents Storage" {
		t.Errorf("bad cargo row %+v", r)
	}
}

func TestLoadRows_UnknownBaseUsesID(t *testing.T) {
	a, kb := newFixtureDBs(t)
	seedFactions(t, a)
	execAll(t, a, `INSERT INTO agent_storage_items VALUES('p1','mystery_base','x','X',1,1,'`+fixtureTS+`')`)
	rows, err := LoadRows(context.Background(), a, kb)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Station != "mystery_base" {
		t.Errorf("rows=%+v", rows)
	}
}

func TestLoadRows_UnknownAgentLabel(t *testing.T) {
	a, kb := newFixtureDBs(t)
	execAll(t, a,
		`INSERT INTO agent_storage_items VALUES('player-unknown','b1','x','X',1,1,'`+fixtureTS+`')`,
		`INSERT INTO agent_cargo VALUES('abcdefghijkl','s','x','X',1,1,'`+fixtureTS+`')`,
	)
	rows, err := LoadRows(context.Background(), a, kb)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows=%+v", rows)
	}
	for _, r := range rows {
		if r.Agent == "" || r.Faction != "Independent" || r.Tier != "Agents Storage" {
			t.Errorf("bad row %+v", r)
		}
	}
	if r, _ := find(rows, func(r Row) bool { return r.Source == "cargo" }); r.Agent != "abcdefgh" {
		t.Errorf("agent fallback %q want first 8 chars of player id", r.Agent)
	}
}

func TestLoadRows_FactionLabelFallbacks(t *testing.T) {
	a, kb := newFixtureDBs(t)
	execAll(t, a,
		`INSERT INTO faction_profile VALUES('f-noname','Only Name','')`,
		`INSERT INTO faction_storage_items VALUES('f-noname','b','x','X',1,1,'`+fixtureTS+`')`,
		`INSERT INTO faction_storage_items VALUES('0123456789abcdef','b','x','X',1,1,'`+fixtureTS+`')`,
	)
	rows, err := LoadRows(context.Background(), a, kb)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := find(rows, func(r Row) bool { return r.Faction == "Only Name" }); !ok {
		t.Errorf("name fallback missing: %+v", rows)
	}
	if _, ok := find(rows, func(r Row) bool { return r.Faction == "01234567" }); !ok {
		t.Errorf("id fallback missing: %+v", rows)
	}
}

func TestLoadRows_ModuleSection(t *testing.T) {
	a, kb := newFixtureDBs(t)
	execAll(t, kb,
		`INSERT INTO items VALUES('mining_laser_i','Mining Laser I','')`,
		`INSERT INTO item_modules VALUES('mining_laser_i','mining')`,
	)
	execAll(t, a, `INSERT INTO faction_storage_items VALUES('f','b','mining_laser_i','stored',1,1,'`+fixtureTS+`')`)
	rows, err := LoadRows(context.Background(), a, kb)
	if err != nil || len(rows) != 1 {
		t.Fatalf("%v %+v", err, rows)
	}
	if rows[0].Section != "Module - Mining" || rows[0].Name != "Mining Laser I" {
		t.Errorf("%+v", rows[0])
	}
}

func TestLoadRows_ZeroQtyDropped(t *testing.T) {
	a, kb := newFixtureDBs(t)
	execAll(t, a,
		`INSERT INTO faction_storage_items VALUES('f','b','x','X',0,1,'`+fixtureTS+`')`,
		`INSERT INTO agent_storage_items VALUES('p','b','x','X',-2,1,'`+fixtureTS+`')`,
		`INSERT INTO agent_cargo VALUES('p','s','x','X',0,1,'`+fixtureTS+`')`,
		`INSERT INTO agent_cargo VALUES('p','s','y','Y',3,1,'`+fixtureTS+`')`,
	)
	rows, err := LoadRows(context.Background(), a, kb)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Item != "y" {
		t.Errorf("rows=%+v", rows)
	}
}

func TestLoadRows_EmptyCargoTableOK(t *testing.T) {
	a, kb := newFixtureDBs(t)
	execAll(t, a, `INSERT INTO faction_storage_items VALUES('f','b','x','X',1,1,'`+fixtureTS+`')`)
	rows, err := LoadRows(context.Background(), a, kb)
	if err != nil || len(rows) != 1 {
		t.Fatalf("%v %+v", err, rows)
	}
}

func TestLoadRows_AgentLabelFromProfileUsername(t *testing.T) {
	a, kb := newFixtureDBs(t)
	execAll(t, a,
		`INSERT INTO agent_profile(player_id,username,faction_id) VALUES('pz','profile-name','')`,
		`INSERT INTO agent_storage_items VALUES('pz','b','x','X',1,1,'`+fixtureTS+`')`,
		`INSERT INTO faction_storage_items VALUES('','b','x','X',1,1,'`+fixtureTS+`')`,
	)
	rows, err := LoadRows(context.Background(), a, kb)
	if err != nil || len(rows) != 2 {
		t.Fatalf("%v %+v", err, rows)
	}
	if r, _ := find(rows, func(r Row) bool { return r.Source == "agent" }); r.Agent != "profile-name" {
		t.Errorf("agent=%q", r.Agent)
	}
	if r, _ := find(rows, func(r Row) bool { return r.Source == "faction" }); r.Faction != "Unknown" || r.Tier != "Faction Storage" {
		t.Errorf("faction row %+v", r)
	}
}

func TestLoadRows_CargoOnlyOwnedHulls(t *testing.T) {
	a, kb := newFixtureDBs(t)
	seedFactions(t, a)
	execAll(t, kb, `INSERT INTO bases VALUES('b1','Conjunction Junction')`)
	execAll(t, a,
		`INSERT INTO agent_hulls VALUES('p1','shipA','cobble','Cobble',1,'','`+fixtureTS+`')`,
		`INSERT INTO agent_hulls VALUES('p1','shipB','theoria','Theoria',0,'b1','`+fixtureTS+`')`,
		`INSERT INTO agent_hulls VALUES('p1','shipC','x','',0,'raw_base','`+fixtureTS+`')`,
		`INSERT INTO agent_cargo VALUES('p1','shipA','act','Active',1,1,'`+fixtureTS+`')`,
		`INSERT INTO agent_cargo VALUES('p1','shipB','stored','Stored',2,1,'`+fixtureTS+`')`,
		`INSERT INTO agent_cargo VALUES('p1','shipC','rawc','Raw',3,1,'`+fixtureTS+`')`,
		`INSERT INTO agent_cargo VALUES('p1','gone','lost','Lost',4,1,'`+fixtureTS+`')`,
	)
	rows, err := LoadRows(context.Background(), a, kb)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("rows=%+v", rows)
	}
	if r, _ := find(rows, func(r Row) bool { return r.Item == "act" }); r.Station != "" || r.Ship != "" || r.Source != "cargo" {
		t.Errorf("active %+v", r)
	}
	if r, _ := find(rows, func(r Row) bool { return r.Item == "stored" }); r.Station != "Conjunction Junction" || r.Ship != "Theoria" || r.Source != "cargo" {
		t.Errorf("stored %+v", r)
	}
	if r, _ := find(rows, func(r Row) bool { return r.Item == "rawc" }); r.Station != "raw_base" || r.Ship != "shipC" {
		t.Errorf("raw %+v", r)
	}
	if _, ok := find(rows, func(r Row) bool { return r.Item == "lost" }); ok {
		t.Error("cargo of unowned hull counted")
	}
}

func TestLoadRows_CargoActiveShipFallback(t *testing.T) {
	a, kb := newFixtureDBs(t)
	seedFactions(t, a)
	execAll(t, a,
		`UPDATE agent_profile SET active_ship_id='cur' WHERE player_id='p1'`,
		`INSERT INTO agent_cargo VALUES('p1','cur','now','Now',1,1,'`+fixtureTS+`')`,
		`INSERT INTO agent_cargo VALUES('p1','old','then','Then',1,1,'`+fixtureTS+`')`,
		// p2: active ship has no cargo rows -> keep all
		`UPDATE agent_profile SET active_ship_id='empty' WHERE player_id='p2'`,
		`INSERT INTO agent_cargo VALUES('p2','o1','k1','K1',1,1,'`+fixtureTS+`')`,
		`INSERT INTO agent_cargo VALUES('p2','o2','k2','K2',1,1,'`+fixtureTS+`')`,
	)
	rows, err := LoadRows(context.Background(), a, kb)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, r := range rows {
		got[r.Item] = true
		if r.Ship != "" || r.Station != "" {
			t.Errorf("fallback row %+v", r)
		}
	}
	if len(got) != 3 || !got["now"] || !got["k1"] || !got["k2"] {
		t.Errorf("got %v", got)
	}
}
