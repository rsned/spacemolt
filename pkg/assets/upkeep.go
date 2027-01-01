package assets

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"time"
)

// Facility upkeep runway. Each upkeep facility reports the average units of
// each item it burns per 100-tick cycle; the station's faction storage (and,
// for "fuel", its tank) is what is left to burn. Days left for an item is the
// station's stock over every facility's combined burn, since they draw from
// the same pool; a facility's runway is its shortest item.

// CyclesPerDay is facility cycles in a day: a cycle is 100 ticks of 10 s.
const CyclesPerDay = 86400.0 / (100 * 10)

// listedToAverage turns a catalog's listed upkeep quantity per cycle into the
// average burn per cycle ("whole units are drawn on rotating cycles"). The
// live facility list sends maintenance_average_burn_per_cycle for only a few
// facilities (12-11: just the Trade Concourse), but every pair we can see is
// 1/30: the concourse lists 1 trade_authenticator and burns 0.033, and the
// API's life-support example lists 1/3/2 and burns 0.033/0.1/0.067.
const listedToAverage = 1.0 / 30

// UpkeepCatalog maps a facility type to its listed upkeep per cycle by item
// ("fuel" = station tank). Dining and leisure venues are left out: their burn
// follows paying footfall, not a fixed bill.
type UpkeepCatalog map[string]map[string]float64

// LoadUpkeepCatalog reads catalog_facilities.json (maintenance_inputs and
// maintenance_fuel per type).
func LoadUpkeepCatalog(path string) (UpkeepCatalog, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("assets: upkeep catalog: %w", err)
	}
	var doc struct {
		Items []struct {
			ID                string  `json:"id"`
			TourismUpkeep     bool    `json:"tourism_upkeep"`
			MaintenanceFuel   float64 `json:"maintenance_fuel"`
			MaintenanceInputs []struct {
				ItemID   string  `json:"item_id"`
				Quantity float64 `json:"quantity"`
			} `json:"maintenance_inputs"`
		} `json:"items"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("assets: upkeep catalog %s: %w", path, err)
	}
	cat := UpkeepCatalog{}
	for _, it := range doc.Items {
		if it.TourismUpkeep {
			continue
		}
		m := map[string]float64{}
		for _, in := range it.MaintenanceInputs {
			if in.Quantity > 0 {
				m[in.ItemID] += in.Quantity
			}
		}
		if it.MaintenanceFuel > 0 {
			m["fuel"] += it.MaintenanceFuel
		}
		if len(m) > 0 {
			cat[it.ID] = m
		}
	}
	return cat, nil
}

// Upkeep urgency, worst first.
const (
	UpkeepDegraded = "degraded" // went short last cycle (or damaged): benefit lost now
	UpkeepRed      = "red"      // under 1 day of stock
	UpkeepYellow   = "yellow"   // under 3 days of stock
	UpkeepOK       = "ok"
)

// UpkeepItem is one upkeep item across the station.
type UpkeepItem struct {
	ItemID     string   `json:"item_id"`
	Stock      float64  `json:"stock"`
	BurnPerDay float64  `json:"burn_per_day"`
	DaysLeft   float64  `json:"days_left"` // -1 = no burn (infinite)
	Status     string   `json:"status"`
	Facilities []string `json:"facilities"`          // names of the facilities that burn it
	Estimated  bool     `json:"estimated,omitempty"` // some burn comes from the catalog, not the server
}

// UpkeepFacilityItem is one item one facility burns.
type UpkeepFacilityItem struct {
	ItemID     string  `json:"item_id"`
	BurnPerDay float64 `json:"burn_per_day"`
	DaysLeft   float64 `json:"days_left"` // the station-wide runway of the item
	Estimated  bool    `json:"estimated,omitempty"`
}

// UpkeepFacility is one facility with upkeep.
type UpkeepFacility struct {
	FacilityID       string               `json:"facility_id"`
	Name             string               `json:"name"`
	Type             string               `json:"type"`
	Satisfied        *bool                `json:"satisfied,omitempty"`
	MaintenanceLevel float64              `json:"maintenance_level"`
	Damaged          bool                 `json:"damaged,omitempty"`
	DaysLeft         float64              `json:"days_left"` // -1 = no burn
	Status           string               `json:"status"`
	Items            []UpkeepFacilityItem `json:"items"`
}

// StationUpkeep is the upkeep runway of one station.
type StationUpkeep struct {
	BaseID       string    `json:"base_id"`
	FacilitiesAt time.Time `json:"facilities_at"`
	StockAt      time.Time `json:"stock_at"`
	// StockBucket names the storage bucket the stock was read from, when the
	// station's upkeep is pointed at one; empty means main faction storage.
	StockBucket string           `json:"stock_bucket,omitempty"`
	DaysLeft    float64          `json:"days_left"` // shortest item runway; -1 = none
	Status      string           `json:"status"`
	Items       []UpkeepItem     `json:"items"`
	Facilities  []UpkeepFacility `json:"facilities"`
}

func upkeepStatus(days float64) string {
	switch {
	case days < 0:
		return UpkeepOK
	case days < 1:
		return UpkeepRed
	case days < 3:
		return UpkeepYellow
	}
	return UpkeepOK
}

var upkeepRank = map[string]int{UpkeepDegraded: 3, UpkeepRed: 2, UpkeepYellow: 1, UpkeepOK: 0}

func worseStatus(a, b string) string {
	if upkeepRank[b] > upkeepRank[a] {
		return b
	}
	return a
}

// minDays folds a runway into a running minimum where -1 means "none yet".
func minDays(cur, d float64) float64 {
	if d < 0 {
		return cur
	}
	if cur < 0 || d < cur {
		return d
	}
	return cur
}

// facilityBurn is a facility's average burn per cycle: the server's figure
// when it sent one, else the catalog's listed upkeep scaled by
// listedToAverage for a facility that has upkeep (maintenance reported).
func facilityBurn(f FacilityRow, cat UpkeepCatalog) (map[string]float64, bool) {
	if len(f.UpkeepBurn) > 0 {
		return f.UpkeepBurn, false
	}
	listed := cat[f.Type]
	if len(listed) == 0 || f.MaintenanceSatisfied == nil {
		return nil, false
	}
	m := make(map[string]float64, len(listed))
	for item, q := range listed {
		m[item] = q * listedToAverage
	}
	return m, true
}

// ComputeUpkeep derives the runway from the newest facility pass and the
// station's stock (item -> units, "fuel" -> tank). cat may be nil.
func ComputeUpkeep(baseID string, facilities []FacilityRow, stock map[string]float64, cat UpkeepCatalog) StationUpkeep {
	out := StationUpkeep{BaseID: baseID, DaysLeft: -1, Status: UpkeepOK}
	burnPerDay := map[string]float64{}
	users := map[string][]string{}
	estimated := map[string]bool{}
	burns := make([]map[string]float64, len(facilities))
	est := make([]bool, len(facilities))
	for i, f := range facilities {
		burns[i], est[i] = facilityBurn(f, cat)
		for item, perCycle := range burns[i] {
			if perCycle <= 0 {
				continue
			}
			burnPerDay[item] += perCycle * CyclesPerDay
			users[item] = append(users[item], f.Name)
			estimated[item] = estimated[item] || est[i]
		}
	}
	itemDays := map[string]float64{}
	for item, b := range burnPerDay {
		d := stock[item] / b
		itemDays[item] = d
		st := upkeepStatus(d)
		sort.Strings(users[item])
		out.Items = append(out.Items, UpkeepItem{ItemID: item, Stock: stock[item], BurnPerDay: b,
			DaysLeft: d, Status: st, Facilities: users[item], Estimated: estimated[item]})
		out.DaysLeft = minDays(out.DaysLeft, d)
		out.Status = worseStatus(out.Status, st)
	}
	sort.Slice(out.Items, func(i, j int) bool { return out.Items[i].DaysLeft < out.Items[j].DaysLeft })

	for i, f := range facilities {
		if len(burns[i]) == 0 && f.MaintenanceSatisfied == nil && !f.Damaged {
			continue
		}
		uf := UpkeepFacility{FacilityID: f.FacilityID, Name: f.Name, Type: f.Type,
			Satisfied: f.MaintenanceSatisfied, MaintenanceLevel: f.MaintenanceLevel, Damaged: f.Damaged, DaysLeft: -1}
		for item, perCycle := range burns[i] {
			if perCycle <= 0 {
				continue
			}
			d := itemDays[item]
			uf.Items = append(uf.Items, UpkeepFacilityItem{ItemID: item, BurnPerDay: perCycle * CyclesPerDay, DaysLeft: d, Estimated: est[i]})
			uf.DaysLeft = minDays(uf.DaysLeft, d)
		}
		sort.Slice(uf.Items, func(i, j int) bool { return uf.Items[i].DaysLeft < uf.Items[j].DaysLeft })
		uf.Status = upkeepStatus(uf.DaysLeft)
		if f.Damaged || (f.MaintenanceSatisfied != nil && !*f.MaintenanceSatisfied) {
			uf.Status = UpkeepDegraded
		}
		out.Status = worseStatus(out.Status, uf.Status)
		out.Facilities = append(out.Facilities, uf)
	}
	sort.SliceStable(out.Facilities, func(i, j int) bool {
		a, b := out.Facilities[i], out.Facilities[j]
		if upkeepRank[a.Status] != upkeepRank[b.Status] {
			return upkeepRank[a.Status] > upkeepRank[b.Status]
		}
		return daysKey(a.DaysLeft) < daysKey(b.DaysLeft)
	})
	return out
}

func daysKey(d float64) float64 {
	if d < 0 {
		return math.Inf(1)
	}
	return d
}

// upkeepBucket returns the storage bucket the station's upkeep is pointed at,
// from its newest `station info` reading; empty id when it burns main storage
// or has no reading.
func (s *Store) upkeepBucket(ctx context.Context, baseID string) (id, name string) {
	var raw string
	err := s.db.QueryRowContext(ctx,
		`SELECT raw FROM station_info_snapshots WHERE base_id=? ORDER BY captured_at DESC, rowid DESC LIMIT 1`, baseID).Scan(&raw)
	if err != nil || raw == "" {
		return "", ""
	}
	var info struct {
		ID   string `json:"upkeep_bucket_id"`
		Name string `json:"upkeep_bucket_name"`
	}
	if json.Unmarshal([]byte(raw), &info) != nil {
		return "", ""
	}

	return info.ID, info.Name
}

// StationStock returns the stock the station's upkeep burns, by item, plus its
// fuel tank under "fuel", when the storage was read, and the bucket it came
// from. That is main faction storage, or, when the station's upkeep is pointed
// at a storage bucket, that bucket alone (bucket is then its name).
func (s *Store) StationStock(ctx context.Context, baseID string) (map[string]float64, time.Time, string, error) {
	stock := map[string]float64{}
	var newest time.Time
	bucketID, bucket := s.upkeepBucket(ctx, baseID)
	query, args := `SELECT item_id, sum(quantity), max(captured_at) FROM faction_storage_items WHERE base_id=? GROUP BY item_id`, []any{baseID}
	if bucketID != "" {
		if bucket == "" {
			bucket = bucketID
		}
		query = `SELECT item_id, sum(quantity), max(captured_at) FROM faction_bucket_items WHERE base_id=? AND bucket_id=? GROUP BY item_id`
		args = append(args, bucketID)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, newest, "", fmt.Errorf("assets: station stock %s: %w", baseID, err)
	}
	defer rows.Close() //nolint:errcheck // read-only
	for rows.Next() {
		var item, at string
		var q float64
		if serr := rows.Scan(&item, &q, &at); serr != nil {
			return nil, newest, "", fmt.Errorf("assets: station stock %s: %w", baseID, serr)
		}
		stock[item] = q
		if t := parseCapturedAt(at); t.After(newest) {
			newest = t
		}
	}
	if rerr := rows.Err(); rerr != nil {
		return nil, newest, "", fmt.Errorf("assets: station stock %s: %w", baseID, rerr)
	}
	var fuel float64
	err = s.db.QueryRowContext(ctx,
		`SELECT fuel_reserve FROM base_snapshots WHERE base_id=? ORDER BY captured_at DESC, rowid DESC LIMIT 1`, baseID).Scan(&fuel)
	if err == nil {
		stock["fuel"] += fuel
	}
	return stock, newest, bucket, nil
}

// StationUpkeepReport combines the newest facility pass with current stock.
// ok is false when the base has no snapshot.
func (s *Store) StationUpkeepReport(ctx context.Context, baseID string, cat UpkeepCatalog) (StationUpkeep, bool, error) {
	r, ok, err := s.LatestStation(ctx, baseID)
	if err != nil || !ok {
		return StationUpkeep{}, ok, err
	}
	stock, at, bucket, err := s.StationStock(ctx, baseID)
	if err != nil {
		return StationUpkeep{}, false, err
	}
	u := ComputeUpkeep(baseID, r.Facilities, stock, cat)
	u.StockAt = at
	u.StockBucket = bucket
	u.FacilitiesAt = r.FacilitiesAt
	return u, true, nil
}
