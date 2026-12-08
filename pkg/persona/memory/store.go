package memory

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rsned/spacemolt/pkg/persona/declog"
	_ "modernc.org/sqlite" // sqlite driver
)

const schema = `
CREATE TABLE IF NOT EXISTS events (
	id TEXT PRIMARY KEY,
	encounter TEXT NOT NULL,
	at INTEGER NOT NULL,
	kind TEXT NOT NULL,
	actor TEXT NOT NULL,
	target TEXT NOT NULL,
	actor_name TEXT NOT NULL DEFAULT '',
	target_name TEXT NOT NULL DEFAULT '',
	system_id TEXT NOT NULL DEFAULT '',
	poi_id TEXT NOT NULL DEFAULT '',
	amount INTEGER NOT NULL DEFAULT 0,
	staged INTEGER NOT NULL DEFAULT 0,
	source TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS events_actor_at ON events(actor, at);
CREATE INDEX IF NOT EXISTS events_target_at ON events(target, at);
CREATE INDEX IF NOT EXISTS events_encounter ON events(encounter);
`

// Store is the sqlite-backed event store.
type Store struct{ db *sql.DB }

// Open opens path, creating the file and table if absent. The file is put
// in WAL mode so the service and the operator command can use it together.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("memory: open: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("memory: wal: %w", err)
	}
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("memory: init: %w", err)
	}
	return &Store{db: db}, nil
}

// Close closes the store.
func (s *Store) Close() error { return s.db.Close() }

func validate(e Event) error {
	if _, ok := GradeOf(e.Kind); !ok {
		return fmt.Errorf("memory: unknown kind %q", e.Kind)
	}
	switch {
	case e.Actor == "" || e.Target == "":
		return errors.New("memory: empty actor or target")
	case e.Actor == e.Target:
		return errors.New("memory: actor equals target")
	case e.At.IsZero():
		return errors.New("memory: zero time")
	case IsThing(e.Target):
		return errors.New("memory: a thing cannot be a target")
	case e.Amount < 0:
		return errors.New("memory: negative amount")
	case IsThing(e.Actor) && (e.Kind == TollPaid || e.Kind == TollRefused):
		return fmt.Errorf("memory: a thing cannot take part in %s", e.Kind)
	}
	aOut, tOut := IsOutside(e.Actor), IsOutside(e.Target)
	aThing := IsThing(e.Actor)
	switch {
	case aOut && tOut:
		return errors.New("memory: both parties outside")
	case aThing && e.ActorName == "":
		return errors.New("memory: thing actor needs a name")
	case aOut && e.ActorName == "":
		return errors.New("memory: outside actor needs a name")
	case tOut && e.TargetName == "":
		return errors.New("memory: outside target needs a name")
	case e.Staged && (aOut || tOut):
		return errors.New("memory: staged event with an outside party")
	case aThing && tOut:
		return errors.New("memory: no fleet pilot in the row")
	}
	return nil
}

// Append writes evs in one transaction. An empty ID is filled with a new
// time-sortable id; an empty Encounter is set to the first event's ID.
func (s *Store) Append(evs ...Event) error {
	if len(evs) == 0 {
		return nil
	}
	rows := make([]Event, len(evs))
	copy(rows, evs)
	for i := range rows {
		if err := validate(rows[i]); err != nil {
			return err
		}
		if rows[i].ID == "" {
			rows[i].ID = declog.NewID(time.Now())
		}
	}
	for i := range rows {
		if rows[i].Encounter == "" {
			rows[i].Encounter = rows[0].ID
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("memory: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, e := range rows {
		_, err := tx.Exec(`INSERT INTO events (id, encounter, at, kind, actor, target, actor_name, target_name,
			system_id, poi_id, amount, staged, source) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			e.ID, e.Encounter, e.At.UnixNano(), string(e.Kind), e.Actor, e.Target, e.ActorName, e.TargetName,
			e.SystemID, e.POIID, e.Amount, e.Staged, e.Source)
		if err != nil {
			return fmt.Errorf("memory: insert %s: %w", e.ID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("memory: commit: %w", err)
	}
	return nil
}

// Query selects events. Pilots is required.
type Query struct {
	Pilots        []string  // either party is one of these (required)
	Others        []string  // the other party is one of these; nil = anyone
	Since         time.Time // At >= Since
	Until         time.Time // At <= Until; zero = no bound
	IncludeStaged bool
	Source        string // "" = any
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// Events returns the matching events, oldest first.
func (s *Store) Events(q Query) ([]Event, error) {
	if len(q.Pilots) == 0 {
		return nil, errors.New("memory: query needs pilots")
	}
	var args []any
	list := func(ids []string) string {
		for _, id := range ids {
			args = append(args, id)
		}
		return "(" + placeholders(len(ids)) + ")"
	}
	where := "(actor IN " + list(q.Pilots)
	if len(q.Others) > 0 {
		where += " AND target IN " + list(q.Others)
		where += ") OR (target IN " + list(q.Pilots) + " AND actor IN " + list(q.Others) + ")"
	} else {
		where += ") OR (target IN " + list(q.Pilots) + ")"
	}
	where = "(" + where + ")"
	if !q.Since.IsZero() {
		where += " AND at >= ?"
		args = append(args, q.Since.UnixNano())
	}
	if !q.Until.IsZero() {
		where += " AND at <= ?"
		args = append(args, q.Until.UnixNano())
	}
	if !q.IncludeStaged {
		where += " AND staged = 0"
	}
	if q.Source != "" {
		where += " AND source = ?"
		args = append(args, q.Source)
	}
	return s.selectEvents(where, args)
}

// Recollect returns everything pilot's memory draws on: the pilot's events
// in [since, until] (a zero bound is open), plus every other row of the
// same encounters, so a group encounter is seen whole (co-actors, every
// target, and a fired_on row between other pilots). Staged rows are read
// only when includeStaged. Oldest first.
func (s *Store) Recollect(pilot string, since, until time.Time, includeStaged bool) ([]Event, error) {
	var filter string
	var fargs []any
	if !since.IsZero() {
		filter += " AND at >= ?"
		fargs = append(fargs, since.UnixNano())
	}
	if !until.IsZero() {
		filter += " AND at <= ?"
		fargs = append(fargs, until.UnixNano())
	}
	if !includeStaged {
		filter += " AND staged = 0"
	}
	where := "encounter IN (SELECT encounter FROM events WHERE (actor = ? OR target = ?)" + filter + ")" + filter
	args := append([]any{pilot, pilot}, fargs...)
	args = append(args, fargs...)
	return s.selectEvents(where, args)
}

func (s *Store) selectEvents(where string, args []any) ([]Event, error) {
	rows, err := s.db.Query(`SELECT id, encounter, at, kind, actor, target, actor_name, target_name,
		system_id, poi_id, amount, staged, source FROM events WHERE `+where+` ORDER BY at, id`, args...)
	if err != nil {
		return nil, fmt.Errorf("memory: query: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Event
	for rows.Next() {
		var e Event
		var at int64
		var kind string
		if err := rows.Scan(&e.ID, &e.Encounter, &at, &kind, &e.Actor, &e.Target, &e.ActorName, &e.TargetName,
			&e.SystemID, &e.POIID, &e.Amount, &e.Staged, &e.Source); err != nil {
			return nil, fmt.Errorf("memory: scan: %w", err)
		}
		e.Kind = Kind(kind)
		e.At = time.Unix(0, at).UTC()
		out = append(out, e)
	}
	return out, rows.Err()
}
