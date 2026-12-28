package pnl

// Frozen weeks: once a week has been over for 48 hours its statements are
// saved, as JSON and as printable HTML, and never rewritten unless forced.

import (
	"bytes"
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// freezeDelay is how long after a week's end its statements are frozen, so
// events logged late are in the ledger first.
const freezeDelay = 48 * time.Hour

// Frozen is one week's saved statements.
type Frozen struct {
	WeekID   string               `json:"week_id"`
	FrozenAt time.Time            `json:"frozen_at"`
	Global   Statement            `json:"global"`
	Factions map[string]Statement `json:"factions"` // faction id, "" = No faction
}

// FreezeDue freezes every week W whose Monday is at or after the week of
// State.FirstRun, that ended at least 48 hours before now, and that has no
// <dir>/<W>.json yet. force, when not "", is a week id frozen regardless of
// the first run and of existing files, replacing them; it is refused before
// the week has been over for 48 hours. It returns the week ids written, oldest first. A nil
// market or kb leaves the memo's estimates out.
func FreezeDue(ctx context.Context, st *Store, cfg Config, market, kb *sql.DB, dir string, now time.Time, force string) ([]string, error) {
	var forced time.Time
	if force != "" {
		var err error
		if forced, err = ParseWeekID(force); err != nil {
			return nil, err
		}
		if due := forced.AddDate(0, 0, 7).Add(freezeDelay); now.Before(due) {
			return nil, fmt.Errorf("week %s cannot be frozen before %s (48h after it ends)",
				force, due.UTC().Format(time.RFC3339))
		}
	}
	state, err := st.State(ctx)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}

	var weeks []time.Time
	if !state.FirstRun.IsZero() {
		for w := WeekStart(state.FirstRun); !now.Before(w.AddDate(0, 0, 7).Add(freezeDelay)); w = w.AddDate(0, 0, 7) {
			if w.Equal(forced) {
				continue // frozen below
			}
			_, err := os.Stat(filepath.Join(dir, WeekID(w)+".json"))
			switch {
			case errors.Is(err, os.ErrNotExist):
				weeks = append(weeks, w)
			case err != nil:
				return nil, err
			}
		}
	}
	if !forced.IsZero() {
		weeks = append(weeks, forced)
	}

	var written []string
	for _, w := range weeks {
		if err := freezeWeek(ctx, st, cfg, market, kb, dir, w, now); err != nil {
			return written, fmt.Errorf("freeze %s: %w", WeekID(w), err)
		}
		written = append(written, WeekID(w))
	}
	return written, nil
}

// freezeWeek writes the HTML files of the week starting at mon, then its JSON,
// whose presence marks the week frozen.
func freezeWeek(ctx context.Context, st *Store, cfg Config, market, kb *sql.DB, dir string, mon, now time.Time) error {
	from, to := mon, mon.AddDate(0, 0, 7)
	build := func(sc Scope) (Statement, error) {
		s, err := Build(ctx, st, cfg, sc, from, to)
		if err != nil {
			return s, err
		}
		s.Provisional = false
		if s.Memo, err = Memo(ctx, st, market, kb, sc, from, to); err != nil {
			return s, err
		}
		s.Trading, err = Trades(ctx, st, sc, from, to)
		return s, err
	}

	fz := Frozen{WeekID: WeekID(mon), FrozenAt: now.UTC(), Factions: map[string]Statement{}}
	var err error
	if fz.Global, err = build(Scope{All: true}); err != nil {
		return err
	}
	factions, err := Factions(ctx, st)
	if err != nil {
		return err
	}
	for _, f := range factions {
		if fz.Factions[f], err = build(Scope{FactionID: f}); err != nil {
			return err
		}
	}

	if err = writeHTML(dir, fz.WeekID+".html", "All factions", fz.Global, now); err != nil {
		return err
	}
	for _, f := range factions {
		tag := fileTag(cfg, f)
		if err = writeHTML(dir, fz.WeekID+"-"+tag+".html", scopeTitle(cfg, f), fz.Factions[f], now); err != nil {
			return err
		}
	}
	b, err := json.MarshalIndent(fz, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(dir, fz.WeekID+".json", append(b, '\n'))
}

// LoadFrozen reads <dir>/<weekID>.json; a missing file is ok=false, nil error.
func LoadFrozen(dir, weekID string) (Frozen, bool, error) {
	var fz Frozen
	b, err := os.ReadFile(filepath.Join(dir, weekID+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return fz, false, nil
	}
	if err != nil {
		return fz, false, err
	}
	if err := json.Unmarshal(b, &fz); err != nil {
		return fz, false, fmt.Errorf("frozen week %s: %w", weekID, err)
	}
	return fz, true, nil
}

// FactionTags returns faction id -> tag from faction_profile.
func FactionTags(ctx context.Context, assets *sql.DB) (map[string]string, error) {
	out := map[string]string{}
	err := queryEach(ctx, assets, "SELECT faction_id, tag FROM faction_profile", func(r *sql.Rows) error {
		var id, tag string
		if err := r.Scan(&id, &tag); err != nil {
			return err
		}
		out[id] = tag
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read faction tags: %w", err)
	}
	return out, nil
}

// fileTag is the file-name part for faction f: its tag lower-cased with
// anything but letters, digits, '-' and '_' dropped; the faction id when it
// has no usable tag; "none" for No faction.
func fileTag(cfg Config, f string) string {
	if f == "" {
		return "none"
	}
	clean := func(s string) string {
		return strings.Map(func(r rune) rune {
			switch {
			case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
				return r
			}
			return -1
		}, strings.ToLower(s))
	}
	if t := clean(cfg.FactionTags[f]); t != "" {
		return t
	}
	return clean(f)
}

// scopeTitle names faction f's statement: its tag, else its id.
func scopeTitle(cfg Config, f string) string {
	if f == "" {
		return labelNoFaction
	}
	if t := cfg.FactionTags[f]; t != "" {
		return t
	}
	return f
}

// writeAtomic writes data to a temp file in dir and renames it to name.
func writeAtomic(dir, name string, data []byte) error {
	tmp, err := os.CreateTemp(dir, "."+name+".tmp*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, name)); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

//go:embed statement.html.tmpl
var statementHTML string

var statementTmpl = template.Must(template.New("statement").Funcs(template.FuncMap{
	"money": money,
	"neg":   func(v float64) float64 { return -v },
	"perAgent": func(amount float64, agents int) string {
		if agents <= 0 {
			return ""
		}
		return money(amount / float64(agents))
	},
	"units": func(u float64) string { return groupDigits(int64(math.Round(u))) },
}).Parse(statementHTML))

// htmlPage is the data of the printable statement.
type htmlPage struct {
	Title     string
	Period    string
	FrozenAt  string
	Transfers float64
	S         Statement
}

func writeHTML(dir, name, title string, s Statement, frozenAt time.Time) error {
	p := htmlPage{Title: title, S: s, FrozenAt: frozenAt.UTC().Format("2006-01-02 15:04 UTC")}
	p.Period = s.From
	if to, err := time.Parse(dayLayout, s.To); err == nil {
		p.Period += " to " + to.AddDate(0, 0, -1).Format(dayLayout)
	}
	for _, l := range s.Transfers {
		p.Transfers += l.Amount
	}
	var buf bytes.Buffer
	if err := statementTmpl.Execute(&buf, p); err != nil {
		return err
	}
	return writeAtomic(dir, name, buf.Bytes())
}

// money formats a whole-credit amount with thousands separators; negatives in
// parentheses, as on a printed statement.
func money(v float64) string {
	n := int64(math.Round(v))
	if n < 0 {
		return "(" + groupDigits(-n) + ")"
	}
	return groupDigits(n)
}

func groupDigits(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := fmt.Sprint(n)
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return b.String()
}
