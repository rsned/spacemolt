package market

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
)

const maxHoldingLocs = 5

// LoadSpikeHoldings sums what the fleet holds of each item across agent
// storage, faction storage and ship cargo in assets.db (opened read-only).
// Operator is OperatorAgent's share; everything else, including faction
// storage, is Fleet. It returns an error, never an empty map, when the
// database cannot be read.
func LoadSpikeHoldings(ctx context.Context, assetsPath string, items []string) (map[string]SpikeHoldings, error) {
	// A relative path would become "file://data/assets.db", whose first
	// segment SQLite reads as a URI authority and refuses to open.
	abs, err := filepath.Abs(assetsPath)
	if err != nil {
		return nil, fmt.Errorf("open assets db: %w", err)
	}
	u := url.URL{Scheme: "file", Path: abs, RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("open assets db: %w", err)
	}
	defer func() { _ = db.Close() }()
	if err = db.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("open assets db: %w", err)
	}

	out := make(map[string]SpikeHoldings, len(items))
	if len(items) == 0 {
		return out, nil
	}
	in := strings.TrimSuffix(strings.Repeat("?,", len(items)), ",")
	q := `
SELECT s.item_id, COALESCE(a.agent_id, ''), s.base_id, SUM(s.quantity)
  FROM agent_storage_items s LEFT JOIN agents a ON a.player_id = s.player_id
 WHERE s.quantity > 0 AND s.item_id IN (` + in + `) GROUP BY 1, 2, 3
UNION ALL
SELECT c.item_id, COALESCE(a.agent_id, ''), 'cargo:' || COALESCE(a.agent_id, c.player_id), SUM(c.quantity)
  FROM agent_cargo c LEFT JOIN agents a ON a.player_id = c.player_id
 WHERE c.quantity > 0 AND c.item_id IN (` + in + `) GROUP BY 1, 2, 3
UNION ALL
SELECT f.item_id, '', 'CRFT@' || f.base_id, SUM(f.quantity)
  FROM faction_storage_items f
 WHERE f.quantity > 0 AND f.item_id IN (` + in + `) GROUP BY 1, 2, 3`

	args := make([]any, 0, 3*len(items))
	for range 3 {
		for _, it := range items {
			args = append(args, it)
		}
	}
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("query holdings: %w", err)
	}
	defer func() { _ = rows.Close() }()

	type key struct {
		item string
		op   bool
	}
	locs := map[key]map[string]int64{}
	for rows.Next() {
		var item, agent, label string
		var qty int64
		if err := rows.Scan(&item, &agent, &label, &qty); err != nil {
			return nil, fmt.Errorf("scan holdings: %w", err)
		}
		k := key{item, agent == OperatorAgent}
		if locs[k] == nil {
			locs[k] = map[string]int64{}
		}
		locs[k][label] += qty
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read holdings: %w", err)
	}

	for k, m := range locs {
		var total int64
		for _, n := range m {
			total += n
		}
		h := out[k.item]
		if k.op {
			h.Operator, h.OperatorLocs = float64(total), formatHoldingLocs(m)
		} else {
			h.Fleet, h.FleetLocs = float64(total), formatHoldingLocs(m)
		}
		out[k.item] = h
	}
	for _, it := range items {
		if _, ok := out[it]; !ok {
			out[it] = SpikeHoldings{}
		}
	}
	return out, nil
}

// formatHoldingLocs renders "<n> @ <label>" entries, largest first (ties by
// label), at most maxHoldingLocs.
func formatHoldingLocs(m map[string]int64) string {
	type ent struct {
		label string
		n     int64
	}
	es := make([]ent, 0, len(m))
	for l, n := range m {
		es = append(es, ent{l, n})
	}
	sort.Slice(es, func(i, j int) bool {
		if es[i].n != es[j].n {
			return es[i].n > es[j].n
		}
		return es[i].label < es[j].label
	})
	if len(es) > maxHoldingLocs {
		es = es[:maxHoldingLocs]
	}
	parts := make([]string, len(es))
	for i, e := range es {
		parts[i] = commaInt(e.n) + " @ " + e.label
	}
	return strings.Join(parts, ", ")
}
