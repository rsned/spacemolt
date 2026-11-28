package knowledge

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/game/serverapi"
)

func wreckFixture(id string) WreckSighting {
	return WreckSighting{
		WreckID: id, Type: "ship", ShipClass: "hauler", POIID: "poi_a", SystemID: "sys_a",
		VictimName: "Vic", KillerName: "Kil", ModulesJSON: `[{"module_id":"m1"}]`,
		CargoJSON: `[{"item_id":"iron","quantity":3}]`, InsurancePolicyID: "pol1", TowedBy: "",
		SalvageValue: 120, ExpireTick: 5000, SeenTick: 4000,
		SeenAt: time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC), SeenBy: "hunter-1", Status: "open",
	}
}

func TestWreckSightingUpsertAndOpen(t *testing.T) {
	kb := newTestKB(t)
	ctx := context.Background()
	a, b := wreckFixture("w1"), wreckFixture("w2")
	if err := kb.UpsertWreckSightings(ctx, []WreckSighting{a, b}); err != nil {
		t.Fatal(err)
	}
	got, err := kb.OpenWreckSightings(ctx, 0)
	if err != nil || len(got) != 2 {
		t.Fatalf("open = %v, %v", got, err)
	}
	byID := map[string]WreckSighting{}
	for _, g := range got {
		byID[g.WreckID] = g
	}
	if !reflect.DeepEqual(byID["w1"], a) || !reflect.DeepEqual(byID["w2"], b) {
		t.Fatalf("round trip mismatch: %+v", byID)
	}
	a.CargoJSON = `[{"item_id":"gold","quantity":1}]`
	if err := kb.UpsertWreckSightings(ctx, []WreckSighting{a}); err != nil {
		t.Fatal(err)
	}
	got, _ = kb.OpenWreckSightings(ctx, 0)
	for _, g := range got {
		if g.WreckID == "w1" && g.CargoJSON != a.CargoJSON {
			t.Fatalf("cargo not replaced: %q", g.CargoJSON)
		}
	}
}

func TestWreckSightingMarkTakenStaysTaken(t *testing.T) {
	kb := newTestKB(t)
	ctx := context.Background()
	w := wreckFixture("w1")
	if err := kb.UpsertWreckSightings(ctx, []WreckSighting{w}); err != nil {
		t.Fatal(err)
	}
	if err := kb.MarkWreckSighting(ctx, "w1", "taken"); err != nil {
		t.Fatal(err)
	}
	if err := kb.UpsertWreckSightings(ctx, []WreckSighting{w}); err != nil {
		t.Fatal(err)
	}
	if got, _ := kb.OpenWreckSightings(ctx, 0); len(got) != 0 {
		t.Fatalf("taken wreck reopened: %+v", got)
	}
}

func TestWreckSightingGoneReopensWhenSeenUntowed(t *testing.T) {
	kb := newTestKB(t)
	ctx := context.Background()
	w := wreckFixture("w1")
	if err := kb.UpsertWreckSightings(ctx, []WreckSighting{w}); err != nil {
		t.Fatal(err)
	}
	_ = kb.MarkWreckSighting(ctx, "w1", "gone")
	towed := w
	towed.TowedBy = "someone"
	if err := kb.UpsertWreckSightings(ctx, []WreckSighting{towed}); err != nil {
		t.Fatal(err)
	}
	if got, _ := kb.OpenWreckSightings(ctx, 0); len(got) != 0 {
		t.Fatalf("towed wreck reopened: %+v", got)
	}
	if err := kb.UpsertWreckSightings(ctx, []WreckSighting{w}); err != nil {
		t.Fatal(err)
	}
	if got, _ := kb.OpenWreckSightings(ctx, 0); len(got) != 1 {
		t.Fatalf("untowed gone wreck not reopened: %+v", got)
	}
}

func TestSalvageYardsFromBaseServices(t *testing.T) {
	kb := newTestKB(t)
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO systems (id, name, empire, police_level, position_x, position_y) VALUES ('sys_y','Yard Sys','',0,0,0)`,
		`INSERT INTO pois (id, system_id, name, type, position_x, position_y) VALUES ('poi_y','sys_y','Yard POI','station',0,0)`,
		`INSERT INTO bases (id, poi_id, name) VALUES ('base_y','poi_y','Yard Base'), ('base_n','poi_y','Plain Base')`,
		`INSERT INTO base_services (base_id, service_name, available) VALUES ('base_y','salvage_yard',1), ('base_n','market',1)`,
	} {
		if _, err := kb.db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	got, err := kb.SalvageYards(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []SalvageYard{{BaseID: "base_y", BaseName: "Yard Base", POIID: "poi_y", SystemID: "sys_y"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("yards = %+v, want %+v", got, want)
	}
}

func TestWreckSightingFromAPI(t *testing.T) {
	at := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	w := serverapi.Wreck{
		ID: "w9", Type: "", ShipClass: "miner", POIID: "p", SystemID: "s",
		Cargo:        []serverapi.CargoItem{{ItemID: "iron", Quantity: 2}},
		Modules:      []serverapi.LootedModule{{}},
		SalvageValue: 7, ExpireTick: 99, TowedByPlayerID: "tow", InsurancePolicyID: "pol",
	}
	s := WreckSightingFromAPI(w, "h1", 42, at)
	if s.WreckID != "w9" || s.Type != "" || s.SeenBy != "h1" || s.SeenTick != 42 || !s.SeenAt.Equal(at) ||
		s.TowedBy != "tow" || s.Status != "open" || s.SalvageValue != 7 || s.ExpireTick != 99 || s.InsurancePolicyID != "pol" {
		t.Fatalf("bad sighting %+v", s)
	}
	var cargo []serverapi.CargoItem
	if err := json.Unmarshal([]byte(s.CargoJSON), &cargo); err != nil || len(cargo) != 1 || cargo[0].ItemID != "iron" {
		t.Fatalf("cargo json %q %v", s.CargoJSON, err)
	}
	var mods []serverapi.LootedModule
	if err := json.Unmarshal([]byte(s.ModulesJSON), &mods); err != nil || len(mods) != 1 {
		t.Fatalf("modules json %q %v", s.ModulesJSON, err)
	}
}

// Finding 3b: a skipped wreck stays skipped when it is sighted again, like a
// taken one; otherwise every hunter re-sighting reopens an untowable wreck.
func TestWreckSightingSkipStaysSkipped(t *testing.T) {
	kb := newTestKB(t)
	ctx := context.Background()
	w := wreckFixture("w1")
	if err := kb.UpsertWreckSightings(ctx, []WreckSighting{w}); err != nil {
		t.Fatal(err)
	}
	if err := kb.MarkWreckSighting(ctx, "w1", "skip"); err != nil {
		t.Fatal(err)
	}
	if err := kb.UpsertWreckSightings(ctx, []WreckSighting{w}); err != nil {
		t.Fatal(err)
	}
	if got, _ := kb.OpenWreckSightings(ctx, 0); len(got) != 0 {
		t.Fatalf("skipped wreck reopened: %+v", got)
	}
}

// Finding 3a: tow_wreck failures are counted per wreck and survive a
// re-sighting; a tow (towed_by set) clears the count.
func TestWreckSightingTowFailuresCount(t *testing.T) {
	kb := newTestKB(t)
	ctx := context.Background()
	w := wreckFixture("w1")
	if err := kb.UpsertWreckSightings(ctx, []WreckSighting{w}); err != nil {
		t.Fatal(err)
	}
	for want := 1; want <= 3; want++ {
		n, err := kb.RecordWreckTowFailure(ctx, "w1")
		if err != nil || n != want {
			t.Fatalf("failure %d: got %d, %v", want, n, err)
		}
		if err := kb.UpsertWreckSightings(ctx, []WreckSighting{w}); err != nil {
			t.Fatal(err)
		}
	}
	towed := w
	towed.TowedBy = "someone"
	if err := kb.UpsertWreckSightings(ctx, []WreckSighting{towed}); err != nil {
		t.Fatal(err)
	}
	if n, err := kb.RecordWreckTowFailure(ctx, "w1"); err != nil || n != 1 {
		t.Fatalf("after a tow: got %d, %v; want the count restarted at 1", n, err)
	}
}

// Issue 7: a re-sighting keeps the first seen_at, so the fresh-carcass guard
// measures from the kill, not from the latest look at a busy POI.
func TestWreckSightingKeepsFirstSeenAt(t *testing.T) {
	kb := newTestKB(t)
	ctx := context.Background()
	w := wreckFixture("w1")
	if err := kb.UpsertWreckSightings(ctx, []WreckSighting{w}); err != nil {
		t.Fatal(err)
	}
	again := w
	again.SeenAt = w.SeenAt.Add(2 * time.Hour)
	if err := kb.UpsertWreckSightings(ctx, []WreckSighting{again}); err != nil {
		t.Fatal(err)
	}
	got, err := kb.OpenWreckSightings(ctx, 0)
	if err != nil || len(got) != 1 {
		t.Fatalf("open = %v, %v", got, err)
	}
	if !got[0].SeenAt.Equal(w.SeenAt) {
		t.Errorf("seen_at = %v, want the first sighting %v", got[0].SeenAt, w.SeenAt)
	}
}

// Issue 9: expired sightings drop out of the open set at the current tick;
// expire_tick 0 means unknown and stays.
func TestOpenWreckSightingsDropsExpired(t *testing.T) {
	kb := newTestKB(t)
	ctx := context.Background()
	expired, live, unknown := wreckFixture("old"), wreckFixture("live"), wreckFixture("unknown")
	expired.ExpireTick, live.ExpireTick, unknown.ExpireTick = 900, 2000, 0
	if err := kb.UpsertWreckSightings(ctx, []WreckSighting{expired, live, unknown}); err != nil {
		t.Fatal(err)
	}
	got, err := kb.OpenWreckSightings(ctx, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, g := range got {
		ids = append(ids, g.WreckID)
	}
	if !reflect.DeepEqual(ids, []string{"live", "unknown"}) {
		t.Errorf("open at tick 1000 = %v, want [live unknown]", ids)
	}
	if all, _ := kb.OpenWreckSightings(ctx, 0); len(all) != 3 {
		t.Errorf("tick 0 (no filter) = %d rows, want 3", len(all))
	}
}
