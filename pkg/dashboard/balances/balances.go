// Package balances is the dashboard page of per-agent credit sparklines, drawn
// from the server's daily balance snapshot (action log event
// session.daily_balance, captured by capture_action_log into assets.db).
package balances

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rsned/spacemolt/pkg/overmind/supervisor"
)

// Series is one agent's balance per day of the window, aligned to
// Report.Dates; a nil entry is a day with no snapshot.
type Series struct {
	Agent    string     `json:"agent"`
	Fleet    string     `json:"fleet"`
	Balances []*float64 `json:"balances"`
}

// Report is the page's data: the window's dates and every agent with at
// least one snapshot in it.
type Report struct {
	Dates  []string `json:"dates"`
	Agents []Series `json:"agents"`
}

// Load reads the last days daily balances up to and including today's UTC
// date. Several snapshots on one date keep the latest. Agents are labelled by
// the agents table and grouped by fleetOf; an unmapped player shows by player
// id, an agent in no fleet under "other".
func Load(ctx context.Context, db *sql.DB, today time.Time, days int, fleetOf map[string]string) (Report, error) {
	end := today.UTC().Truncate(24 * time.Hour)
	start := end.AddDate(0, 0, -(days - 1))
	rep := Report{}
	index := make(map[string]int, days)
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		index[d.Format(time.DateOnly)] = len(rep.Dates)
		rep.Dates = append(rep.Dates, d.Format(time.DateOnly))
	}

	rows, err := db.QueryContext(ctx, `
		SELECT e.player_id, COALESCE(NULLIF(a.agent_id, ''), e.player_id), e.data_json
		FROM action_log_events e LEFT JOIN agents a ON a.player_id = e.player_id
		WHERE e.event_type = 'session.daily_balance' AND e.created_at >= ?
		ORDER BY e.created_at`, start.Format(time.RFC3339))
	if err != nil {
		return rep, fmt.Errorf("balances: query: %w", err)
	}
	defer rows.Close() //nolint:errcheck
	series := map[string]*Series{}
	for rows.Next() {
		var player, agent, data string
		if err := rows.Scan(&player, &agent, &data); err != nil {
			return rep, fmt.Errorf("balances: scan: %w", err)
		}
		var snap struct {
			Balance json.RawMessage `json:"balance"`
			Date    string          `json:"date"`
		}
		if json.Unmarshal([]byte(data), &snap) != nil {
			continue
		}
		i, ok := index[snap.Date]
		if !ok {
			continue
		}
		bal, err := strconv.ParseFloat(strings.Trim(string(snap.Balance), `"`), 64)
		if err != nil {
			continue
		}
		s := series[player]
		if s == nil {
			fleet := fleetOf[agent]
			if fleet == "" {
				fleet = "other"
			}
			s = &Series{Agent: agent, Fleet: fleet, Balances: make([]*float64, len(rep.Dates))}
			series[player] = s
		}
		s.Balances[i] = &bal // rows are in time order: the latest snapshot wins
	}
	if err := rows.Err(); err != nil {
		return rep, fmt.Errorf("balances: rows: %w", err)
	}
	for _, s := range series {
		rep.Agents = append(rep.Agents, *s)
	}
	slices.SortFunc(rep.Agents, func(a, b Series) int {
		return cmp.Or(cmp.Compare(a.Fleet, b.Fleet), cmp.Compare(a.Agent, b.Agent))
	})
	return rep, nil
}

// FleetsFromDir maps agent id to fleet name from the overmind rosters in dir
// (<fleet>-fleet.yaml). An agent listed in several rosters keeps the first in
// name order; unreadable rosters are skipped.
func FleetsFromDir(dir string) map[string]string {
	out := map[string]string{}
	paths, _ := filepath.Glob(filepath.Join(dir, "*-fleet.yaml"))
	slices.Sort(paths)
	for _, p := range paths {
		workers, err := supervisor.LoadFleet(p)
		if err != nil {
			continue
		}
		fleet := strings.TrimSuffix(filepath.Base(p), "-fleet.yaml")
		for _, w := range workers {
			if _, seen := out[w.AgentID]; !seen {
				out[w.AgentID] = fleet
			}
		}
	}
	return out
}
