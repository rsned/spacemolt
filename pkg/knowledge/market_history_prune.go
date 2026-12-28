package knowledge

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/rsned/spacemolt/pkg/game"
)

// historyPruneScanSize is how many expired rowids one read collects before
// they are deleted. The read holds no write lock, and that is the point: the
// tables have no index led by bucket_utc, so finding expired rows walks a whole
// index of several million entries. Done inside the delete transaction, that
// walk held the KB write lock for 20-90 s on every pass and every fleet writer
// (sightings, wildlife, demand captures) failed SQLITE_BUSY meanwhile
// (2026-12-28: 88 failures in one 96 s pass).
const historyPruneScanSize = 50_000

// historyPruneBatchSize is how many rows one delete transaction removes. It is
// a lock-duration budget: each transaction deletes by rowid, so it holds the KB
// write lock only for the deletes themselves.
const historyPruneBatchSize = 2_000

// historyPruneBatchPause yields the write lock between batches so fleet writers
// (sightings, demand captures) can interleave; SQLite has no fairness queue.
// A variable only so tests can drop the wait.
var historyPruneBatchPause = game.SleepQuick

// PruneMarketHistory deletes market_demand_history and market_supply_history
// rows whose hourly bucket is older than olderThan, returning the rows removed
// from each table. Deletes are batched (see historyPruneScanSize). Freed pages
// are reused by later inserts; the file only shrinks after a VACUUM.
func (kb *SQLiteKB) PruneMarketHistory(ctx context.Context, olderThan time.Time) (demand, supply int64, err error) {
	demand, err = kb.pruneHistoryTable(ctx, "market_demand_history", olderThan)
	if err != nil {
		return demand, 0, err
	}
	supply, err = kb.pruneHistoryTable(ctx, "market_supply_history", olderThan)

	return demand, supply, err
}

// pruneHistoryTable deletes rows of table older than olderThan: it reads a
// page of expired rowids with no transaction open, then deletes them in small
// batches. table is interpolated into the SQL, so only this file's constant
// names may be passed.
func (kb *SQLiteKB) pruneHistoryTable(ctx context.Context, table string, olderThan time.Time) (int64, error) {
	cutoff := olderThan.UTC().Format(time.RFC3339)

	var total int64
	for {
		ids, err := kb.expiredHistoryRowIDs(ctx, table, cutoff)
		if err != nil {
			return total, err
		}
		for batch := range slices.Chunk(ids, historyPruneBatchSize) {
			deleted, err := kb.deleteHistoryRows(ctx, table, cutoff, batch)
			total += deleted
			if err != nil {
				return total, err
			}
			select {
			case <-ctx.Done():
				return total, ctx.Err()
			case <-time.After(historyPruneBatchPause):
			}
		}
		if len(ids) < historyPruneScanSize {
			return total, nil
		}
	}
}

// expiredHistoryRowIDs returns up to historyPruneScanSize rowids of table whose
// bucket is before cutoff. It runs outside any transaction, so the index walk
// it needs blocks no writer.
func (kb *SQLiteKB) expiredHistoryRowIDs(ctx context.Context, table, cutoff string) ([]any, error) {
	rows, err := kb.db.QueryContext(ctx,
		`SELECT rowid FROM `+table+` WHERE bucket_utc < ? LIMIT ?`, cutoff, historyPruneScanSize)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var ids []any
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}

	return ids, rows.Err()
}

// deleteHistoryRows deletes the given rowids of table in one transaction. The
// cutoff is re-checked so a rowid reused since the scan is never removed.
func (kb *SQLiteKB) deleteHistoryRows(ctx context.Context, table, cutoff string, ids []any) (int64, error) {
	query := `DELETE FROM ` + table + ` WHERE bucket_utc < ? AND rowid IN (?` +
		strings.Repeat(",?", len(ids)-1) + `)`
	args := append([]any{cutoff}, ids...)

	var deleted int64
	err := kb.inTx(ctx, func(tx txer) error {
		res, err := tx.ExecContext(ctx, query, args...)
		if err != nil {
			return err
		}
		deleted, err = res.RowsAffected()

		return err
	})

	return deleted, err
}
