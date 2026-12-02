package market

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func openSpikeDB(t *testing.T) *Collector {
	t.Helper()
	c, err := Open(Config{DBPath: filepath.Join(t.TempDir(), "spike.db")})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func snap(t *testing.T, c *Collector, station string, at time.Time, orders ...Order) {
	t.Helper()
	for i := range orders {
		orders[i].StationID = station
		orders[i].CapturedAt = at
		if orders[i].Side == "" {
			orders[i].Side = "buy"
		}
	}
	err := c.WriteSnapshot(context.Background(), MarketSnapshot{
		StationID: station, StationName: station, SystemID: "sys", SystemName: "sys",
		CapturedAt: at, Orders: orders,
	})
	if err != nil {
		t.Fatalf("WriteSnapshot: %v", err)
	}
}

func TestCurrentStationBidsTopLevelStationOnly(t *testing.T) {
	c := openSpikeDB(t)
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	snap(t, c, "stn", at,
		Order{ItemID: "a", PriceEach: 5000, Quantity: 2, Source: "station"},
		Order{ItemID: "a", PriceEach: 4000, Quantity: 9, Source: "station"},
		Order{ItemID: "a", PriceEach: 9000, Quantity: 1, Source: "worker"},
		Order{ItemID: "a", PriceEach: 100000, Quantity: 1, Side: "sell", Source: "station"},
		Order{ItemID: "b", PriceEach: 500, Quantity: 1, Source: "station"},
	)
	got, err := c.CurrentStationBids(context.Background(), 1000)
	if err != nil {
		t.Fatal(err)
	}
	want := StationBid{ItemID: "a", StationID: "stn", Price: 5000, Depth: 2}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("got %+v want [%+v]", got, want)
	}
}

func TestCurrentStationBidsDropsVanishedOrder(t *testing.T) {
	c := openSpikeDB(t)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	snap(t, c, "x", t0,
		Order{ItemID: "a", PriceEach: 5000, Quantity: 1, Source: "station"},
		Order{ItemID: "b", PriceEach: 6000, Quantity: 1, Source: "station"})
	snap(t, c, "x", t0.Add(10*time.Minute),
		Order{ItemID: "b", PriceEach: 6000, Quantity: 1, Source: "station"})
	got, err := c.CurrentStationBids(context.Background(), 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ItemID != "b" {
		t.Fatalf("got %+v, want only b", got)
	}
}

func TestDailyMaxBidsGroupsByUTCDay(t *testing.T) {
	c := openSpikeDB(t)
	for i, p := range []float64{10, 30, 20} {
		b := time.Date(2026, 11, 30, 5+i, 0, 0, 0, time.UTC)
		snap(t, c, "s", b, Order{ItemID: "a", PriceEach: p, Quantity: 1, Source: "station"})
	}
	snap(t, c, "s", time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC), Order{ItemID: "a", PriceEach: 99, Quantity: 1})
	got, err := c.DailyMaxBids(context.Background(), []string{"a"}, "2026-11-30", "2026-12-01")
	if err != nil {
		t.Fatal(err)
	}
	if len(got["a"]) != 1 || got["a"][0] != (DailyMax{Day: "2026-11-30", Price: 30}) {
		t.Fatalf("got %+v", got)
	}
}

var spikeNow = time.Date(2026, 12, 1, 23, 3, 30, 0, time.UTC)

func TestRecordSpikesAlertsOnlyWhenOperatorHolds(t *testing.T) {
	c := openSpikeDB(t)
	spikes := []Spike{
		{ItemID: "heavy_mass_driver", StationID: "blood_forge_smelting_works", Kind: "blocker", Bid: 637079, Depth: 1, Baseline: 23, Ratio: 27699.5},
		{ItemID: "other", StationID: "s2", Kind: "shortage", Bid: 9000, Depth: 5, Baseline: 100, Ratio: 90},
	}
	hold := map[string]SpikeHoldings{
		"heavy_mass_driver": {Operator: 11, Fleet: 11, OperatorLocs: "11 @ frontier_station"},
	}
	al, err := c.RecordSpikes(context.Background(), spikes, hold, DefaultSpikeOptions(), spikeNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(al) != 1 {
		t.Fatalf("alerts = %d, want 1", len(al))
	}
	want := "2026-12-01T23:03Z SPIKE blocker heavy_mass_driver 637,079 x1 @ blood_forge_smelting_works (27,699x) — craftsman-1 holds 11 @ frontier_station"
	if al[0].Line != want {
		t.Fatalf("line:\n got %q\nwant %q", al[0].Line, want)
	}
}

func TestRecordSpikesReAlertsAtFiftyPercentRise(t *testing.T) {
	c := openSpikeDB(t)
	ctx := context.Background()
	hold := map[string]SpikeHoldings{"i": {Operator: 3, Fleet: 3, OperatorLocs: "3 @ x"}}
	rec := func(bid float64, min int) int {
		sp := []Spike{{ItemID: "i", StationID: "s", Kind: "shortage", Bid: bid, Depth: 1, Baseline: 10, Ratio: bid / 10}}
		al, err := c.RecordSpikes(ctx, sp, hold, DefaultSpikeOptions(), spikeNow.Add(time.Duration(min)*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		return len(al)
	}
	if n := rec(100000, 0); n != 1 {
		t.Fatalf("first alerts=%d", n)
	}
	if n := rec(140000, 10); n != 0 {
		t.Fatalf("140k alerts=%d", n)
	}
	if n := rec(150000, 20); n != 1 {
		t.Fatalf("150k alerts=%d", n)
	}
}

func TestRecordSpikesAlertsWhenOperatorHoldingsAppearLater(t *testing.T) {
	c := openSpikeDB(t)
	ctx := context.Background()
	sp := []Spike{{ItemID: "i", StationID: "s", Kind: "shortage", Bid: 5000, Depth: 1, Baseline: 10, Ratio: 500}}
	al, err := c.RecordSpikes(ctx, sp, map[string]SpikeHoldings{"i": {Fleet: 4}}, DefaultSpikeOptions(), spikeNow)
	if err != nil || len(al) != 0 {
		t.Fatalf("al=%v err=%v", al, err)
	}
	hold := map[string]SpikeHoldings{"i": {Operator: 1, Fleet: 4, OperatorLocs: "1 @ x"}}
	al, err = c.RecordSpikes(ctx, sp, hold, DefaultSpikeOptions(), spikeNow.Add(time.Minute))
	if err != nil || len(al) != 1 {
		t.Fatalf("al=%v err=%v", al, err)
	}
}

func TestRecordSpikesMarksGone(t *testing.T) {
	c := openSpikeDB(t)
	ctx := context.Background()
	sp := []Spike{{ItemID: "i", StationID: "s", Kind: "shortage", Bid: 5000, Depth: 1, Baseline: 10, Ratio: 500}}
	if _, err := c.RecordSpikes(ctx, sp, nil, DefaultSpikeOptions(), spikeNow); err != nil {
		t.Fatal(err)
	}
	act, err := c.ActiveSpikes(ctx)
	if err != nil || len(act) != 1 {
		t.Fatalf("active=%v err=%v", act, err)
	}
	if _, err = c.RecordSpikes(ctx, nil, nil, DefaultSpikeOptions(), spikeNow.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	var status string
	if err = c.db.QueryRow(`SELECT status FROM market_spikes WHERE item_id='i'`).Scan(&status); err != nil || status != "gone" {
		t.Fatalf("status=%q err=%v", status, err)
	}
	if act, _ = c.ActiveSpikes(ctx); len(act) != 0 {
		t.Fatalf("active=%v", act)
	}
}

func TestConsignableUsesFleetUnitsAndDepth(t *testing.T) {
	c := openSpikeDB(t)
	ctx := context.Background()
	sp := []Spike{
		{ItemID: "big", StationID: "s", Kind: "shortage", Bid: 227027, Depth: 30, Baseline: 100, Ratio: 2270},
		{ItemID: "small", StationID: "s", Kind: "shortage", Bid: 17577, Depth: 1, Baseline: 10, Ratio: 1757},
	}
	hold := map[string]SpikeHoldings{"big": {Fleet: 86}, "small": {Fleet: 243}}
	if _, err := c.RecordSpikes(ctx, sp, hold, DefaultSpikeOptions(), spikeNow); err != nil {
		t.Fatal(err)
	}
	act, err := c.ActiveSpikes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, r := range act {
		got[r.ItemID] = r.Consignable
	}
	if !got["big"] || got["small"] {
		t.Fatalf("consignable = %v", got)
	}
	items, err := c.ActiveSpikeItems(ctx, spikeNow)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := items["big"]; !ok || v != 500000 || len(items) != 1 {
		t.Fatalf("items = %v", items)
	}
}

func TestActiveSpikeItemsIgnoresStaleRows(t *testing.T) {
	c := openSpikeDB(t)
	ctx := context.Background()
	sp := []Spike{{ItemID: "i", StationID: "s", Kind: "shortage", Bid: 227027, Depth: 30, Baseline: 100, Ratio: 2270}}
	hold := map[string]SpikeHoldings{"i": {Fleet: 86}}
	if _, err := c.RecordSpikes(ctx, sp, hold, DefaultSpikeOptions(), spikeNow); err != nil {
		t.Fatal(err)
	}
	if m, _ := c.ActiveSpikeItems(ctx, spikeNow.Add(29*time.Minute)); len(m) != 1 {
		t.Fatalf("fresh: %v", m)
	}
	if m, _ := c.ActiveSpikeItems(ctx, spikeNow.Add(31*time.Minute)); len(m) != 0 {
		t.Fatalf("stale: %v", m)
	}
}

func TestCurrentStationBidsDepthNotDoubleCountedAcrossCaptures(t *testing.T) {
	c := openSpikeDB(t)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	o := Order{ItemID: "a", PriceEach: 5000, Quantity: 1, Source: "station"}
	snap(t, c, "stn", t0, o)
	snap(t, c, "stn", t0.Add(2*time.Minute), o)
	got, err := c.CurrentStationBids(context.Background(), 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Depth != 1 {
		t.Fatalf("got %+v, want depth 1", got)
	}
}

func TestCurrentStationBidsSumsSamePriceWithinOneCapture(t *testing.T) {
	c := openSpikeDB(t)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	snap(t, c, "stn", t0,
		Order{ItemID: "a", PriceEach: 5000, Quantity: 2, Source: "station"},
		Order{ItemID: "a", PriceEach: 5000, Quantity: 3, Source: "station"})
	got, err := c.CurrentStationBids(context.Background(), 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Depth != 5 {
		t.Fatalf("got %+v, want depth 5", got)
	}
}

func TestCurrentStationBidsFilledTopOrderNotResurrected(t *testing.T) {
	c := openSpikeDB(t)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	snap(t, c, "stn", t0, Order{ItemID: "a", PriceEach: 9000, Quantity: 1, Source: "station"},
		Order{ItemID: "a", PriceEach: 4000, Quantity: 1, Source: "station"})
	snap(t, c, "stn", t0.Add(2*time.Minute), Order{ItemID: "a", PriceEach: 4000, Quantity: 1, Source: "station"})
	got, err := c.CurrentStationBids(context.Background(), 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Price != 4000 || got[0].Depth != 1 {
		t.Fatalf("got %+v, want 4000 x1", got)
	}
}
