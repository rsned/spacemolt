package pnl

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func newMarketDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "market.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec(`
CREATE TABLE station_fuel_prices (
  station_id TEXT PRIMARY KEY, fuel_price INTEGER NOT NULL, fuel_tax_per_unit INTEGER NOT NULL,
  fuel_price_all_in INTEGER NOT NULL, captured_at TEXT NOT NULL, captured_by TEXT);`)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func newKBDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "kb.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec(`CREATE TABLE market_supply_history (
  station_id TEXT NOT NULL, system_id TEXT, item_id TEXT NOT NULL, item_name TEXT,
  bucket_utc TEXT NOT NULL, captured_utc TEXT NOT NULL, best_price REAL NOT NULL DEFAULT 0,
  total_qty REAL NOT NULL DEFAULT 0, sm_best_price REAL NOT NULL DEFAULT 0, sm_qty REAL NOT NULL DEFAULT 0,
  order_count INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (station_id, item_id, bucket_utc));
CREATE INDEX market_supply_history_item ON market_supply_history(item_id, bucket_utc);`)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func addSupply(t *testing.T, db *sql.DB, station, item, bucket string, price float64) {
	t.Helper()
	_, err := db.Exec(`INSERT INTO market_supply_history(station_id,item_id,bucket_utc,captured_utc,best_price) VALUES(?,?,?,?,?)`,
		station, item, bucket, bucket, price)
	if err != nil {
		t.Fatal(err)
	}
}

func addFuel(t *testing.T, db *sql.DB, station string, price int) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO station_fuel_prices VALUES(?,?,0,?, '2026-12-28T00:00:00Z','t')`, station, price, price); err != nil {
		t.Fatal(err)
	}
}

func memoFixture(t *testing.T) *Store {
	t.Helper()
	f := newFx()
	f.d("2026-12-23").Prod = []ProdRow{
		{Day: "2026-12-23", PlayerID: "pa1", AgentID: "a1", FactionID: "A", Fleet: "craft", Kind: KindCrafted, ItemID: "manufacture_fuel_h2o2", Units: 100},
		{Day: "2026-12-24", PlayerID: "pa1", AgentID: "a1", FactionID: "A", Fleet: "craft", Kind: KindCrafted, ItemID: "manufacture_fuel_basic", Units: 200},
		{Day: "2026-12-24", PlayerID: "pa1", AgentID: "a1", FactionID: "A", Fleet: "craft", Kind: KindCrafted, ItemID: "craft_fuel_cell", Units: 50},
		{Day: "2026-12-24", PlayerID: "pa1", AgentID: "a1", FactionID: "A", Fleet: "craft", Kind: KindCrafted, ItemID: "purify_argon", Units: 9},
		{Day: "2026-12-24", PlayerID: "pa1", AgentID: "a1", FactionID: "A", Fleet: "craft", Kind: KindBuildMaterial, ItemID: "steel_plate", Units: 100},
		{Day: "2026-12-24", PlayerID: "pb1", AgentID: "b1", FactionID: "B", Fleet: "craft", Kind: KindBuildMaterial, ItemID: "control_node", Units: 5},
		{Day: "2026-12-30", PlayerID: "pa1", AgentID: "a1", FactionID: "A", Fleet: "craft", Kind: KindBuildMaterial, ItemID: "steel_plate", Units: 999},
	}
	return f.store(t)
}

func TestMemoFuel(t *testing.T) {
	st := memoFixture(t)
	db := newMarketDB(t)
	for i, p := range []int{2, 4, 9} {
		addFuel(t, db, string(rune('a'+i)), p)
	}
	ls, err := Memo(context.Background(), st, db, nil, scA, wkFrom, wkTo)
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) != 2 {
		t.Fatalf("lines = %d", len(ls))
	}
	fuel := ls[0]
	if !near(fuel.Units, 300) || fuel.Estimate == nil || !near(*fuel.Estimate, 1200) {
		t.Errorf("fuel = %+v", fuel)
	}
	if !strings.Contains(fuel.Basis, "3 station fuel prices") {
		t.Errorf("basis %q", fuel.Basis)
	}
}

func TestMemoMaterialsUnpriced(t *testing.T) {
	st := memoFixture(t)
	kb := newKBDB(t)
	addSupply(t, kb, "s1", "steel_plate", "2026-12-27T00:00:00Z", 8)
	addSupply(t, kb, "s1", "steel_plate", "2026-12-27T01:00:00Z", 10)
	addSupply(t, kb, "s2", "steel_plate", "2026-12-27T01:00:00Z", 50)
	addSupply(t, kb, "s3", "steel_plate", "2026-12-27T01:00:00Z", 0) // no ask: ignored
	ls, err := Memo(context.Background(), st, nil, kb, scAll, wkFrom, wkTo)
	if err != nil {
		t.Fatal(err)
	}
	m := ls[1]
	if !near(m.Units, 105) || m.Estimate == nil || !near(*m.Estimate, 1000) {
		t.Errorf("materials = %+v", m)
	}
	if !strings.Contains(m.Basis, "1 item unpriced") {
		t.Errorf("basis %q", m.Basis)
	}
}

func TestMemoNilMarket(t *testing.T) {
	st := memoFixture(t)
	ls, err := Memo(context.Background(), st, nil, nil, scAll, wkFrom, wkTo)
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) != 2 {
		t.Fatalf("lines = %d", len(ls))
	}
	for _, l := range ls {
		if l.Estimate != nil {
			t.Errorf("%s has estimate", l.Label)
		}
	}
	if !near(ls[0].Units, 300) || !near(ls[1].Units, 105) {
		t.Errorf("units %v %v", ls[0].Units, ls[1].Units)
	}
}

func TestMemoNilKB(t *testing.T) {
	st := memoFixture(t)
	db := newMarketDB(t)
	addFuel(t, db, "a", 4)
	ls, err := Memo(context.Background(), st, db, nil, scAll, wkFrom, wkTo)
	if err != nil {
		t.Fatal(err)
	}
	if ls[0].Estimate == nil || !near(*ls[0].Estimate, 1200) {
		t.Errorf("fuel = %+v", ls[0])
	}
	if ls[1].Estimate != nil || !near(ls[1].Units, 105) {
		t.Errorf("materials = %+v", ls[1])
	}
}

func TestMemoNeverInTotals(t *testing.T) {
	st := memoFixture(t)
	db := newMarketDB(t)
	addFuel(t, db, "a", 4)
	before := build(t, st, scAll)
	ls, err := Memo(context.Background(), st, db, nil, scAll, wkFrom, wkTo)
	if err != nil {
		t.Fatal(err)
	}
	after := build(t, st, scAll)
	after.Memo = ls
	stripped := after
	stripped.Memo = nil
	if !reflect.DeepEqual(before, stripped) {
		t.Errorf("statement changed after attaching the memo")
	}
	if !near(before.NetProfit, after.NetProfit) || !near(before.TotalRevenue, after.TotalRevenue) {
		t.Errorf("totals moved")
	}
	if ls[0].Estimate == nil {
		t.Error("memo has no estimate")
	}
}
