package budget

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"time"

	_ "modernc.org/sqlite" // sqlite driver
)

// staleAfter is the age at which an unsettled reservation is treated as a
// crash leftover.
const staleAfter = 10 * time.Minute

// nano is the fixed-point unit (1e-9 USD) amounts are stored in, so sums of
// small reservations compare exactly against allowances.
const nano = 1e9

// LedgerConfig sets allowances. Days are UTC.
type LedgerConfig struct {
	// DailyUSD is each tier's daily allowance; a tier absent from the map
	// has allowance 0 and every reserve for it is refused.
	DailyUSD map[string]float64
	// RolloverDays is how many previous days' unspent allowance carries
	// forward (default 3 via DefaultLedgerConfig).
	RolloverDays int
	// PerPilotDailyUSD caps one pilot's spend per UTC day across tiers; it
	// does not roll over. Zero means no per-pilot cap.
	PerPilotDailyUSD float64
}

// DefaultLedgerConfig returns claude 0.80, gemini 0.80, 3 rollover days and
// a 0.25 per-pilot cap.
func DefaultLedgerConfig() LedgerConfig {
	return LedgerConfig{
		DailyUSD:         map[string]float64{"claude": 0.80, "gemini": 0.80},
		RolloverDays:     3,
		PerPilotDailyUSD: 0.25,
	}
}

// Ledger is the sqlite spend ledger.
type Ledger struct {
	db  *sql.DB
	cfg LedgerConfig
	now func() time.Time
}

const schema = `
CREATE TABLE IF NOT EXISTS spend (
  id      INTEGER PRIMARY KEY AUTOINCREMENT,
  day     TEXT    NOT NULL,
  tier    TEXT    NOT NULL,
  pilot   TEXT    NOT NULL,
  nano    INTEGER NOT NULL,
  open    INTEGER NOT NULL,
  created INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS spend_day ON spend(day, tier);`

func toNano(usd float64) int64 { return int64(math.Round(usd * nano)) }

func dayOf(t time.Time) string { return t.UTC().Format("2006-01-02") }

// OpenLedger opens (creating if needed) the ledger at path.
//
// Crash recovery: a reservation still open and older than 10 minutes was
// left by a crash between Reserve and Settle/Release. It is settled at its
// reserved amount (conservative): the money is counted as spent rather than
// lost forever or handed back as free.
func OpenLedger(path string, cfg LedgerConfig) (*Ledger, error) {
	return openLedger(path, cfg, time.Now)
}

func openLedger(path string, cfg LedgerConfig, now func() time.Time) (*Ledger, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("budget: open ledger: %w", err)
	}
	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("budget: wal: %w", err)
	}
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("budget: schema: %w", err)
	}
	cutoff := now().Add(-staleAfter).Unix()
	if _, err := db.Exec("UPDATE spend SET open=0 WHERE open=1 AND created<?", cutoff); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("budget: recover stale reservations: %w", err)
	}
	return &Ledger{db: db, cfg: cfg, now: now}, nil
}

// Close closes the ledger.
func (l *Ledger) Close() error { return l.db.Close() }

// dayTotals returns tier spend (settled plus open) per day from from..to.
func dayTotals(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, tier, from, to string) (map[string]int64, error) {
	rows, err := q.QueryContext(ctx,
		"SELECT day, SUM(nano) FROM spend WHERE tier=? AND day>=? AND day<=? GROUP BY day", tier, from, to)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int64{}
	for rows.Next() {
		var d string
		var n int64
		if err := rows.Scan(&d, &n); err != nil {
			return nil, err
		}
		out[d] = n
	}
	return out, rows.Err()
}

// allowanceNano computes today's allowance for tier: the daily amount plus
// unspent allowance of up to RolloverDays previous days. History is simulated
// day by day with oldest-first consumption, so carry already spent is not
// counted again.
func (l *Ledger) allowanceNano(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, tier string, now time.Time) (int64, error) {
	daily := toNano(l.cfg.DailyUSD[tier])
	if daily <= 0 {
		return 0, nil
	}
	r := max(l.cfg.RolloverDays, 0)
	today := now.UTC().Truncate(24 * time.Hour)
	span := 2*r + 1
	start := today.AddDate(0, 0, -span)
	totals, err := dayTotals(ctx, q, tier, dayOf(start), dayOf(today.AddDate(0, 0, -1)))
	if err != nil {
		return 0, err
	}
	type bank struct {
		idx int
		rem int64
	}
	var banks []bank
	for i := range span {
		day := start.AddDate(0, 0, i)
		// expire banks older than r days
		kept := banks[:0]
		for _, b := range banks {
			if i-b.idx <= r {
				kept = append(kept, b)
			}
		}
		banks = kept
		spent := totals[dayOf(day)]
		for j := range banks { // oldest first
			use := min(spent, banks[j].rem)
			banks[j].rem -= use
			spent -= use
		}
		own := daily - spent
		if own < 0 {
			own = 0
		}
		banks = append(banks, bank{idx: i, rem: own})
	}
	total := daily
	for _, b := range banks {
		if span-b.idx <= r {
			total += b.rem
		}
	}
	return total, nil
}

// Reserve atomically reserves estUSD against tier's allowance and the
// pilot's per-pilot ceiling. Outstanding reservations count as spent. ok is
// false (with nil error) when the reservation is refused.
func (l *Ledger) Reserve(tier, pilot string, estUSD float64, now time.Time) (int64, bool, error) {
	ctx := context.Background()
	conn, err := l.db.Conn(ctx)
	if err != nil {
		return 0, false, fmt.Errorf("budget: conn: %w", err)
	}
	defer func() { _ = conn.Close() }()
	if _, err = conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return 0, false, fmt.Errorf("budget: begin: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(ctx, "ROLLBACK")
		}
	}()

	est := toNano(estUSD)
	day := dayOf(now)
	allow, err := l.allowanceNano(ctx, conn, tier, now)
	if err != nil {
		return 0, false, fmt.Errorf("budget: allowance: %w", err)
	}
	var spent int64
	if err = conn.QueryRowContext(ctx,
		"SELECT COALESCE(SUM(nano),0) FROM spend WHERE tier=? AND day=?", tier, day).Scan(&spent); err != nil {
		return 0, false, fmt.Errorf("budget: spent: %w", err)
	}
	// spent today counts against the pooled allowance; carry already used by
	// earlier days is accounted for in allowanceNano.
	if spent+est > allow {
		return 0, false, nil
	}
	if l.cfg.PerPilotDailyUSD > 0 {
		var ps int64
		if err = conn.QueryRowContext(ctx,
			"SELECT COALESCE(SUM(nano),0) FROM spend WHERE pilot=? AND day=?", pilot, day).Scan(&ps); err != nil {
			return 0, false, fmt.Errorf("budget: pilot spent: %w", err)
		}
		if ps+est > toNano(l.cfg.PerPilotDailyUSD) {
			return 0, false, nil
		}
	}
	res, err := conn.ExecContext(ctx,
		"INSERT INTO spend(day,tier,pilot,nano,open,created) VALUES(?,?,?,?,1,?)",
		day, tier, pilot, est, now.Unix())
	if err != nil {
		return 0, false, fmt.Errorf("budget: insert: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, false, fmt.Errorf("budget: id: %w", err)
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return 0, false, fmt.Errorf("budget: commit: %w", err)
	}
	committed = true
	return id, true, nil
}

// Settle replaces the reserved amount with the actual one, which may exceed
// the estimate and is recorded regardless. Unknown or closed reservations
// are an error.
func (l *Ledger) Settle(resID int64, actualUSD float64) error {
	res, err := l.db.Exec("UPDATE spend SET nano=?, open=0 WHERE id=? AND open=1", toNano(actualUSD), resID)
	return oneRow(res, err, "settle", resID)
}

// Release removes an open reservation. Unknown or closed reservations are an
// error.
func (l *Ledger) Release(resID int64) error {
	res, err := l.db.Exec("DELETE FROM spend WHERE id=? AND open=1", resID)
	return oneRow(res, err, "release", resID)
}

func oneRow(res sql.Result, err error, op string, id int64) error {
	if err != nil {
		return fmt.Errorf("budget: %s: %w", op, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("budget: %s: %w", op, err)
	}
	if n != 1 {
		return fmt.Errorf("budget: %s: %w: %d", op, errNoReservation, id)
	}
	return nil
}

var errNoReservation = errors.New("no open reservation")

// Today returns tier spend (settled plus outstanding) for now's UTC day and
// today's allowance including rollover.
func (l *Ledger) Today(tier string, now time.Time) (spent, allowance float64, err error) {
	ctx := context.Background()
	var s int64
	if err = l.db.QueryRowContext(ctx,
		"SELECT COALESCE(SUM(nano),0) FROM spend WHERE tier=? AND day=?", tier, dayOf(now)).Scan(&s); err != nil {
		return 0, 0, fmt.Errorf("budget: today: %w", err)
	}
	a, err := l.allowanceNano(ctx, l.db, tier, now)
	if err != nil {
		return 0, 0, fmt.Errorf("budget: today: %w", err)
	}
	return float64(s) / nano, float64(a) / nano, nil
}
