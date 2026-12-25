package worker

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/rsned/spacemolt/pkg/game"
)

// Live 2026-12-24: miningbot_0031 came home from Nusakan with water ice and
// flew straight onto Stairway's POI while pirates were fighting there, was
// pulled into the battle on arrival, fled, and was sent back. get_system lists
// every battle in the system with its POI (v0.767.0), so the in-system hop
// checks it and holds off instead of arriving into the fight.
const systemWithBattleAtStairway = `{"action":"get_system","system":{"id":"glenhaven"},"active_battle":[{"battle_id":"b1","poi_id":"9934e3e748b6ac9ded0aa190e1ee2fcd","sides":[],"participants":[{"player_id":"10bbdee6c6fd7f63f9ff66a63f9fc235","username":"Stalwart","side_id":1,"is_npc":true}]}]}`

func TestTravelToPOIHoldsOffBattleAtDestination(t *testing.T) {
	fc := &fakeClient{
		state: &game.State{CurrentPOI: "glenhaven_ice_belt"},
		raw:   map[string][]byte{"system": []byte(systemWithBattleAtStairway)},
	}
	var out strings.Builder
	err := autopilotTravelToPOI(context.Background(), fc, &out, "9934e3e748b6ac9ded0aa190e1ee2fcd")
	if !errors.Is(err, ErrBattleAtDestination) {
		t.Fatalf("err = %v, want ErrBattleAtDestination", err)
	}
	for _, c := range fc.calls {
		if strings.HasPrefix(c, "travel:") {
			t.Errorf("issued %q into a running battle", c)
		}
	}
	if !strings.Contains(out.String(), "b1") {
		t.Errorf("log should name the battle, got %q", out.String())
	}
}

func TestTravelToPOIIgnoresBattleElsewhere(t *testing.T) {
	fc := &fakeClient{
		state: &game.State{CurrentPOI: "glenhaven_ice_belt"},
		raw:   map[string][]byte{"system": []byte(systemWithBattleAtStairway)},
	}
	if err := autopilotTravelToPOI(context.Background(), fc, io.Discard, "glenhaven_gas_cloud"); err != nil {
		t.Fatalf("a battle at another POI must not block travel: %v", err)
	}
	var traveled bool
	for _, c := range fc.calls {
		traveled = traveled || c == "travel:glenhaven_gas_cloud"
	}
	if !traveled {
		t.Fatalf("expected travel, calls %v", fc.calls)
	}
}
