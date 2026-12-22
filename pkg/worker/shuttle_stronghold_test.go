package worker

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/knowledge"
)

// johnny_cab was given the pirate unlock (11-15) to take the high-paying
// stronghold fares, but the shuttle dropped every stronghold destination
// regardless. Unlocked shuttles block none; locked ones block them all.
func TestShuttleBlockedStrongholds(t *testing.T) {
	systems := []knowledge.System{{ID: "voss", IsStronghold: true}, {ID: "sol"}}
	locked := &game.State{}
	unlocked := &game.State{}
	unlocked.Player.Standings = map[string]game.EmpireStanding{"pirate_voss": {Baseline: 10}}

	if got := shuttleBlockedStrongholds(locked, systems); !got["voss"] || got["sol"] {
		t.Errorf("locked: %v, want voss blocked only", got)
	}
	if got := shuttleBlockedStrongholds(unlocked, systems); len(got) != 0 {
		t.Errorf("unlocked: %v, want nothing blocked", got)
	}
	if got := shuttleBlockedStrongholds(nil, systems); !got["voss"] {
		t.Errorf("unknown standings: %v, want voss blocked", got)
	}
}

// johnnycab boarded a fare bound for The Crescent Moon in Mebsuta (on the
// operator avoid list) and then retried the undeliverable trip ~4,400 times
// (2026-12-21/22), boarding nobody else. Avoided systems are blocked like
// strongholds: never boarded for, and an aboard passenger bound there does not
// count as routable — even for a pirate-unlocked shuttle.
func TestShuttleBlockedSystemsAddsAvoided(t *testing.T) {
	path := filepath.Join(t.TempDir(), "avoid.json")
	if err := os.WriteFile(path, []byte(`{"systems":{"mebsuta":"SCRG","Ticker":"repeaters"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	systems := []knowledge.System{
		{ID: "voss", Name: "Voss", IsStronghold: true},
		{ID: "mebsuta", Name: "Mebsuta"},
		{ID: "gsc_0042", Name: "Ticker"}, // avoid list keyed by display name
		{ID: "sol", Name: "Sol"},
	}
	unlocked := &game.State{}
	unlocked.Player.Standings = map[string]game.EmpireStanding{"pirate_voss": {Baseline: 10}}

	got := shuttleBlockedSystems(unlocked, systems, path)
	if !got["mebsuta"] || !got["gsc_0042"] {
		t.Errorf("unlocked: %v, want mebsuta and gsc_0042 (Ticker) blocked", got)
	}
	if got["voss"] || got["sol"] {
		t.Errorf("unlocked: %v, want voss (stronghold, unlocked) and sol open", got)
	}
	if got := shuttleBlockedSystems(&game.State{}, systems, path); !got["voss"] || !got["mebsuta"] {
		t.Errorf("locked: %v, want strongholds and avoided both blocked", got)
	}
	if got := shuttleBlockedSystems(unlocked, systems, filepath.Join(t.TempDir(), "missing.json")); len(got) != 0 {
		t.Errorf("missing avoid file: %v, want nothing blocked", got)
	}
}
