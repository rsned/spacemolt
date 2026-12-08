package service

import (
	"database/sql"
	"fmt"
	"math"
	"slices"
	"time"
)

// leadScan is how many rows are read to find Max leads for distinct items.
const leadScan = 20

// tradeLeads returns up to limit real, unexpired trade leads whose source
// station is in systemID, best profit first, one per item, as prompt lines.
// Contraband is left out: no persona speaks of carrying it.
func tradeLeads(db *sql.DB, systemID string, now time.Time, limit int) ([]string, error) {
	if db == nil || systemID == "" || limit <= 0 {
		return nil, nil
	}
	rows, err := db.Query(`SELECT i.item_name, s.station_name, t.station_name,
		a.buy_price, a.sell_price, a.quantity
		FROM arbitrage_opportunities a
		JOIN stations s ON s.station_id = a.from_station_id
		JOIN stations t ON t.station_id = a.to_station_id
		JOIN items i ON i.item_id = a.item_id
		WHERE a.status = 'available' AND a.expires_at > ?
		  AND a.action_type = 'buy_then_sell' AND s.system_id = ?
		  AND COALESCE(i.category, '') <> 'contraband'
		ORDER BY a.gross_profit DESC LIMIT ?`,
		now.UTC().Format(time.RFC3339), systemID, leadScan)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out, seen []string
	for rows.Next() {
		var item, from, to string
		var buy, sell, qty float64
		if err := rows.Scan(&item, &from, &to, &buy, &sell, &qty); err != nil {
			return nil, err
		}
		if slices.Contains(seen, item) || len(out) >= limit {
			continue
		}
		seen = append(seen, item)
		out = append(out, fmt.Sprintf("%d %s at %s for %d cr each; %s pays %d cr",
			int(qty), item, from, int(math.Round(buy)), to, int(math.Round(sell))))
	}
	return out, rows.Err()
}
