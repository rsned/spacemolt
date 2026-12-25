package worker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/assets"
	"github.com/rsned/spacemolt/pkg/knowledge"
)

// huntFuelFixture makes haven_station (in test_system) an empire pump and
// puts a hunter docked there with the given tank. The belt at pollux is one
// jump out and one jump from that pump, so with the 2-jump reserve and the
// default 8 a jump a leg to it wants 32 fuel.
func huntFuelFixture(t *testing.T, fuel, maxFuel float64) (*huntNeedFake, HuntDeps, *strings.Builder) {
	t.Helper()
	kb := huntNeedKBFixture(t)
	if err := kb.RememberBase(context.Background(), knowledge.SpaceBase{
		ID: "haven_station", POIID: "haven_station", PublicAccess: true, Empire: "solarian",
		Services: map[string]bool{"refuel": true},
	}); err != nil {
		t.Fatal(err)
	}
	f := newHuntNeedFake(t, "gauntlet", huntFakeOpts{})
	f.state.Fuel, f.state.MaxFuel, f.state.Doc = fuel, maxFuel, true
	log := &strings.Builder{}
	return f, huntNeedDeps(f, kb, log), log
}

func huntFuelGateTo(deps HuntDeps, system, poi string) error {
	return huntFuelGate(context.Background(), deps, io.Discard, AutopilotDeps{Client: deps.Client, Out: io.Discard, KB: deps.KB}, system, poi)
}

func TestHuntFuelGateRefusesAGroundBeyondTheTank(t *testing.T) {
	f, deps, _ := huntFuelFixture(t, 20, 20)
	err := huntFuelGateTo(deps, "pollux", "pollux_outer_belt")
	if !errors.Is(err, errHuntOutOfFuelRange) {
		t.Fatalf("a 20-fuel tank cannot make a 32-fuel round trip; got %v", err)
	}
	if called(f.huntFake, "refuel") {
		t.Errorf("refuelling cannot help a tank that is too small; calls %v", f.calls)
	}
}

func TestHuntFuelGateFillsUpBeforeAShortLeg(t *testing.T) {
	f, deps, _ := huntFuelFixture(t, 10, 100)
	_ = huntFuelGateTo(deps, "pollux", "pollux_outer_belt")
	if !called(f.huntFake, "refuel") {
		t.Fatalf("docked and short of the round trip: want a refuel first; calls %v", f.calls)
	}
}

func TestHuntFuelGatePassesAFullTankAndALegToAPump(t *testing.T) {
	_, deps0, _ := huntFuelFixture(t, 100, 100)
	if err := huntFuelGateTo(deps0, "pollux", "pollux_outer_belt"); err != nil {
		t.Fatalf("a full tank covers the trip: %v", err)
	}
	f, deps, _ := huntFuelFixture(t, 1, 100)
	if err := huntFuelGateTo(deps, "test_system", "haven_station"); err != nil {
		t.Fatalf("a leg to a pump is the autopilot's business: %v", err)
	}
	if called(f.huntFake, "refuel") {
		t.Errorf("no refuel expected; calls %v", f.calls)
	}
}

// A hive or a mobile base lists refuel in the KB but belongs to no empire.
func TestHuntFuelStationWantsAnEmpire(t *testing.T) {
	_, deps, _ := huntFuelFixture(t, 100, 100)
	ctx := context.Background()
	if !huntFuelStation(ctx, deps.KB, "haven_station") {
		t.Fatal("an empire station with refuel is a pump")
	}
	if err := deps.KB.RememberBase(ctx, knowledge.SpaceBase{
		ID: "irlc_civitas", POIID: "irlc_civitas", PublicAccess: true,
		Services: map[string]bool{"refuel": true},
	}); err != nil {
		t.Fatal(err)
	}
	if huntFuelStation(ctx, deps.KB, "irlc_civitas") {
		t.Fatal("a base with no empire is not a pump, whatever the KB lists")
	}
}

func TestHuntStrandedAtDockStaysPut(t *testing.T) {
	f, deps, log := huntFuelFixture(t, 3, 100)
	f.refuelErr = errors.New("no_fuel_source")
	huntStrandedTried = time.Time{}
	if !huntStrandedAtDock(context.Background(), deps, log, "pirate-x") {
		t.Fatal("docked on 3 fuel with no refuel to be had is stranded")
	}
	if !strings.Contains(log.String(), "STRANDED") {
		t.Errorf("want the stranded line, got %q", log.String())
	}
	n := len(f.calls)
	if !huntStrandedAtDock(context.Background(), deps, log, "pirate-x") || len(f.calls) != n {
		t.Errorf("a second pass stays stranded without another refuel attempt; calls %v", f.calls[n:])
	}
	huntStrandedTried = time.Time{}
	_, deps, log = huntFuelFixture(t, 60, 100)
	if huntStrandedAtDock(context.Background(), deps, log, "pirate-x") {
		t.Fatal("60 fuel is not stranded")
	}
}

func TestHuntLegRefusedNamesThePOI(t *testing.T) {
	err := fmt.Errorf("transit to %s: %w", "far_belt", fmt.Errorf("%w: far_belt wants ~90 fuel", errHuntOutOfFuelRange))
	if got := huntLegRefused(err, errHuntOutOfFuelRange); got != "far_belt" {
		t.Fatalf("got %q, want far_belt", got)
	}
	if got := huntLegRefused(err, ErrRouteThroughAvoided); got != "" {
		t.Fatalf("a different refusal must not match, got %q", got)
	}
}

func TestHuntNeedPaysWantsRewardOverFuelByTheMargin(t *testing.T) {
	t.Parallel()
	// pirate-9's Nitrogen Bladder of 2026-11-25: 1,288 cr, grounds far out.
	if huntNeedPays(1288, 20*huntFuelPerJumpDefault*13) {
		t.Error("1,288 cr must not clear 20 jumps of fuel at the 11-25 price of 13")
	}
	if !huntNeedPays(8395, 20*huntFuelPerJumpDefault*13) {
		t.Error("8,395 cr clears 20 jumps of fuel")
	}
	if !huntNeedPays(150, 100) || huntNeedPays(149, 100) {
		t.Error("the floor is exactly huntNeedRewardMargin times the fuel")
	}
	if !huntNeedPays(1, 0) {
		t.Error("a need at the ground and the base costs no fuel and always pays")
	}
}

func TestHuntNeedFuelCostUsesTheStationPrice(t *testing.T) {
	_, deps, _ := huntFuelFixture(t, 100, 100)
	deps.Client.GetState().CurrentPOI = "haven_station"
	// No price source: the default unit price.
	if got, want := huntNeedFuelCost(deps, 10), 10*huntFuelPerJumpDefault*huntFuelDefaultUnitPrice; got != want {
		t.Errorf("no price source: got %d, want %d", got, want)
	}
	deps.FuelPriceAt = func(id string) (float64, bool) {
		if id == "haven_station" {
			return 2.5, true
		}
		return 0, false
	}
	if got, want := huntNeedFuelCost(deps, 10), 200; got != want {
		t.Errorf("2.5 a unit at the station: got %d, want %d", got, want)
	}
	deps.Client.GetState().CurrentPOI = "some_belt"
	if got, want := huntNeedFuelCost(deps, 10), 10*huntFuelPerJumpDefault*huntFuelDefaultUnitPrice; got != want {
		t.Errorf("no known price here: got %d, want %d", got, want)
	}
	// pirate-7's 614 cr for 11 jumps, refused at 13 a unit, pays at 3.
	deps.Client.GetState().CurrentPOI = "haven_station"
	deps.FuelPriceAt = func(string) (float64, bool) { return 3, true }
	if !huntNeedPays(614, huntNeedFuelCost(deps, 11)) {
		t.Error("614 cr clears 11 jumps of fuel at 3 a unit")
	}
}

type fakeSortieReader struct {
	calls int
	stats map[string]assets.NeedSortieStat
	err   error
}

func (f *fakeSortieReader) NeedSortieJumps(context.Context, time.Time) (map[string]assets.NeedSortieStat, error) {
	f.calls++
	return f.stats, f.err
}

// A need is priced on the longer of its one trip and the fleet's measured
// sortie length for the item. pirate-10's 2,507 cr Krypton Bladder need on
// 2026-12-24: 20 jumps priced at 19 fuel a jump and 3 cr a unit is 1,140 cr
// and passes the 1.5x margin; the measured ~40 jumps is 2,280 cr and fails.
func TestHuntNeedTripJumpsUsesTheMeasuredSortie(t *testing.T) {
	r := &fakeSortieReader{stats: map[string]assets.NeedSortieStat{
		"krypton_bladder": {Samples: 111, MeanJumps: 39.6},
		"grazer_hide":     {Samples: 3, MeanJumps: 60},
		"whale_oil":       {Samples: 147, MeanJumps: 5.5},
	}}
	now := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	deps := HuntDeps{SortieJumps: huntSortieJumpsFrom(r, func() time.Time { return now })}
	ctx := context.Background()
	if got := huntNeedTripJumps(ctx, deps, "krypton_bladder", 20); got != 40 {
		t.Errorf("krypton: %d jumps, want the measured 40", got)
	}
	if got := huntNeedTripJumps(ctx, deps, "whale_oil", 12); got != 12 {
		t.Errorf("whale_oil: %d jumps, want the longer one-trip 12", got)
	}
	if got := huntNeedTripJumps(ctx, deps, "grazer_hide", 8); got != 8 {
		t.Errorf("grazer_hide on 3 samples: %d jumps, want the one trip 8", got)
	}
	if got := huntNeedTripJumps(ctx, HuntDeps{}, "krypton_bladder", 20); got != 20 {
		t.Errorf("no measurements: %d jumps, want 20", got)
	}
	if r.calls != 1 {
		t.Errorf("ledger read %d times within the TTL, want 1", r.calls)
	}
	if huntNeedPays(2507, int(math.Ceil(float64(40*19)*3))) {
		t.Error("2,507 cr should not clear 1.5x the fuel of 40 jumps at 19/jump, 3 cr/unit")
	}
	if !huntNeedPays(2507, int(math.Ceil(float64(20*19)*3))) {
		t.Error("2,507 cr should clear the one-trip 20 jumps (the old, wrong answer)")
	}
}

// A failed ledger read keeps the last good measurements, and the cache
// refreshes after huntSortieTTL.
func TestHuntSortieJumpsFromKeepsTheLastGoodRead(t *testing.T) {
	r := &fakeSortieReader{stats: map[string]assets.NeedSortieStat{"krypton_bladder": {Samples: 10, MeanJumps: 40}}}
	now := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	f := huntSortieJumpsFrom(r, func() time.Time { return now })
	ctx := context.Background()
	if j, ok := f(ctx, "krypton_bladder"); !ok || j != 40 {
		t.Fatalf("first read: %v %v", j, ok)
	}
	r.stats, r.err = nil, errors.New("database is locked")
	now = now.Add(huntSortieTTL)
	if j, ok := f(ctx, "krypton_bladder"); !ok || j != 40 || r.calls != 2 {
		t.Fatalf("after a failed refresh: %v %v (calls %d), want the last good 40", j, ok, r.calls)
	}
}

// The leg check counts jumps on the graph hunters fly. Open map: home-x-g is
// 2 jumps out and 2 back, (2+2+2)x8 = 48 fuel, inside a 60 tank. x is on
// the hunter avoid list, so the leg really flies home-d1-d2-d3-g and back:
// (4+4+2)x8 = 80, beyond the tank, and the leg is refused before it strands
// the ship. Not parallel: it swaps huntAvoidSystemsPath.
func TestHuntFuelGateCountsTheFlownDetour(t *testing.T) {
	huntRepeaterCache.reset()
	old := huntAvoidSystemsPath
	huntAvoidSystemsPath = writeAvoidSystems(t, `{"systems":{"x":"Rainbow Leviathan"}}`)
	t.Cleanup(func() { huntAvoidSystemsPath = old })
	ctx := context.Background()
	kb := knowledge.NewMemoryKB()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	sys := func(id string, conns ...string) {
		t.Helper()
		var cs []knowledge.SystemConnection
		for _, c := range conns {
			cs = append(cs, knowledge.SystemConnection{SystemID: c})
		}
		must(kb.RememberSystem(ctx, knowledge.System{ID: id, PoliceLevel: 55, LastVisitedTick: 1, Connections: cs}))
	}
	sys("home", "x", "d1")
	sys("x", "home", "g")
	sys("d1", "home", "d2")
	sys("d2", "d1", "d3")
	sys("d3", "d2", "g")
	sys("g", "x", "d3")
	must(kb.RememberPOI(ctx, knowledge.POI{ID: "home_station", SystemID: "home", Type: "station"}))
	must(kb.RememberBase(ctx, knowledge.SpaceBase{ID: "home_station", POIID: "home_station", PublicAccess: true, Empire: "solarian", Services: map[string]bool{"refuel": true}}))
	must(kb.RememberPOI(ctx, knowledge.POI{ID: "g_belt", SystemID: "g", Type: "asteroid_belt"}))

	f := newHuntNeedFake(t, "gauntlet", huntFakeOpts{})
	f.state.Fuel, f.state.MaxFuel, f.state.Doc = 60, 60, true
	f.state.System.ID, f.state.CurrentPOI = "home", "home_station"
	deps := huntNeedDeps(f, kb, &strings.Builder{})
	need, out, back, ok := huntFuelNeed(ctx, deps, "home", "g")
	if !ok || out != 4 || back != 4 || need != 80 {
		t.Fatalf("huntFuelNeed = %d (out %d, back %d, ok %v), want 80 (4 out, 4 back)", need, out, back, ok)
	}
	if err := huntFuelGateTo(deps, "g", "g_belt"); !errors.Is(err, errHuntOutOfFuelRange) {
		t.Fatalf("a 60 tank cannot fly the 80-fuel detour; got %v", err)
	}
}
