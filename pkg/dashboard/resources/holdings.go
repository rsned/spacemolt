// Package resources serves the fleet-wide holdings view: what every faction
// store, agent store and ship hold, grouped for the dashboard.
package resources

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// Tier labels.
const (
	tierFaction       = "Faction Storage"
	tierFactionAgents = "Faction Agents Storage"
	tierAgents        = "Agents Storage"
	independent       = "Independent"
)

// Row is one holding of one item in one place.
type Row struct {
	Item       string    `json:"item"`    // item id
	Name       string    `json:"name"`    // display name (KB name, else stored name, else id)
	Section    string    `json:"section"` // see sectionFor
	Faction    string    `json:"faction"` // tag, else name, else short id; "Independent" if none
	Tier       string    `json:"tier"`
	Agent      string    `json:"agent"`   // "" for faction storage
	Station    string    `json:"station"` // station display name; "" for cargo
	Source     string    `json:"source"`  // "faction" | "agent" | "cargo"
	Ship       string    `json:"ship"`    // stored (non-active) hull name for cargo; "" otherwise
	Qty        float64   `json:"qty"`
	CapturedAt time.Time `json:"captured_at"`
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func titleCase(s string) string {
	words := strings.Fields(strings.ReplaceAll(s, "_", " "))
	for i, w := range words {
		words[i] = strings.ToUpper(w[:1]) + strings.ToLower(w[1:])
	}
	return strings.Join(words, " ")
}

// sectionFor picks the display section: KB category, else module type, else
// package, else Uncategorized.
func sectionFor(category, moduleType, itemID string) string {
	switch {
	case category != "":
		return titleCase(category)
	case moduleType != "":
		return "Module - " + titleCase(moduleType)
	case strings.HasPrefix(itemID, "package:"):
		return "Packages"
	default:
		return "Uncategorized"
	}
}

type kbItem struct{ name, category, modType string }

type lookups struct {
	items        map[string]kbItem
	bases        map[string]string
	factions     map[string]string // faction_id -> label
	agentLabel   map[string]string // player_id -> agent_id
	agentFaction map[string]string // player_id -> faction_id
	agentUser    map[string]string // player_id -> profile username
	activeShip   map[string]string // player_id -> profile active_ship_id
	hulls        map[string]map[string]hull
}

// hull is one owned ship from agent_hulls.
type hull struct {
	class  string
	active bool
	base   string
}

func loadPairs(ctx context.Context, db *sql.DB, q string, n int, fn func(v []string)) error {
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		return fmt.Errorf("query %q: %w", q, err)
	}
	defer func() { _ = rows.Close() }()
	vals := make([]sql.NullString, n)
	ptrs := make([]any, n)
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	out := make([]string, n)
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return fmt.Errorf("scan %q: %w", q, err)
		}
		for i, v := range vals {
			out[i] = v.String
		}
		fn(out)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read %q: %w", q, err)
	}
	return nil
}

func loadLookups(ctx context.Context, assets, kb *sql.DB) (*lookups, error) {
	l := &lookups{
		items:        map[string]kbItem{},
		bases:        map[string]string{},
		factions:     map[string]string{},
		agentLabel:   map[string]string{},
		agentFaction: map[string]string{},
		agentUser:    map[string]string{},
		activeShip:   map[string]string{},
		hulls:        map[string]map[string]hull{},
	}
	err := loadPairs(ctx, kb, `SELECT id, name, category FROM items`, 3, func(v []string) {
		l.items[v[0]] = kbItem{name: v[1], category: v[2]}
	})
	if err != nil {
		return nil, err
	}
	err = loadPairs(ctx, kb, `SELECT item_id, type FROM item_modules ORDER BY item_id, type`, 2, func(v []string) {
		it := l.items[v[0]]
		if it.modType == "" {
			it.modType = v[1]
			l.items[v[0]] = it
		}
	})
	if err != nil {
		return nil, err
	}
	if err = loadPairs(ctx, kb, `SELECT id, name FROM bases`, 2, func(v []string) { l.bases[v[0]] = v[1] }); err != nil {
		return nil, err
	}
	err = loadPairs(ctx, assets, `SELECT faction_id, name, tag FROM faction_profile`, 3, func(v []string) {
		switch {
		case v[2] != "":
			l.factions[v[0]] = v[2]
		case v[1] != "":
			l.factions[v[0]] = v[1]
		}
	})
	if err != nil {
		return nil, err
	}
	err = loadPairs(ctx, assets, `SELECT player_id, agent_id FROM agents`, 2, func(v []string) {
		l.agentLabel[v[0]] = v[1]
	})
	if err != nil {
		return nil, err
	}
	err = loadPairs(ctx, assets, `SELECT player_id, faction_id, username, active_ship_id FROM agent_profile`, 4, func(v []string) {
		l.agentFaction[v[0]] = v[1]
		l.agentUser[v[0]] = v[2]
		l.activeShip[v[0]] = v[3]
	})
	if err != nil {
		return nil, err
	}
	err = loadPairs(ctx, assets, `SELECT player_id, ship_id, class_name, is_active, location_base_id FROM agent_hulls`, 5, func(v []string) {
		m := l.hulls[v[0]]
		if m == nil {
			m = map[string]hull{}
			l.hulls[v[0]] = m
		}
		m[v[1]] = hull{class: v[2], active: v[3] == "1", base: v[4]}
	})
	if err != nil {
		return nil, err
	}
	return l, nil
}

func (l *lookups) factionLabel(id string) string {
	if id == "" {
		return independent
	}
	if s, ok := l.factions[id]; ok {
		return s
	}
	return shortID(id)
}

func parseTS(s string) time.Time {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t
	}
	return time.Time{}
}

// LoadRows reads every holding from the assets DB and enriches it from the
// knowledge DB. Both handles are expected to be opened read-only.
func LoadRows(ctx context.Context, assets, kb *sql.DB) ([]Row, error) {
	l, err := loadLookups(ctx, assets, kb)
	if err != nil {
		return nil, err
	}
	var out []Row

	add := func(source, owner, baseID, ship, item, stored string, qty float64, ts string) {
		if qty <= 0 {
			return
		}
		r := Row{Item: item, Source: source, Ship: ship, Qty: qty, CapturedAt: parseTS(ts)}
		kbi := l.items[item]
		switch {
		case kbi.name != "":
			r.Name = kbi.name
		case stored != "":
			r.Name = stored
		default:
			r.Name = item
		}
		r.Section = sectionFor(kbi.category, kbi.modType, item)
		if baseID != "" {
			r.Station = baseID
			if n := l.bases[baseID]; n != "" {
				r.Station = n
			}
		}
		if source == "faction" {
			r.Faction = l.factionLabel(owner)
			if owner == "" {
				r.Faction = "Unknown"
			}
			r.Tier = tierFaction
		} else {
			r.Agent = l.agentLabel[owner]
			if r.Agent == "" {
				r.Agent = l.agentUser[owner]
			}
			if r.Agent == "" {
				r.Agent = shortID(owner)
			}
			r.Faction = l.factionLabel(l.agentFaction[owner])
			r.Tier = tierFactionAgents
			if r.Faction == independent {
				r.Tier = tierAgents
			}
		}
		out = append(out, r)
	}

	scan := func(source, q string, hasBase bool) error {
		rows, err := assets.QueryContext(ctx, q)
		if err != nil {
			return fmt.Errorf("query %s holdings: %w", source, err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var owner, base, item, name, ts sql.NullString
			var qty sql.NullFloat64
			if err := rows.Scan(&owner, &base, &item, &name, &qty, &ts); err != nil {
				return fmt.Errorf("scan %s holdings: %w", source, err)
			}
			b := ""
			if hasBase {
				b = base.String
			}
			add(source, owner.String, b, "", item.String, name.String, qty.Float64, ts.String)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("read %s holdings: %w", source, err)
		}
		return nil
	}
	if err := scan("faction", `SELECT faction_id, base_id, item_id, name, quantity, captured_at FROM faction_storage_items`, true); err != nil {
		return nil, err
	}
	if err := scan("agent", `SELECT player_id, base_id, item_id, name, quantity, captured_at FROM agent_storage_items`, true); err != nil {
		return nil, err
	}
	if err := scanCargo(ctx, assets, l, add); err != nil {
		return nil, err
	}
	return out, nil
}

type cargoRow struct {
	owner, ship, item, name, ts string
	qty                         float64
}

// scanCargo adds cargo rows only for hulls the player still owns, since the
// capture rewrites rows for the active ship only and leaves rows of sold or
// lost ships behind. With hull rows: keep cargo of those ships (stored hulls
// are labelled with their class and station). Without: keep only the profile's
// active ship, or everything when that ship has no cargo rows.
func scanCargo(ctx context.Context, assets *sql.DB, l *lookups,
	add func(source, owner, baseID, ship, item, stored string, qty float64, ts string)) error {
	rows, err := assets.QueryContext(ctx, `SELECT player_id, ship_id, item_id, name, quantity, captured_at FROM agent_cargo`)
	if err != nil {
		return fmt.Errorf("query cargo holdings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var all []cargoRow
	onActive := map[string]bool{} // players with cargo rows on their active ship
	for rows.Next() {
		var owner, ship, item, name, ts sql.NullString
		var qty sql.NullFloat64
		if err := rows.Scan(&owner, &ship, &item, &name, &qty, &ts); err != nil {
			return fmt.Errorf("scan cargo holdings: %w", err)
		}
		all = append(all, cargoRow{owner.String, ship.String, item.String, name.String, ts.String, qty.Float64})
		if a := l.activeShip[owner.String]; a != "" && a == ship.String {
			onActive[owner.String] = true
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read cargo holdings: %w", err)
	}
	for _, c := range all {
		base, label := "", ""
		if hs := l.hulls[c.owner]; len(hs) > 0 {
			h, ok := hs[c.ship]
			if !ok {
				continue
			}
			if !h.active {
				base, label = h.base, h.class
				if label == "" {
					label = shortID(c.ship)
				}
			}
		} else if onActive[c.owner] && l.activeShip[c.owner] != c.ship {
			continue
		}
		add("cargo", c.owner, base, label, c.item, c.name, c.qty, c.ts)
	}
	return nil
}
