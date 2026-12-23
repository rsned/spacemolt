package home

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/rsned/spacemolt/pkg/assets"
)

// Alert severities.
const (
	SevNotice   = 1
	SevWarning  = 2
	SevCritical = 3
)

// staleAfter is how old a station snapshot may be before it counts as stale.
const staleAfter = 2 * time.Hour

// staleCritical is the age at which stale data is critical, not a warning.
const staleCritical = 24 * time.Hour

// failedRescueFresh is how recent a failed rescue must be to stay critical.
const failedRescueFresh = 24 * time.Hour

// Alert is one thing that needs attention.
type Alert struct {
	Severity               int // 3 critical, 2 warning, 1 notice
	Subject, Problem, Link string
	DataAt                 time.Time // age of the data behind it; zero = unknown
	// NoExpiry keeps the alert past AlertExpiry: for stale-data alerts an old
	// DataAt is the problem itself, not a sign it has gone away.
	NoExpiry bool
}

// AlertExpiry drops alerts whose data is older than this (operator
// 2026-12-22: fleets restart more often than weekly, so a problem still live
// after a week re-raises itself with fresh data; week-old rows were noise).
const AlertExpiry = 7 * 24 * time.Hour

// Provider produces alerts from one source.
type Provider func(ctx context.Context, s Sources, store *assets.Store) ([]Alert, error)

// Providers lists every alert source. Add new ones here.
func Providers() []Provider {
	return []Provider{
		stationDanger, upkeepRunway, powerDeficit, damagedFacility,
		rescueQueue, shipDestroyed, staleData,
	}
}

// Rank sorts by severity then recency and returns the first n plus how many
// were cut.
func Rank(alerts []Alert, n int) (top []Alert, more int) {
	sorted := append([]Alert(nil), alerts...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Severity != sorted[j].Severity {
			return sorted[i].Severity > sorted[j].Severity
		}
		// Unknown age (zero DataAt) ranks as newest so missing data is not hidden.
		zi, zj := sorted[i].DataAt.IsZero(), sorted[j].DataAt.IsZero()
		if zi != zj {
			return zi
		}
		return sorted[i].DataAt.After(sorted[j].DataAt)
	})
	if n < 0 || n >= len(sorted) {
		return sorted, 0
	}
	return sorted[:n], len(sorted) - n
}

// RunProviders collects alerts; a failing provider is logged and skipped.
func RunProviders(ctx context.Context, s Sources, store *assets.Store, ps []Provider) []Alert {
	var all []Alert
	for _, p := range ps {
		a, err := p(ctx, s, store)
		if err != nil {
			log.Printf("dashboard/home: alert provider: %v", err)
		}
		for _, x := range a {
			if !x.NoExpiry && !x.DataAt.IsZero() && s.now().Sub(x.DataAt) > AlertExpiry {
				continue
			}
			all = append(all, x)
		}
	}
	return all
}

// ownedBases lists our station ids: bases we capture facilities for. Other
// stations in base_snapshots (marketbot outposts) are not ours.
func ownedBases(ctx context.Context, store *assets.Store) ([]string, error) {
	rows, err := store.DB().QueryContext(ctx, `SELECT DISTINCT base_id FROM facility_snapshots ORDER BY base_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // query rows; Close error is not actionable
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

type baseRow struct {
	Condition                                  string
	Hull, MaxHull, Shield, MaxShield           int64
	LSSupply, LSDemand, PowerSupply, PowerDraw int64
	At                                         time.Time
}

// latestBase returns the newest base_snapshots row; ok false when none.
func latestBase(ctx context.Context, store *assets.Store, id string) (baseRow, bool, error) {
	var b baseRow
	var at string
	err := store.DB().QueryRowContext(ctx, `SELECT condition, hull, max_hull, shield, max_shield,
		life_support_supply, life_support_demand, power_supply, power_draw, captured_at
		FROM base_snapshots WHERE base_id=? ORDER BY captured_at DESC, rowid DESC LIMIT 1`, id).
		Scan(&b.Condition, &b.Hull, &b.MaxHull, &b.Shield, &b.MaxShield,
			&b.LSSupply, &b.LSDemand, &b.PowerSupply, &b.PowerDraw, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return b, false, nil
	}
	b.At = parseTime(at)
	return b, err == nil, err
}

const stationsLink = "/stations/"

func stationDanger(ctx context.Context, _ Sources, store *assets.Store) ([]Alert, error) {
	ids, err := ownedBases(ctx, store)
	if err != nil {
		return nil, err
	}
	var out []Alert
	for _, id := range ids {
		b, ok, err := latestBase(ctx, store, id)
		if err != nil {
			return out, err
		}
		if !ok {
			continue
		}
		var why []string
		switch strings.ToLower(b.Condition) {
		case "", "normal", "operational", "thriving", "struggling":
		default:
			why = append(why, "condition "+b.Condition)
		}
		if b.MaxHull > 0 && b.Hull*2 < b.MaxHull {
			why = append(why, fmt.Sprintf("hull %d/%d", b.Hull, b.MaxHull))
		}
		if b.MaxShield > 0 && b.Shield*2 < b.MaxShield {
			why = append(why, fmt.Sprintf("shield %d/%d", b.Shield, b.MaxShield))
		}
		if len(why) > 0 {
			out = append(out, Alert{Severity: SevCritical, Subject: id,
				Problem: "station damaged: " + strings.Join(why, ", "), Link: stationsLink, DataAt: b.At})
		}
	}
	return out, nil
}

func upkeepRunway(ctx context.Context, s Sources, store *assets.Store) ([]Alert, error) {
	ids, err := ownedBases(ctx, store)
	if err != nil {
		return nil, err
	}
	cat, cerr := assets.LoadUpkeepCatalog(s.Catalog)
	if cerr != nil {
		cat = nil // server-reported burns only
	}
	var out []Alert
	for _, id := range ids {
		u, ok, err := store.StationUpkeepReport(ctx, id, cat)
		if err != nil {
			return out, err
		}
		if !ok {
			continue
		}
		at := u.StockAt
		if u.FacilitiesAt.Before(at) || at.IsZero() {
			at = u.FacilitiesAt
		}
		for _, it := range u.Items {
			if it.DaysLeft < 0 || it.DaysLeft >= 3 {
				continue
			}
			sev := SevWarning
			if it.DaysLeft < 1 {
				sev = SevCritical
			}
			out = append(out, Alert{Severity: sev, Subject: id + " " + it.ItemID,
				Problem: fmt.Sprintf("upkeep runway %.1f days (stock %.0f)", it.DaysLeft, it.Stock),
				Link:    stationsLink, DataAt: at})
		}
		unsat := 0
		for _, f := range u.Facilities {
			if f.Satisfied != nil && !*f.Satisfied {
				unsat++
			}
		}
		if unsat > 0 {
			out = append(out, Alert{Severity: SevWarning, Subject: id,
				Problem: fmt.Sprintf("%d facilities without maintenance supplies", unsat),
				Link:    stationsLink, DataAt: u.FacilitiesAt})
		}
	}
	return out, nil
}

func powerDeficit(ctx context.Context, _ Sources, store *assets.Store) ([]Alert, error) {
	ids, err := ownedBases(ctx, store)
	if err != nil {
		return nil, err
	}
	var out []Alert
	for _, id := range ids {
		b, ok, err := latestBase(ctx, store, id)
		if err != nil {
			return out, err
		}
		if !ok {
			continue
		}
		if b.PowerDraw > b.PowerSupply {
			out = append(out, Alert{Severity: SevCritical, Subject: id,
				Problem: fmt.Sprintf("power deficit: draw %d > supply %d", b.PowerDraw, b.PowerSupply),
				Link:    stationsLink, DataAt: b.At})
		}
		if b.LSDemand > b.LSSupply {
			out = append(out, Alert{Severity: SevCritical, Subject: id,
				Problem: fmt.Sprintf("life support deficit: demand %d > supply %d", b.LSDemand, b.LSSupply),
				Link:    stationsLink, DataAt: b.At})
		}
	}
	return out, nil
}

func damagedFacility(ctx context.Context, _ Sources, store *assets.Store) ([]Alert, error) {
	rows, err := store.DB().QueryContext(ctx, `SELECT f.base_id, COUNT(*), f.captured_at FROM facility_snapshots f
		WHERE f.damaged=1 AND f.captured_at=(SELECT MAX(captured_at) FROM facility_snapshots g WHERE g.base_id=f.base_id)
		GROUP BY f.base_id, f.captured_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // query rows; Close error is not actionable
	var out []Alert
	for rows.Next() {
		var id, at string
		var n int
		if err := rows.Scan(&id, &n, &at); err != nil {
			return out, err
		}
		out = append(out, Alert{Severity: SevWarning, Subject: id,
			Problem: fmt.Sprintf("%d damaged facilities", n), Link: stationsLink, DataAt: parseTime(at)})
	}
	return out, rows.Err()
}

type rescueRec struct {
	AgentID   string `json:"agent_id"`
	Status    string `json:"status"`
	Reason    string `json:"reason"`
	Error     string `json:"error"`
	System    string `json:"system"`
	UpdatedAt string `json:"updated_at"`
}

func rescueQueue(_ context.Context, s Sources, _ *assets.Store) ([]Alert, error) {
	b, err := os.ReadFile(filepath.Join(s.OvermindDir, "rescue-queue.json"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var recs []rescueRec
	if err := json.Unmarshal(b, &recs); err != nil {
		return nil, fmt.Errorf("rescue-queue.json: %w", err)
	}
	var out []Alert
	for _, r := range recs {
		a := Alert{Subject: r.AgentID, Link: "/overmind/", DataAt: parseTime(r.UpdatedAt)}
		where := ""
		if r.System != "" {
			where = " in " + r.System
		}
		switch r.Status {
		case "failed":
			// Old failures are probably resolved or abandoned: notice only.
			a.Severity = SevNotice
			if !a.DataAt.IsZero() && s.now().Sub(a.DataAt) <= failedRescueFresh {
				a.Severity = SevCritical
			}
			a.Problem = "unrescuable" + where + ": " + r.Reason
			if r.Error != "" {
				a.Problem += " (" + r.Error + ")"
			}
		case "pending", "claimed":
			a.Severity = SevNotice
			a.Problem = "rescue " + r.Status + where + ": " + r.Reason
		default:
			continue
		}
		out = append(out, a)
	}
	return out, nil
}

func shipDestroyed(ctx context.Context, s Sources, store *assets.Store) ([]Alert, error) {
	cutoff := s.now().UTC().Add(-24 * time.Hour).Format(time.RFC3339)
	// action_log_events rows are logged under the victim's own player_id.
	rows, err := store.DB().QueryContext(ctx, `SELECT e.player_id, COALESCE(p.username,''), e.created_at, e.data_json
		FROM action_log_events e JOIN agent_profile p ON p.player_id=e.player_id
		WHERE e.event_type='combat.ship_destroyed' AND e.created_at>=? ORDER BY e.created_at DESC`, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // query rows; Close error is not actionable
	var out []Alert
	for rows.Next() {
		var id, name, at, data string
		if err := rows.Scan(&id, &name, &at, &data); err != nil {
			return out, err
		}
		var d struct {
			Cause     string `json:"cause"`
			ShipClass string `json:"ship_class"`
			SystemID  string `json:"system_id"`
		}
		_ = json.Unmarshal([]byte(data), &d)
		if name == "" {
			name = id
		}
		out = append(out, Alert{Severity: SevCritical, Subject: name,
			Problem: fmt.Sprintf("ship destroyed (%s, %s) in %s", d.ShipClass, d.Cause, d.SystemID),
			Link:    "/overmind/", DataAt: parseTime(at)})
	}
	return out, rows.Err()
}

func staleData(ctx context.Context, s Sources, store *assets.Store) ([]Alert, error) {
	now := s.now()
	ids, err := ownedBases(ctx, store)
	if err != nil {
		return nil, err
	}
	var out []Alert
	if len(ids) == 0 {
		out = append(out, Alert{Severity: SevWarning, Subject: "stations",
			Problem: "stale data: no station captures found", Link: stationsLink})
	}
	for _, id := range ids {
		b, ok, err := latestBase(ctx, store, id)
		if err != nil {
			return out, err
		}
		if !ok || now.Sub(b.At) > staleAfter {
			out = append(out, Alert{Severity: staleSeverity(now, b.At, ok), Subject: id,
				Problem: "stale data: station snapshot " + staleAge(now, b.At, ok), Link: stationsLink, DataAt: b.At, NoExpiry: true})
		}
	}
	var at sql.NullString
	if err := store.DB().QueryRowContext(ctx, `SELECT MAX(captured_at) FROM faction_storage_items WHERE faction_id=?`,
		s.FactionID).Scan(&at); err != nil {
		return out, err
	}
	t := parseTime(at.String)
	if !at.Valid || now.Sub(t) > staleAfter {
		out = append(out, Alert{Severity: staleSeverity(now, t, at.Valid), Subject: "faction storage",
			Problem: "stale data: storage snapshot " + staleAge(now, t, at.Valid), Link: stationsLink, DataAt: t, NoExpiry: true})
	}
	return out, nil
}

func staleAge(now, t time.Time, ok bool) string {
	if !ok || t.IsZero() {
		return "missing"
	}
	return "is " + ageString(now, t) + " old"
}

// staleSeverity is a warning past staleAfter and critical past staleCritical.
// Data that was never captured stays a warning.
func staleSeverity(now, t time.Time, ok bool) int {
	if ok && !t.IsZero() && now.Sub(t) > staleCritical {
		return SevCritical
	}
	return SevWarning
}
