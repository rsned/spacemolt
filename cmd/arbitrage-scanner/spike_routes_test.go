package main

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/market"
)

type fakeSpikeRoutes struct {
	routes map[string]market.SpikeRoute
	err    error
	calls  int
}

func (f *fakeSpikeRoutes) ActiveConsignSpikes(context.Context, time.Time) (map[string]market.SpikeRoute, error) {
	f.calls++
	return f.routes, f.err
}

// Path b: a failed active-spike read yields an empty (non-nil) set, so every
// spike-marked consign row is skipped that cycle rather than routed at the
// ordinary floor; the error is reported.
func TestLoadSpikeRoutesReadFailureIsEmpty(t *testing.T) {
	var log bytes.Buffer
	src := &fakeSpikeRoutes{err: errors.New("database is locked"),
		routes: map[string]market.SpikeRoute{"X": {MinValue: 1, Stations: map[string]bool{"s": true}}}}
	got := loadSpikeRoutes(context.Background(), src, false, &log)
	if got == nil || len(got) != 0 {
		t.Fatalf("routes on read failure = %#v, want empty non-nil", got)
	}
	if !strings.Contains(log.String(), "database is locked") {
		t.Fatalf("log = %q, want the read error", log.String())
	}
}

// --no-spikes: spike-marked rows are never routed, and market_spikes is not read.
func TestLoadSpikeRoutesNoSpikesIsEmpty(t *testing.T) {
	src := &fakeSpikeRoutes{routes: map[string]market.SpikeRoute{"X": {MinValue: 1, Stations: map[string]bool{"s": true}}}}
	got := loadSpikeRoutes(context.Background(), src, true, &bytes.Buffer{})
	if got == nil || len(got) != 0 || src.calls != 0 {
		t.Fatalf("routes = %#v calls = %d, want empty and no read", got, src.calls)
	}
}

func TestLoadSpikeRoutesPassesActiveSet(t *testing.T) {
	want := map[string]market.SpikeRoute{"X": {MinValue: 5e5, Stations: map[string]bool{"s": true}}}
	got := loadSpikeRoutes(context.Background(), &fakeSpikeRoutes{routes: want}, false, &bytes.Buffer{})
	if len(got) != 1 || got["X"].MinValue != 5e5 || !got["X"].Stations["s"] {
		t.Fatalf("routes = %#v", got)
	}
}

// seedSpikeScanDB writes a market.db where X is bid at factory_belt (100,000
// x30, an active consignable spike) and other_dock (90,000 x30, ordinary),
// and a collector reports 30 X at voss_redoubt as spike-only stock.
func seedSpikeScanDB(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "market.db")
	c, err := market.Open(market.Config{DBPath: path})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	now := time.Now().UTC()
	for _, st := range []struct {
		id    string
		price float64
	}{{"voss_redoubt", 0}, {"factory_belt", 100000}, {"other_dock", 90000}} {
		snap := market.MarketSnapshot{StationID: st.id, StationName: st.id, SystemID: "sys_" + st.id, SystemName: st.id, CapturedAt: now}
		if st.price > 0 {
			snap.Orders = []market.Order{{StationID: st.id, ItemID: "X", Side: "buy", Source: "station",
				PriceEach: st.price, Quantity: 30, CapturedAt: now}}
		}
		if err := c.WriteSnapshot(ctx, snap); err != nil {
			t.Fatal(err)
		}
	}
	spikes := []market.Spike{{ItemID: "X", StationID: "factory_belt", Kind: "shortage", Bid: 100000, Depth: 30, Baseline: 100, Ratio: 1000}}
	if _, err := c.RecordSpikes(ctx, spikes, map[string]market.SpikeHoldings{"X": {Fleet: 30}},
		market.DefaultSpikeOptions(), now); err != nil {
		t.Fatal(err)
	}
	if err := c.UpsertConsignStock(ctx, market.ConsignStock{Holder: "miningbot_0000", StationID: "voss_redoubt",
		BaseID: "voss_redoubt_station", ItemID: "X", Units: 30, UpdatedAt: now, Spike: true}); err != nil {
		t.Fatal(err)
	}
	return path
}

func consignedDests(t *testing.T, path string) []string {
	t.Helper()
	c, err := market.Open(market.Config{DBPath: path})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	opps, err := c.GetOpportunities(context.Background(), "available", 100)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, o := range opps {
		if o.IsConsigned() {
			out = append(out, o.ToStationID)
		}
	}
	slices.Sort(out)
	return out
}

// Path c: the one-shot scan loads the active spikes like watch does, so
// spike-only stock routes to the spike station only.
func TestRunScanRoutesSpikeStockOnlyToSpikeStation(t *testing.T) {
	path := seedSpikeScanDB(t)
	cfg := defaultScanArgs()
	cfg.dbPath = path
	cfg.kbPath = "" // no knowledge base in this fixture
	if err := runScan(cfg); err != nil {
		t.Fatal(err)
	}
	if got := consignedDests(t, path); !slices.Equal(got, []string{"factory_belt"}) {
		t.Fatalf("consigned destinations = %v, want [factory_belt]", got)
	}
}

// Path c with --no-spikes: spike-only stock is not routed at all.
func TestRunScanNoSpikesNeverRoutesSpikeStock(t *testing.T) {
	path := seedSpikeScanDB(t)
	cfg := defaultScanArgs()
	cfg.dbPath = path
	cfg.kbPath = "" // no knowledge base in this fixture
	cfg.noSpikes = true
	if err := runScan(cfg); err != nil {
		t.Fatal(err)
	}
	if got := consignedDests(t, path); len(got) != 0 {
		t.Fatalf("consigned destinations = %v, want none", got)
	}
}

// Path a: the spike pass marks the spike gone in the same watch cycle while
// the worker's spike-only report is still fresh. The cycle's scan (the
// watch sequence: pass, loadSpikeRoutes, ScanArbitrage) must not route it.
func TestWatchCycleSpikeEndedSkipsFreshSpikeStock(t *testing.T) {
	path := seedSpikeScanDB(t)
	ctx := context.Background()
	c, err := market.Open(market.Config{DBPath: path})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if _, err := c.RecordSpikes(ctx, nil, nil, market.DefaultSpikeOptions(), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	opts := defaultScanArgs().opts
	opts.Spikes = loadSpikeRoutes(ctx, c, false, &bytes.Buffer{})
	if _, err := c.ScanArbitrage(ctx, opts); err != nil {
		t.Fatal(err)
	}
	if got := consignedDests(t, path); len(got) != 0 {
		t.Fatalf("consigned destinations after spike ended = %v, want none", got)
	}
}
