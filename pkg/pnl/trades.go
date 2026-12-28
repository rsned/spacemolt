package pnl

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"time"
)

// The statement's "Trading sales" and "Trading purchases" lines are turnover:
// they mix goods bought to resell, goods bought to keep (station stock, build
// materials) and goods sold that were never bought (mined, crafted, gifted).
// The trade breakdown splits them by matching each sale, per agent and item,
// against that agent's earlier purchases of the item, oldest first.

// TradeMatchWindow is how long a purchase stays matchable. A haul round trip
// closes in hours; something still held a week later was bought to keep.
const TradeMatchWindow = 7 * 24 * time.Hour

// Trade kinds.
const (
	TradeResold   = "resold"    // a sale matched to a purchase inside the window; booked on the sale day
	TradeOwnStock = "own_stock" // a sale with no purchase behind it; booked on the sale day
	TradeKept     = "kept"      // a purchase not resold within the window; booked on the purchase day
	TradeOpen     = "open"      // a purchase not yet resold, still inside the window; booked on the purchase day
)

// TradeRow is one agent's trades of one kind on one day. Proceeds are what
// the sales brought in, Cost what the matched or unsold purchases cost (both
// positive). Sales tax is not in either; it has its own statement line.
type TradeRow struct {
	Day, PlayerID, AgentID, FactionID, Fleet, Kind string
	Units, Proceeds, Cost                          float64
}

type tradeFill struct {
	player, item string
	at           time.Time
	buy          bool
	units, total float64
}

type tradeLot struct {
	at          time.Time
	units, cost float64 // remaining
}

// MatchTrades folds fills (in time order) into trade rows. asOf closes the
// run: a purchase older than the window at asOf is kept, a younger one open.
func MatchTrades(fills []tradeFill, w World, asOf time.Time) []TradeRow {
	type key struct{ player, item string }
	type rowKey struct{ day, player, kind string }
	lots := map[key][]tradeLot{}
	rows := map[rowKey]*TradeRow{}
	add := func(at time.Time, player, kind string, units, proceeds, cost float64) {
		k := rowKey{at.Format(dayLayout), player, kind}
		r := rows[k]
		if r == nil {
			a := w.Actors[player]
			if a.AgentID == "" {
				a.AgentID = player
			}
			r = &TradeRow{Day: k.day, PlayerID: player, AgentID: a.AgentID, FactionID: a.FactionID, Fleet: a.Fleet, Kind: kind}
			rows[k] = r
		}
		r.Units += units
		r.Proceeds += proceeds
		r.Cost += cost
	}
	// expire books the lots of k that fell out of the window at now as kept.
	expire := func(k key, now time.Time) {
		ls := lots[k]
		i := 0
		for ; i < len(ls) && now.Sub(ls[i].at) > TradeMatchWindow; i++ {
			add(ls[i].at, k.player, TradeKept, ls[i].units, 0, ls[i].cost)
		}
		lots[k] = ls[i:]
	}
	for _, f := range fills {
		if f.units <= 0 {
			continue
		}
		k := key{f.player, f.item}
		expire(k, f.at)
		if f.buy {
			lots[k] = append(lots[k], tradeLot{at: f.at, units: f.units, cost: f.total})
			continue
		}
		left, price := f.units, f.total/f.units
		ls := lots[k]
		for len(ls) > 0 && left > 0 {
			take := min(left, ls[0].units)
			cost := ls[0].cost * take / ls[0].units
			add(f.at, f.player, TradeResold, take, take*price, cost)
			ls[0].units -= take
			ls[0].cost -= cost
			left -= take
			if ls[0].units <= 0 {
				ls = ls[1:]
			}
		}
		lots[k] = ls
		if left > 0 {
			add(f.at, f.player, TradeOwnStock, left, left*price, 0)
		}
	}
	for k, ls := range lots {
		expire(k, asOf)
		for _, l := range lots[k] {
			add(l.at, k.player, TradeOpen, l.units, 0, l.cost)
		}
		_ = ls
	}
	out := make([]TradeRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Day != b.Day {
			return a.Day < b.Day
		}
		if a.PlayerID != b.PlayerID {
			return a.PlayerID < b.PlayerID
		}
		return a.Kind < b.Kind
	})
	return out
}

// loadTradeFills reads every exchange fill before the day upper, oldest first.
func loadTradeFills(ctx context.Context, assets *sql.DB, upper string) ([]tradeFill, error) {
	var fills []tradeFill
	err := queryEach(ctx, assets, `SELECT player_id, created_at, data_json FROM action_log_events
		WHERE event_type='trading.exchange_fill' AND created_at < ? ORDER BY created_at, event_id`,
		func(r *sql.Rows) error {
			var player, at, raw string
			if err := r.Scan(&player, &at, &raw); err != nil {
				return err
			}
			var d map[string]string
			t, terr := parseEventTime(at)
			if terr != nil || json.Unmarshal([]byte(raw), &d) != nil || d["item_id"] == "" {
				return nil //nolint:nilerr // an unreadable fill is skipped, as the roll skips it
			}
			units, _ := strconv.ParseFloat(d["quantity"], 64)
			total, _ := strconv.ParseFloat(d["total"], 64)
			if d["role"] != "buyer" && d["role"] != "seller" {
				return nil
			}
			fills = append(fills, tradeFill{player: player, item: d["item_id"], at: t, buy: d["role"] == "buyer", units: units, total: total})
			return nil
		}, upper)
	if err != nil {
		return nil, fmt.Errorf("read exchange fills: %w", err)
	}
	return fills, nil
}

// rollTrades rebuilds the whole trade table from the fills up to and
// including day to. Matching runs across the full history, so it is not
// rolled day by day.
func rollTrades(ctx context.Context, assets *sql.DB, st *Store, w World, to string) error {
	end, err := time.Parse(dayLayout, to)
	if err != nil {
		return err
	}
	upper := end.AddDate(0, 0, 1)
	fills, err := loadTradeFills(ctx, assets, upper.Format(dayLayout))
	if err != nil {
		return err
	}
	return st.ReplaceTrades(ctx, MatchTrades(fills, w, upper))
}

// ReplaceTrades swaps the trade table for rows.
func (s *Store) ReplaceTrades(ctx context.Context, rows []TradeRow) (err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if _, err = tx.ExecContext(ctx, "DELETE FROM trades"); err != nil {
		return err
	}
	for _, r := range rows {
		if _, err = tx.ExecContext(ctx, `INSERT INTO trades(day,player_id,agent_id,faction_id,fleet,kind,units,proceeds,cost)
			VALUES(?,?,?,?,?,?,?,?,?)`, r.Day, r.PlayerID, r.AgentID, r.FactionID, r.Fleet, r.Kind, r.Units, r.Proceeds, r.Cost); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// TradeLine is the trade breakdown of one fleet, or of the whole scope.
type TradeLine struct {
	Fleet          string  `json:"fleet"`
	Agents         int     `json:"agents"`          // agents with a resold trade
	ResoldProceeds float64 `json:"resold_proceeds"` // sales matched to a purchase
	ResoldCost     float64 `json:"resold_cost"`     // what those goods cost
	ResoldProfit   float64 `json:"resold_profit"`   // proceeds less cost, before tax and fuel
	OwnStock       float64 `json:"own_stock"`       // sales of goods never bought
	Kept           float64 `json:"kept"`            // purchases not resold within the window
	Open           float64 `json:"open"`            // purchases not yet resold, inside the window
}

// TradeBreakdown splits the scope's trading turnover; it is in no total.
type TradeBreakdown struct {
	Total   TradeLine   `json:"total"`
	ByFleet []TradeLine `json:"by_fleet"` // largest resold proceeds first
}

// Trades builds the trade breakdown of sc for [from, to). nil when the scope
// traded nothing in the range.
func Trades(ctx context.Context, st *Store, sc Scope, from, to time.Time) (*TradeBreakdown, error) {
	by := map[string]*TradeLine{}
	agents := map[string]map[string]bool{}
	all := map[string]bool{}
	tb := &TradeBreakdown{}
	err := queryEach(ctx, st.db, `SELECT faction_id, fleet, player_id, kind, proceeds, cost FROM trades WHERE day >= ? AND day < ?`,
		func(r *sql.Rows) error {
			var faction, fleet, player, kind string
			var proceeds, cost float64
			if err := r.Scan(&faction, &fleet, &player, &kind, &proceeds, &cost); err != nil {
				return err
			}
			if !sc.hasFaction(faction) {
				return nil
			}
			l := by[fleet]
			if l == nil {
				l = &TradeLine{Fleet: fleet}
				by[fleet] = l
				agents[fleet] = map[string]bool{}
			}
			for _, t := range []*TradeLine{l, &tb.Total} {
				switch kind {
				case TradeResold:
					t.ResoldProceeds += proceeds
					t.ResoldCost += cost
					t.ResoldProfit += proceeds - cost
				case TradeOwnStock:
					t.OwnStock += proceeds
				case TradeKept:
					t.Kept += cost
				case TradeOpen:
					t.Open += cost
				}
			}
			if kind == TradeResold {
				agents[fleet][player] = true
				all[player] = true
			}
			return nil
		}, from.UTC().Format(dayLayout), to.UTC().Format(dayLayout))
	if err != nil {
		return nil, fmt.Errorf("read trades: %w", err)
	}
	if len(by) == 0 {
		return nil, nil //nolint:nilnil // no trading in the range is not an error
	}
	tb.Total.Agents = len(all)
	for f, l := range by {
		l.Agents = len(agents[f])
		tb.ByFleet = append(tb.ByFleet, *l)
	}
	sort.Slice(tb.ByFleet, func(i, j int) bool {
		a, b := tb.ByFleet[i], tb.ByFleet[j]
		if a.ResoldProceeds != b.ResoldProceeds {
			return a.ResoldProceeds > b.ResoldProceeds
		}
		return a.Fleet < b.Fleet
	})
	return tb, nil
}
