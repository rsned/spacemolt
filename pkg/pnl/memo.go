package pnl

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"
)

// fuelItem is the item ship fuel is made as.
const fuelItem = "fuel_reserve"

// defaultFuelRecipes is the fuel output per run of the recipes that make
// ship fuel, used when there is no KB (which lists every recipe with a
// fuel_reserve output in recipe_outputs). A substring match on "fuel" is
// wrong: fabricate_*_fuel_rod, build_fuel_tank and craft_fuel_cell are not
// ship fuel.
var defaultFuelRecipes = map[string]float64{
	"manufacture_fuel_basic": 100,
	"manufacture_fuel_h2o2":  200,
}

// Memo estimates what in-house production saved in purchases over [from, to).
// It is shown beside the statement and never enters a total. Fuel units are
// the crafted runs of each fuel recipe times its fuel_reserve output per run
// (kb: recipe_outputs; without a KB, defaultFuelRecipes). The fuel line is
// priced at the current median station fuel price (market: station_fuel_prices
// keeps only the latest price) and the materials line at the median best
// supply price of the last 14 days (kb: market_supply_history). A nil database
// leaves its line with units and no estimate.
func Memo(ctx context.Context, st *Store, market, kb *sql.DB, sc Scope, from, to time.Time) ([]MemoLine, error) {
	fuel := MemoLine{Label: "Fuel made in-house", Basis: "units only: no market data"}
	mats := MemoLine{Label: "Build materials from own stock", Basis: "units only: no market data"}
	fuelRecipes := defaultFuelRecipes
	if kb != nil {
		var err error
		if fuelRecipes, err = kbFuelRecipes(ctx, kb); err != nil {
			return nil, err
		}
	}
	perItem := map[string]float64{}
	err := queryArgs(ctx, st, `SELECT kind, item_id, SUM(units) FROM production
WHERE day >= ? AND day < ? AND (? OR faction_id = ?) AND kind IN (?, ?) GROUP BY kind, item_id`,
		func(r *sql.Rows) error {
			var kind, item string
			var units float64
			if err := r.Scan(&kind, &item, &units); err != nil {
				return err
			}
			switch {
			case kind == KindCrafted && fuelRecipes[item] > 0:
				fuel.Units += units * fuelRecipes[item]
			case kind == KindBuildMaterial:
				mats.Units += units
				perItem[item] += units
			}
			return nil
		}, from.UTC().Format(dayLayout), to.UTC().Format(dayLayout), sc.All, sc.FactionID, KindCrafted, KindBuildMaterial)
	if err != nil {
		return nil, fmt.Errorf("read memo production: %w", err)
	}
	if market != nil {
		if err := priceFuel(ctx, market, &fuel); err != nil {
			return nil, err
		}
	}
	if kb != nil {
		if err := priceMaterials(ctx, kb, perItem, &mats); err != nil {
			return nil, err
		}
	} else {
		fuel.Basis += "; no KB, so 100 units per run of basic fuel and 200 of h2o2 fuel assumed"
	}
	return []MemoLine{fuel, mats}, nil
}

// kbFuelRecipes returns the fuel output per run of every recipe whose output
// is fuel_reserve.
func kbFuelRecipes(ctx context.Context, kb *sql.DB) (map[string]float64, error) {
	out := map[string]float64{}
	rows, err := kb.QueryContext(ctx, `SELECT recipe_id, quantity FROM recipe_outputs WHERE item_id = ? AND quantity > 0`, fuelItem)
	if err != nil {
		return nil, fmt.Errorf("read fuel recipes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var recipe string
		var qty float64
		if err := rows.Scan(&recipe, &qty); err != nil {
			return nil, fmt.Errorf("read fuel recipes: %w", err)
		}
		out[recipe] = qty
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read fuel recipes: %w", err)
	}
	return out, nil
}

func priceFuel(ctx context.Context, market *sql.DB, l *MemoLine) error {
	prices, err := floats(ctx, market, `SELECT fuel_price FROM station_fuel_prices WHERE fuel_price > 0`)
	if err != nil {
		return fmt.Errorf("read station fuel prices: %w", err)
	}
	if len(prices) == 0 {
		l.Basis = "units only: no station fuel prices"
		return nil
	}
	e := median(prices) * l.Units
	l.Estimate = &e
	l.Basis = fmt.Sprintf("median of %d station fuel prices today (current prices, not a 30-day median)", len(prices))
	return nil
}

func priceMaterials(ctx context.Context, kb *sql.DB, perItem map[string]float64, l *MemoLine) error {
	if len(perItem) == 0 {
		l.Basis = "units only: none built"
		return nil
	}
	items := make([]string, 0, len(perItem))
	marks := make([]string, 0, len(perItem))
	args := make([]any, 0, len(perItem))
	for it := range perItem {
		items = append(items, it)
		marks = append(marks, "?")
		args = append(args, it)
	}
	sort.Strings(items)
	closes := map[string][]float64{}
	rows, err := kb.QueryContext(ctx, `SELECT item_id, best_price FROM market_supply_history
WHERE item_id IN (`+strings.Join(marks, ",")+`) AND best_price > 0`, args...)
	if err != nil {
		return fmt.Errorf("read supply prices: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var it string
		var c float64
		if err := rows.Scan(&it, &c); err != nil {
			return fmt.Errorf("read supply prices: %w", err)
		}
		closes[it] = append(closes[it], c)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read supply prices: %w", err)
	}
	var total float64
	priced, unpriced := 0, 0
	for _, it := range items {
		if len(closes[it]) == 0 {
			unpriced++
			continue
		}
		priced++
		total += perItem[it] * median(closes[it])
	}
	if priced == 0 {
		l.Basis = fmt.Sprintf("units only: no supply prices (%d %s unpriced)", unpriced, plural(unpriced, "item"))
		return nil
	}
	l.Estimate = &total
	l.Basis = fmt.Sprintf("median of supply prices over the last 14 days, %d %s priced", priced, plural(priced, "item"))
	if unpriced > 0 {
		l.Basis += fmt.Sprintf("; %d %s unpriced", unpriced, plural(unpriced, "item"))
	}
	return nil
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

func floats(ctx context.Context, db *sql.DB, q string) ([]float64, error) {
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []float64
	for rows.Next() {
		var f float64
		if err := rows.Scan(&f); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// median returns the middle value (the mean of the two middle values for an
// even count). xs must not be empty; it is sorted in place.
func median(xs []float64) float64 {
	sort.Float64s(xs)
	n := len(xs)
	if n%2 == 1 {
		return xs[n/2]
	}
	return (xs[n/2-1] + xs[n/2]) / 2
}
