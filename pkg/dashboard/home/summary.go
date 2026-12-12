// Package home renders the dashboard launcher's Home page: a fleet summary
// and the most urgent alerts, read from the existing data files (the assets
// store is opened normally, so its idempotent migrations may run).
package home

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rsned/spacemolt/pkg/assets"
)

// Sources locates the data Home reads. Home only reads from them; opening the
// assets DB may apply its idempotent schema migrations.
type Sources struct {
	AssetsDB    string // data/assets.db
	AgentsDir   string // data/agents
	OvermindDir string // data/overmind (fleet yamls, rescue-queue.json)
	Catalog     string // data/game-api/latest/catalog_facilities.json (upkeep)
	FactionID   string // our faction (CRFT)
	// Procs returns process command lines; default reads /proc/*/cmdline.
	Procs func() ([]string, error)
	Now   func() time.Time
}

// Summary is the data behind the tile row.
type Summary struct {
	AgentsTotal, AgentsRunning int
	AgentCredits, Treasury     int64
	FleetsTotal, FleetsRunning int
	// Bases counts owned bases by kind. Kinds without data are absent.
	Bases map[string]int
	// AsOf maps a tile name to the time of the data behind it. Missing or
	// zero means unknown.
	AsOf map[string]time.Time
}

// parseTime parses a captured_at value; zero time on failure.
func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// ReadProcs returns the command line of every process, args joined by spaces.
func ReadProcs() ([]string, error) {
	dirs, err := filepath.Glob("/proc/[0-9]*/cmdline")
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(dirs))
	for _, p := range dirs {
		b, rerr := os.ReadFile(p)
		if rerr != nil || len(b) == 0 {
			continue
		}
		out = append(out, strings.TrimSpace(strings.ReplaceAll(string(b), "\x00", " ")))
	}
	return out, nil
}

func (s Sources) procs() []string {
	f := s.Procs
	if f == nil {
		f = ReadProcs
	}
	p, err := f()
	if err != nil {
		return nil
	}
	return p
}

func (s Sources) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// agentRunning reports whether a `bin/worker --agent <id> ` process exists.
func agentRunning(procs []string, id string) bool {
	want := "--agent " + id + " "
	for _, p := range procs {
		if strings.Contains(p, "bin/worker") && strings.Contains(p+" ", want) {
			return true
		}
	}
	return false
}

// fleetRunning reports whether an overmind runs the given fleet yaml,
// matching on the base name of its --fleet argument.
func fleetRunning(procs []string, yamlPath string) bool {
	base := filepath.Base(yamlPath)
	for _, p := range procs {
		if !strings.Contains(p, "bin/overmind") {
			continue
		}
		f := strings.Fields(p)
		for i, a := range f {
			v := ""
			switch {
			case a == "--fleet" && i+1 < len(f):
				v = f[i+1]
			case strings.HasPrefix(a, "--fleet="):
				v = strings.TrimPrefix(a, "--fleet=")
			}
			if v != "" && filepath.Base(v) == base {
				return true
			}
		}
	}
	return false
}

// ComputeSummary reads the tile data. Missing sources leave zero values; a
// database error is returned alongside whatever was computed.
func ComputeSummary(ctx context.Context, s Sources, store *assets.Store) (Summary, error) {
	sum := Summary{Bases: map[string]int{}, AsOf: map[string]time.Time{}}
	procs := s.procs()
	now := s.now()

	agentIDs := map[string]bool{} // player id of our agents -> has a running worker
	if ents, err := os.ReadDir(s.AgentsDir); err == nil {
		for _, e := range ents {
			if !e.IsDir() {
				continue
			}
			running := agentRunning(procs, e.Name())
			if id := playerID(filepath.Join(s.AgentsDir, e.Name(), "credentials.json")); id != "" {
				agentIDs[id] = running
			}
			sum.AgentsTotal++
			if running {
				sum.AgentsRunning++
			}
		}
		sum.AsOf["agents"] = now
	}
	if yamls, err := filepath.Glob(filepath.Join(s.OvermindDir, "*-fleet.yaml")); err == nil {
		for _, y := range yamls {
			sum.FleetsTotal++
			if fleetRunning(procs, y) {
				sum.FleetsRunning++
			}
		}
		sum.AsOf["fleets"] = now
	}
	if store == nil {
		return sum, errors.New("home: no assets store")
	}
	db := store.DB()
	if err := sumCredits(ctx, db, agentIDs, &sum); err != nil {
		return sum, err
	}
	var treasury, owned int64
	var fat string
	err := db.QueryRowContext(ctx, `SELECT treasury, owned_bases, captured_at FROM faction_profile WHERE faction_id=?`,
		s.FactionID).Scan(&treasury, &owned, &fat)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return sum, err
	default:
		sum.Treasury = treasury
		sum.AsOf["treasury"] = parseTime(fat)
		// base_snapshots carries no category column, so every owned base
		// counts as a station.
		if owned > 0 {
			sum.Bases["stations"] = int(owned)
			sum.AsOf["bases"] = parseTime(fat)
		}
	}
	return sum, nil
}

// playerID reads only the player_id field of an agent's credentials file.
// Unreadable or malformed files yield "".
func playerID(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var c struct {
		PlayerID string `json:"player_id"`
	}
	if json.Unmarshal(b, &c) != nil {
		return ""
	}
	return c.PlayerID
}

// sumCredits totals the latest agent_profile credits of our agents. The
// tile's age is the oldest captured_at among agents that currently have a
// running worker: a stopped agent's profile is stale by definition and would
// pin the age forever. Stopped agents are still summed. When no agent is
// running, the age falls back to the oldest of all summed rows.
func sumCredits(ctx context.Context, db *sql.DB, ours map[string]bool, sum *Summary) error {
	rows, err := db.QueryContext(ctx, `SELECT player_id, credits, captured_at FROM agent_profile`)
	if err != nil {
		return err
	}
	defer rows.Close() //nolint:errcheck // query rows; Close error is not actionable
	var total float64
	var oldest, oldestAny time.Time
	n, nRunning := 0, 0
	for rows.Next() {
		var id, at string
		var c float64
		if err := rows.Scan(&id, &c, &at); err != nil {
			return err
		}
		running, isOurs := ours[id]
		if !isOurs {
			continue
		}
		total += c
		t := parseTime(at)
		if n == 0 || t.Before(oldestAny) {
			oldestAny = t
		}
		n++
		if running {
			if nRunning == 0 || t.Before(oldest) {
				oldest = t
			}
			nRunning++
		}
	}
	if n > 0 {
		sum.AgentCredits = int64(total)
		sum.AsOf["credits"] = oldestAny
		if nRunning > 0 {
			sum.AsOf["credits"] = oldest
		}
	}
	return rows.Err()
}
