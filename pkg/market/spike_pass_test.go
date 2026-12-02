package market

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var passNow = time.Date(2026, 12, 1, 23, 3, 0, 0, time.UTC)

func seedPassBid(t *testing.T, c *Collector) {
	t.Helper()
	snap(t, c, "stn", passNow.Add(-time.Minute),
		Order{ItemID: "x", PriceEach: 637079, Quantity: 1, Source: "station"})
}

func TestSpikePassSkipsAlertsWhenHoldingsFail(t *testing.T) {
	c := openSpikeDB(t)
	seedPassBid(t, c)
	var buf bytes.Buffer
	p := &SpikePass{
		AssetsPath: filepath.Join(t.TempDir(), "missing.db"), Opts: DefaultSpikeOptions(),
		AlertLog: &buf, Now: func() time.Time { return passNow },
	}
	if _, err := p.Run(context.Background(), c); err == nil {
		t.Fatal("want error for unreadable assets db")
	}
	rows, err := c.ActiveSpikes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 || buf.Len() != 0 {
		t.Fatalf("rows=%d buf=%q, want none", len(rows), buf.String())
	}
}

func TestSpikePassWritesOperatorAlertLine(t *testing.T) {
	c := openSpikeDB(t)
	seedPassBid(t, c)
	var buf bytes.Buffer
	p := &SpikePass{
		AssetsPath: buildAssetsDB(t), Opts: DefaultSpikeOptions(),
		AlertLog: &buf, Now: func() time.Time { return passNow },
	}
	al, err := p.Run(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	if len(al) != 1 {
		t.Fatalf("alerts = %d, want 1", len(al))
	}
	want := "2026-12-01T23:03Z SPIKE blocker x 637,079 x1 @ stn (newx) — craftsman-1 holds 832 @ treasure_cache_trading_post, 101 @ gold_run_extraction_hub\n"
	if buf.String() != want {
		t.Fatalf("log:\n got %q\nwant %q", buf.String(), want)
	}
	if strings.Count(buf.String(), "\n") != 1 {
		t.Fatalf("want exactly one line")
	}
}

func TestSpikePassReadsHistoryOncePerDay(t *testing.T) {
	c := openSpikeDB(t)
	seedPassBid(t, c)
	reads := 0
	p := &SpikePass{
		AssetsPath: buildAssetsDB(t), Opts: DefaultSpikeOptions(),
		Now: func() time.Time { return passNow },
		loadHist: func(ctx context.Context, items []string, from, to string) (map[string][]DailyMax, error) {
			reads++
			if reads == 1 && (from != "2026-11-24" || to != "2026-12-01") {
				t.Errorf("window = %s..%s", from, to)
			}
			return c.DailyMaxBids(ctx, items, from, to)
		},
	}
	for range 2 {
		if _, err := p.Run(context.Background(), c); err != nil {
			t.Fatal(err)
		}
	}
	if reads != 1 {
		t.Fatalf("history reads = %d, want 1", reads)
	}
	next := passNow.Add(24 * time.Hour)
	p.Now = func() time.Time { return next }
	if _, err := p.Run(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if reads != 2 {
		t.Fatalf("history reads after day change = %d, want 2", reads)
	}
}

func histLoader(calls *[][]string, data map[string][]DailyMax) func(context.Context, []string, string, string) (map[string][]DailyMax, error) {
	return func(_ context.Context, items []string, _, _ string) (map[string][]DailyMax, error) {
		*calls = append(*calls, append([]string(nil), items...))
		out := map[string][]DailyMax{}
		for _, it := range items {
			if d, ok := data[it]; ok {
				out[it] = d
			}
		}
		return out, nil
	}
}

func TestSpikePassLoadsHistoryForItemsSeenLaterInDay(t *testing.T) {
	c := openSpikeDB(t)
	seedPassBid(t, c) // item x
	var calls [][]string
	p := &SpikePass{
		AssetsPath: buildAssetsDB(t), Opts: DefaultSpikeOptions(),
		Now: func() time.Time { return passNow },
		loadHist: histLoader(&calls, map[string][]DailyMax{
			"y": {{Day: "2026-11-28", Price: 1000}, {Day: "2026-11-29", Price: 1000}},
		}),
	}
	ctx := context.Background()
	if _, err := p.Run(ctx, c); err != nil {
		t.Fatal(err)
	}
	snap(t, c, "stn2", passNow, Order{ItemID: "y", PriceEach: 637079, Quantity: 1, Source: "station"})
	if _, err := p.Run(ctx, c); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || len(calls[0]) != 1 || calls[0][0] != "x" || len(calls[1]) != 1 || calls[1][0] != "y" {
		t.Fatalf("loader calls = %v, want [[x] [y]]", calls)
	}
	rows, err := c.ActiveSpikes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.ItemID == "y" && r.Baseline != 1000 {
			t.Fatalf("y baseline = %v, want 1000 (not 'new')", r.Baseline)
		}
	}
}

func TestSpikePassDoesNotRequeryEmptyHistoryItem(t *testing.T) {
	c := openSpikeDB(t)
	seedPassBid(t, c)
	var calls [][]string
	p := &SpikePass{
		AssetsPath: buildAssetsDB(t), Opts: DefaultSpikeOptions(),
		Now:      func() time.Time { return passNow },
		loadHist: histLoader(&calls, nil), // returns an empty map
	}
	for range 3 {
		if _, err := p.Run(context.Background(), c); err != nil {
			t.Fatal(err)
		}
	}
	if len(calls) != 1 {
		t.Fatalf("loader calls = %v, want 1", calls)
	}
}
