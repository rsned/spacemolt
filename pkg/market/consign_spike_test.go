package market

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

// A consign_stock table from before spike-marked reports gains the spike
// column on open, defaulting existing rows to explicit (0).
func TestRunMigrations_AddsConsignStockSpikeColumn(t *testing.T) {
	t.Parallel()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`CREATE TABLE consign_stock (
		holder TEXT NOT NULL, station_id TEXT NOT NULL, base_id TEXT NOT NULL, item_id TEXT NOT NULL,
		units REAL NOT NULL, updated_at TEXT NOT NULL, PRIMARY KEY (holder, station_id, item_id))`); err != nil {
		t.Fatalf("old table: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO consign_stock VALUES ('h','s','b','i',5,'2026-12-01T00:00:00Z')`); err != nil {
		t.Fatalf("old row: %v", err)
	}
	if err := runMigrations(db); err != nil {
		t.Fatalf("runMigrations: %v", err)
	}
	var spike int
	if err := db.QueryRow(`SELECT spike FROM consign_stock WHERE holder='h'`).Scan(&spike); err != nil {
		t.Fatalf("read spike: %v", err)
	}
	if spike != 0 {
		t.Fatalf("old row spike = %d, want 0", spike)
	}
}

func consignSpikeFlag(t *testing.T, c *Collector, item string) int {
	t.Helper()
	var spike int
	if err := c.db.QueryRow(`SELECT spike FROM consign_stock WHERE item_id=?`, item).Scan(&spike); err != nil {
		t.Fatalf("read spike flag: %v", err)
	}
	return spike
}

// The report's spike flag is stored, and a later report replaces it: an item
// the worker now lists explicitly is no longer spike-only.
func TestUpsertConsignStockRecordsSpikeFlag(t *testing.T) {
	c := openArbDB(t)
	ctx := context.Background()
	st := alhenaStock(30, time.Now().UTC())
	st.Spike = true
	if err := c.UpsertConsignStock(ctx, st); err != nil {
		t.Fatal(err)
	}
	if got := consignSpikeFlag(t, c, st.ItemID); got != 1 {
		t.Fatalf("spike = %d, want 1", got)
	}
	st.Spike = false
	if err := c.UpsertConsignStock(ctx, st); err != nil {
		t.Fatal(err)
	}
	if got := consignSpikeFlag(t, c, st.ItemID); got != 0 {
		t.Fatalf("spike after explicit report = %d, want 0", got)
	}
}
