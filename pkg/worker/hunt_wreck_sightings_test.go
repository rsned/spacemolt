package worker

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/rsned/spacemolt/pkg/game/serverapi"
	"github.com/rsned/spacemolt/pkg/knowledge"
	"github.com/rsned/spacemolt/pkg/knowledge/knowledgetest"
)

// huntSightKB is the hunt fixture KB plus a real SQLite wreck sighting store.
type huntSightKB struct {
	*huntNeedFakeKB
	real *knowledge.SQLiteKB
}

func (k *huntSightKB) UpsertWreckSightings(ctx context.Context, rows []knowledge.WreckSighting) error {
	return k.real.UpsertWreckSightings(ctx, rows)
}

func (k *huntSightKB) OpenWreckSightings(ctx context.Context, nowTick int64) ([]knowledge.WreckSighting, error) {
	return k.real.OpenWreckSightings(ctx, nowTick)
}

func (k *huntSightKB) MarkWreckSighting(ctx context.Context, id, status string) error {
	return k.real.MarkWreckSighting(ctx, id, status)
}

func (k *huntSightKB) RecordWreckTowFailure(ctx context.Context, id string) (int, error) {
	return k.real.RecordWreckTowFailure(ctx, id)
}

func (k *huntSightKB) SalvageYards(ctx context.Context) ([]knowledge.SalvageYard, error) {
	return k.real.SalvageYards(ctx)
}

func huntSightKBFixture(t *testing.T) *huntSightKB {
	t.Helper()
	real, err := knowledge.NewSQLiteKB(knowledge.Config{DBPath: knowledgetest.Path(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = real.Close() })
	return &huntSightKB{huntNeedFakeKB: huntNeedKBFixture(t), real: real}
}

func sightingByID(t *testing.T, kb *huntSightKB, id string) knowledge.WreckSighting {
	t.Helper()
	rows, err := kb.OpenWreckSightings(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.WreckID == id {
			return r
		}
	}
	t.Fatalf("no open sighting %q in %+v", id, rows)
	return knowledge.WreckSighting{}
}

func TestHuntRecordsOtherWrecksAtPOI(t *testing.T) {
	t.Parallel()
	f := newHuntNeedFake(t, "gauntlet", huntFakeOpts{cargoCapacity: 4})
	f.state.CurrentTick = 777
	f.wrecks = []serverapi.Wreck{
		{ID: "own", VictimID: "c1", Type: "creature", POIID: "pollux_outer_belt"},
		{
			ID: "ship1", Type: "ship", ShipClass: "gauntlet", POIID: "pollux_outer_belt", SalvageValue: 900,
			InsurancePolicyID: "pol-1", Modules: []serverapi.LootedModule{{ID: "m1", TypeID: "laser"}},
		},
		{ID: "other", VictimID: "c9", Type: "creature", POIID: "pollux_outer_belt"},
	}
	kb := huntSightKBFixture(t)
	var log strings.Builder
	deps := huntNeedDeps(f, kb, &log)
	huntLootCarcass(context.Background(), deps, &log, serverapi.NearbyCreature{CreatureID: "c1"}, 3, nil)

	for _, id := range []string{"own", "ship1", "other"} {
		sightingByID(t, kb, id)
	}
	ship := sightingByID(t, kb, "ship1")
	if ship.InsurancePolicyID != "pol-1" || ship.SalvageValue != 900 || !strings.Contains(ship.ModulesJSON, "laser") {
		t.Errorf("ship sighting lost its detail: %+v", ship)
	}
	if ship.SeenTick != 777 {
		t.Errorf("SeenTick = %d, want 777", ship.SeenTick)
	}
}

func TestHuntRecordsOwnCarcassRemainder(t *testing.T) {
	t.Parallel()
	f := newHuntNeedFake(t, "gauntlet", huntFakeOpts{cargoCapacity: 4})
	// The need fake gives every carcass 3 hide_scrap then 4 caustic_sac; a
	// 4-unit hold takes the 3 scraps and 1 sac, leaving 3 sacs on the wreck.
	f.wrecks = []serverapi.Wreck{{ID: "own", VictimID: "c1", Type: "creature"}}
	kb := huntSightKBFixture(t)
	var log strings.Builder
	deps := huntNeedDeps(f, kb, &log)
	huntLootCarcass(context.Background(), deps, &log, serverapi.NearbyCreature{CreatureID: "c1"}, 3, nil)

	row := sightingByID(t, kb, "own")
	var cargo []serverapi.CargoItem
	if err := json.Unmarshal([]byte(row.CargoJSON), &cargo); err != nil {
		t.Fatalf("cargo json %q: %v\n%s", row.CargoJSON, err, log.String())
	}
	if len(cargo) != 1 || cargo[0].ItemID != "caustic_sac" || cargo[0].Quantity != 3 {
		t.Errorf("cargo = %+v, want 3 caustic_sac (hide_scrap fully looted)\n%s", cargo, log.String())
	}
}

func TestHuntRecordsWhenOwnCarcassMissing(t *testing.T) {
	t.Parallel()
	f := newHuntNeedFake(t, "gauntlet", huntFakeOpts{cargoCapacity: 10})
	f.wrecks = []serverapi.Wreck{{ID: "ship1", Type: "ship", ShipClass: "gauntlet", POIID: "pollux_outer_belt"}}
	kb := huntSightKBFixture(t)
	var log strings.Builder
	deps := huntNeedDeps(f, kb, &log)
	if huntLootCarcass(context.Background(), deps, &log, serverapi.NearbyCreature{CreatureID: "nomatch"}, 3, nil) {
		t.Fatal("carcass should not be found")
	}
	sightingByID(t, kb, "ship1")
}

func openHas(t *testing.T, kb *huntSightKB, id string) bool {
	t.Helper()
	rows, err := kb.OpenWreckSightings(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.WreckID == id {
			return true
		}
	}
	return false
}

func TestHuntFullyLootedCarcassNotOpen(t *testing.T) {
	t.Parallel()
	f := newHuntNeedFake(t, "gauntlet", huntFakeOpts{cargoCapacity: 50})
	f.wrecks = []serverapi.Wreck{
		{ID: "own", VictimID: "c1", Type: "creature"},
		{ID: "ship1", Type: "ship", ShipClass: "gauntlet"},
	}
	kb := huntSightKBFixture(t)
	var log strings.Builder
	huntLootCarcass(context.Background(), huntNeedDeps(f, kb, &log), &log, serverapi.NearbyCreature{CreatureID: "c1"}, 3, nil)
	if openHas(t, kb, "own") {
		t.Errorf("fully looted carcass is still open\n%s", log.String())
	}
	if !openHas(t, kb, "ship1") {
		t.Error("ship wreck must stay open")
	}
}

// A carcass the hold cannot empty is left for a tow: the server has no
// salvage_wreck command.
func TestHuntUnlootedCarcassIsLeftOpen(t *testing.T) {
	t.Parallel()
	f := newHuntNeedFake(t, "gauntlet", huntFakeOpts{cargoCapacity: 5})
	f.state.Ship.CargoUsed = f.state.Ship.CargoCapacity
	f.wrecks = []serverapi.Wreck{{ID: "own", VictimID: "c1", Type: "creature", SalvageValue: 50}}
	kb := huntSightKBFixture(t)
	var log strings.Builder
	huntLootCarcass(context.Background(), huntNeedDeps(f, kb, &log), &log, serverapi.NearbyCreature{CreatureID: "c1"}, 3, nil)
	if len(f.salvageCalls) != 0 {
		t.Fatalf("hunter called salvage_wreck: %v\n%s", f.salvageCalls, log.String())
	}
	if !openHas(t, kb, "own") {
		t.Error("a carcass left with cargo must stay open")
	}
}
