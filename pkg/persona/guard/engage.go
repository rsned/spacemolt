package guard

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	_ "modernc.org/sqlite"
)

// DoNotEngagePattern matches an outside player's message that asks us to go
// away; the sender is then marked do-not-engage for good.
var DoNotEngagePattern = regexp.MustCompile(`(?i)\b(stop|bots?|spam|report)\b`)

// Caps are the engagement limits Allow enforces. Days and hours are UTC.
type Caps struct {
	PerPilotDay     int           // lines per pilot per UTC day
	PerPilotHour    int           // lines per pilot in any rolling hour
	MinGap          time.Duration // minimum time between a pilot's lines
	FleetDay        int           // lines fleet-wide per UTC day
	PerSenderDay    int           // exchanges per outside sender, per pilot, per UTC day
	MaxDepth        int           // conversation depth limit
	AmbientPerPilot int           // unaddressed responses per pilot per UTC day
}

// DefaultCaps are the production limits.
func DefaultCaps() Caps {
	return Caps{
		PerPilotDay: 6, PerPilotHour: 2, MinGap: 10 * time.Minute,
		FleetDay: 40, PerSenderDay: 4, MaxDepth: 3, AmbientPerPilot: 2,
	}
}

// Ledger records every line the personas send and decides whether another is
// allowed. It is backed by sqlite. One service process owns the ledger:
// Allow followed by Record is not atomic across processes.
type Ledger struct {
	db *sql.DB
	// Caps may be adjusted before use; OpenLedger sets DefaultCaps.
	Caps Caps
}

const ledgerSchema = `
CREATE TABLE IF NOT EXISTS lines (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	pilot TEXT NOT NULL,
	channel TEXT NOT NULL,
	sender TEXT NOT NULL,
	ambient INTEGER NOT NULL,
	ts INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS lines_pilot_ts ON lines(pilot, ts);
CREATE INDEX IF NOT EXISTS lines_ts ON lines(ts);
CREATE TABLE IF NOT EXISTS do_not_engage (
	sender TEXT PRIMARY KEY,
	reason TEXT NOT NULL
);`

// OpenLedger opens (creating if needed) the ledger database at path.
func OpenLedger(path string) (*Ledger, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("guard: create dir: %w", err)
	}
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("guard: open ledger: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(ledgerSchema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("guard: init ledger: %w", err)
	}
	return &Ledger{db: db, Caps: DefaultCaps()}, nil
}

// Close closes the database.
func (l *Ledger) Close() error { return l.db.Close() }

func (l *Ledger) count(query string, args ...any) (int, error) {
	var n int
	err := l.db.QueryRow(query, args...).Scan(&n)
	return n, err
}

// Allow reports whether pilot may send another line now. When it may not, the
// string is a short stable token naming the cap that refused it: do_not_engage,
// fleet_day, pilot_day, pilot_hour, gap, sender_day, depth, ambient_day, or
// error (the ledger could not be read; it fails closed). outsideSenderID ""
// means the line does not reply to an outside player, so the per-sender checks
// are skipped. ambient marks an unaddressed response.
func (l *Ledger) Allow(pilot, outsideSenderID string, depth int, ambient bool, now time.Time) (bool, string) {
	now = now.UTC()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	d0, d1 := dayStart.UnixMilli(), dayStart.AddDate(0, 0, 1).UnixMilli()
	c := l.Caps

	if outsideSenderID != "" && l.DoNotEngage(outsideSenderID) {
		return false, "do_not_engage"
	}
	type check struct {
		token string
		limit int
		query string
		args  []any
	}
	checks := []check{
		{"fleet_day", c.FleetDay, `SELECT COUNT(*) FROM lines WHERE ts>=? AND ts<?`, []any{d0, d1}},
		{"pilot_day", c.PerPilotDay, `SELECT COUNT(*) FROM lines WHERE pilot=? AND ts>=? AND ts<?`, []any{pilot, d0, d1}},
		{"pilot_hour", c.PerPilotHour, `SELECT COUNT(*) FROM lines WHERE pilot=? AND ts>? AND ts<=?`, []any{pilot, now.Add(-time.Hour).UnixMilli(), now.UnixMilli()}},
		{"gap", 1, `SELECT COUNT(*) FROM lines WHERE pilot=? AND ts>? AND ts<=?`, []any{pilot, now.Add(-c.MinGap).UnixMilli(), now.UnixMilli()}},
	}
	if outsideSenderID != "" {
		checks = append(checks, check{"sender_day", c.PerSenderDay, `SELECT COUNT(*) FROM lines WHERE pilot=? AND sender=? AND ts>=? AND ts<?`, []any{pilot, outsideSenderID, d0, d1}})
	}
	for _, ck := range checks {
		n, err := l.count(ck.query, ck.args...)
		if err != nil {
			return false, "error"
		}
		if n >= ck.limit {
			return false, ck.token
		}
	}
	if depth > c.MaxDepth {
		return false, "depth"
	}
	if ambient {
		n, err := l.count(`SELECT COUNT(*) FROM lines WHERE pilot=? AND ambient=1 AND ts>=? AND ts<?`, pilot, d0, d1)
		if err != nil {
			return false, "error"
		}
		if n >= c.AmbientPerPilot {
			return false, "ambient_day"
		}
	}
	return true, ""
}

// AllowChannel reports whether pilot may send another line on channel today
// under the persona's own per-channel cap (policy.speech max_per_day). A cap
// of zero or less allows nothing, and a ledger read error refuses (with the
// error): fail closed.
func (l *Ledger) AllowChannel(pilot, channel string, maxPerDay int, now time.Time) (bool, error) {
	if maxPerDay <= 0 {
		return false, nil
	}
	now = now.UTC()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	n, err := l.count(`SELECT COUNT(*) FROM lines WHERE pilot=? AND channel=? AND ts>=? AND ts<?`,
		pilot, channel, dayStart.UnixMilli(), dayStart.AddDate(0, 0, 1).UnixMilli())
	if err != nil {
		return false, fmt.Errorf("guard: channel count: %w", err)
	}
	return n < maxPerDay, nil
}

// Record notes that pilot sent a line on channel at now. outsideSenderID is ""
// when the line did not reply to an outside player.
func (l *Ledger) Record(pilot, channel, outsideSenderID string, ambient bool, now time.Time) error {
	amb := 0
	if ambient {
		amb = 1
	}
	_, err := l.db.Exec(`INSERT INTO lines(pilot, channel, sender, ambient, ts) VALUES (?,?,?,?,?)`,
		pilot, channel, outsideSenderID, amb, now.UTC().UnixMilli())
	if err != nil {
		return fmt.Errorf("guard: record line: %w", err)
	}
	return nil
}

// MarkDoNotEngage marks senderID as never to be engaged again, by any pilot.
// Marking twice is harmless; the first reason is kept.
func (l *Ledger) MarkDoNotEngage(senderID, reason string) error {
	_, err := l.db.Exec(`INSERT OR IGNORE INTO do_not_engage(sender, reason) VALUES (?,?)`,
		senderID, reason)
	if err != nil {
		return fmt.Errorf("guard: mark do-not-engage: %w", err)
	}
	return nil
}

// DoNotEngage reports whether senderID is marked. A read error counts as
// marked: fail closed.
func (l *Ledger) DoNotEngage(senderID string) bool {
	n, err := l.count(`SELECT COUNT(*) FROM do_not_engage WHERE sender=?`, senderID)
	return err != nil || n > 0
}
