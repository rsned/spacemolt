package worker

import (
	"time"

	"github.com/rsned/spacemolt/pkg/knowledge"
	"github.com/rsned/spacemolt/pkg/navigation"
)

const (
	// towHomeDetourJumps is how many extra jumps the home salvage yard may
	// cost over the nearest yard before the nearest wins.
	towHomeDetourJumps = 4
	// towFreshCarcassAge is how long a just-seen carcass is left to its killer.
	towFreshCarcassAge = 5 * time.Minute
)

// towTarget is a wreck chosen for towing and its jump distance.
type towTarget struct {
	Sighting knowledge.WreckSighting
	Jumps    int
}

// pickTowTarget returns the best open ship wreck worth towing: one the ship
// can tow (tier), can reach, and that will not expire before arrival. Score is
// salvage value per jump; ties go to fewer jumps, then the lower wreck id.
func pickTowTarget(sightings []knowledge.WreckSighting, ownTier int, tierOf, jumps map[string]int, nowTick, ticksPerJump int64) (towTarget, bool) {
	var best towTarget
	found := false
	for _, s := range sightings {
		if s.Type == huntWreckTypeCreature || s.Status != "open" || s.TowedBy != "" {
			continue
		}
		tier, ok := tierOf[s.ShipClass]
		if !ok || tier > ownTier {
			continue
		}
		j, ok := jumps[s.SystemID]
		if !ok || j >= navigation.RouteInf {
			continue
		}
		if s.ExpireTick != 0 && s.ExpireTick <= nowTick+int64(j+2)*ticksPerJump {
			continue
		}
		cand := towTarget{Sighting: s, Jumps: j}
		if !found || towBetter(cand, best) {
			best, found = cand, true
		}
	}
	return best, found
}

// towBetter reports whether a outranks b.
func towBetter(a, b towTarget) bool {
	// a.value/(a.j+1) vs b.value/(b.j+1), cross-multiplied to stay exact.
	l := int64(a.Sighting.SalvageValue) * int64(b.Jumps+1)
	r := int64(b.Sighting.SalvageValue) * int64(a.Jumps+1)
	if l != r {
		return l > r
	}
	if a.Jumps != b.Jumps {
		return a.Jumps < b.Jumps
	}
	return a.Sighting.WreckID < b.Sighting.WreckID
}

// pickSalvageYard returns the nearest reachable yard, except that the yard
// whose base is homeBaseID wins unless the nearest is more than
// towHomeDetourJumps jumps closer.
func pickSalvageYard(yards []knowledge.SalvageYard, jumps map[string]int, homeBaseID string) (knowledge.SalvageYard, bool) {
	var nearest, home knowledge.SalvageYard
	nearJ, homeJ := 0, 0
	haveNear, haveHome := false, false
	for _, y := range yards {
		j, ok := jumps[y.SystemID]
		if !ok || j >= navigation.RouteInf {
			continue
		}
		if !haveNear || j < nearJ {
			nearest, nearJ, haveNear = y, j, true
		}
		if y.BaseID == homeBaseID && (!haveHome || j < homeJ) {
			home, homeJ, haveHome = y, j, true
		}
	}
	if !haveNear {
		return knowledge.SalvageYard{}, false
	}
	if haveHome && homeJ-nearJ <= towHomeDetourJumps {
		return home, true
	}
	return nearest, true
}

// towCarcassFree reports whether a wreck is free to tow. Any wreck seen within
// towFreshCarcassAge is held back so its killer can loot it first; the killer
// is a game username the worker cannot map to its own agents.
func towCarcassFree(s knowledge.WreckSighting, now time.Time) bool {
	if s.SeenAt.IsZero() {
		return true
	}
	return now.Sub(s.SeenAt) >= towFreshCarcassAge
}
