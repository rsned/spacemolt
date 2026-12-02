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
