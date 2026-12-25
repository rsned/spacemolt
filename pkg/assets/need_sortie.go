package assets

import (
	"context"
	"fmt"
	"time"
)

// NeedSortieStat is how far creature needs for one item have been flying:
// the mean jumps between mission.accepted and mission.items_delivered.
type NeedSortieStat struct {
	Samples   int
	MeanJumps float64
}

// NeedSortieJumps measures, per delivered item, the jumps each player flew
// between accepting a creature need (mission ids "creature_...") and
// delivering it, over needs delivered since `since`. A hunter's own estimate
// of a need's trip counts one ground and the delivery; this is what the
// whole sortie really took, searching ground after ground included.
func (s *Store) NeedSortieJumps(ctx context.Context, since time.Time) (map[string]NeedSortieStat, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	cut := since.UTC().Format(time.RFC3339)
	rows, err := s.db.QueryContext(ctx, `
		WITH del AS (
			SELECT d.player_id AS pid, json_extract(d.data_json, '$.mission_id') AS mid,
			       d.created_at AS t1, k.key AS item
			  FROM action_log_events d, json_each(json_extract(d.data_json, '$.items')) k
			 WHERE d.event_type = 'mission.items_delivered' AND d.created_at >= ?
			   AND json_extract(d.data_json, '$.mission_id') LIKE 'creature\_%' ESCAPE '\'
		), acc AS (
			SELECT a.player_id AS pid, json_extract(a.data_json, '$.mission_id') AS mid,
			       MIN(a.created_at) AS t0
			  FROM action_log_events a
			 WHERE a.event_type = 'mission.accepted'
			   AND json_extract(a.data_json, '$.mission_id') LIKE 'creature\_%' ESCAPE '\'
			 GROUP BY 1, 2
		)
		SELECT del.item, COUNT(*),
		       AVG((SELECT COUNT(*) FROM action_log_events j
		             WHERE j.player_id = del.pid AND j.event_type = 'navigation.jumped'
		               AND j.created_at BETWEEN acc.t0 AND del.t1))
		  FROM del JOIN acc ON acc.pid = del.pid AND acc.mid = del.mid
		 WHERE acc.t0 <= del.t1
		 GROUP BY del.item`, cut)
	if err != nil {
		return nil, fmt.Errorf("assets: need sortie jumps: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]NeedSortieStat{}
	for rows.Next() {
		var (
			item string
			st   NeedSortieStat
		)
		if err := rows.Scan(&item, &st.Samples, &st.MeanJumps); err != nil {
			return nil, fmt.Errorf("assets: scan need sortie jumps: %w", err)
		}
		out[item] = st
	}
	return out, rows.Err()
}
