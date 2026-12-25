package main

import (
	"os"
	"strings"
	"testing"
)

// A get_base reply shaped like Conjunction Junction's: base.fuel/max_fuel carry
// the tank, so fuel sits at 39%.
const cjBaseReply = `{"action":"get_base","base":{"id":"c976fa7df53c87f9616165d7d411b41a","name":"Conjunction Junction",
"hull":85000,"max_hull":85000,"shield":12000,"max_shield":12000,"weapon_dps":30,"weapon_reach":1,"armor":60,
"fuel":21293,"max_fuel":55000},"condition":{"condition":"thriving","satisfaction_pct":100},
"dining_points":0,"leisure_points":2,"tourism_revenue":7638,
"life_support":{"supply":12,"demand":10},
"power":{"supply":40,"current_draw":0,"battery_capacity":0,"battery_stored":0}}`

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile("../../../pkg/assets/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestFormatBase_CJSections(t *testing.T) {
	got := formatBase([]byte(cjBaseReply), readFixture(t, "cj_facility_list.json"))
	for _, want := range []string{
		"Conjunction Junction — THRIVING (satisfaction 100%)", "STRAINED",
		"Hull", "85,000 / 85,000", "armor 60",
		"Shield", "12,000 / 12,000", "1 layer",
		"30 dps", "reach 1", "point_defense_battery L1",
		"battery none", "Life      supply 12 / demand 10 (120%)",
		"21,293 / 55,000 (39%)", "fuel 39% < 40%",
		"7,638 cr lifetime", "leisure 2",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

func TestFormatBase_IgnoresOtherBaseFacilities(t *testing.T) {
	other := strings.Replace(string(readFixture(t, "cj_facility_list.json")),
		"c976fa7df53c87f9616165d7d411b41a", "some_other_base", 1)
	got := formatBase([]byte(cjBaseReply), []byte(other))
	if strings.Contains(got, "point_defense_battery") {
		t.Fatalf("another base's facilities must not show:\n%s", got)
	}
	if got := formatBase([]byte(cjBaseReply), nil); !strings.Contains(got, "Hull") {
		t.Fatalf("a nil facility list must still render:\n%s", got)
	}
}

func TestFormatBase_BacklogAndMaintenance(t *testing.T) {
	fac := `{"base_id":"c976fa7df53c87f9616165d7d411b41a","faction_facilities":[
{"facility_id":"f1","type":"iron_refinery","name":"Iron Refinery","category":"production","level":1,
"production":{"recipe":"r","queued_runs":3,"queued_items":3,"backlog_ticks":120,"items_per_hour":1}},
{"facility_id":"f2","type":"refueling_dock","name":"Refueling Dock","category":"service","level":1,"maintenance_satisfied":false}]}`
	got := formatBase([]byte(cjBaseReply), []byte(fac))
	for _, want := range []string{"Production  Iron Refinery: 3 queued runs, 120 ticks backlog", "Maintenance refueling_dock L1: unmet"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

// Without a base id the reply is not a base, so the plain JSON view stands.
func TestFormatBase_DeclinesNonBase(t *testing.T) {
	if got := formatBase([]byte(`{"base":{"name":"Conjunction Junction"}}`), nil); got != "" {
		t.Fatalf("want no styled view, got:\n%s", got)
	}
}

func TestFormatBase_MissingDenominatorsShowDash(t *testing.T) {
	reply := `{"action":"get_base","base":{"id":"b1","name":"Bare","hull":5,"shield":3,"fuel":2},
"condition":{"condition":"thriving","satisfaction_pct":100},
"life_support":{"supply":1,"demand":0},"power":{"supply":0,"current_draw":0}}`
	got := formatBase([]byte(reply), nil)
	if !strings.Contains(got, "(—)") {
		t.Errorf("want dash for absent percentages in:\n%s", got)
	}
	if strings.Contains(got, "(0%)") {
		t.Errorf("zero denominators must not print 0%% in:\n%s", got)
	}
}

// Without a facility list for this base the shield layer count is unknown
// (it counts shield_projector rows), so it must not claim "1 layer".
func TestFormatBase_NoFacilityListOmitsLayers(t *testing.T) {
	got := formatBase([]byte(cjBaseReply), nil)
	if strings.Contains(got, "layer") {
		t.Fatalf("layer count shown without a facility list:\n%s", got)
	}
}

// A gate site after an attack (2026-11-28): base.wrecked plus a repairs block.
const wreckedBaseReply = `{"base":{"armor":8,"hull":2280,"id":"b1","max_hull":12000,"name":"Gate Site",
"type":"outpost","wrecked":true},"condition":{"condition":"thriving","satisfaction_pct":100},
"repairs":{"damaged_count":2,"hull_current":2280,"hull_missing":3720,"hull_required":6000,"wrecked":true,
"facilities":[
 {"definition_id":"faction_lockbox","instance_id":"i1","name":"Faction Lockbox","status":"waiting_for_materials",
  "materials":[{"item_id":"steel_plate","name":"Steel Plate","quantity_required":60,"quantity_in_storage":0,"quantity_missing":60},
               {"item_id":"circuit_board","name":"Circuit Board","quantity_required":15,"quantity_in_storage":15,"quantity_missing":0}]},
 {"definition_id":"x","instance_id":"i2","name":"Workshop","status":"repairing","ticks_until_complete":12}]}}`

func TestFormatBase_WreckedShowsRepairs(t *testing.T) {
	got := formatBase([]byte(wreckedBaseReply), nil)
	for _, want := range []string{
		"WRECKED", "hull 2,280 / 6,000 to repair",
		"Repair    Faction Lockbox: waiting for 60 Steel Plate",
		"Repair    Workshop: repairing, 12 ticks left",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Circuit Board") {
		t.Errorf("a fully stocked material should not be listed as waiting:\n%s", got)
	}
}

func TestFormatBase_ReadyRepair(t *testing.T) {
	raw := strings.Replace(wreckedBaseReply, `"status":"waiting_for_materials"`, `"status":"ready_to_start"`, 1)
	got := formatBase([]byte(raw), nil)
	if !strings.Contains(got, "Faction Lockbox: ready to start") {
		t.Errorf("missing ready line in:\n%s", got)
	}
}

func TestFormatBase_HealthyBaseHasNoRepairLines(t *testing.T) {
	got := formatBase([]byte(cjBaseReply), nil)
	if strings.Contains(got, "WRECKED") || strings.Contains(got, "Repair ") {
		t.Errorf("healthy base shows wreck/repair lines:\n%s", got)
	}
}

// An outpost has no station tank (fuel/max_fuel 0); its fuel lives in the
// faction bunker, reported at the top level as faction_fuel_*. A missing
// faction_fuel_reserve means an empty bunker.
const outpostBaseReply = `{"base":{"id":"6867f1a4d84dd4f53a987c677ccd2ccb","name":"Drifting Away To Margaritaville",
"type":"outpost","hull":12000,"max_hull":12000,"armor":8,"fuel":0,"max_fuel":0},
"condition":{"condition":"thriving","satisfaction_pct":100},"faction_fuel_capacity":50000,"services":[]}`

func TestFormatBase_FactionBunker(t *testing.T) {
	got := formatBase([]byte(outpostBaseReply), nil)
	if !strings.Contains(got, "Bunker    0 / 50,000 faction fuel") {
		t.Fatalf("outpost bunker missing:\n%s", got)
	}
	if got := formatBase([]byte(cjBaseReply), nil); strings.Contains(got, "Bunker") {
		t.Fatalf("no bunker line without faction_fuel_capacity:\n%s", got)
	}
}

// v0.832.1, Beid 12-25: degraded_services lists each service short of upkeep;
// one missing from services (refuel here) is offline until supplied.
func TestFormatBase_DegradedServices(t *testing.T) {
	raw := `{"base":{"id":"b7ecd9b1ce7c2689d73d4f15f30dd134","name":"Jim Bob's Backwater Shack"},
"condition":{"condition":"operational","satisfaction_pct":80},
"degraded_services":{"refuel":"The seals are going.","storage":"Seals are leaking."},
"services":["crafting","market","salvage_yard","storage"]}`
	got := formatBase([]byte(raw), nil)
	for _, want := range []string{"Degraded  refuel OFFLINE: The seals are going.", "Degraded  storage: Seals are leaking."} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(formatBase([]byte(cjBaseReply), nil), "Degraded") {
		t.Error("healthy base shows a Degraded line")
	}
}
