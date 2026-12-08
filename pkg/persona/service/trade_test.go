package service

import (
	"database/sql"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestTradeLeads(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	for _, q := range []string{
		`CREATE TABLE stations (station_id TEXT, station_name TEXT, system_id TEXT)`,
		`CREATE TABLE items (item_id TEXT, item_name TEXT, category TEXT)`,
		`CREATE TABLE arbitrage_opportunities (from_station_id TEXT, to_station_id TEXT, item_id TEXT,
			action_type TEXT, buy_price REAL, sell_price REAL, quantity REAL, gross_profit REAL,
			status TEXT, expires_at TEXT)`,
		`INSERT INTO stations VALUES ('ge','Grand Exchange','haven'),('vr','Voss Redoubt','voss'),('tc','Trading Post','cache')`,
		`INSERT INTO items VALUES ('ti','Titanium Ore','ore'),('gr','Ghost Rounds','contraband'),('lh','Liquid Hydrogen','refined')`,
		`INSERT INTO arbitrage_opportunities VALUES
			('ge','vr','ti','buy_then_sell',366.06,407,363,14000,'available','2026-12-08T14:00:00Z'),
			('ge','tc','ti','buy_then_sell',345.7,406,227,13000,'available','2026-12-08T14:00:00Z'),
			('ge','vr','gr','buy_then_sell',89182,137934,1,48000,'available','2026-12-08T14:00:00Z'),
			('ge','vr','lh','buy_then_sell',33,37,4274,9000,'available','2026-12-08T14:00:00Z'),
			('ge','vr','lh','buy_then_sell',30,39,10,99000,'expired','2026-12-08T14:00:00Z'),
			('ge','vr','lh','buy_then_sell',30,39,10,99000,'available','2026-12-08T01:00:00Z'),
			('tc','vr','lh','buy_then_sell',31,37,50,99000,'available','2026-12-08T14:00:00Z')`,
	} {
		if _, err = db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	got, err := tradeLeads(db, "haven", now, 2)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"363 Titanium Ore at Grand Exchange for 366 cr each; Voss Redoubt pays 407 cr",
		"4274 Liquid Hydrogen at Grand Exchange for 33 cr each; Voss Redoubt pays 37 cr",
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("leads = %q, want %q", got, want)
	}
	if got, err := tradeLeads(db, "nowhere", now, 2); err != nil || len(got) != 0 {
		t.Fatalf("unknown system: %q %v", got, err)
	}
	if got, err := tradeLeads(nil, "haven", now, 2); err != nil || got != nil {
		t.Fatalf("nil db: %q %v", got, err)
	}
}
