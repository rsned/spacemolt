package worker

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"reflect"
	"sync"
	"time"

	"github.com/rsned/spacemolt/pkg/knowledge"
	"github.com/rsned/spacemolt/pkg/navigation"
)

// Hunter routes stay in empire-policed space (spec: "Grounds and routes:
// empire-policed space only"). The galaxy graphs and the Autopilot avoid set
// below are what every hunter leg is planned and flown on.

// huntPolicedGraph is the jump graph a hunter may fly: a jump a->b is kept
// only when a is policed (or is src, the system the ship is leaving) and b is
// policed. With homeWaiver, b may also be huntHomeSystem -- the final hop INTO
// cloverfield, never through it (its own jumps out are dropped unless it is
// src). Unknown systems count as unpoliced. A system in barred (recent
// repeaters, huntRepeaterSystems) is never a hop, but src may be one: a ship
// there must be able to leave.
func huntPolicedGraph(conns []knowledge.Connection, systems []knowledge.System, src string, homeWaiver bool, floor int, barred map[string]string) navigation.JumpGraph {
	policed := make(map[string]bool, len(systems))
	for _, s := range systems {
		if s.PoliceLevel >= floor {
			policed[s.ID] = true
		}
	}
	full := navigation.JumpGraphFromConnections(conns)
	out := make(navigation.JumpGraph, len(full))
	for a, nbs := range full {
		if a != src && !policed[a] {
			continue
		}
		for _, b := range nbs {
			if _, bad := barred[b]; bad {
				continue
			}
			if policed[b] || (homeWaiver && b == huntHomeSystem) {
				out[a] = append(out[a], b)
			}
		}
	}
	return out
}

// huntAutopilot is the AutopilotDeps for a hunter leg: every Lawless system
// (police_level below huntPolicedMinLevel, unknown level included) goes on
// the route's avoid set, so find_route's plan through one is replaced by a
// policed KB detour or refused. home is the operator's home-hunting waiver:
// cloverfield itself is left off the set (the hop into it and hunting in it),
// for legs whose destination is home or the home grounds only.
func huntAutopilot(ctx context.Context, deps HuntDeps, out io.Writer, home bool) (AutopilotDeps, error) {
	ap := AutopilotDeps{Client: deps.Client, Out: out, KB: deps.KB, FuelPriceAt: deps.FuelPriceAt, PassDearPumps: true, AvoidSystemsPath: huntAvoidPath()}
	if deps.KB == nil {
		return ap, fmt.Errorf("no knowledge base to check the route's policing")
	}
	systems, err := deps.KB.GetSystems(ctx)
	if err != nil {
		return ap, fmt.Errorf("systems for the policed-route check: %w", err)
	}
	ap.ExtraAvoid = make(map[string]string)
	for _, s := range systems {
		if s.ID == "" || s.PoliceLevel >= huntPoliceFloor(deps) || (home && huntHomeLawlessWaiver(s.ID)) {
			continue
		}
		ap.ExtraAvoid[s.ID] = "Lawless: hunters fly empire-policed routes only"
	}
	for id, why := range huntRepeaterSystems(ctx, deps.KB) {
		ap.ExtraAvoid[id] = "repeaters: " + why
	}
	return ap, nil
}

// huntAvoidSystemsPath is the hunters' own avoid list, in the same format as
// DefaultAvoidSystemsPath and re-read on every check. Hunters fly armed and
// flee ambushes, so they skip the fleet-wide list's leviathan systems, which
// were added for haulers and miners (operator 2026-12-23). A var so tests can
// point it at a temp file.
var huntAvoidSystemsPath = "data/overmind/hunt-avoid-systems.json"

// huntAvoidPath is the avoid list hunter legs fly by: huntAvoidSystemsPath,
// or the fleet-wide DefaultAvoidSystemsPath when that file is missing, so a
// lost hunter list never opens every system.
func huntAvoidPath() string {
	if _, err := os.Stat(huntAvoidSystemsPath); err == nil {
		return huntAvoidSystemsPath
	}
	return DefaultAvoidSystemsPath
}

// huntBarredSystems is every system a hunter leg refuses to hop into: the
// recent repeater systems (huntRepeaterSystems) plus the hunter avoid list
// (huntAvoidPath). Ground ranking counts hops on a graph without them, so a
// ground's jump count is the route Autopilot will really fly; before
// 2026-12-23 the avoid list was left out and pirate-13 took a "17 jump"
// ground that flew 36 around HR 8832 and Taygeta.
func huntBarredSystems(ctx context.Context, kb knowledge.Base) map[string]string {
	rep := huntRepeaterSystems(ctx, kb)
	avoid := loadAvoidSystems(huntAvoidPath())
	if len(avoid) == 0 {
		return rep
	}
	out := make(map[string]string, len(rep)+len(avoid))
	maps.Copy(out, avoid)
	for id, why := range rep {
		out[id] = "repeaters: " + why
	}
	return out
}

// huntRepeaterWindow is how far back a repeater sighting keeps a system off
// hunter routes. Repeaters hold their systems for days; on 2026-12-18
// pirate-10 was destroyed by seven Repeater Panes on arriving at Ticker, with
// panes also seen that day along its route at Mile Mark and Half Life.
const huntRepeaterWindow = 7 * 24 * time.Hour

// huntRepeaterTTL is how long one read of the repeater systems is reused.
const huntRepeaterTTL = 5 * time.Minute

// huntRepeaterCache holds the last huntRepeaterSystems read per KB.
var huntRepeaterCache repeaterCache

type repeaterCache struct {
	mu      sync.Mutex
	kb      knowledge.Base
	at      time.Time
	systems map[string]string
}

func (c *repeaterCache) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.kb, c.at, c.systems = nil, time.Time{}, nil
}

// huntRepeaterSystems maps each system with a repeater sighting within
// huntRepeaterWindow to a description of what was seen. nil when the KB
// cannot say (no KB, or one without hostile sightings): routing then goes on
// as before rather than stopping.
func huntRepeaterSystems(ctx context.Context, kb knowledge.Base) map[string]string {
	rr, ok := kb.(knowledge.RepeaterReader)
	if kb == nil || !ok {
		return nil
	}
	huntRepeaterCache.mu.Lock()
	defer huntRepeaterCache.mu.Unlock()
	now := time.Now()
	// Only a comparable KB (the live *SQLiteKB) is cached; comparing two
	// interfaces holding an uncomparable type panics.
	cacheable := reflect.TypeOf(kb).Comparable()
	if cacheable && huntRepeaterCache.kb == kb && now.Sub(huntRepeaterCache.at) < huntRepeaterTTL {
		return huntRepeaterCache.systems
	}
	systems, err := rr.RepeaterSystemsSince(ctx, now.Add(-huntRepeaterWindow))
	if err != nil {
		if cacheable && huntRepeaterCache.kb == kb {
			return huntRepeaterCache.systems
		}
		return nil
	}
	if cacheable {
		huntRepeaterCache.kb, huntRepeaterCache.at, huntRepeaterCache.systems = kb, now, systems
	}
	return systems
}

// huntFlyPoliced autopilots a hunter leg to systemID/poiID on a policed route
// (huntAutopilot).
func huntFlyPoliced(ctx context.Context, deps HuntDeps, out io.Writer, home bool, systemID, poiID string) error {
	ap, err := huntAutopilot(ctx, deps, out, home)
	if err != nil {
		return err
	}
	if err := huntFuelGate(ctx, deps, out, ap, systemID, poiID); err != nil {
		return err
	}
	return Autopilot(ctx, ap, systemID, poiID)
}
