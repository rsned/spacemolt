package pnl

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestMatchTrades(t *testing.T) {
	d := func(day, hour int) time.Time { return time.Date(2026, 12, day, hour, 0, 0, 0, time.UTC) }
	w := World{Actors: map[string]Actor{
		"p1": {PlayerID: "p1", AgentID: "trader-1", FactionID: "F1", Fleet: "haul"},
		"p2": {PlayerID: "p2", AgentID: "miner-1", FactionID: "F1", Fleet: "mining"},
	}}
	fills := []tradeFill{
		{player: "p1", item: "ore", at: d(1, 1), buy: true, units: 100, total: 1000}, // lot A, 10 each
		{player: "p1", item: "ore", at: d(1, 2), buy: true, units: 100, total: 2000}, // lot B, 20 each
		{player: "p1", item: "ore", at: d(2, 1), units: 150, total: 4500},            // 100 of A + 50 of B at 30
		{player: "p1", item: "steel", at: d(2, 2), buy: true, units: 10, total: 500}, // never sold, old at asOf: kept
		{player: "p1", item: "ore", at: d(10, 1), units: 80, total: 2400},            // B's last 50 expired: own stock
		{player: "p2", item: "ore", at: d(2, 3), units: 40, total: 400},              // p1's lots are not p2's
		{player: "p1", item: "fuel", at: d(19, 1), buy: true, units: 5, total: 50},   // young at asOf: open
		{player: "p1", item: "fuel", at: d(19, 2), buy: true, units: 0, total: 0},    // ignored
	}
	got := map[string]TradeRow{}
	for _, r := range MatchTrades(fills, w, d(20, 0)) {
		got[r.Day+"/"+r.AgentID+"/"+r.Kind] = r
	}
	want := map[string][3]float64{ // units, proceeds, cost
		"2026-12-02/trader-1/resold":    {150, 4500, 2000},
		"2026-12-01/trader-1/kept":      {50, 0, 1000},
		"2026-12-02/trader-1/kept":      {10, 0, 500},
		"2026-12-10/trader-1/own_stock": {80, 2400, 0},
		"2026-12-02/miner-1/own_stock":  {40, 400, 0},
		"2026-12-19/trader-1/open":      {5, 0, 50},
	}
	if len(got) != len(want) {
		t.Errorf("got %d rows %+v, want %d", len(got), got, len(want))
	}
	for k, v := range want {
		r, ok := got[k]
		if !ok || r.Units != v[0] || r.Proceeds != v[1] || r.Cost != v[2] {
			t.Errorf("%s = %+v (found %v), want units %v proceeds %v cost %v", k, r, ok, v[0], v[1], v[2])
		}
	}
	if r := got["2026-12-02/trader-1/resold"]; r.Fleet != "haul" || r.FactionID != "F1" {
		t.Errorf("resold row carries %q/%q", r.Fleet, r.FactionID)
	}
}

func TestTradesBreakdownByScope(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "pnl.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	ctx := context.Background()
	rows := []TradeRow{
		{Day: "2026-12-21", PlayerID: "p1", AgentID: "a1", FactionID: "F1", Fleet: "haul", Kind: TradeResold, Units: 10, Proceeds: 300, Cost: 200},
		{Day: "2026-12-22", PlayerID: "p2", AgentID: "a2", FactionID: "F1", Fleet: "haul", Kind: TradeResold, Units: 10, Proceeds: 100, Cost: 150},
		{Day: "2026-12-22", PlayerID: "p3", AgentID: "a3", FactionID: "F2", Fleet: "mb", Kind: TradeResold, Units: 1, Proceeds: 1000, Cost: 400},
		{Day: "2026-12-22", PlayerID: "p1", AgentID: "a1", FactionID: "F1", Fleet: "haul", Kind: TradeKept, Units: 5, Cost: 70},
		{Day: "2026-12-23", PlayerID: "p4", AgentID: "a4", FactionID: "F1", Fleet: "mining", Kind: TradeOwnStock, Units: 5, Proceeds: 90},
		{Day: "2026-12-27", PlayerID: "p1", AgentID: "a1", FactionID: "F1", Fleet: "haul", Kind: TradeOpen, Units: 5, Cost: 20},
		{Day: "2026-12-28", PlayerID: "p1", AgentID: "a1", FactionID: "F1", Fleet: "haul", Kind: TradeResold, Units: 1, Proceeds: 9999, Cost: 1}, // next week
	}
	if err = st.ReplaceTrades(ctx, rows); err != nil {
		t.Fatal(err)
	}
	if err = st.ReplaceTrades(ctx, rows); err != nil { // a second roll replaces, never doubles
		t.Fatal(err)
	}
	from, to := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)

	all, err := Trades(ctx, st, Scope{All: true}, from, to)
	if err != nil || all == nil {
		t.Fatalf("all: %v %v", all, err)
	}
	if tt := all.Total; tt.ResoldProceeds != 1400 || tt.ResoldCost != 750 || tt.ResoldProfit != 650 || tt.Agents != 3 ||
		tt.OwnStock != 90 || tt.Kept != 70 || tt.Open != 20 {
		t.Errorf("all total = %+v", tt)
	}
	if len(all.ByFleet) != 3 || all.ByFleet[0].Fleet != "mb" || all.ByFleet[1].Fleet != "haul" || all.ByFleet[1].Agents != 2 || all.ByFleet[1].ResoldProfit != 50 {
		t.Errorf("by fleet = %+v", all.ByFleet)
	}

	f1, err := Trades(ctx, st, Scope{FactionID: "F1"}, from, to)
	if err != nil || f1 == nil || f1.Total.ResoldProfit != 50 || f1.Total.Agents != 2 {
		t.Errorf("F1 = %+v %v", f1, err)
	}
	none, err := Trades(ctx, st, Scope{FactionID: "F9"}, from, to)
	if err != nil || none != nil {
		t.Errorf("F9 = %+v %v, want nil", none, err)
	}
}
