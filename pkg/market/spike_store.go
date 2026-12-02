package market

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

const (
	spikeReAlertFactor = 1.5
	spikeActiveWindow  = 30 * time.Minute
	spikeLiveWindow    = "-5 minutes"
	spikeStatusActive  = "active"
	spikeStatusGone    = "gone"
)

// SpikeHoldings is what the fleet holds of a spiking item. Locs strings read
// "11 @ frontier_station, ...".
type SpikeHoldings struct {
	Operator, Fleet         float64
	OperatorLocs, FleetLocs string
}

// SpikeAlert is a spike that should be reported, with its formatted log line.
type SpikeAlert struct {
	Spike
	Holdings SpikeHoldings
	Line     string
}

// SpikeRow is a stored market_spikes row.
type SpikeRow struct {
	ItemID, StationID, Kind                                         string
	Bid, Depth, Baseline, Ratio, PeakBid, OperatorUnits, FleetUnits float64
	OperatorLocs, FleetLocs                                         string
	Consignable                                                     bool
	FirstSeen, LastSeen                                             time.Time
}

// CurrentStationBids returns, per (item, station), the top Station Manager buy
// level and its depth, for bids >= minPrice. It uses the station-latest
// liveness gate of LoadCurrentBuyOrders (datetime() on both sides), so an
// order that vanished from a station's latest capture never resurfaces. The
// scan is driven from stations and bounded by bucket_utc to the station's
// latest capture hour, so it rides idx_orders_station_item instead of walking
// the whole table.
func (c *Collector) CurrentStationBids(ctx context.Context, minPrice float64) ([]StationBid, error) {
	rows, err := c.db.QueryContext(ctx, `
		SELECT o.item_id, o.station_id, o.price_each, o.quantity, o.captured_at
		FROM stations s
		JOIN market_orders o ON o.station_id = s.station_id
		     AND o.bucket_utc >= strftime('%Y-%m-%dT%H:00:00Z', datetime(s.last_updated_utc, '`+spikeLiveWindow+`'))
		WHERE o.source = 'station' AND o.side = 'buy'
		  AND o.price_each >= ? AND o.quantity > 0
		  AND datetime(o.captured_at) >= datetime(s.last_updated_utc, '`+spikeLiveWindow+`')`, minPrice)
	if err != nil {
		return nil, fmt.Errorf("query station bids: %w", err)
	}
	defer func() { _ = rows.Close() }()

	type key struct{ item, station string }
	top := map[key]*StationBid{}
	latest := map[key]string{} // captured_at of the rows folded into top[k]
	var order []key
	for rows.Next() {
		var item, station string
		var price, qty float64
		var capAt string
		if err := rows.Scan(&item, &station, &price, &qty, &capAt); err != nil {
			return nil, fmt.Errorf("scan station bid: %w", err)
		}
		k := key{item, station}
		b, ok := top[k]
		switch {
		case !ok:
			top[k] = &StationBid{ItemID: item, StationID: station, Price: price, Depth: qty}
			latest[k] = capAt
			order = append(order, k)
		case capAt > latest[k]:
			// Newer capture of this (item, station) supersedes older ones, so a
			// filled or repriced order is not resurrected and depth is not
			// double-counted across captures.
			latest[k] = capAt
			b.Price, b.Depth = price, qty
		case capAt < latest[k]:
			// stale capture of an already-superseded book
		case price > b.Price:
			b.Price, b.Depth = price, qty
		case price == b.Price:
			b.Depth += qty
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate station bids: %w", err)
	}
	out := make([]StationBid, 0, len(order))
	for _, k := range order {
		out = append(out, *top[k])
	}
	return out, nil
}

// DailyMaxBids returns, per item, the highest station-manager-side buy price
// per UTC day for days in [from, to) ("2006-01-02"), ascending by day.
func (c *Collector) DailyMaxBids(ctx context.Context, items []string, from, to string) (map[string][]DailyMax, error) {
	out := map[string][]DailyMax{}
	if len(items) == 0 {
		return out, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(items)), ",")
	args := make([]any, 0, len(items)+2)
	for _, it := range items {
		args = append(args, it)
	}
	args = append(args, from, to)
	rows, err := c.db.QueryContext(ctx, `
		SELECT item_id, substr(bucket_utc, 1, 10) AS day, MAX(high_price)
		FROM market_ohlcv
		WHERE side = 'buy' AND item_id IN (`+ph+`)
		  AND bucket_utc >= ? AND bucket_utc < ?
		GROUP BY item_id, day
		ORDER BY item_id, day`, args...)
	if err != nil {
		return nil, fmt.Errorf("query daily max bids: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var item string
		var d DailyMax
		if err := rows.Scan(&item, &d.Day, &d.Price); err != nil {
			return nil, fmt.Errorf("scan daily max: %w", err)
		}
		out[item] = append(out[item], d)
	}
	return out, rows.Err()
}

type spikeState struct {
	status     string
	alertedBid float64
	peakBid    float64
	firstSeen  string
}

// RecordSpikes upserts this scan's spikes into market_spikes, marks active
// rows that did not reappear as gone, and returns the alerts to emit. An alert
// needs craftsman-1 stock; a re-alert needs the bid to reach 1.5x the bid at
// the previous alert. A consignable item has max(Bid x min(Depth, fleet units))
// >= o.MinValue across this call's spikes.
func (c *Collector) RecordSpikes(ctx context.Context, spikes []Spike, hold map[string]SpikeHoldings, o SpikeOptions, now time.Time) ([]SpikeAlert, error) {
	nowStr := now.UTC().Format(time.RFC3339)
	consign := map[string]bool{}
	for _, s := range spikes {
		if s.Bid*math.Min(s.Depth, hold[s.ItemID].Fleet) >= o.MinValue {
			consign[s.ItemID] = true
		}
	}
	var alerts []SpikeAlert
	err := c.writeRetry(ctx, func(tx *sql.Tx) error {
		alerts = alerts[:0]
		seen := map[[2]string]bool{}
		for _, s := range spikes {
			seen[[2]string{s.ItemID, s.StationID}] = true
			h := hold[s.ItemID]
			st, found, err := loadSpikeState(tx, s.ItemID, s.StationID)
			if err != nil {
				return err
			}
			alert := false
			alertedBid := st.alertedBid
			firstSeen, peak := nowStr, s.Bid
			if found {
				peak = math.Max(st.peakBid, s.Bid)
				if st.status == spikeStatusActive {
					firstSeen = st.firstSeen
				} else {
					alertedBid = 0
				}
			}
			if h.Operator > 0 && (alertedBid == 0 || s.Bid >= spikeReAlertFactor*alertedBid) {
				alert = true
				alertedBid = s.Bid
			}
			if found && st.status != spikeStatusActive {
				peak = s.Bid
			}
			_, err = tx.Exec(`
				INSERT INTO market_spikes (item_id, station_id, kind, bid, depth, baseline, ratio, peak_bid,
					alerted_bid, operator_units, fleet_units, operator_locs, fleet_locs, consignable, min_value,
					status, first_seen, last_seen)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'active', ?, ?)
				ON CONFLICT(item_id, station_id) DO UPDATE SET
					kind = excluded.kind, bid = excluded.bid, depth = excluded.depth,
					baseline = excluded.baseline, ratio = excluded.ratio, peak_bid = excluded.peak_bid,
					alerted_bid = excluded.alerted_bid, operator_units = excluded.operator_units,
					fleet_units = excluded.fleet_units, operator_locs = excluded.operator_locs,
					fleet_locs = excluded.fleet_locs, consignable = excluded.consignable,
					min_value = excluded.min_value, status = 'active',
					first_seen = excluded.first_seen, last_seen = excluded.last_seen`,
				s.ItemID, s.StationID, s.Kind, s.Bid, s.Depth, s.Baseline, s.Ratio, peak,
				alertedBid, h.Operator, h.Fleet, h.OperatorLocs, h.FleetLocs, consign[s.ItemID], o.MinValue,
				firstSeen, nowStr)
			if err != nil {
				return fmt.Errorf("upsert spike: %w", err)
			}
			if alert {
				alerts = append(alerts, SpikeAlert{Spike: s, Holdings: h, Line: spikeLine(s, h, now)})
			}
		}
		return markGoneSpikes(tx, seen)
	})
	if err != nil {
		return nil, err
	}
	return alerts, nil
}

func loadSpikeState(tx *sql.Tx, item, station string) (spikeState, bool, error) {
	var st spikeState
	err := tx.QueryRow(`SELECT status, alerted_bid, peak_bid, first_seen FROM market_spikes
		WHERE item_id = ? AND station_id = ?`, item, station).Scan(&st.status, &st.alertedBid, &st.peakBid, &st.firstSeen)
	if err == sql.ErrNoRows {
		return st, false, nil
	}
	if err != nil {
		return st, false, fmt.Errorf("load spike state: %w", err)
	}
	return st, true, nil
}

func markGoneSpikes(tx *sql.Tx, seen map[[2]string]bool) error {
	rows, err := tx.Query(`SELECT item_id, station_id FROM market_spikes WHERE status = 'active'`)
	if err != nil {
		return fmt.Errorf("list active spikes: %w", err)
	}
	var gone [][2]string
	for rows.Next() {
		var k [2]string
		if err := rows.Scan(&k[0], &k[1]); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan active spike: %w", err)
		}
		if !seen[k] {
			gone = append(gone, k)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate active spikes: %w", err)
	}
	_ = rows.Close()
	for _, k := range gone {
		if _, err := tx.Exec(`UPDATE market_spikes SET status = 'gone' WHERE item_id = ? AND station_id = ?`, k[0], k[1]); err != nil {
			return fmt.Errorf("mark spike gone: %w", err)
		}
	}
	return nil
}

func spikeLine(s Spike, h SpikeHoldings, now time.Time) string {
	ratio := "new"
	if s.Baseline > 0 {
		ratio = commaInt(int64(math.Floor(s.Ratio)))
	}
	return fmt.Sprintf("%sZ SPIKE %s %s %s x%s @ %s (%sx) — craftsman-1 holds %s",
		now.UTC().Format("2006-01-02T15:04"), s.Kind, s.ItemID,
		commaInt(int64(math.Round(s.Bid))), commaInt(int64(math.Round(s.Depth))),
		s.StationID, ratio, h.OperatorLocs)
}

func commaInt(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

// ActiveSpikeItems returns the items with an active, consignable spike seen
// within the last 30 minutes, mapped to the min route value in force.
func (c *Collector) ActiveSpikeItems(ctx context.Context, now time.Time) (map[string]float64, error) {
	cutoff := now.UTC().Add(-spikeActiveWindow).Format(time.RFC3339)
	rows, err := c.db.QueryContext(ctx, `
		SELECT item_id, MAX(min_value) FROM market_spikes
		WHERE status = 'active' AND consignable = 1 AND last_seen >= ?
		GROUP BY item_id`, cutoff)
	if err != nil {
		return nil, fmt.Errorf("query active spike items: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]float64{}
	for rows.Next() {
		var item string
		var v float64
		if err := rows.Scan(&item, &v); err != nil {
			return nil, fmt.Errorf("scan active spike item: %w", err)
		}
		out[item] = v
	}
	return out, rows.Err()
}

// ActiveSpikes returns all active spike rows, newest first_seen first.
func (c *Collector) ActiveSpikes(ctx context.Context) ([]SpikeRow, error) {
	rows, err := c.db.QueryContext(ctx, `
		SELECT item_id, station_id, kind, bid, depth, baseline, ratio, peak_bid, operator_units, fleet_units,
		       operator_locs, fleet_locs, consignable, first_seen, last_seen
		FROM market_spikes WHERE status = 'active'
		ORDER BY first_seen DESC, item_id, station_id`)
	if err != nil {
		return nil, fmt.Errorf("query active spikes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []SpikeRow
	for rows.Next() {
		var r SpikeRow
		var first, last string
		var cons int
		if err := rows.Scan(&r.ItemID, &r.StationID, &r.Kind, &r.Bid, &r.Depth, &r.Baseline, &r.Ratio,
			&r.PeakBid, &r.OperatorUnits, &r.FleetUnits, &r.OperatorLocs, &r.FleetLocs, &cons, &first, &last); err != nil {
			return nil, fmt.Errorf("scan active spike: %w", err)
		}
		r.Consignable = cons != 0
		r.FirstSeen, _ = time.Parse(time.RFC3339, first)
		r.LastSeen, _ = time.Parse(time.RFC3339, last)
		out = append(out, r)
	}
	return out, rows.Err()
}

// ActiveConsignSpikes returns, per item, the active consignable spikes seen
// within the last 30 minutes: the highest min route value in force and the
// stations those spikes are at. Spike-marked consign stock routes only
// through this set (ScanOptions.Spikes).
func (c *Collector) ActiveConsignSpikes(ctx context.Context, now time.Time) (map[string]SpikeRoute, error) {
	cutoff := now.UTC().Add(-spikeActiveWindow).Format(time.RFC3339)
	rows, err := c.db.QueryContext(ctx, `
		SELECT item_id, station_id, min_value FROM market_spikes
		WHERE status = 'active' AND consignable = 1 AND last_seen >= ?`, cutoff)
	if err != nil {
		return nil, fmt.Errorf("query active consign spikes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]SpikeRoute{}
	for rows.Next() {
		var item, station string
		var v float64
		if err := rows.Scan(&item, &station, &v); err != nil {
			return nil, fmt.Errorf("scan active consign spike: %w", err)
		}
		r := out[item]
		if r.Stations == nil {
			r.Stations = map[string]bool{}
		}
		r.Stations[station] = true
		r.MinValue = math.Max(r.MinValue, v)
		out[item] = r
	}
	return out, rows.Err()
}

// activeConsignSpikeAt reports whether item has an active consignable spike
// at station seen within the last 30 minutes of now.
func activeConsignSpikeAt(ctx context.Context, tx *sql.Tx, item, station string, now time.Time) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM market_spikes
		WHERE item_id = ? AND station_id = ? AND status = 'active' AND consignable = 1 AND last_seen >= ?`,
		item, station, now.UTC().Add(-spikeActiveWindow).Format(time.RFC3339)).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("read active spike %s@%s: %w", item, station, err)
	}
	return n > 0, nil
}
