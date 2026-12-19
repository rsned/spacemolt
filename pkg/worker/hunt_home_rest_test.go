package worker

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/game"
)

// An empty home sweep rests the grounds for huntHomeRestAfterEmpty; a sweep
// with a kill ends the rest.
func TestHuntHomeGroundsRestAfterAnEmptySweep(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 6, 17, 0, 0, 0, time.UTC)
	deps := HuntDeps{AgentID: "pirate-5", AgentsDir: t.TempDir(), NowFn: func() time.Time { return now }}

	if huntHomeResting(huntLoadRoam(deps, io.Discard), now) {
		t.Fatal("no sweep yet: the grounds must not be resting")
	}
	huntNoteHomeSweep(deps, io.Discard, 0)
	now = now.Add(huntHomeRestAfterEmpty - time.Minute)
	if !huntHomeResting(huntLoadRoam(deps, io.Discard), now) {
		t.Fatal("inside the rest after an empty sweep the grounds must be resting")
	}
	now = now.Add(time.Minute)
	if huntHomeResting(huntLoadRoam(deps, io.Discard), now) {
		t.Fatal("the rest must end at huntHomeRestAfterEmpty")
	}

	huntNoteHomeSweep(deps, io.Discard, 0)
	huntNoteHomeSweep(deps, io.Discard, 2)
	if huntHomeResting(huntLoadRoam(deps, io.Discard), now) {
		t.Fatal("a sweep with kills must clear the rest")
	}
}

type refuelFake struct {
	game.GameClient
	state   *game.State
	refuels int
}

func (f *refuelFake) GetState() *game.State { return f.state }
func (f *refuelFake) Refuel(context.Context) error {
	f.refuels++
	return nil
}

func TestHuntRefuelWhenCheapOnlyAtHomeOrACheapPumpUnderTheFloor(t *testing.T) {
	t.Parallel()
	prices := map[string]float64{
		"starfall_salvage_station":        10, // Outerrim: 9 + 1 tax
		"alpha_centauri_colonial_station": 17, // Solarian: 11 + 6 tax
	}
	priceAt := func(id string) (float64, bool) { p, ok := prices[id]; return p, ok }
	cases := []struct {
		name      string
		poi       string
		docked    bool
		fuel, max float64
		want      int
	}{
		{"low at home", huntHomePOI, true, 100, 315, 1},
		{"full enough at home", huntHomePOI, true, 300, 315, 0},
		{"low at a cheap pump", "starfall_salvage_station", true, 100, 315, 1},
		{"full enough at a cheap pump", "starfall_salvage_station", true, 300, 315, 0},
		{"low at a dear pump", "alpha_centauri_colonial_station", true, 100, 315, 0},
		{"low at an unpriced station", "first_step_memorial_station", true, 100, 315, 0},
		{"low at home but undocked", huntHomePOI, false, 100, 315, 0},
		{"tank size unknown", huntHomePOI, true, 0, 0, 0},
	}
	for _, c := range cases {
		f := &refuelFake{state: &game.State{Doc: c.docked, CurrentPOI: c.poi, Fuel: c.fuel, MaxFuel: c.max}}
		huntRefuelWhenCheap(context.Background(), HuntDeps{Client: f, FuelPriceAt: priceAt}, io.Discard, "pirate-5")
		if f.refuels != c.want {
			t.Errorf("%s: %d refuel(s), want %d", c.name, f.refuels, c.want)
		}
	}
	// Without prices only home counts.
	f := &refuelFake{state: &game.State{Doc: true, CurrentPOI: "starfall_salvage_station", Fuel: 100, MaxFuel: 315}}
	huntRefuelWhenCheap(context.Background(), HuntDeps{Client: f}, io.Discard, "pirate-5")
	if f.refuels != 0 {
		t.Errorf("no price source: %d refuel(s), want 0", f.refuels)
	}
}

// A dry board holds the hunter huntDryBoardWait from its first dry read; a
// new station starts the clock again, and a found job clears it.
func TestHuntDryBoardWaitHoldsBeforeMovingOn(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	deps := HuntDeps{AgentID: "pirate-9", AgentsDir: t.TempDir(), NowFn: func() time.Time { return now }}
	wait := func(station string) bool {
		r := huntLoadRoam(deps, io.Discard)
		return huntDryBoardWaiting(deps, io.Discard, "pirate-9", &r, station)
	}
	if !wait("first_step_memorial_station") {
		t.Fatal("the first dry read must start a wait")
	}
	now = now.Add(huntDryBoardWait - time.Minute)
	if !wait("first_step_memorial_station") {
		t.Fatal("inside huntDryBoardWait the hunter must stay")
	}
	now = now.Add(time.Minute)
	if wait("first_step_memorial_station") {
		t.Fatal("at huntDryBoardWait the hunter must move on")
	}
	if !wait("starfall_salvage_station") {
		t.Fatal("a new station must start its own wait")
	}
	huntRoamFoundJob(deps, io.Discard)
	if r := huntLoadRoam(deps, io.Discard); r.DryStation != "" || r.DryUTC != "" {
		t.Fatalf("a found job must clear the dry board, got %+v", r)
	}
}

type bountyFake struct {
	game.GameClient
	state *game.State
	paid  []string
}

func (f *bountyFake) GetState() *game.State { return f.state }
func (f *bountyFake) PayBounty(_ context.Context, empire, _ string) error {
	f.paid = append(f.paid, empire)
	return nil
}

// A bounty the wallet covers is paid; one it does not cover is left.
func TestHuntPayBountiesPaysWhatTheWalletCovers(t *testing.T) {
	st := &game.State{}
	st.Player.Credits = 1000
	st.Player.Standings = map[string]game.EmpireStanding{
		"crimson":  {OutstandingBounty: 5000},
		"outerrim": {OutstandingBounty: 647},
		"solarian": {},
		"voidborn": {OutstandingBounty: 400},
	}
	c := &bountyFake{state: st}
	now := time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)
	deps := HuntDeps{Client: c, AgentID: "pirate-7", NowFn: func() time.Time { return now }}
	huntBountyTried = time.Time{}
	huntPayBounties(context.Background(), deps, io.Discard, "pirate-7")
	if len(c.paid) != 1 || c.paid[0] != "outerrim" {
		t.Fatalf("paid %v, want only outerrim (647 of 1000; voidborn's 400 no longer fits)", c.paid)
	}
	huntPayBounties(context.Background(), deps, io.Discard, "pirate-7")
	if len(c.paid) != 1 {
		t.Fatalf("a second pass inside the retry interval paid again: %v", c.paid)
	}
}
