package assets

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// InsertFactionLogEvents appends faction-log events, ignoring any event_id
// already stored for the faction. Returns the number of rows inserted.
func (s *Store) InsertFactionLogEvents(ctx context.Context, factionID string, evs []ActionLogEvent) (int, error) {
	if s == nil || s.db == nil || factionID == "" || len(evs) == 0 {
		return 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("assets: begin faction_log insert: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO faction_log_events (faction_id, event_id, event_type, category, created_at, data_json)
		VALUES (?,?,?,?,?,?)
		ON CONFLICT(faction_id, event_id) DO NOTHING`)
	if err != nil {
		return 0, fmt.Errorf("assets: prepare faction_log insert: %w", err)
	}
	defer func() { _ = stmt.Close() }()

	inserted := 0
	for _, e := range evs {
		data, err := MarshalActionLogData(e.Data)
		if err != nil {
			return 0, err
		}
		res, err := stmt.ExecContext(ctx, factionID, e.EventID, e.EventType, e.Category, e.CreatedAt, data)
		if err != nil {
			return 0, fmt.Errorf("assets: insert faction_log event %d: %w", e.EventID, err)
		}
		if n, err := res.RowsAffected(); err == nil {
			inserted += int(n)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("assets: commit faction_log insert: %w", err)
	}

	return inserted, nil
}

// LoadFactionLogCursor returns a faction's walk position. ok is false when the
// faction log has never been polled.
func (s *Store) LoadFactionLogCursor(ctx context.Context, factionID string) (ActionLogCursor, bool, error) {
	if s == nil || s.db == nil || factionID == "" {
		return ActionLogCursor{}, false, nil
	}
	var (
		c        ActionLogCursor
		caughtUp int
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT next_since_id, events_stored, caught_up, captured_at
		FROM faction_log_cursor WHERE faction_id = ?`, factionID).Scan(
		&c.NextSinceID, &c.EventsStored, &caughtUp, &c.CapturedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return ActionLogCursor{}, false, nil
	}
	if err != nil {
		return ActionLogCursor{}, false, fmt.Errorf("assets: load faction_log cursor %s: %w", factionID, err)
	}
	c.CaughtUp = caughtUp != 0

	return c, true, nil
}

// SaveFactionLogCursor writes a faction's walk position.
func (s *Store) SaveFactionLogCursor(ctx context.Context, factionID string, c ActionLogCursor, now time.Time) error {
	if s == nil || s.db == nil || factionID == "" {
		return nil
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO faction_log_cursor (faction_id, next_since_id, events_stored, caught_up, captured_at)
		VALUES (?,?,?,?,?)
		ON CONFLICT(faction_id) DO UPDATE SET
			next_since_id = excluded.next_since_id,
			events_stored = excluded.events_stored,
			caught_up     = excluded.caught_up,
			captured_at   = excluded.captured_at`,
		factionID, c.NextSinceID, c.EventsStored, boolToInt(c.CaughtUp), rfc3339(now),
	); err != nil {
		return fmt.Errorf("assets: save faction_log cursor %s: %w", factionID, err)
	}

	return nil
}
