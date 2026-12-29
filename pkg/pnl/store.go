// Package pnl keeps a per-day profit-and-loss ledger in SQLite.
package pnl

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// Row is one ledger row. Day is "2006-01-02".
type Row struct {
	Day, PlayerID, AgentID, FactionID, Fleet           string
	Account, Bucket, Counterparty, CounterpartyFaction string
	Amount                                             float64
	Events                                             int
}

// ProdRow is one production row.
type ProdRow struct {
	Day, PlayerID, AgentID, FactionID, Fleet, Kind, ItemID string
	Units                                                  float64
}

// TreasuryEvent is a timestamped treasury movement.
type TreasuryEvent struct {
	FactionID string
	At        time.Time
	Amount    float64
}

// Reading is a treasury balance reading.
type Reading struct {
	FactionID string
	At        time.Time
	Balance   float64
}

// DayData is everything stored for one day.
type DayData struct {
	Rows     []Row
	Prod     []ProdRow
	Treasury []TreasuryEvent
	Cash     map[string]float64 // player id -> closing balance of the day
}

// State is the roll-up bookkeeping. FirstRun is set once, on the first SetState.
type State struct {
	LastDay      string
	RulesVersion int
	FirstRun     time.Time
	// FactionLogRows is how many faction-log rows the last roll could see. A
	// log still being walked back gains rows on days long since rolled.
	FactionLogRows int64
}

// Store is the ledger database.
type Store struct{ db *sql.DB }

const schema = `
CREATE TABLE IF NOT EXISTS ledger(
  day TEXT NOT NULL, player_id TEXT NOT NULL, agent_id TEXT NOT NULL,
  faction_id TEXT NOT NULL, fleet TEXT NOT NULL, account TEXT NOT NULL,
  bucket TEXT NOT NULL, counterparty TEXT NOT NULL, counterparty_faction TEXT NOT NULL,
  amount REAL NOT NULL, events INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ledger_day ON ledger(day);
CREATE TABLE IF NOT EXISTS production(
  day TEXT NOT NULL, player_id TEXT NOT NULL, agent_id TEXT NOT NULL,
  faction_id TEXT NOT NULL, fleet TEXT NOT NULL, kind TEXT NOT NULL,
  item_id TEXT NOT NULL, units REAL NOT NULL);
CREATE INDEX IF NOT EXISTS production_day ON production(day);
CREATE TABLE IF NOT EXISTS treasury_events(
  faction_id TEXT NOT NULL, at TEXT NOT NULL, amount REAL NOT NULL);
CREATE INDEX IF NOT EXISTS treasury_events_at ON treasury_events(at);
CREATE TABLE IF NOT EXISTS treasury(
  faction_id TEXT NOT NULL, captured_at TEXT NOT NULL, balance REAL NOT NULL,
  PRIMARY KEY(faction_id, captured_at));
CREATE TABLE IF NOT EXISTS cash(
  day TEXT NOT NULL, player_id TEXT NOT NULL, balance REAL NOT NULL,
  PRIMARY KEY(day, player_id));
CREATE TABLE IF NOT EXISTS trades(
  day TEXT NOT NULL, player_id TEXT NOT NULL, agent_id TEXT NOT NULL,
  faction_id TEXT NOT NULL, fleet TEXT NOT NULL, kind TEXT NOT NULL,
  units REAL NOT NULL, proceeds REAL NOT NULL, cost REAL NOT NULL);
CREATE INDEX IF NOT EXISTS trades_day ON trades(day);
CREATE TABLE IF NOT EXISTS roll_state(k TEXT PRIMARY KEY, v TEXT NOT NULL);
`

func fmtTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// Open creates the file and schema if needed.
func Open(path string) (*Store, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	dsn := "file:" + (&url.URL{Path: abs}).EscapedPath() +
		"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("pnl schema: %w", err)
	}
	return &Store{db: db}, nil
}

// OpenReadOnly opens an existing ledger; it fails if the file is missing.
func OpenReadOnly(path string) (*Store, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: abs, RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// DB exposes the handle for the readers in statement.go.
func (s *Store) DB() *sql.DB { return s.db }

// ReplaceDay deletes the day's rows in all four tables and inserts d, in one transaction.
func (s *Store) ReplaceDay(ctx context.Context, day string, d DayData) (err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	for _, q := range []string{
		"DELETE FROM ledger WHERE day=?",
		"DELETE FROM production WHERE day=?",
		"DELETE FROM cash WHERE day=?",
		"DELETE FROM treasury_events WHERE substr(at,1,10)=?",
	} {
		if _, err = tx.ExecContext(ctx, q, day); err != nil {
			return err
		}
	}
	for _, r := range d.Rows {
		if _, err = tx.ExecContext(ctx, `INSERT INTO ledger(day,player_id,agent_id,faction_id,fleet,account,bucket,counterparty,counterparty_faction,amount,events)
VALUES(?,?,?,?,?,?,?,?,?,?,?)`, r.Day, r.PlayerID, r.AgentID, r.FactionID, r.Fleet, r.Account, r.Bucket, r.Counterparty, r.CounterpartyFaction, r.Amount, r.Events); err != nil {
			return err
		}
	}
	for _, p := range d.Prod {
		if _, err = tx.ExecContext(ctx, `INSERT INTO production(day,player_id,agent_id,faction_id,fleet,kind,item_id,units)
VALUES(?,?,?,?,?,?,?,?)`, p.Day, p.PlayerID, p.AgentID, p.FactionID, p.Fleet, p.Kind, p.ItemID, p.Units); err != nil {
			return err
		}
	}
	for _, e := range d.Treasury {
		if _, err = tx.ExecContext(ctx, "INSERT INTO treasury_events(faction_id,at,amount) VALUES(?,?,?)",
			e.FactionID, fmtTime(e.At), e.Amount); err != nil {
			return err
		}
	}
	for pid, bal := range d.Cash {
		if _, err = tx.ExecContext(ctx, "INSERT INTO cash(day,player_id,balance) VALUES(?,?,?)", day, pid, bal); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// AddReadings stores treasury readings, ignoring duplicates on (faction_id, captured_at).
func (s *Store) AddReadings(ctx context.Context, rs []Reading) (err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	for _, r := range rs {
		if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO treasury(faction_id,captured_at,balance) VALUES(?,?,?)",
			r.FactionID, fmtTime(r.At), r.Balance); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// State reads the roll state; missing keys yield zero values.
func (s *Store) State(ctx context.Context) (State, error) {
	var st State
	rows, err := s.db.QueryContext(ctx, "SELECT k, v FROM roll_state")
	if err != nil {
		return st, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return st, err
		}
		switch k {
		case "last_day":
			st.LastDay = v
		case "rules_version":
			st.RulesVersion, _ = strconv.Atoi(v)
		case "faction_log_rows":
			st.FactionLogRows, _ = strconv.ParseInt(v, 10, 64)
		case "first_run":
			st.FirstRun, _ = time.Parse(time.RFC3339, v)
		}
	}
	return st, rows.Err()
}

// SetState writes the roll state. FirstRun is stored only if not already set.
func (s *Store) SetState(ctx context.Context, st State) (err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	const upsert = "INSERT INTO roll_state(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v"
	if _, err = tx.ExecContext(ctx, upsert, "last_day", st.LastDay); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, upsert, "rules_version", strconv.Itoa(st.RulesVersion)); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, upsert, "faction_log_rows", strconv.FormatInt(st.FactionLogRows, 10)); err != nil {
		return err
	}
	if !st.FirstRun.IsZero() {
		if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO roll_state(k,v) VALUES('first_run',?)", fmtTime(st.FirstRun)); err != nil {
			return err
		}
	}
	return tx.Commit()
}
