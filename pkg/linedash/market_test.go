package linedash

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/market"
)

type orderRow struct {
	station, item, side string
	price, qty, mine    float64
	source, captured    string
}

func seedMarket(t *testing.T, rows []orderRow) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "market.db")
	c, err := market.Open(market.Config{DBPath: path, WAL: true})
	if err != nil {
		t.Fatalf("market.Open: %v", err)
	}
	if err = c.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close() //nolint:errcheck
	stmts := []string{
		`INSERT INTO stations VALUES ('st1','Station One','sys1','Sys One','2026-10-01T00:00:00Z','2026-10-01T00:00:00Z')`,
		`INSERT INTO stations VALUES ('st2','Station Two','sys1','Sys One','2026-10-01T00:00:00Z','2026-10-01T00:00:00Z')`,
		`INSERT INTO items VALUES ('moonshine','Moonshine','x','2026-10-01T00:00:00Z','2026-10-01T00:00:00Z')`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("seed %q: %v", s, err)
		}
	}
	for _, r := range rows {
		var src any
		if r.source != "" {
			src = r.source
		}
		if _, err := db.Exec(`INSERT INTO market_orders(station_id,item_id,side,price_each,quantity,my_quantity,source,captured_at,bucket_utc)
VALUES (?,?,?,?,?,?,?,?,?)`, r.station, r.item, r.side, r.price, r.qty, r.mine, src, r.captured, r.captured); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}

	return path
}

func openTestMarket(t *testing.T, rows []orderRow, agentsDir string) *Market {
	t.Helper()
	m, err := OpenMarket(context.Background(), seedMarket(t, rows), agentsDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })

	return m
}

func TestDemandExcludesWorkerSource(t *testing.T) {
	ts := "2026-10-24T10:00:00Z"
	m := openTestMarket(t, []orderRow{
		{"st1", "moonshine", "buy", 1, 59126, 0, "", ts},
		{"st1", "moonshine", "buy", 1, 50000, 0, "worker", ts},
		{"st1", "moonshine", "buy", 9, 7, 0, "station", ts},
	}, t.TempDir())
	d, err := m.Demand(context.Background(), "st1", "moonshine")
	if err != nil {
		t.Fatal(err)
	}
	if d.BidUnits != 59133 || d.BestBid != 9 || d.Station != "st1" {
		t.Fatalf("got %+v", d)
	}
	if !d.CapturedAt.Equal(time.Date(2026, 10, 24, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("CapturedAt %v", d.CapturedAt)
	}
}

func TestDemandUsesLatestCaptureOnly(t *testing.T) {
	m := openTestMarket(t, []orderRow{
		{"st1", "moonshine", "buy", 5, 100, 0, "", "2026-10-24T09:00:00Z"},
		{"st1", "moonshine", "buy", 2, 30, 0, "", "2026-10-24T10:00:00Z"},
		{"st1", "moonshine", "buy", 3, 40, 0, "", "2026-10-24T10:00:00Z"},
		// a newer worker-only capture must not blank genuine demand
		{"st1", "moonshine", "buy", 1, 999, 0, "worker", "2026-10-24T11:00:00Z"},
	}, t.TempDir())
	d, err := m.Demand(context.Background(), "st1", "moonshine")
	if err != nil {
		t.Fatal(err)
	}
	if d.BidUnits != 70 || d.BestBid != 3 {
		t.Fatalf("got %+v", d)
	}
}

func TestDemandNeverCaptured(t *testing.T) {
	m := openTestMarket(t, nil, t.TempDir())
	d, err := m.Demand(context.Background(), "st2", "moonshine")
	if err != nil {
		t.Fatal(err)
	}
	if d != (Demand{Station: "st2"}) {
		t.Fatalf("got %+v", d)
	}
}

const shopJSON = `{"Items":{"moonshine":{"Price":5500,"OrderID":"abc123","PostedAt":"2026-10-24T20:12:16.412131375-07:00","LastFillAt":"0001-01-01T00:00:00Z"}}}`

func writeShop(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "a1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a1", "shopkeep.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	return dir
}

func TestMarketOurAskPrefersExchangeRow(t *testing.T) {
	m := openTestMarket(t, []orderRow{
		{"st1", "moonshine", "sell", 2900, 4, 10, "", "2026-10-24T09:00:00Z"},
		{"st1", "moonshine", "sell", 3000, 20, 15, "station", "2026-10-24T10:00:00Z"},
		{"st1", "moonshine", "sell", 100, 20, 0, "", "2026-10-24T11:00:00Z"},
	}, writeShop(t, shopJSON))
	a, ok, err := m.OurAsk(context.Background(), "a1", "st1", "moonshine")
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if a.Price != 3000 || a.Units != 15 || a.OrderID != "abc123" {
		t.Fatalf("got %+v", a)
	}
	want := time.Date(2026, 10, 25, 3, 12, 16, 412131375, time.UTC)
	if !a.PostedAt.Equal(want) {
		t.Fatalf("PostedAt %v want %v", a.PostedAt, want)
	}
	if !a.SeenAt.Equal(time.Date(2026, 10, 24, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("SeenAt %v", a.SeenAt)
	}
}

func TestOurAskJSONOnly(t *testing.T) {
	m := openTestMarket(t, nil, writeShop(t, shopJSON))
	a, ok, err := m.OurAsk(context.Background(), "a1", "st1", "moonshine")
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if a.Price != 5500 || a.Units != 0 || a.OrderID != "abc123" || a.PostedAt.IsZero() {
		t.Fatalf("got %+v", a)
	}
}

func TestOurAskJSONWithoutOrderIsFalse(t *testing.T) {
	m := openTestMarket(t, nil, writeShop(t, `{"Items":{"moonshine":{"Price":5500,"OrderID":""}}}`))
	if _, ok, err := m.OurAsk(context.Background(), "a1", "st1", "moonshine"); err != nil || ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
}

func TestOurAskNoRowNoJsonIsFalse(t *testing.T) {
	for name, dir := range map[string]string{"missing": t.TempDir(), "corrupt": writeShop(t, "{not json")} {
		t.Run(name, func(t *testing.T) {
			m := openTestMarket(t, nil, dir)
			a, ok, err := m.OurAsk(context.Background(), "a1", "st1", "moonshine")
			if err != nil || ok || a != (OurAsk{Station: "st1"}) {
				t.Fatalf("a=%+v ok=%v err=%v", a, ok, err)
			}
		})
	}
}

// The shopkeeper saw the ask fill after the last capture that showed it: the
// row is a sold-out ask, not a standing one.
func TestOurAskDropsSoldOutRow(t *testing.T) {
	m := openTestMarket(t, []orderRow{
		{"st1", "moonshine", "sell", 3000, 20, 15, "", "2026-10-24T10:00:00Z"},
	}, writeShop(t, `{"Items":{"moonshine":{"Price":3000,"OrderID":"","LastFillAt":"2026-10-24T10:30:00Z"}}}`))
	a, ok, err := m.OurAsk(context.Background(), "a1", "st1", "moonshine")
	if err != nil || ok || a != (OurAsk{Station: "st1"}) {
		t.Fatalf("a=%+v ok=%v err=%v, want no ask", a, ok, err)
	}
}

// A fill older than the capture says nothing about the row: it is kept.
func TestOurAskKeepsRowSeenAfterLastFill(t *testing.T) {
	m := openTestMarket(t, []orderRow{
		{"st1", "moonshine", "sell", 3000, 20, 15, "", "2026-10-24T10:00:00Z"},
	}, writeShop(t, `{"Items":{"moonshine":{"Price":3000,"OrderID":"","LastFillAt":"2026-10-24T09:30:00Z"}}}`))
	a, ok, err := m.OurAsk(context.Background(), "a1", "st1", "moonshine")
	if err != nil || !ok || a.Price != 3000 || a.Units != 15 {
		t.Fatalf("a=%+v ok=%v err=%v, want the row", a, ok, err)
	}
}

func TestOurAskCorruptJSONStillUsesExchangeRow(t *testing.T) {
	m := openTestMarket(t, []orderRow{
		{"st1", "moonshine", "sell", 3000, 20, 15, "", "2026-10-24T10:00:00Z"},
	}, writeShop(t, "{not json"))
	a, ok, err := m.OurAsk(context.Background(), "a1", "st1", "moonshine")
	if err != nil || !ok || a.Price != 3000 || !a.PostedAt.IsZero() {
		t.Fatalf("a=%+v ok=%v err=%v", a, ok, err)
	}
}

func TestOurListingsLatestCaptureOnly(t *testing.T) {
	m := openTestMarket(t, []orderRow{
		{station: "st1", item: "moonshine", side: "sell", price: 200, qty: 500, mine: 500, captured: "2026-11-01T10:00:00Z"},
		{station: "st1", item: "moonshine", side: "sell", price: 190, qty: 80, mine: 0, captured: "2026-11-01T11:00:00Z"},
		{station: "st2", item: "moonshine", side: "sell", price: 210, qty: 40, mine: 40, captured: "2026-11-01T11:00:00Z"},
		{station: "st2", item: "moonshine", side: "buy", price: 150, qty: 10, mine: 10, captured: "2026-11-01T11:00:00Z"},
	}, t.TempDir())
	got, err := m.OurListings(context.Background(), time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].StationID != "st2" || got[0].Item != "moonshine" {
		t.Errorf("OurListings = %+v, want only st2 (st1's newest capture has no ask of ours)", got)
	}
}

func seedSpikes(t *testing.T, path string, stmts ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close() //nolint:errcheck
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("seed %q: %v", s, err)
		}
	}
}

const spikeInsert = `INSERT INTO market_spikes(item_id,station_id,kind,bid,depth,baseline,ratio,peak_bid,operator_units,fleet_units,operator_locs,fleet_locs,consignable,status,first_seen,last_seen) VALUES `

func TestMarketSpikesActiveOnly(t *testing.T) {
	path := seedMarket(t, nil)
	seedSpikes(t, path,
		spikeInsert+`('heavy_mass_driver','st1','ramp',637079,3,1000,637.4,637079,12,0,'12 @ Beid','',1,'active','2026-12-01T10:00:00Z','2026-12-01T11:00:00Z')`,
		spikeInsert+`('old_thing','st2','shortage',9000,1,100,0,9000,0,5,'','5 @ CJ',0,'gone','2026-11-30T10:00:00Z','2026-11-30T11:00:00Z')`,
		spikeInsert+`('newer_thing','st2','blocker',70000,1,100,700,70000,0,0,'','',0,'active','2026-12-01T12:00:00Z','2026-12-01T12:30:00Z')`,
	)
	m, err := OpenMarket(context.Background(), path, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	got, err := m.Spikes(context.Background())
	if err != nil {
		t.Fatalf("Spikes: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d spikes, want 2 active: %+v", len(got), got)
	}
	if got[0].Item != "newer_thing" || got[1].Item != "heavy_mass_driver" {
		t.Errorf("order = %s, %s; want newest first_seen first", got[0].Item, got[1].Item)
	}
	h := got[1]
	if h.Station != "Station One" || h.Kind != "ramp" || h.Bid != 637079 || h.Depth != 3 || !h.Consignable {
		t.Errorf("heavy_mass_driver = %+v", h)
	}
	if h.Operator != "12 @ Beid" || h.Fleet != "—" {
		t.Errorf("holds = %q / %q", h.Operator, h.Fleet)
	}
	if want := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC); !h.FirstSeen.Equal(want) {
		t.Errorf("FirstSeen = %v", h.FirstSeen)
	}
	if got[0].Station != "st2" && got[0].Station != "Station Two" {
		t.Errorf("station = %q", got[0].Station)
	}
}

func TestMarketSpikesMissingTableIsEmpty(t *testing.T) {
	path := seedMarket(t, nil)
	seedSpikes(t, path, `DROP TABLE market_spikes`)
	m, err := OpenMarket(context.Background(), path, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	got, err := m.Spikes(context.Background())
	if err != nil || len(got) != 0 {
		t.Fatalf("Spikes = %v, %v; want empty, nil", got, err)
	}
}
