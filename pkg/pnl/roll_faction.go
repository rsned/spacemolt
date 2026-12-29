package pnl

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// factionEntry is one classified faction-log event.
type factionEntry struct {
	at time.Time
	en Entry
}

// factionLogProgress reports how many faction-log rows assets holds and
// whether any faction's walk has yet to reach the present. An assets
// database from before the faction log reports none.
func factionLogProgress(ctx context.Context, assets *sql.DB) (rows int64, behind bool, err error) {
	var n int
	if err = assets.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='faction_log_events'").Scan(&n); err != nil || n == 0 {
		return 0, false, err
	}
	if err = assets.QueryRowContext(ctx, "SELECT COUNT(*) FROM faction_log_events").Scan(&rows); err != nil {
		return 0, false, fmt.Errorf("count faction log: %w", err)
	}
	if err = assets.QueryRowContext(ctx, "SELECT COUNT(*) FROM faction_log_cursor WHERE caught_up = 0").Scan(&n); err != nil {
		return 0, false, fmt.Errorf("read faction log cursors: %w", err)
	}
	return rows, n > 0, nil
}

// factionEntries classifies the faction-log events of [from, upper) and
// returns their treasury entries by day. An event whose id is also in a
// member's own log is left to that log's rules.
func factionEntries(ctx context.Context, assets *sql.DB, w World, from, upper string) (map[string][]factionEntry, error) {
	out := map[string][]factionEntry{}
	var has int
	if err := assets.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='faction_log_events'").Scan(&has); err != nil || has == 0 {
		return out, err
	}
	types := FactionLogTypes()
	in := strings.TrimSuffix(strings.Repeat("?,", len(types)), ",")
	args := make([]any, 0, len(types)+2)
	for _, t := range types {
		args = append(args, t)
	}
	args = append(args, from, upper)

	memberHas := map[int64]bool{}
	err := queryEach(ctx, assets, `SELECT event_id FROM action_log_events
WHERE event_type IN (`+in+`) AND created_at >= ? AND created_at < ?`, func(r *sql.Rows) error {
		var id int64
		if err := r.Scan(&id); err != nil {
			return err
		}
		memberHas[id] = true
		return nil
	}, args...)
	if err != nil {
		return nil, fmt.Errorf("read member faction events: %w", err)
	}

	err = queryEach(ctx, assets, `SELECT faction_id, event_id, event_type, created_at, data_json FROM faction_log_events
WHERE event_type IN (`+in+`) AND created_at >= ? AND created_at < ? ORDER BY created_at, event_id`, func(r *sql.Rows) error {
		var fid, typ, createdAt, dataJSON string
		var id int64
		if serr := r.Scan(&fid, &id, &typ, &createdAt, &dataJSON); serr != nil {
			return serr
		}
		at, placed := eventTime(createdAt)
		if !placed || memberHas[id] {
			return nil
		}
		data, derr := decodeData(dataJSON)
		if derr != nil {
			return nil //nolint:nilerr // an unreadable event is skipped, as the member log skips it
		}
		if en, ok := ClassifyFaction(Event{Type: typ, At: at, Data: data}, fid, w); ok {
			day := at.Format(dayLayout)
			out[day] = append(out[day], factionEntry{at: at, en: en})
		}
		return nil
	}, args...)
	if err != nil {
		return nil, fmt.Errorf("read faction log: %w", err)
	}
	return out, nil
}

// bookFaction adds the day's faction-log entries to its rows and treasury
// movements, under the faction's own ledger player.
func (d *dayAcc) bookFaction() {
	for _, f := range d.faction {
		en := f.en
		pid := FactionPlayerPrefix + en.FactionID
		k := rowKey{pid, en.Account, en.Bucket, en.Counterparty, en.CounterpartyFaction, en.FactionID}
		r, ok := d.rows[k]
		if !ok {
			r = &Row{Day: d.day, PlayerID: pid, AgentID: factionAgent, FactionID: en.FactionID,
				Account: en.Account, Bucket: en.Bucket, Counterparty: en.Counterparty, CounterpartyFaction: en.CounterpartyFaction}
			d.rows[k] = r
		}
		r.Amount += en.Amount
		r.Events++
		d.treasury = append(d.treasury, TreasuryEvent{FactionID: en.FactionID, At: f.at, Amount: en.Amount})
	}
	d.faction = nil
}
