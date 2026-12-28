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
CREATE TABLE market_ohlcv (
  station_id TEXT NOT NULL, item_id TEXT NOT NULL, side TEXT NOT NULL, bucket_utc TEXT NOT NULL,
  open_price REAL NOT NULL, high_price REAL NOT NULL, low_price REAL NOT NULL, close_price REAL NOT NULL,
  volume REAL NOT NULL, trade_count INTEGER NOT NULL, vwap REAL NOT NULL, median_price REAL NOT NULL DEFAULT 0,
  PRIMARY KEY (station_id, item_id, side, bucket_utc));
CREATE TABLE station_fuel_prices (
  station_id TEXT PRIMARY KEY, fuel_price INTEGER NOT NULL, fuel_tax_per_unit INTEGER NOT NULL,
  fuel_price_all_in INTEGER NOT NULL, captured_at TEXT NOT NULL, captured_by TEXT);`)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func addCandle(t *testing.T, db *sql.DB, station, item, side, bucket string, closePrice float64) {
	t.Helper()
	_, err := db.Exec(`INSERT INTO market_ohlcv(station_id,item_id,side,bucket_utc,open_price,high_price,low_price,close_price,volume,trade_count,vwap)
VALUES(?,?,?,?,?,?,?,?,1,1,?)`, station, item, side, bucket, closePrice, closePrice, closePrice, closePrice, closePrice)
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
	ls, err := Memo(context.Background(), st, db, scA, wkFrom, wkTo)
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
	db := newMarketDB(t)
	addCandle(t, db, "s1", "steel_plate", "sell", "2026-12-27T00:00:00Z", 8)
	addCandle(t, db, "s1", "steel_plate", "sell", "2026-12-27T01:00:00Z", 10)
	addCandle(t, db, "s2", "steel_plate", "sell", "2026-12-27T01:00:00Z", 50)
	addCandle(t, db, "s1", "steel_plate", "buy", "2026-12-27T01:00:00Z", 1000) // buy side ignored
	ls, err := Memo(context.Background(), st, db, scAll, wkFrom, wkTo)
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
	ls, err := Memo(context.Background(), st, nil, scAll, wkFrom, wkTo)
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

func TestMemoNeverInTotals(t *testing.T) {
	st := memoFixture(t)
	db := newMarketDB(t)
	addFuel(t, db, "a", 4)
	before := build(t, st, scAll)
	ls, err := Memo(context.Background(), st, db, scAll, wkFrom, wkTo)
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
