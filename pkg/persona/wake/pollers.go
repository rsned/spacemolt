package wake

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/rsned/spacemolt/pkg/persona/presence"
)

// ArrivalTriggers returns an arrival trigger for each pilot present in both
// snapshots whose system id changed. A pilot missing from prev, or with an
// unknown (empty) system id on either side, yields nothing. Ids are used, never
// the Status display names, so triggers compare with chat and kill locations.
func ArrivalTriggers(prev, cur map[string]presence.Presence) []Trigger {
	var out []Trigger
	for id, c := range cur {
		p, ok := prev[id]
		if !ok || c.SystemID == "" || p.SystemID == "" || c.SystemID == p.SystemID {
			continue
		}
		out = append(out, Trigger{
			Kind: KindArrival, Pilot: id, At: c.WrittenAt,
			System: c.SystemID, POI: c.POIID,
			Event: map[string]any{"from": p.SystemID},
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Pilot < out[j].Pilot })
	return out
}

// KillTriggers returns one kill trigger per wildlife_kills row for the given
// agents killed after since, plus the new cursor (the latest killed_utc seen,
// or since when there are none). Rows whose killed_utc cannot be parsed are
// skipped; the good rows are still returned, together with a non-nil error
// naming each bad row, so the caller should use the triggers and log the error.
// The cursor is compared as parsed time, never as text, so mixed whole- and
// fractional-second rows are safe; kills sharing the cursor's exact instant that
// are inserted after a poll are not seen again (the cursor holds only a time).
func KillTriggers(db *sql.DB, agents []string, since time.Time) ([]Trigger, time.Time, error) {
	if len(agents) == 0 {
		return nil, since, nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(agents)), ",")
	// Text ordering is only a coarse pre-filter: query from a second earlier
	// and decide on the parsed time below.
	args := []any{since.UTC().Add(-time.Second).Truncate(time.Second).Format(time.RFC3339)}
	for _, a := range agents {
		args = append(args, a)
	}
	rows, err := db.Query(`SELECT creature_id, agent_id, killed_utc, species, creature_name, system_id, poi_id
		FROM wildlife_kills WHERE killed_utc >= ? AND agent_id IN (`+marks+`)
		ORDER BY killed_utc, agent_id`, args...)
	if err != nil {
		return nil, since, fmt.Errorf("query wildlife_kills: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Trigger
	var bad []error
	cursor := since
	for rows.Next() {
		var cid, agent, killed, species, name, system, poi string
		if err := rows.Scan(&cid, &agent, &killed, &species, &name, &system, &poi); err != nil {
			return nil, since, fmt.Errorf("scan wildlife_kills: %w", err)
		}
		at, err := time.Parse(time.RFC3339Nano, killed)
		if err != nil {
			bad = append(bad, fmt.Errorf("wildlife_kills row %q: bad killed_utc %q: %w", cid, killed, err))
			continue
		}
		if !at.After(since) {
			continue
		}
		out = append(out, Trigger{
			Kind: KindKill, Pilot: agent, At: at, System: system, POI: poi,
			Event: map[string]any{"species": species, "creature_name": name},
		})
		if at.After(cursor) {
			cursor = at
		}
	}
	if err := rows.Err(); err != nil {
		return nil, since, fmt.Errorf("iterate wildlife_kills: %w", err)
	}
	return out, cursor, errors.Join(bad...)
}
