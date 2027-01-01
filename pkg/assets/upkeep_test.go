package assets

import (
	"context"
	"math"
	"os"
	"testing"
	"time"
)

func TestFacilityRowsFrom_FractionalMaintenanceAndBurn(t *testing.T) {
	raw := `{"action":"list","base_id":"b","faction_facilities":[
		{"facility_id":"f1","type":"atmospheric_recycler","name":"Atmospheric Recycler","category":"infrastructure","level":1,
		 "maintenance_satisfied":false,"maintenance_level":0.85,"damaged":true,
		 "maintenance_average_burn_per_cycle":{"oxygen_gas":0.5,"fuel":2}}]}`
	_, rows, ok := FacilityRowsFrom([]byte(raw))
	if !ok || len(rows) != 1 {
		t.Fatalf("ok=%v rows=%d: a fractional maintenance_level must parse", ok, len(rows))
	}
	f := rows[0]
	if f.MaintenanceLevel != 0.85 || !f.Damaged || f.UpkeepBurn["oxygen_gas"] != 0.5 || f.UpkeepBurn["fuel"] != 2 {
		t.Fatalf("row = %+v", f)
	}
}

func boolp(b bool) *bool { return &b }

func TestComputeUpkeep(t *testing.T) {
	facs := []FacilityRow{
		{FacilityID: "r1", Name: "Recycler A", MaintenanceSatisfied: boolp(true), MaintenanceLevel: 1,
			UpkeepBurn: map[string]float64{"oxygen_gas": 1}},
		{FacilityID: "r2", Name: "Recycler B", MaintenanceSatisfied: boolp(true), MaintenanceLevel: 1,
			UpkeepBurn: map[string]float64{"oxygen_gas": 1, "water_ice": 0.5}},
		{FacilityID: "d1", Name: "Point Defense", MaintenanceSatisfied: boolp(false), MaintenanceLevel: 0.2,
			UpkeepBurn: map[string]float64{"ammo": 1}},
		{FacilityID: "p1", Name: "Copper Mill", Category: "production"},
	}
	// oxygen: 2/cycle -> 172.8/day; 400 stock -> 2.31 days (yellow).
	// water_ice: 0.5/cycle -> 43.2/day; 10000 stock -> 231 days.
	// ammo: 86.4/day; 50 stock -> 0.58 days (red); the facility itself went short.
	stock := map[string]float64{"oxygen_gas": 400, "water_ice": 10000, "ammo": 50}
	u := ComputeUpkeep("b", facs, stock, nil)
	if u.Status != UpkeepDegraded {
		t.Fatalf("station status = %s, want degraded", u.Status)
	}
	if len(u.Items) != 3 || u.Items[0].ItemID != "ammo" || u.Items[0].Status != UpkeepRed {
		t.Fatalf("items = %+v", u.Items)
	}
	if ox := u.Items[1]; ox.ItemID != "oxygen_gas" || math.Abs(ox.DaysLeft-400/172.8) > 1e-9 ||
		ox.Status != UpkeepYellow || len(ox.Facilities) != 2 {
		t.Fatalf("oxygen = %+v", ox)
	}
	if len(u.Facilities) != 3 {
		t.Fatalf("facilities = %d, want 3 (production line has no upkeep)", len(u.Facilities))
	}
	if u.Facilities[0].FacilityID != "d1" || u.Facilities[0].Status != UpkeepDegraded {
		t.Fatalf("worst facility = %+v", u.Facilities[0])
	}
	if b := u.Facilities[1]; b.Status != UpkeepYellow || b.Items[0].ItemID != "oxygen_gas" {
		t.Fatalf("second facility = %+v", b)
	}
	if math.Abs(u.DaysLeft-50/86.4) > 1e-9 {
		t.Fatalf("station days = %v", u.DaysLeft)
	}
}

func TestComputeUpkeep_NoUpkeepIsOK(t *testing.T) {
	u := ComputeUpkeep("b", []FacilityRow{{Name: "Mill"}}, nil, nil)
	if u.Status != UpkeepOK || u.DaysLeft != -1 || len(u.Facilities) != 0 {
		t.Fatalf("u = %+v", u)
	}
}

func TestPruneStationVitals_KeepsFourteenDaysPerBase(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	old, fresh := now.Add(-StationVitalsTTL-time.Hour), now.Add(-time.Hour)
	for _, at := range []time.Time{old, fresh} {
		for _, base := range []string{"b", "other"} {
			if err := st.InsertBaseSnapshot(ctx, "a", BaseSnapshot{BaseID: base}, at); err != nil {
				t.Fatal(err)
			}
			if err := st.InsertFacilityRows(ctx, base, "a", []FacilityRow{{FacilityID: "f"}}, at); err != nil {
				t.Fatal(err)
			}
			if err := st.InsertStationInfo(ctx, "a", StationInfoSnapshot{BaseID: base}, at); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := st.PruneStationVitals(ctx, "b", now); err != nil {
		t.Fatal(err)
	}
	for _, tbl := range stationVitalsTables {
		var b, other int
		_ = st.db.QueryRow("SELECT count(*) FROM " + tbl + " WHERE base_id='b'").Scan(&b)
		_ = st.db.QueryRow("SELECT count(*) FROM " + tbl + " WHERE base_id='other'").Scan(&other)
		if b != 1 || other != 2 {
			t.Fatalf("%s: b=%d other=%d, want 1 and 2", tbl, b, other)
		}
	}
}

func TestStationInfoFrom(t *testing.T) {
	raw := `{"action":"info","base_id":"b","name":"CJ","public_access":true,"build_access":"faction","market_fee_bps":150}`
	si, ok := StationInfoFrom([]byte(raw))
	if !ok || si.Name != "CJ" || !si.PublicAccess || si.MarketFeeBps != 150 || si.Raw != raw {
		t.Fatalf("si=%+v ok=%v", si, ok)
	}
	if _, ok := StationInfoFrom([]byte(`{}`)); ok {
		t.Fatal("no base_id: ok = true")
	}
}

// v0.833.0: a jump gate's station info says why it is closed and what the far
// end holds. Both must land in queryable columns, not only in raw.
func TestStationInfo_GateClosedReasonAndPartnerUpkeep(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	raw := `{"action":"info","base_id":"g","gate":{"built":true,"closed_reason":"To Luminous Frame is wrecked",
		"online":false,"partner_upkeep":{"upkeep_cycles_covered":0,"upkeep_short":{"circuit_board":0.5}},
		"upkeep_cycles_covered":79,"upkeep_short":{"fuel_cell":5}}}`
	si, ok := StationInfoFrom([]byte(raw))
	if !ok || si.Gate == nil {
		t.Fatalf("si=%+v ok=%v", si, ok)
	}
	if err := st.InsertStationInfo(ctx, "a", si, time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	var online, cycles, pCycles int
	var reason, short, pShort string
	if err := st.db.QueryRow(`SELECT gate_online, gate_closed_reason, gate_cycles_covered, gate_upkeep_short,
		partner_cycles_covered, partner_upkeep_short FROM station_info_snapshots WHERE base_id='g'`).
		Scan(&online, &reason, &cycles, &short, &pCycles, &pShort); err != nil {
		t.Fatal(err)
	}
	if online != 0 || reason != "To Luminous Frame is wrecked" || cycles != 79 || short != `{"fuel_cell":5}` ||
		pCycles != 0 || pShort != `{"circuit_board":0.5}` {
		t.Fatalf("online=%d reason=%q cycles=%d short=%s pCycles=%d pShort=%s", online, reason, cycles, short, pCycles, pShort)
	}

	// A station without a gate leaves the gate columns empty.
	plain, _ := StationInfoFrom([]byte(`{"base_id":"s"}`))
	if err := st.InsertStationInfo(ctx, "a", plain, time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if err := st.db.QueryRow(`SELECT gate_closed_reason, gate_upkeep_short, partner_upkeep_short
		FROM station_info_snapshots WHERE base_id='s'`).Scan(&reason, &short, &pShort); err != nil {
		t.Fatal(err)
	}
	if reason != "" || short != "" || pShort != "" {
		t.Fatalf("plain station: reason=%q short=%q pShort=%q", reason, short, pShort)
	}
}

func TestStationUpkeepReport_UsesStorageAndTank(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	if err := st.InsertBaseSnapshot(ctx, "a", BaseSnapshot{BaseID: "b", FuelReserve: 864}, now); err != nil {
		t.Fatal(err)
	}
	facs := []FacilityRow{{FacilityID: "c", Name: "Combustor", MaintenanceSatisfied: boolp(true),
		UpkeepBurn: map[string]float64{"fuel": 1, "oxygen_gas": 1}}}
	if err := st.InsertFacilityRows(ctx, "b", "a", facs, now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`INSERT INTO faction_storage_items (faction_id, base_id, item_id, quantity, captured_at)
		VALUES ('crft','b','oxygen_gas',172.8,?)`, rfc3339(now)); err != nil {
		t.Fatal(err)
	}
	u, ok, err := st.StationUpkeepReport(ctx, "b", nil)
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	days := map[string]float64{}
	for _, it := range u.Items {
		days[it.ItemID] = it.DaysLeft
	}
	if math.Abs(days["fuel"]-10) > 1e-9 || math.Abs(days["oxygen_gas"]-2) > 1e-9 {
		t.Fatalf("days = %v, want fuel 10, oxygen 2", days)
	}
	if u.Status != UpkeepYellow || u.FacilitiesAt.IsZero() || u.StockAt.IsZero() {
		t.Fatalf("u = %+v", u)
	}
}

func TestComputeUpkeep_CatalogFallback(t *testing.T) {
	cat := UpkeepCatalog{"point_defense_battery": {"coolant_fluid": 1}, "trade_concourse": {"trade_authenticator": 1}}
	facs := []FacilityRow{
		{FacilityID: "pd", Name: "PD", Type: "point_defense_battery", MaintenanceSatisfied: boolp(true)},
		// The server's own figure wins over the catalog.
		{FacilityID: "tc", Name: "TC", Type: "trade_concourse", MaintenanceSatisfied: boolp(true),
			UpkeepBurn: map[string]float64{"trade_authenticator": 0.5}},
		// No maintenance reported: no upkeep assumed even if the type has one.
		{FacilityID: "x", Name: "X", Type: "point_defense_battery"},
	}
	u := ComputeUpkeep("b", facs, map[string]float64{"coolant_fluid": 2.88, "trade_authenticator": 43.2}, cat)
	by := map[string]UpkeepItem{}
	for _, it := range u.Items {
		by[it.ItemID] = it
	}
	if c := by["coolant_fluid"]; !c.Estimated || math.Abs(c.BurnPerDay-2.88) > 1e-9 || math.Abs(c.DaysLeft-1) > 1e-9 {
		t.Fatalf("coolant = %+v, want estimated 2.88/day, 1 day", c)
	}
	if a := by["trade_authenticator"]; a.Estimated || math.Abs(a.DaysLeft-1) > 1e-9 {
		t.Fatalf("authenticator = %+v, want server burn 43.2/day", a)
	}
}

func TestLoadUpkeepCatalog(t *testing.T) {
	p := t.TempDir() + "/cat.json"
	raw := `{"items":[{"id":"pd","maintenance_inputs":[{"item_id":"coolant_fluid","quantity":1}]},
		{"id":"reactor","maintenance_fuel":55},
		{"id":"grill","tourism_upkeep":true,"maintenance_inputs":[{"item_id":"ribs","quantity":1}]},
		{"id":"mill"}]}`
	if err := os.WriteFile(p, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cat, err := LoadUpkeepCatalog(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(cat) != 2 || cat["pd"]["coolant_fluid"] != 1 || cat["reactor"]["fuel"] != 55 {
		t.Fatalf("cat = %v", cat)
	}
}

// A station whose upkeep is pointed at a storage bucket burns the bucket, not
// main faction storage, so the runway reads the bucket (live 2027-01-01: the
// panel showed zero armor plate, scrubber cartridges and purified water at a
// station whose bucket held weeks of each).
func TestStationUpkeepReport_ReadsTheUpkeepBucket(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Date(2027, 1, 1, 11, 0, 0, 0, time.UTC)
	if err := st.InsertBaseSnapshot(ctx, "a", BaseSnapshot{BaseID: "b"}, now); err != nil {
		t.Fatal(err)
	}
	facs := []FacilityRow{{FacilityID: "ls", Name: "Recycler", MaintenanceSatisfied: boolp(true),
		UpkeepBurn: map[string]float64{"purified_water": 1, "armor_plate": 1}}}
	if err := st.InsertFacilityRows(ctx, "b", "a", facs, now); err != nil {
		t.Fatal(err)
	}
	// Main storage holds plenty of armor plate and no water; the bucket the
	// other way round. Only the bucket counts.
	if err := st.ReplaceFactionStorage(ctx, "crft", []FactionStorageBase{{
		BaseID: "b",
		Items:  []StorageItem{{ItemID: "armor_plate", Quantity: 8640}},
		Buckets: []FactionBucket{
			{ID: "bk1", Name: "Maintainence", Items: []StorageItem{{ItemID: "purified_water", Quantity: 864}}},
			{ID: "bk2", Name: "Spare", Items: []StorageItem{{ItemID: "armor_plate", Quantity: 500}}},
		},
	}}, now); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertStationInfo(ctx, "a", StationInfoSnapshot{BaseID: "b", Name: "B",
		Raw: `{"base_id":"b","upkeep_bucket_id":"bk1","upkeep_bucket_name":"Maintainence"}`}, now); err != nil {
		t.Fatal(err)
	}

	u, ok, err := st.StationUpkeepReport(ctx, "b", nil)
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	stock := map[string]float64{}
	for _, it := range u.Items {
		stock[it.ItemID] = it.Stock
	}
	if stock["purified_water"] != 864 || stock["armor_plate"] != 0 {
		t.Fatalf("stock = %v, want the bucket's 864 water and no armor plate", stock)
	}
	if u.StockBucket != "Maintainence" || u.StockAt.IsZero() {
		t.Fatalf("StockBucket = %q, StockAt = %v, want the bucket named and dated", u.StockBucket, u.StockAt)
	}
}

// With no upkeep bucket set the runway still reads main storage, bucket
// contents or not.
func TestStationUpkeepReport_NoUpkeepBucketReadsMainStorage(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Date(2027, 1, 1, 11, 0, 0, 0, time.UTC)
	if err := st.InsertBaseSnapshot(ctx, "a", BaseSnapshot{BaseID: "b"}, now); err != nil {
		t.Fatal(err)
	}
	facs := []FacilityRow{{FacilityID: "ls", Name: "Recycler", MaintenanceSatisfied: boolp(true),
		UpkeepBurn: map[string]float64{"armor_plate": 1}}}
	if err := st.InsertFacilityRows(ctx, "b", "a", facs, now); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceFactionStorage(ctx, "crft", []FactionStorageBase{{
		BaseID:  "b",
		Items:   []StorageItem{{ItemID: "armor_plate", Quantity: 864}},
		Buckets: []FactionBucket{{ID: "bk1", Name: "Storage Extension", Items: []StorageItem{{ItemID: "armor_plate", Quantity: 5}}}},
	}}, now); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertStationInfo(ctx, "a", StationInfoSnapshot{BaseID: "b", Name: "B", Raw: `{"base_id":"b"}`}, now); err != nil {
		t.Fatal(err)
	}
	u, ok, err := st.StationUpkeepReport(ctx, "b", nil)
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if len(u.Items) != 1 || u.Items[0].Stock != 864 || u.StockBucket != "" {
		t.Fatalf("u = %+v, want main storage's 864 and no bucket named", u)
	}
}
