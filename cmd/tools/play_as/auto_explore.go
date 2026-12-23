package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"strconv"
	"strings"
	"time"

	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/knowledge"
)

const (
	autoExploreDefaultMaxHops = 10
	// Fuel threshold (percentage) under which we attempt to refuel from
	// cargo fuel_cells between system hops while NOT docked at a station.
	autoExploreLowFuelPct = 30.0

	// autoExploreMaxRepeats bounds how often the walk may stand in one system
	// planning toward one target before it is declared stuck (see walkGuard).
	// A correction learned along the way can legitimately send the route back
	// through the same system for the same target, so a repeat or two is
	// allowed; a fourth is a cycle.
	autoExploreMaxRepeats = 3
)

// autoExplore drives a tour across multiple systems, running a full explore
// in each before jumping to the next. Selection favors unvisited neighbors,
// preferring those farther from the starting system's position (so the
// tour drifts "outward" from the agent's home base when invoked from home).
//
// Flags:
//
//	--max-hops=N    maximum number of systems to visit (default 10)
//
// Stops when:
//   - --max-hops reached,
//   - no connections remain (all visited / isolated system),
//   - a jump fails,
//   - fuel is exhausted with no cargo fuel_cells to burn.
func autoExplore(client game.GameClient, ctx context.Context, parts []string, format outputFormat) error {
	maxHops := autoExploreDefaultMaxHops
	stopOnUnscanned := true
	if len(parts) > 1 {
		flags, err := parseFlagArgs(parts[1:], "max_hops", "max-hops", "no-stop-unscanned", "no_stop_unscanned")
		if err != nil {
			return err
		}
		for _, k := range []string{"no-stop-unscanned", "no_stop_unscanned"} {
			if v, ok := flags[k]; ok {
				if s, ok := v.(string); !ok || s != "false" {
					stopOnUnscanned = false
				}
			}
		}
		if v, ok := flags["max_hops"]; ok {
			if n, ok := v.(int); ok && n > 0 {
				maxHops = n
			}
		}
		if v, ok := flags["max-hops"]; ok {
			if n, ok := v.(int); ok && n > 0 {
				maxHops = n
			}
		}
		// Also accept a bare numeric positional arg for ergonomics:
		//   auto_explore 5
		if len(parts) == 2 && !strings.HasPrefix(parts[1], "--") {
			if n, err := strconv.Atoi(parts[1]); err == nil && n > 0 {
				maxHops = n
			}
		}
	}

	// Refresh state so we have current system + position info.
	if err := client.GetSystem(ctx); err != nil {
		return fmt.Errorf("get_system failed: %w", err)
	}
	time.Sleep(game.SleepQuick)

	state := client.GetState()
	if state == nil || state.System.ID == "" {
		return fmt.Errorf("no system data available")
	}

	anchorSystemID := state.System.ID
	anchorPos, anchorHasPos := systemPosition(ctx, anchorSystemID)

	if format == formatStyled {
		fmt.Printf("\n🚀 Auto-explore starting from %s", state.System.Name)
		if anchorHasPos {
			fmt.Printf(" @ (%.1f, %.1f)", anchorPos.X, anchorPos.Y)
		}
		fmt.Printf("\n   Max hops: %d\n", maxHops)
		// Coverage, not position, is what the walk is steering by now, so
		// report that instead of the anchor's coordinates.
		if ever, fresh, eligible, total, ok := surveyCoverage(ctx); ok {
			fmt.Printf("   Coverage: %d of %d ever surveyed (%.0f%%), %d still fresh\n",
				ever, total, 100*float64(ever)/float64(total), fresh)
			fmt.Printf("   To visit: %d eligible (never surveyed, or older than %s)\n",
				eligible, (time.Duration(game.FreshnessSystem) * time.Second))
		}
		fmt.Println()
	}

	visited := map[string]bool{anchorSystemID: true}
	systemsExplored := 0
	currentSystemName := state.System.Name
	mem := newFrontierMemory()
	// guard detects a walk that is going nowhere. The frontier memory
	// should prevent it, but a phantom edge deeper in the stored graph — in a
	// system this run never stands in, so never corrects — can still form a
	// longer cycle. Burning 200 hops on one is worse than stopping and saying
	// so.
	guard := newWalkGuard()

	// Collect raw responses for non-styled formats
	var allResponses []json.RawMessage

	for hop := 0; hop < maxHops; hop++ {
		// Let anything blocked on the command mutex run before this hop. A
		// 500-hop tour is a session, not a command, and the REPL holds execMu
		// around the whole call -- so without this the scheduler goroutine
		// stays frozen inside fire() for hours, losing boundaries outright
		// (dropped ticks) and then double-firing when the lock finally frees.
		// Between systems is the safe point: nothing is mid-transaction here,
		// unlike between the POIs of one system.
		yieldExec()

		if format == formatStyled {
			fmt.Printf("━━━ Hop %d/%d: exploring %s ━━━\n", hop+1, maxHops, currentSystemName)
		}

		// A death is not a recoverable error. The ship is gone, the pilot is
		// somewhere else entirely, and the tour's premise no longer holds —
		// continuing is how explorer-8 kept "exploring Fuyue" after it was
		// destroyed there and respawned at war_citadel.
		if st := client.GetState(); st != nil && st.Died {
			if format == formatStyled {
				fmt.Printf("\n💀 Stopping: destroyed. ")
				if w := st.LastWreck; w.SystemID != "" {
					fmt.Printf("Wreck at %s in %s", firstNonEmpty(w.POIName, w.POIID),
						firstNonEmpty(w.SystemName, w.SystemID))
					if w.RespawnBase != "" {
						fmt.Printf("; respawned at %s", w.RespawnBase)
					}
					fmt.Println(".")
				} else {
					fmt.Println()
				}
				fmt.Printf("   %d system(s) toured. Recover the cargo before re-running.\n", systemsExplored)
			}

			return nil
		}

		if err := exploreSystem(client, ctx, true, stopOnUnscanned, format); err != nil {
			var halt *unscannedHalt
			if errors.As(err, &halt) {
				// A clean stop, not a failure: the ship is parked at the POI
				// with the unscanned creature(s) so the operator can decide
				// whether to spend the tick on a scan.
				if format == formatStyled {
					fmt.Printf("\n🛑 Stopping at %s: unscanned wildlife present — %s\n",
						halt.POIName, strings.Join(halt.Species, ", "))
					fmt.Printf("   `get_nearby` for creature ids, then `scan <creature_id>` to characterise.\n")
					fmt.Printf("   (%d system(s) toured; rerun auto_explore to continue, or --no-stop-unscanned to tour through.)\n",
						systemsExplored+1)
				}
				return nil
			}
			if isInBattle(err) {
				if format == formatStyled {
					fmt.Printf("\n⚔️  Stopping: in combat — %v\n", err)
					fmt.Printf("   auto-explore has no combat code and will not fly a losing fight.\n")
					fmt.Printf("   Use `battle` to fight or flee, then re-run. (%d system(s) toured.)\n",
						systemsExplored+1)
				}

				return nil
			}
			if format == formatStyled {
				fmt.Printf("  Explore reported: %v (continuing)\n", err)
			}
		}
		systemsExplored++

		// Opportunistic in-space refuel from cargo fuel_cells when low. A
		// stranded report means the tank cannot be topped up from cargo, so
		// STOP here: the remaining fuel is the only thing that can still carry
		// the agent to a station, and spending it on another hop is what turns
		// a warning into a tow.
		if refuelFromCargoIfLow(client, ctx, format) {
			if format == formatStyled {
				fmt.Printf("\n🛑 Stopping: out of fuel with no cargo cells — distress raised, awaiting rescue\n")
			}

			break
		}

		// Refresh state after explore; we may have landed at a POI or be in space.
		state = client.GetState()
		if state == nil {
			return fmt.Errorf("state unavailable after explore")
		}

		// Pick next system.
		next, target, reason := pickNextSystem(ctx, state, visited, mem)
		if next == "" {
			if format == formatStyled {
				fmt.Printf("\n🛑 Stopping: %s\n", reason)
			}
			break
		}
		here := state.System.ID
		if here == "" {
			here = state.CurrentSystem
		}
		if n, stuck := guard.stuck(here, target); stuck {
			if format == formatStyled {
				fmt.Printf("\n🛑 Stopping: planned %s -> %s %d times without arriving — %s.\n",
					here, target, n, reason)
				fmt.Printf("   That means the target is reachable only over a connection the\n")
				fmt.Printf("   server does not honor: a phantom edge in the stored graph.\n")
				fmt.Printf("   Survey the systems on that route to correct it, or explore from elsewhere.\n")
			}

			break
		}

		// Undock if still docked (needed for jump).
		if state.Doc {
			if format == formatStyled {
				fmt.Printf("  Undocking for jump...\n")
			}
			if err := client.Undock(ctx); err != nil {
				if format == formatStyled {
					fmt.Printf("  Undock warning: %v\n", err)
				}
			}
			time.Sleep(game.SleepTick)
			// Collect undock response
			if format != formatStyled {
				if raw := client.GetRawJSON("_last"); raw != nil {
					allResponses = append(allResponses, raw)
				}
			}
		}

		if format == formatStyled {
			fmt.Printf("\n🌌 Jumping to %s (%s)\n", next, reason)
		}
		result, err := client.Jump(ctx, next)
		if err != nil {
			if isInBattle(err) {
				if format == formatStyled {
					fmt.Printf("\n⚔️  Stopping: in combat, cannot jump — %v\n", err)
					fmt.Printf("   Use `battle` to fight or flee, then re-run.\n")
				}

				return nil
			}

			return fmt.Errorf("jump to %s failed: %w", next, err)
		}
		if result != nil && result.Canceled {
			return fmt.Errorf("jump to %s canceled mid-travel", next)
		}
		if result != nil && result.SystemName != "" {
			currentSystemName = result.SystemName
		} else {
			currentSystemName = next
		}
		// Collect jump response
		if format != formatStyled {
			if raw := client.GetRawJSON("_last"); raw != nil {
				allResponses = append(allResponses, raw)
			}
		}
		visited[next] = true
		time.Sleep(game.SleepJump)
	}

	if format == formatStyled {
		fmt.Printf("\n✅ Auto-explore complete: %d systems visited\n", systemsExplored)
	} else {
		// Print all collected raw responses
		for i, raw := range allResponses {
			if len(allResponses) > 1 {
				fmt.Printf("\n--- Auto-explore response %d ---\n", i+1)
			}
			fmt.Printf("%s\n", string(raw))
		}
	}
	return nil
}

// distressRaised records that a fuel distress signal is currently outstanding.
//
// The signal is a PUBLIC broadcast that generates rescue missions, so it fires
// once per STRAND rather than once per pass -- without this a fleet checking
// fuel every tick would flood the emergency channel. It is cleared again as
// soon as fuel is healthy, so a rescued agent that later runs dry can still
// call for help; latching it for the life of the process would silence every
// strand after the first.
var distressRaised bool

// refuelFromCargoIfLow burns fuel_cell items from cargo if current fuel is
// below autoExploreLowFuelPct, and raises a distress signal when it cannot.
// Only acts when the agent is NOT docked (at stations, explore() already
// refueled via refuelAtStations).
//
// It reports whether the agent is STRANDED, so the caller stops instead of
// spending what is left of the tank. That is not a nicety: craftsman-1 printed
// "Fuel low (5%) but no fuel_cell in cargo — continuing" with three jumps of
// fuel still aboard, kept exploring, and ended on 8 fuel at
// groombridge_1618 -- a system with no station, five jumps from the nearest
// refuel and ten from the nearest tanker. Continuing is what converted a
// warning into a recovery operation.
//
// A GSA tow costs ~500 credits and arrives in ~15 minutes, against ~4 hours
// for a tanker round trip, so the signal is the cheap first move and
// DistressSignal has been on the GameClient interface all along with no fleet
// caller. See reference_gsa_tow_beats_the_tanker_fleet.
func refuelFromCargoIfLow(client game.GameClient, ctx context.Context, format outputFormat) (stranded bool) {
	state := client.GetState()
	if state == nil || state.MaxFuel == 0 || state.Doc {
		return false
	}
	fuelPct := (state.Fuel / state.MaxFuel) * 100
	if fuelPct >= autoExploreLowFuelPct {
		// Fuel is healthy, so any earlier strand is over and a future one
		// deserves its own signal.
		distressRaised = false

		return false
	}

	// Look for any fuel_cell variant in cargo.
	var found bool
	for _, item := range state.Ship.Cargo {
		if strings.Contains(strings.ToLower(item.ItemID), "fuel_cell") && item.Quantity >= 1 {
			found = true
			break
		}
	}
	if !found {
		raiseFuelDistress(client, ctx, state, fuelPct, format)

		return true
	}

	if format == formatStyled {
		fmt.Printf("  Fuel low (%.0f%%) — burning cargo fuel_cell via refuel command\n", fuelPct)
	}
	if err := client.Refuel(ctx); err != nil {
		if !isTankFullError(err) {
			if format == formatStyled {
				fmt.Printf("  Refuel warning: %v\n", err)
			}
		}

		// A cell was aboard but burning it failed, so the tank is still low.
		// Not stranded -- the cell is still there to retry with -- but say so
		// rather than reporting success.
		return false
	}
	time.Sleep(game.SleepQuick)
	_ = client.GetStatus(ctx)
	time.Sleep(game.SleepQuick)
	if state = client.GetState(); state != nil && state.MaxFuel > 0 {
		if format == formatStyled {
			fmt.Printf("  Fuel now: %.0f/%.0f (%.0f%%)\n",
				state.Fuel, state.MaxFuel, (state.Fuel/state.MaxFuel)*100)
		}
	}

	return false
}

// pickNextSystem chooses the adjacent system to jump to next.
//
// The goal of auto-explore is eventual coverage of the whole galaxy, so the
// target is the NEAREST ELIGIBLE system -- never surveyed, or surveyed longer
// ago than game.FreshnessSystem -- found by a breadth-first walk of the
// connection graph, and the return value is the first hop along the way.
//
// This replaces a picker that considered only the current system's immediate
// connections and held its visited set in memory. That produced four distinct
// failures, all of the same root:
//
//   - a server restart made it re-target the system it had just come from,
//     because the visited set died with the process;
//   - it re-surveyed systems it had finished minutes earlier, for the same
//     reason;
//   - it stopped dead with "all connections already visited" as soon as the
//     immediate neighbourhood was done, because nothing looked further;
//   - and it walled itself into pockets of the map, because a corridor it had
//     just crossed counted as visited and so could not be re-entered.
//
// The old "farthest from anchor" tiebreak is gone with it. That biased the walk
// away from gaps it had left behind, which is reasonable for a local wander and
// wrong when the objective is covering everything.
//
// Falling back to the old immediate-neighbour behaviour when the KB is
// unavailable is deliberate: an explorer with no graph should still explore.
func pickNextSystem(ctx context.Context, state *game.State, visited map[string]bool, mem *frontierMemory) (hop, target, reason string) {
	connections := state.System.Connections
	if len(connections) == 0 {
		return "", "", "no connections from current system"
	}

	adjacency, elig, err := loadFrontier(ctx, visited)
	if err != nil {
		hop, reason = pickNearestUnvisitedNeighbor(connections, visited)

		return hop, hop, reason
	}

	// The live reply is AUTHORITATIVE for the current system — not merely
	// fresher. The stored graph both misses links (a wormhole arrival) and
	// carries links the server no longer honors (an expired wormhole's
	// one-way row, which wedged auto-explore at albireo repeatedly jumping
	// at a non-neighbor). Replace, don't fold.
	from := state.System.ID
	if from == "" {
		from = state.CurrentSystem
	}
	// Remember it for the rest of the run, not just this hop. Forgetting is
	// what made the walk oscillate between horizon and first_step: see
	// frontierMemory.
	mem.learn(from, connections)
	adjacency = mem.adjacency(adjacency, from)

	hop, target, jumps, ok := nextHopToward(adjacency, from, elig)
	if !ok {
		hop, reason = pickNearestUnvisitedNeighbor(connections, visited)

		return hop, hop, reason
	}
	if target == hop {
		return hop, target, "nearest unsurveyed system"
	}

	return hop, target, fmt.Sprintf("toward %s (%d jumps)", target, jumps)
}

// pickNearestUnvisitedNeighbor is the fallback for when the connection graph
// cannot be read: any neighbour not yet seen this run, by name for determinism.
func pickNearestUnvisitedNeighbor(connections []game.ConnectionInfo, visited map[string]bool) (string, string) {
	var names []string
	byName := make(map[string]string, len(connections))
	for _, c := range connections {
		if visited[c.SystemID] {
			continue
		}
		names = append(names, c.Name)
		byName[c.Name] = c.SystemID
	}
	if len(names) == 0 {
		return "", fmt.Sprintf("all %d connections already visited and no graph to widen into", len(connections))
	}
	slices.Sort(names)

	return byName[names[0]], "unvisited neighbor (no graph)"
}

// systemPosition returns the position of a system from the knowledge base,
// if available. Returns (zero, false) when the KB is not loaded or the
// system isn't known.
func systemPosition(ctx context.Context, systemID string) (game.Position, bool) {
	if globalKB == nil || systemID == "" {
		return game.Position{}, false
	}
	sys, err := globalKB.GetSystem(ctx, systemID)
	if err != nil || sys == nil {
		return game.Position{}, false
	}
	// Treat all-zero positions as unknown so tie-breaking falls back cleanly.
	if sys.Position.X == 0 && sys.Position.Y == 0 {
		return game.Position{}, false
	}
	return sys.Position, true
}

// surveyCoverage reports how much of the known galaxy has been surveyed, for
// the opening line of an auto-explore run. Best-effort: a KB that cannot answer
// produces no line rather than an error.
func surveyCoverage(ctx context.Context) (ever, fresh, eligible, total int, ok bool) {
	if globalKB == nil {
		return 0, 0, 0, 0, false
	}
	systems, err := globalKB.GetSystems(ctx)
	if err != nil || len(systems) == 0 {
		return 0, 0, 0, 0, false
	}
	seen, err := knowledge.SystemsLastSurveyed(ctx, globalKB)
	if err != nil {
		return 0, 0, 0, 0, false
	}
	ever, fresh, eligible = coverageCounts(len(systems), seen, time.Now().UTC())

	return ever, fresh, eligible, len(systems), true
}

// coverageCounts splits "surveyed" into the two different questions the banner
// used to conflate.
//
// ever is how many systems have ANY survey on record; fresh is how many were
// surveyed inside game.FreshnessSystem. eligible — total minus fresh — is the
// one that matters, because it is what systemEligible.eligible actually
// targets: a system surveyed a fortnight ago is as much a destination as one
// never visited.
//
// Reporting only `ever` read as near-done when it was not. On 2026-09-14 the
// banner said "406 of 505 surveyed (80%)" while 425 of those 505 were eligible
// to visit — an operator would reasonably read 99 systems left, not 425.
func coverageCounts(total int, surveyed map[string]time.Time, now time.Time) (ever, fresh, eligible int) {
	ever = len(surveyed)
	cutoff := time.Duration(game.FreshnessSystem) * time.Second
	for _, at := range surveyed {
		if now.Sub(at) < cutoff {
			fresh++
		}
	}
	eligible = total - fresh
	if eligible < 0 {
		eligible = 0
	}

	return ever, fresh, eligible
}

// firstNonEmpty returns the first non-empty string, for preferring a display
// name over an id without repeating the check at every call site.
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}

	return ""
}

// isInBattle reports whether an error is the server refusing an action because
// the ship is in combat.
//
// The tour must stop on this rather than retry. auto-explore has no combat
// code, and fight-or-flee is not a judgement a survey walk can make — but
// "(continuing)" turns every refusal into another doomed attempt. explorer-8
// was killed at Fuyue on 2026-09-14 doing exactly that: travel refused, POI
// travel refused, jump to taygeta refused, then destroyed.
func isInBattle(err error) bool {
	if err == nil {
		return false
	}

	return strings.Contains(err.Error(), "in_battle") ||
		strings.Contains(err.Error(), "while in combat")
}

// raiseFuelDistress broadcasts a one-time fuel distress signal.
//
// It does NOT gate on credits. A tow has to be paid for, but the broadcast is
// free and reaches every player within five jumps on the emergency channel, so
// a broke agent still gains from shouting -- and the historical strandees were
// precisely the broke ones (six for six, ~1.5k credits between them). Credits
// are printed so the operator can see whether a tow is affordable without a
// second command.
func raiseFuelDistress(client game.GameClient, ctx context.Context, state *game.State,
	fuelPct float64, format outputFormat,
) {
	if distressRaised {
		if format == formatStyled {
			fmt.Printf("  Fuel low (%.0f%%), no fuel_cell in cargo — distress already raised, holding\n", fuelPct)
		}

		return
	}

	if format == formatStyled {
		fmt.Printf("  Fuel low (%.0f%%: %.0f/%.0f) and no fuel_cell in cargo — raising distress and stopping\n",
			fuelPct, state.Fuel, state.MaxFuel)
	}

	if err := client.DistressSignal(ctx, "fuel"); err != nil {
		if format == formatStyled {
			fmt.Printf("  Distress signal failed: %v\n", err)
		}

		return
	}
	distressRaised = true

	if format == formatStyled {
		fmt.Printf("  Distress signal raised (fuel). A GSA tow is ~500 credits; this agent holds %.0f.\n",
			state.Credits)
	}
}
