package linedash

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite" // database/sql driver for market.db
)

// Demand is the standing buy-side demand for one item at one station.
type Demand struct {
	Station    string
	BidUnits   float64   // sum of quantity over the latest non-worker buy capture
	BestBid    float64   // max price_each among those rows
	CapturedAt time.Time // zero when the station was never captured
}

// OurAsk is our own standing sell order for one item at one station.
type OurAsk struct {
	Station  string
	Price    float64   // from the exchange row when one exists
	Units    float64   // my_quantity of the exchange row; 0 when only shopkeep.json knows
	SeenAt   time.Time // captured_at of the exchange row
	PostedAt time.Time // from shopkeep.json; zero when unknown
	OrderID  string    // from shopkeep.json
}

// shopState mirrors worker.ShopState (the shopkeep.json shape). pkg/worker is
// not imported because it pulls in game, knowledge, navigation, rescue and
// other heavy packages the dashboard does not need.
type shopState struct {
	Items map[string]shopItemState
}

// shopItemState mirrors worker.ShopItemState (only the fields read here).
type shopItemState struct {
	Price      int
	OrderID    string
	PostedAt   time.Time
	LastFillAt time.Time
}

// Market reads order books from market.db, read-only.
type Market struct {
	db        *sql.DB
	agentsDir string
}

// OpenMarket opens market.db read-only. agentsDir holds <agent>/shopkeep.json.
func OpenMarket(_ context.Context, marketPath, agentsDir string) (*Market, error) {
	db, err := openReadOnly(marketPath)
	if err != nil {
		return nil, err
	}

	return &Market{db: db, agentsDir: agentsDir}, nil
}

// Close releases the database handle.
func (m *Market) Close() error { return m.db.Close() }

// Demand sums the buy-side quantity of the latest capture for (station, item),
// ignoring our own workers' bids. A never-captured station yields zeros.
func (m *Market) Demand(ctx context.Context, station, item string) (Demand, error) {
	d := Demand{Station: station}
	const q = `
SELECT COALESCE(SUM(quantity), 0), COALESCE(MAX(price_each), 0), MAX(captured_at)
FROM market_orders
WHERE station_id = ? AND item_id = ? AND side = 'buy' AND COALESCE(source, '') <> 'worker'
  AND captured_at = (SELECT MAX(captured_at) FROM market_orders
                     WHERE station_id = ? AND item_id = ? AND side = 'buy' AND COALESCE(source, '') <> 'worker')`
	var captured sql.NullString
	if err := m.db.QueryRowContext(ctx, q, station, item, station, item).
		Scan(&d.BidUnits, &d.BestBid, &captured); err != nil {
		return d, fmt.Errorf("demand %s/%s: %w", station, item, err)
	}
	if captured.Valid {
		d.CapturedAt = parseTime(captured.String)
	}

	return d, nil
}

// OurAsk returns our standing ask for (station, item). The exchange row is the
// truth for price and units; shopkeep.json supplies the order id and posted
// time. A row is dropped when shopkeep.json holds no order and last saw a fill
// after the row's capture. ok is false when neither source knows an ask.
func (m *Market) OurAsk(ctx context.Context, agent, station, item string) (OurAsk, bool, error) {
	a := OurAsk{Station: station}
	const q = `
SELECT price_each, my_quantity, captured_at FROM market_orders
WHERE station_id = ? AND item_id = ? AND side = 'sell' AND my_quantity > 0
ORDER BY captured_at DESC, id DESC LIMIT 1`
	var captured string
	haveRow := true
	err := m.db.QueryRowContext(ctx, q, station, item).Scan(&a.Price, &a.Units, &captured)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		haveRow = false
	case err != nil:
		return OurAsk{Station: station}, false, fmt.Errorf("our ask %s/%s: %w", station, item, err)
	default:
		a.SeenAt = parseTime(captured)
	}

	st, haveJSON := m.shopItem(agent, item)
	if haveJSON {
		a.PostedAt = st.PostedAt
		a.OrderID = st.OrderID
	}
	// The shopkeeper saw the ask fill after this capture and holds no order:
	// the row is a sold-out ask, not a standing one.
	if haveRow && haveJSON && st.OrderID == "" && st.LastFillAt.After(a.SeenAt) {
		haveRow = false
	}
	if haveRow {
		return a, true, nil
	}
	if haveJSON && st.OrderID != "" {
		a.Price = float64(st.Price)

		return a, true, nil
	}

	return OurAsk{Station: station}, false, nil
}

// shopItem reads one item from the agent's shopkeep.json. A missing or
// unparsable file means nothing is known.
func (m *Market) shopItem(agent, item string) (shopItemState, bool) {
	raw, err := os.ReadFile(filepath.Join(m.agentsDir, agent, "shopkeep.json"))
	if err != nil {
		return shopItemState{}, false
	}
	var s shopState
	if err := json.Unmarshal(raw, &s); err != nil {
		return shopItemState{}, false
	}
	st, ok := s.Items[item]

	return st, ok
}

// OurListings returns every (station, item) where the latest captured sell
// book, captured since since, holds an ask of ours. The agent is left empty;
// the caller attributes it from the roster. The since bound, applied to the
// hourly bucket index, keeps the query on recent rows: market.db holds
// millions of order rows per hour (1.5s for two buckets live, 6s unbounded).
func (m *Market) OurListings(ctx context.Context, since time.Time) ([]Listing, error) {
	const q = `
SELECT DISTINCT o.station_id, o.item_id FROM market_orders o INDEXED BY idx_orders_bucket
WHERE o.bucket_utc >= ? AND o.side = 'sell' AND o.my_quantity > 0
  AND o.captured_at = (SELECT MAX(captured_at) FROM market_orders
                       WHERE station_id = o.station_id AND item_id = o.item_id AND side = 'sell')
ORDER BY o.station_id, o.item_id`
	rows, err := m.db.QueryContext(ctx, q, since.UTC().Truncate(time.Hour).Format(time.RFC3339))
	if err != nil {
		return nil, fmt.Errorf("our listings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Listing
	for rows.Next() {
		var l Listing
		if err := rows.Scan(&l.StationID, &l.Item); err != nil {
			return nil, fmt.Errorf("our listings: %w", err)
		}
		out = append(out, l)
	}

	return out, rows.Err()
}

// SpikeView is one active Station Manager bid spike from market_spikes.
type SpikeView struct {
	Item, Station, Kind string
	Bid, Ratio, Depth   float64
	Operator, Fleet     string // "<n> @ <loc>[, …]" as the scanner wrote it, or "—"
	Consignable         bool
	FirstSeen           time.Time
}

// Spikes lists the active rows of market_spikes, newest first_seen first. A
// market.db the scanner has not yet upgraded has no such table: that is an
// empty list, not an error. The table is read directly so this package does
// not import pkg/market.
func (m *Market) Spikes(ctx context.Context) ([]SpikeView, error) {
	const q = `
SELECT s.item_id, COALESCE(st.station_name, s.station_id), s.kind, s.bid, s.ratio, s.depth,
       s.operator_units, s.operator_locs, s.fleet_units, s.fleet_locs, s.consignable, s.first_seen
FROM market_spikes s LEFT JOIN stations st ON st.station_id = s.station_id
WHERE s.status = 'active'
ORDER BY s.first_seen DESC, s.item_id, s.station_id`
	rows, err := m.db.QueryContext(ctx, q)
	if err != nil {
		if strings.Contains(err.Error(), "no such table: market_spikes") {
			return nil, nil
		}

		return nil, fmt.Errorf("spikes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	holds := func(units float64, locs string) string {
		if units > 0 && locs != "" {
			return locs
		}

		return "—"
	}
	var out []SpikeView
	for rows.Next() {
		var v SpikeView
		var opUnits, flUnits float64
		var opLocs, flLocs, first string
		var consign int
		if err := rows.Scan(&v.Item, &v.Station, &v.Kind, &v.Bid, &v.Ratio, &v.Depth,
			&opUnits, &opLocs, &flUnits, &flLocs, &consign, &first); err != nil {
			return nil, fmt.Errorf("spikes: %w", err)
		}
		v.Operator, v.Fleet = holds(opUnits, opLocs), holds(flUnits, flLocs)
		v.Consignable = consign != 0
		v.FirstSeen = parseTime(first)
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("spikes: %w", err)
	}

	return out, nil
}
