package main

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestLoadContrabandRule(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kb.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	for _, q := range []string{
		`CREATE TABLE items (id TEXT PRIMARY KEY, category TEXT)`,
		`CREATE TABLE bases (id TEXT PRIMARY KEY, poi_id TEXT, empire TEXT)`,
		`INSERT INTO items VALUES ('ghost_rounds','contraband'),('nerve_burn','contraband'),('iron_ore','ore')`,
		`INSERT INTO bases VALUES ('mera_sanctum_station','mera_sanctum','pirates'),('sol_central_base','sol_central','solarian')`,
	} {
		if _, execErr := db.Exec(q); execErr != nil {
			t.Fatalf("%s: %v", q, execErr)
		}
	}
	_ = db.Close()

	items, sources, err := loadContrabandRule(path)
	if err != nil {
		t.Fatalf("loadContrabandRule: %v", err)
	}
	if !items["ghost_rounds"] || !items["nerve_burn"] || items["iron_ore"] {
		t.Errorf("items = %v, want ghost_rounds and nerve_burn only", items)
	}
	// Market data keys stations by POI id, not base id.
	if !sources["mera_sanctum"] || sources["mera_sanctum_station"] || sources["sol_central"] {
		t.Errorf("sources = %v, want stronghold poi ids", sources)
	}
	if !sources["treasure_cache_trading_post"] {
		t.Errorf("sources = %v, want treasure_cache_trading_post", sources)
	}
}

func TestApplyScanRulesExcludeItemsAndDisabledKB(t *testing.T) {
	cfg := defaultScanArgs()
	cfg.kbPath = ""
	cfg.excludeItems = "nebula_stellar_vintage, foo"
	if err := applyScanRules(&cfg); err != nil {
		t.Fatalf("applyScanRules: %v", err)
	}
	if !cfg.opts.ExcludeItems["nebula_stellar_vintage"] || !cfg.opts.ExcludeItems["foo"] {
		t.Errorf("ExcludeItems = %v", cfg.opts.ExcludeItems)
	}
	if cfg.opts.ContrabandItems != nil {
		t.Errorf("empty --kb-path must disable the contraband rule, got %v", cfg.opts.ContrabandItems)
	}
}

func TestApplyScanRulesMissingKBFails(t *testing.T) {
	cfg := defaultScanArgs()
	cfg.kbPath = filepath.Join(t.TempDir(), "absent.db")
	if err := applyScanRules(&cfg); err == nil {
		t.Fatal("a missing knowledge base must fail loudly, not scan without the contraband rule")
	}
}
