package worker

import (
	"context"
	"testing"

	"github.com/rsned/spacemolt/pkg/game/serverapi"
	"github.com/rsned/spacemolt/pkg/huntdecide"
)

// A forced exploration picks among the quarry only: a refused creature is
// never the random target.
func TestHuntTargetExplorationStaysAmongTheQuarry(t *testing.T) {
	quarry := []serverapi.NearbyCreature{
		{CreatureID: "crt_a", Species: "belt_grazer", Role: "grazer", Hull: 20, MaxHull: 60},
		{CreatureID: "crt_b", Species: "belt_grazer", Role: "grazer", Hull: 60, MaxHull: 60},
	}
	all := append([]serverapi.NearbyCreature{
		{CreatureID: "lev_whale", Species: "cloudwhale", Role: "grazer", Hull: 3501, MaxHull: 3501},
		{CreatureID: "crt_busy", Species: "belt_grazer", Role: "grazer", Hull: 60, MaxHull: 60, InCombat: true},
	}, quarry...)
	d := huntdecide.Decision{Kind: huntdecide.KindTarget, Options: huntTargetOptions(quarry, all, huntThreat{})}

	for pick := range 2 {
		e := huntdecide.Explorer{
			Inner:   huntRules{},
			Epsilon: map[huntdecide.Kind]float64{huntdecide.KindTarget: 1},
			Float:   func() float64 { return 0 },
			Intn: func(n int) int {
				if n != len(quarry) {
					t.Fatalf("explorable options = %d, want %d", n, len(quarry))
				}
				return pick
			},
		}
		c := e.Decide(context.Background(), d)
		if c.OptionID != quarry[pick].CreatureID || c.Source != huntdecide.SourceExplore || c.RuleOptionID != "crt_a" {
			t.Errorf("pick %d: got %+v", pick, c)
		}
	}
}
