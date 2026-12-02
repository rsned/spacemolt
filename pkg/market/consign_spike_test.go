package market

import (
	"context"
	"database/sql"
	"maps"
	"slices"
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

// seedSpikeRow writes a market_spikes row for item at station.
func seedSpikeRow(t *testing.T, c *Collector, item, station, status string, consignable bool, minValue float64, lastSeen time.Time) {
	t.Helper()
	ls := lastSeen.UTC().Format(time.RFC3339)
	if _, err := c.db.Exec(`INSERT INTO market_spikes (item_id, station_id, kind, bid, depth, baseline, ratio, peak_bid,
		consignable, min_value, status, first_seen, last_seen) VALUES (?,?,'shortage',10000,30,100,100,10000,?,?,?,?,?)
		ON CONFLICT(item_id, station_id) DO UPDATE SET status=excluded.status, consignable=excluded.consignable,
		  min_value=excluded.min_value, last_seen=excluded.last_seen`,
		item, station, consignable, minValue, status, ls, ls); err != nil {
		t.Fatalf("seed spike: %v", err)
	}
}

// seedSecondBidder adds a second station bidding for item.
func seedSecondBidder(t *testing.T, c *Collector, item string, price, qty float64) {
	t.Helper()
	now := time.Now().UTC()
	if err := c.WriteSnapshot(context.Background(), MarketSnapshot{
		StationID: "other_dock", StationName: "Other Dock", SystemID: "sysO", SystemName: "Other", CapturedAt: now,
		Orders: []Order{{StationID: "other_dock", ItemID: item, Side: "buy", PriceEach: price, Quantity: qty, CapturedAt: now}},
	}); err != nil {
		t.Fatalf("WriteSnapshot other: %v", err)
	}
}

// spikeScan seeds two bidders for X (factory_belt 10,000 x30 and other_dock
// 9,000 x30), a stock report of 30 X with the given spike mark, then scans
// with opts and returns the consigned routes' destinations.
func spikeScan(t *testing.T, spikeMarked bool, opts ScanOptions) []string {
	t.Helper()
	ctx := context.Background()
	c := openArbDB(t)
	seedConsignBook(t, c, "X", Order{PriceEach: 10000, Quantity: 30})
	seedSecondBidder(t, c, "X", 9000, 30)
	st := alhenaStock(30, time.Now().UTC())
	st.ItemID, st.Spike = "X", spikeMarked
	if err := c.UpsertConsignStock(ctx, st); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ScanArbitrage(ctx, opts); err != nil {
		t.Fatal(err)
	}
	var dsts []string
	for _, o := range consignedRows(t, c) {
		dsts = append(dsts, o.ToStationID)
	}
	slices.Sort(dsts)
	return dsts
}

var spikeBaseOpts = ScanOptions{MinProfit: 5000, MinPrice: 1, MinQuantity: 1, ExpiresIn: time.Hour}

// Path a/b: a spike-marked report whose spike is no longer active (ended, or
// the active set could not be read) is never routed at the ordinary floor.
func TestConsignSpikeRowSkippedWithoutActiveSpike(t *testing.T) {
	if got := spikeScan(t, true, spikeBaseOpts); len(got) != 0 {
		t.Fatalf("spike-marked stock with no active spike routed to %v", got)
	}
	opts := spikeBaseOpts
	opts.Spikes = map[string]SpikeRoute{"Y": {MinValue: 1, Stations: map[string]bool{"factory_belt": true}}}
	if got := spikeScan(t, true, opts); len(got) != 0 {
		t.Fatalf("spike-marked X routed on another item's spike: %v", got)
	}
}

// Path d: while the spike is active, spike-marked stock goes only to the
// stations whose spike is active, never to an ordinary bidder.
func TestConsignSpikeRowOnlyToActiveSpikeStations(t *testing.T) {
	opts := spikeBaseOpts
	opts.Spikes = map[string]SpikeRoute{"X": {MinValue: 200000, Stations: map[string]bool{"factory_belt": true}}}
	got := spikeScan(t, true, opts)
	if !slices.Equal(got, []string{"factory_belt"}) {
		t.Fatalf("destinations = %v, want only the spike station factory_belt", got)
	}
}

// A spike-marked route must clear the spike floor, not MinProfit.
func TestConsignSpikeRowUsesSpikeFloor(t *testing.T) {
	opts := spikeBaseOpts
	opts.Spikes = map[string]SpikeRoute{"X": {MinValue: 500000, Stations: map[string]bool{"factory_belt": true}}}
	if got := spikeScan(t, true, opts); len(got) != 0 {
		t.Fatalf("300k route under a 500k spike floor routed to %v", got)
	}
}

// Important 1: an explicit consign_offer (spike=0) for an item that also has
// an active spike keeps the ordinary floor and every destination.
func TestConsignExplicitOfferIgnoresSpikeFloorAndStations(t *testing.T) {
	opts := spikeBaseOpts
	opts.Spikes = map[string]SpikeRoute{"X": {MinValue: 500000, Stations: map[string]bool{"factory_belt": true}}}
	got := spikeScan(t, false, opts)
	if !slices.Equal(got, []string{"factory_belt", "other_dock"}) {
		t.Fatalf("explicit offer destinations = %v, want both bidders at the ordinary floor", got)
	}
	if got := spikeScan(t, false, spikeBaseOpts); !slices.Equal(got, []string{"factory_belt", "other_dock"}) {
		t.Fatalf("explicit offer without spikes = %v", got)
	}
}

// Claim time: a spike-marked consigned route is refused once its destination
// is no longer an active consignable spike for the item.
func TestAdmitConsignClaim_RefusesEndedSpike(t *testing.T) {
	ctx := context.Background()
	setup := func(spike bool) (*Collector, int) {
		c := newTestCollector(t)
		st := alhenaStock(500, time.Now().UTC().Add(-time.Minute))
		st.Spike = spike
		if err := c.UpsertConsignStock(ctx, st); err != nil {
			t.Fatal(err)
		}
		return c, seedConsignRoute(t, c, "dst_a", 500)
	}
	book := BookKey{"adamantite_ore", "voss_redoubt"}
	admit := func(c *Collector, id int) AdmitResult {
		r, err := c.AdmitConsignClaim(ctx, book, []BookCandidate{{id, "dst_a"}}, "h1", 100, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	c, id := setup(true)
	if r := admit(c, id); r.OK {
		t.Fatalf("no spike row: admitted %+v", r)
	}
	c, id = setup(true)
	seedSpikeRow(t, c, "adamantite_ore", "dst_a", "gone", true, 1, time.Now())
	if r := admit(c, id); r.OK {
		t.Fatalf("gone spike: admitted %+v", r)
	}
	c, id = setup(true)
	seedSpikeRow(t, c, "adamantite_ore", "dst_b", "active", true, 1, time.Now())
	if r := admit(c, id); r.OK {
		t.Fatalf("spike at another station: admitted %+v", r)
	}
	c, id = setup(true)
	seedSpikeRow(t, c, "adamantite_ore", "dst_a", "active", false, 1, time.Now())
	if r := admit(c, id); r.OK {
		t.Fatalf("non-consignable spike: admitted %+v", r)
	}
	c, id = setup(true)
	seedSpikeRow(t, c, "adamantite_ore", "dst_a", "active", true, 1, time.Now().Add(-31*time.Minute))
	if r := admit(c, id); r.OK {
		t.Fatalf("stale spike: admitted %+v", r)
	}
	c, id = setup(true)
	seedSpikeRow(t, c, "adamantite_ore", "dst_a", "active", true, 1, time.Now())
	if r := admit(c, id); !r.OK {
		t.Fatalf("active spike: refused %+v", r)
	}
	c, id = setup(false)
	if r := admit(c, id); !r.OK {
		t.Fatalf("explicit offer: refused %+v", r)
	}
}

// ActiveConsignSpikes returns item -> {max min_value, active stations} for
// active, consignable rows seen within 30 minutes.
func TestActiveConsignSpikes(t *testing.T) {
	c := openArbDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	seedSpikeRow(t, c, "X", "s1", "active", true, 500000, now)
	seedSpikeRow(t, c, "X", "s2", "active", true, 600000, now.Add(-10*time.Minute))
	seedSpikeRow(t, c, "X", "s3", "gone", true, 500000, now)
	seedSpikeRow(t, c, "X", "s4", "active", true, 500000, now.Add(-31*time.Minute))
	seedSpikeRow(t, c, "Y", "s1", "active", false, 500000, now)
	got, err := c.ActiveConsignSpikes(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]SpikeRoute{"X": {MinValue: 600000, Stations: map[string]bool{"s1": true, "s2": true}}}
	if len(got) != 1 || got["X"].MinValue != want["X"].MinValue || !maps.Equal(got["X"].Stations, want["X"].Stations) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
