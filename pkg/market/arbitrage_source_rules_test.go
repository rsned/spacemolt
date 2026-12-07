package market

import (
	"context"
	"testing"
	"time"
)

// book is one order for writeBooks.
type book struct {
	itemID, side string
	price, qty   float64
}

// writeBooks writes one snapshot holding all of orders at stationID. A
// station's snapshot replaces its earlier one, so every item a test needs at
// a station must go in the same call.
func writeBooks(t *testing.T, c *Collector, stationID string, orders ...book) {
	t.Helper()
	now := time.Now().UTC()
	snap := MarketSnapshot{StationID: stationID, StationName: stationID, SystemID: "sys_" + stationID, SystemName: stationID, CapturedAt: now}
	for _, o := range orders {
		snap.Orders = append(snap.Orders, Order{StationID: stationID, ItemID: o.itemID, ItemName: o.itemID, Side: o.side, PriceEach: o.price, Quantity: o.qty, CapturedAt: now})
	}
	if err := c.WriteSnapshot(context.Background(), snap); err != nil {
		t.Fatalf("WriteSnapshot %s: %v", stationID, err)
	}
}

// oppSources returns the from_station_id of every opportunity for itemID.
func oppSources(t *testing.T, c *Collector, itemID string) map[string]bool {
	t.Helper()
	rows, err := c.db.Query(`SELECT from_station_id FROM arbitrage_opportunities WHERE item_id = ?`, itemID)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]bool{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatalf("scan: %v", err)
		}
		out[s] = true
	}
	return out
}

// Contraband can only be bought at a stronghold or Treasure Cache. An ask
// anywhere else (live 2026-12-04: craftsman-1's own listings at Nebula empire
// stations, bought out by station managers) sent haulers 12-23 jumps to a
// source that was gone on arrival.
func TestScanArbitrageContrabandOnlyFromAllowedSources(t *testing.T) {
	c := openArbDB(t)
	writeBooks(t, c, "empire_stn", book{"ghost_rounds", "sell", 50000, 5})
	writeBooks(t, c, "stronghold_stn", book{"ghost_rounds", "sell", 55000, 5})
	writeBooks(t, c, "buyer_stn", book{"ghost_rounds", "buy", 160000, 5})

	_, err := c.ScanArbitrage(context.Background(), ScanOptions{
		MinProfit: 1, MinPrice: 1, MinQuantity: 1, ExpiresIn: time.Hour,
		ContrabandItems:   map[string]bool{"ghost_rounds": true},
		ContrabandSources: map[string]bool{"stronghold_stn": true},
	})
	if err != nil {
		t.Fatalf("ScanArbitrage: %v", err)
	}
	got := oppSources(t, c, "ghost_rounds")
	if got["empire_stn"] {
		t.Errorf("contraband sourced at a non-stronghold station: %v", got)
	}
	if !got["stronghold_stn"] {
		t.Errorf("contraband from an allowed source was dropped: %v", got)
	}
}

func TestScanArbitrageContrabandRuleLeavesOtherItemsAlone(t *testing.T) {
	c := openArbDB(t)
	writeBooks(t, c, "empire_stn", book{"iron_ore", "sell", 5, 100})
	writeBooks(t, c, "buyer_stn", book{"iron_ore", "buy", 9, 100})

	_, err := c.ScanArbitrage(context.Background(), ScanOptions{
		MinProfit: 1, MinPrice: 1, MinQuantity: 1, ExpiresIn: time.Hour,
		ContrabandItems:   map[string]bool{"ghost_rounds": true},
		ContrabandSources: map[string]bool{"stronghold_stn": true},
	})
	if err != nil {
		t.Fatalf("ScanArbitrage: %v", err)
	}
	if got := oppSources(t, c, "iron_ore"); !got["empire_stn"] {
		t.Errorf("non-contraband item was filtered by the contraband rule: %v", got)
	}
}

func TestScanArbitrageExcludeItems(t *testing.T) {
	c := openArbDB(t)
	writeBooks(t, c, "src_stn", book{"nebula_stellar_vintage", "sell", 200000, 2}, book{"iron_ore", "sell", 5, 100})
	writeBooks(t, c, "dst_stn", book{"nebula_stellar_vintage", "buy", 450000, 2}, book{"iron_ore", "buy", 9, 100})

	_, err := c.ScanArbitrage(context.Background(), ScanOptions{
		MinProfit: 1, MinPrice: 1, MinQuantity: 1, ExpiresIn: time.Hour,
		ExcludeItems: map[string]bool{"nebula_stellar_vintage": true},
	})
	if err != nil {
		t.Fatalf("ScanArbitrage: %v", err)
	}
	if got := oppSources(t, c, "nebula_stellar_vintage"); len(got) != 0 {
		t.Errorf("excluded item still produced opportunities: %v", got)
	}
	if got := oppSources(t, c, "iron_ore"); !got["src_stn"] {
		t.Errorf("exclusion dropped an unrelated item: %v", got)
	}
}
