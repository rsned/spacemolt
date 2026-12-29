package worker

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/knowledge"
)

// CaptureFunc records knowledge-base state at a waypoint. Autopilot calls it
// once after each jump arrival; it is best-effort — a returned error is logged
// to the autopilot's writer and never aborts the route. nil means no capture.
type CaptureFunc func(ctx context.Context) error

// WaypointCheckFunc is an optional per-arrival decision hook (distinct from the
// capture-only CaptureFunc). Autopilot calls it after each jump arrival; returning
// stop=true makes Autopilot halt at the current system and return errAutopilotStopped
// so the caller can re-plan. A returned error is logged and treated as "do not stop"
// (best-effort — the watchdog never aborts a route on its own failure). nil means no check.
type WaypointCheckFunc func(ctx context.Context) (stop bool, err error)

// errAutopilotStopped is returned when a WaypointCheckFunc requests an early stop.
// Callers detect it with errors.Is to distinguish a deliberate re-plan from a failure.
var errAutopilotStopped = errors.New("autopilot stopped early by waypoint check")

// ErrInsufficientRouteFuel is returned when a route needs more fuel than the ship
// has after the origin top-up attempt, so autopilot refuses to depart. Callers
// should treat it as "still at the origin, nothing moved": release any claim and
// re-plan rather than retrying the same route. Exported so roles outside this
// package can distinguish it from a genuine mid-route failure.
var ErrInsufficientRouteFuel = errors.New("insufficient fuel for route")

// AutopilotRefuelThreshold: when find_route fuel estimates are unavailable, the
// pre-route station refuel triggers if current fuel is below this fraction of capacity.
const AutopilotRefuelThreshold = 0.5

// AutopilotDeferReserveJumps is the fuel headroom, expressed in jump-equivalents, that
// must remain beyond a route's jump estimate before a refuel may be DEFERRED to a
// cheaper destination. It exists because estimatedFuel covers jumps ONLY -- the
// in-system POI travel at both ends also burns fuel -- so a tank that merely clears the
// estimate can still strand on the final hop. Stranding costs a rescue, which dwarfs
// any endpoint price spread, so this is deliberately generous.
const AutopilotDeferReserveJumps = 2

// fuelTiming carries the endpoint fuel prices for a refuel-timing decision. The zero
// value is Comparable=false, which reproduces the legacy price-blind behavior exactly --
// so every caller that does not opt in is unaffected.
type fuelTiming struct {
	OriginPrice float64
	DestPrice   float64
	// Comparable is true only when BOTH endpoint prices are known. One unknown end
	// makes the comparison meaningless, and guessing is how a worker strands.
	Comparable bool
	// Reserve is the fuel headroom required beyond the route estimate before a
	// refuel may be deferred. Zero disables deferral.
	Reserve int
}

// needsRefuelForRoute reports whether to station-refuel before starting a route. It
// refuels when the route's jump estimate needs more fuel than is available, OR whenever
// the tank is below a fuel-fraction threshold. The threshold check matters because the
// jump estimate ignores in-system POI travel, which also burns fuel — a tank that
// clears the jumps can still strand on the final travel to the station. Returns false if
// capacity is unknown (maxFuel <= 0).
func needsRefuelForRoute(estimatedFuel, fuelAvailable int, fuel, maxFuel, threshold float64) bool {
	return needsRefuelForRouteAt(estimatedFuel, fuelAvailable, fuel, maxFuel, threshold, fuelTiming{})
}

// needsRefuelForRouteAt is needsRefuelForRoute with endpoint price comparison. Given an
// incomparable timing it is exactly needsRefuelForRoute.
//
// A station refuel always fills the tank to full and charges only for the gap (the
// server ignores quantity for credit refuels), so the purchase is all-or-nothing per
// visit and its cost scales with how empty the tank is. Total units burned over a
// journey is fixed by the route, so the only free variable is the price paid per unit:
// buy at the cheaper of the two stations you were going to visit anyway.
func needsRefuelForRouteAt(estimatedFuel, fuelAvailable int, fuel, maxFuel, threshold float64, ft fuelTiming) bool {
	if maxFuel <= 0 {
		return false
	}
	// Forced: the route needs more fuel than we hold. No price makes this optional.
	if estimatedFuel > 0 && estimatedFuel > fuelAvailable {
		return true
	}
	if !ft.Comparable {
		return fuel/maxFuel < threshold
	}
	// No dearer here than at the destination: buy now and fill completely, even above
	// the threshold. Since the refuel fills to full either way, a cheap stop also
	// pre-pays the next leg. Equal prices buy here too — waiting gains nothing and
	// risks the destination's price having drifted (it tracks bunker reserve level).
	if ft.OriginPrice <= ft.DestPrice {
		return fuel < maxFuel
	}
	// Dearer here than there: defer the purchase, but only with headroom to spare.
	if estimatedFuel > 0 && ft.Reserve > 0 && fuelAvailable >= estimatedFuel+ft.Reserve {
		return false
	}
	return fuel/maxFuel < threshold
}

// ensureRouteFuel station-refuels before departing when fuel is short for the route: it
// docks if needed and pays for a full tank (Refuel has no amount). Best-effort — if the
// ship is not at a dockable station the dock fails, so it logs and returns, leaving
// autopilot to fall back to burning cargo fuel cells. Returns the (possibly increased)
// available fuel for display. Shared by every mobile role via Autopilot.
func ensureRouteFuel(ctx context.Context, client game.GameClient, out io.Writer, estimatedFuel, fuelAvailable int, ft fuelTiming) int {
	state := client.GetState()
	if state == nil {
		return fuelAvailable
	}
	fuel, maxFuel := state.GetFuel()
	if !needsRefuelForRouteAt(estimatedFuel, fuelAvailable, fuel, maxFuel, AutopilotRefuelThreshold, ft) {
		// Make a deliberate deferral visible: otherwise "departed on a half tank"
		// is indistinguishable in the log from the old threshold behavior.
		if ft.Comparable && ft.OriginPrice > ft.DestPrice && fuel < maxFuel {
			fmt.Fprintf(out, "  Fuel %.0f/%.0f: deferring refuel (%.0f/unit here vs %.0f at destination)\n", //nolint:errcheck
				fuel, maxFuel, ft.OriginPrice, ft.DestPrice)
		}
		return fuelAvailable
	}
	if !state.IsDocked() {
		waitOutRestart(ctx, out, client)
		waitOutHold(ctx, out, client)
		if err := client.Dock(ctx); err != nil {
			fmt.Fprintf(out, "  Fuel low and not at a station to refuel (%v); continuing\n", err) //nolint:errcheck
			return fuelAvailable
		}
	}
	if err := client.Refuel(ctx); err != nil {
		fmt.Fprintf(out, "  Station refuel failed: %v\n", err) //nolint:errcheck
		return fuelAvailable
	}
	_ = client.GetStatus(ctx)
	if s := client.GetState(); s != nil {
		f2, m2 := s.GetFuel()
		fmt.Fprintf(out, "  Refueled at station: %.0f/%.0f\n", f2, m2) //nolint:errcheck
		return int(f2)
	}
	return fuelAvailable
}

// AutopilotDeps are the injected dependencies for Autopilot.
type AutopilotDeps struct {
	Client     game.GameClient
	Out        io.Writer   // progress lines; nil -> io.Discard
	OnWaypoint CaptureFunc // per-arrival capture; nil -> no-op
	// WaypointCheck is an optional per-arrival early-stop decision (re-route hook);
	// nil -> never stops. It runs after OnWaypoint on each jump arrival.
	WaypointCheck WaypointCheckFunc
	// FuelPriceAt opts this route into price-aware refuel timing: buy fuel at the
	// cheaper of the origin and destination stations rather than topping off blindly
	// at AutopilotRefuelThreshold. nil (the default for every role that has not opted
	// in) leaves the legacy price-blind behavior untouched.
	FuelPriceAt FuelPriceAt
	// PassDearPumps skips a refuel stop on the way when a cheaper empire pump
	// further along the route is within reach (cheaperPumpAhead). The hunt
	// fleet sets it: from 2026-12-14 to 12-16 pirate-10 paid 42,700 cr at two
	// player stations charging 25 a unit. Needs FuelPriceAt.
	PassDearPumps bool
	// KB powers the stronghold gate below. Every role should pass it: the guard
	// used to live in the CALLERS, which meant each new role started unprotected
	// and five of them still are — assist.go having none is how assist-sol lost a
	// 1,500-fuel Tanker at algol. nil disables the gate with a loud line rather
	// than silently, so a missing wire-up shows up in the worker log.
	KB knowledge.Base
	// PassageTo exempts named stronghold systems from the gate for THIS route,
	// because an active mission grants temporary docking there. an_introduction
	// — the mission that earns the pirate unlock — delivers INTO a stronghold and
	// says so plainly: "While this mission is active, pirate NPCs will leave you
	// alone and their stations will let you dock." Without this the gate refused
	// the one flight that lifts the ban, telling the agent to "complete the
	// pirate unlock" it was on its way to earn.
	//
	// Keyed by system id and/or name (strongholds are dual-named; callers should
	// register what they have). nil — every caller that has not opted in — leaves
	// the gate exactly as strict as before.
	//
	// Scope is deliberately per-destination, never a blanket unlock. That costs
	// nothing in reach: all nine strongholds are degree-1 dead ends, so one can
	// never be a transit hop, and the destination is the only stronghold a route
	// can contain.
	PassageTo map[string]bool
	// AvoidSystemsPath is the avoid list (DefaultAvoidSystemsPath when empty).
	// A route through an avoided system is replaced by a detour planned on the
	// KB map; with no detour the route is refused. Tests point it elsewhere.
	AvoidSystemsPath string
	// ExtraAvoid adds systems (id -> reason) to the avoid list for THIS route
	// only, under the same rules: a route through one is replaced by a KB
	// detour that enters none of them, and with no detour, or an avoided
	// destination, the trip is refused. The hunt fleet passes every Lawless
	// system here (empire-policed routes only). nil adds nothing.
	ExtraAvoid map[string]string
	// CustomsMapPath is the customs map (customs.DefaultMapPath when empty).
	// When the hold carries contraband, every monitored system in it joins
	// the avoid list for this route, except the route's endpoints. A missing
	// map changes nothing; clean ships never read the KB for it.
	CustomsMapPath string
	// CustomsAlertsPath records contraband runs with no customs-free route
	// (DefaultCustomsAlertsPath when empty).
	CustomsAlertsPath string
}

// fuelTimingFor resolves the endpoint fuel prices for a route into a refuel-timing
// decision input. It returns the zero (incomparable) value — i.e. exactly the legacy
// price-blind behavior — when the role has not opted in, when there is no distinct
// destination station, or when EITHER endpoint's price is unknown. Roughly half the
// galaxy's stations have never been price-captured, so "unknown" is the common case and
// must stay safe.
func (d AutopilotDeps) fuelTimingFor(destStation string, fuelPerJump int) fuelTiming {
	if d.FuelPriceAt == nil || destStation == "" || fuelPerJump <= 0 {
		return fuelTiming{}
	}
	state := d.Client.GetState()
	if state == nil || state.CurrentPOI == "" || state.CurrentPOI == destStation {
		return fuelTiming{}
	}
	originPrice, originOK := d.FuelPriceAt(state.CurrentPOI)
	destPrice, destOK := d.FuelPriceAt(destStation)
	if !originOK || !destOK {
		return fuelTiming{}
	}
	return fuelTiming{
		OriginPrice: originPrice,
		DestPrice:   destPrice,
		Comparable:  true,
		Reserve:     AutopilotDeferReserveJumps * fuelPerJump,
	}
}

// Autopilot executes a multi-jump route to targetSystem, then travels to
// targetPOI within the destination system when targetPOI != "". It uses
// FindRoute for the route, jumps each hop (attempting fuel-cell use / refuel
// when fuel runs short), invokes OnWaypoint after each arrival, and performs
// the final in-system Travel. Returns on FindRoute failure, a jump that fails
// after fuel attempts, a jump interruption, or ctx cancellation.
func Autopilot(ctx context.Context, deps AutopilotDeps, targetSystem, targetPOI string) error {
	err := autopilotOnce(ctx, deps, targetSystem, targetPOI)
	if err == nil || ctx.Err() != nil || deps.Client == nil {
		return err
	}
	st := deps.Client.GetState()
	if st == nil || !st.RestartRecent(time.Now()) {
		return err
	}
	// A move broken by an announced server restart (live 2026-11-22: jumps
	// started into the v0.733.0 restart timed out after 5m and dropped the
	// route). Say so, wait the restart out, and resume once from wherever the
	// ship is now; a second failure is returned as before.
	out := deps.Out
	if out == nil {
		out = io.Discard
	}
	fmt.Fprintf(out, "⏸ route interrupted by server restart (%v); resuming from the ship's position\n", err) //nolint:errcheck
	waitOutRestart(ctx, out, deps.Client)
	if rerr := autopilotOnce(ctx, deps, targetSystem, targetPOI); rerr != nil {
		return fmt.Errorf("resumed after server restart: %w", rerr)
	}
	return nil
}

// autopilotOnce is one Autopilot run with no restart resume.
func autopilotOnce(ctx context.Context, deps AutopilotDeps, targetSystem, targetPOI string) error {
	out := deps.Out
	if out == nil {
		out = io.Discard
	}
	client := deps.Client

	fmt.Fprintf(out, "Finding route to %s...\n", targetSystem) //nolint:errcheck
	route, err := client.FindRoute(ctx, targetSystem)
	if err != nil {
		return fmt.Errorf("find_route failed: %w", err)
	}
	// The first entry is the current system; a route of <=1 means we are
	// already in the target system.
	if len(route) <= 1 {
		fmt.Fprintln(out, "Already in target system (or no route found).") //nolint:errcheck
		if targetPOI != "" {
			return autopilotTravelToPOI(ctx, client, out, targetPOI)
		}
		return nil
	}
	// Read the fuel estimates NOW: they live in the client's last raw response,
	// and the gates below send their own queries (the customs gate's get_cargo,
	// the stronghold gate's get_status) that replace it. Parsed after them the
	// estimates were always zero, which skipped the route reserve: trucker-118
	// (2026-12-06) left CJ on exactly half a tank and stranded in Alhena twice.
	fuelPerJump, estimatedFuel, fuelAvailable := parseFuelEstimates(client)
	origin := route[0].SystemID
	route = route[1:]

	// Stronghold gate, at the movement layer so EVERY role inherits it. A
	// pirate-locked agent is attacked on sight in a stronghold and cannot dock
	// there, and 8 of 24 recorded ship losses were exactly this. Checked against
	// the whole route, not just the destination, because the transit hops kill
	// too. An unlocked agent gets an empty ref set and flies on unaffected —
	// stronghold routes are the richest on the board.
	//
	// Refusing here leaves the agent DOCKED and alive, the same contract as the
	// insufficient-fuel refusal below.
	//
	// PassageTo carves out the one legitimate exception: a stronghold an active
	// mission has been granted temporary docking at. Without it the gate blocked
	// an_introduction, the very mission that earns the unlock.
	strongholdRefs := strongholdRefsForRoute(ctx, deps.KB, client, out)
	blocking := strongholdsOnRoute(route, strongholdRefs)
	if exempt := dropPassageExempt(blocking, deps.PassageTo); len(exempt) < len(blocking) {
		fmt.Fprintf(out, "   stronghold passage: flying to %s on an active mission's guest pass\n", strings.Join(blocking, ", ")) //nolint:errcheck
		blocking = exempt
	}
	if len(blocking) > 0 {
		fmt.Fprintf(out, "   NOT DEPARTING: route enters pirate stronghold(s): %s\n", strings.Join(blocking, ", ")) //nolint:errcheck
		return routeStrongholdError(targetSystem, blocking)
	}

	// Avoid list (data/overmind/avoid-systems.json): a system the operator has
	// declared a kill zone — explorer-10 died 2026-11-13 merely transiting Izar,
	// where a Molt Leviathan holds the belt. find_route cannot be told to skip a
	// system, so a route through one is replaced by our own fewest-jumps detour
	// on the KB map, which also stays out of the strongholds this agent may not
	// enter. No detour, or an avoided destination, refuses the trip and leaves
	// the ship where it is.
	detoured := false
	avoid := loadAvoidSystems(deps.AvoidSystemsPath)
	if len(deps.ExtraAvoid) > 0 {
		merged := make(map[string]string, len(avoid)+len(deps.ExtraAvoid))
		maps.Copy(merged, avoid)
		for id, why := range deps.ExtraAvoid {
			merged[strings.ToLower(id)] = why
		}
		avoid = merged
	}
	// Customs: a hold with contraband also stays out of every system the
	// customs map has seen inspect (pkg/customs), except on an outbound exit:
	// customs scans ships entering an empire, not ships leaving it. Clean
	// ships skip this.
	customsSet := customsAvoid(ctx, deps, client, origin, route[len(route)-1].SystemID, out)
	var gate contrabandGate
	var customsHits []string
	if len(customsSet) > 0 {
		gate = contrabandGate{customs: customsSet, empire: systemEmpires(ctx, deps.KB)}
		customsHits = customsEntriesOnRoute(origin, route, gate)
		if exits := len(avoidedOnRoute(route[:len(route)-1], customsSet)) - len(customsHits); exits > 0 {
			fmt.Fprintf(out, "   customs: %d monitored system(s) on the route are outbound exits (leaving the empire); not scanned\n", exits) //nolint:errcheck
		}
	}
	hits := avoidedOnRoute(route, avoid)
	if len(hits)+len(customsHits) > 0 {
		dest := route[len(route)-1]
		if stepAvoided(dest, avoid) {
			fmt.Fprintf(out, "   NOT DEPARTING: destination %s is on the avoid list\n", cmp.Or(dest.Name, dest.SystemID)) //nolint:errcheck
			return fmt.Errorf("%w: destination %s", ErrRouteThroughAvoided, cmp.Or(dest.Name, dest.SystemID))
		}
		blocked := maps.Clone(strongholdRefs)
		for sys := range deps.PassageTo {
			delete(blocked, sys)
		}
		var detour []game.RouteStep
		var derr error
		if len(customsSet) > 0 {
			gate.noTransit = avoid
			detour, derr = contrabandDetour(ctx, deps.KB, origin, dest.SystemID, gate, blocked)
		} else {
			detour, derr = avoidDetour(ctx, deps.KB, origin, dest.SystemID, avoid, blocked)
		}
		all := append(slices.Clone(hits), customsHits...)
		if derr != nil || len(detour) == 0 {
			why := "no route around it"
			if derr != nil {
				why = derr.Error()
			}
			fmt.Fprintf(out, "   NOT DEPARTING: route enters avoided %s (%s)\n", strings.Join(all, ", "), why) //nolint:errcheck
			if len(customsHits) > 0 {
				return customsBlocked(deps, client, cmp.Or(dest.Name, dest.SystemID), customsHits, out)
			}
			return fmt.Errorf("%w: route to %s enters %s (%s)", ErrRouteThroughAvoided, targetSystem, strings.Join(hits, ", "), why)
		}
		fmt.Fprintf(out, "   AVOIDING %s: detour of %d jump(s) instead of %d\n", strings.Join(all, ", "), len(detour), len(route)) //nolint:errcheck
		route = detour
		detoured = true
	}

	if detoured && fuelPerJump > 0 {
		// find_route priced the route we are not flying.
		estimatedFuel = fuelPerJump * len(route)
	}
	// Top up at the origin station if the route needs more fuel than we have. Without
	// this, a mobile worker carrying no fuel cells (e.g. a hauler) strands on jump 1.
	// With FuelPriceAt configured this also defers a merely-optional top-off when the
	// destination sells fuel cheaper.
	// The jump estimate leaves nothing for the final in-system hop: trader-4
	// (2026-11-13) left with exactly the 48 fuel a 16-jump route needed and
	// stranded in The Anvil one hop short of the Arsenal. Top up to the route
	// plus a reserve, and stop on the way when the ship could not.
	reserve := routeReserve(fuelPerJump, targetPOI)
	needed := estimatedFuel
	if needed > 0 {
		needed += reserve
	}
	fuelAvailable = ensureRouteFuel(ctx, client, out, needed, fuelAvailable, deps.fuelTimingFor(targetPOI, fuelPerJump))
	totalJumps := len(route)
	fmt.Fprintf(out, "\n Route: %d jump(s) to %s\n", totalJumps, targetSystem) //nolint:errcheck
	for i, step := range route {
		fmt.Fprintf(out, "   %d. %s\n", i+1, step.Name) //nolint:errcheck
	}
	if estimatedFuel > 0 {
		fmt.Fprintf(out, "   Fuel: %d per jump, ~%d total, %d available\n", fuelPerJump, estimatedFuel, fuelAvailable) //nolint:errcheck
		// Do not start a journey we have just computed we cannot finish.
		// ensureRouteFuel above already tried to top up; still being short means the
		// origin desk is dry, empty, or unaffordable, so departing means running out
		// in deep space. Refusing leaves the agent DOCKED and alive — recoverable by
		// a later refuel, an assist, or the operator — instead of fuel-dead at a
		// station-less POI needing a GSA tow.
		//
		// Live 2026-08-15: craftsman-1 printed this warning 56 fuel short and
		// departed anyway, dying at westmark_star with 4/400; salvager-3 and
		// engineer-1 stranded the same night the same way.
		if estimatedFuel > fuelAvailable && fuelPerJump > 0 {
			// More than the tank holds now (or ever): fly it anyway when known
			// refuel stations on the way split it into legs the tank covers.
			// refuelStopIfShort below makes those stops (trader-8, 11-15:
			// ~111 fuel on a 110 tank, looping on the gate forever).
			unlocked := len(strongholdRefs) == 0
			refuelAt := make([]bool, totalJumps)
			stops := 0
			for i := range totalJumps {
				here := origin
				if i > 0 {
					here = route[i-1].SystemID
				}
				if refuelStationPOI(ctx, deps.KB, here, unlocked) != "" {
					refuelAt[i] = true
					stops++
				}
			}
			tank := fuelAvailable
			if st := client.GetState(); st != nil {
				if _, m := st.GetFuel(); int(m) > tank {
					tank = int(m)
				}
			}
			if stops > 0 && routeFuelFeasible(fuelAvailable, tank, fuelPerJump, refuelAt) {
				fmt.Fprintf(out, "   Fuel short for the whole route; %d known refuel station(s) on the way cover it\n", stops) //nolint:errcheck
				estimatedFuel = 0                                                                                              // gate passed
			}
		}
		if estimatedFuel > fuelAvailable {
			fmt.Fprintf(out, "   NOT DEPARTING: route needs ~%d fuel, %d available (short %d)\n", //nolint:errcheck
				estimatedFuel, fuelAvailable, estimatedFuel-fuelAvailable)
			return fmt.Errorf("%w: route to %s needs ~%d fuel, %d available",
				ErrInsufficientRouteFuel, targetSystem, estimatedFuel, fuelAvailable)
		}
	}
	// Jump-gate tolls (v0.720.0): find_route now plans through open player
	// gates and the toll is charged on the jump itself. Checked after the fuel
	// top-up so the credits are what is left to pay with. A detour from the KB
	// map carries no gate data (gate edges are not in the KB yet).
	if toll, hops := routeGateTolls(route); len(hops) > 0 {
		credits := 0
		if st := client.GetState(); st != nil {
			credits = int(st.Credits)
		}
		fmt.Fprintf(out, "   Gate hop(s): %s; tolls %d cr, %d credits\n", strings.Join(hops, ", "), toll, credits) //nolint:errcheck
		if toll > credits {
			fmt.Fprintf(out, "   NOT DEPARTING: gate tolls %d cr, %d credits (short %d)\n", toll, credits, toll-credits) //nolint:errcheck
			return fmt.Errorf("%w: route to %s needs %d cr in tolls, %d credits", ErrGateTollUnaffordable, targetSystem, toll, credits)
		}
	}

	// Each jump ~2 ticks travel + ~1 tick update overhead.
	estTotalTicks := totalJumps * 3
	fmt.Fprintf(out, "   Est. time: ~%d ticks (~%s)\n\n", estTotalTicks, FormatDuration(estTotalTicks*10)) //nolint:errcheck

	startTime := time.Now()
	stopped := map[string]bool{}
	for i, step := range route {
		here := origin
		if i > 0 {
			here = route[i-1].SystemID
		}
		if fuelPerJump > 0 {
			var cheaperAhead func(string, float64) (string, bool)
			if deps.PassDearPumps {
				ahead := make([]string, 0, totalJumps-i)
				for _, s := range route[i:] {
					ahead = append(ahead, s.SystemID)
				}
				cheaperAhead = func(poi string, fuel float64) (string, bool) {
					return cheaperPumpAhead(ctx, deps.KB, deps.FuelPriceAt, poi, fuel, fuelPerJump, ahead)
				}
			}
			refuelStopIfShort(ctx, deps.KB, client, out, here, fuelPerJump*(totalJumps-i)+reserve, len(strongholdRefs) == 0, stopped, cheaperAhead)
		}
		// Check fuel before each jump — use fuel cells if below 10%.
		autopilotRefuelIfNeeded(ctx, client, out)

		remaining := ""
		if i > 0 {
			perJump := time.Since(startTime) / time.Duration(i)
			left := perJump * time.Duration(totalJumps-i)
			remaining = fmt.Sprintf(" | ETA %s", FormatDuration(int(left.Seconds())))
		}
		fmt.Fprintf(out, "[Jump %d/%d] Jumping to %s...%s\n", i+1, totalJumps, step.Name, remaining) //nolint:errcheck
		if step.ViaGate {
			fmt.Fprintf(out, "   gate toll: jumping to %s through a jump gate (%s)\n", cmp.Or(step.Name, step.SystemID), gateFee(step)) //nolint:errcheck
		}

		waitOutRestart(ctx, out, client)
		waitOutHold(ctx, out, client)
		result, err := client.Jump(ctx, step.SystemID)
		if err != nil {
			// Insufficient fuel: try fuel cells and retry once.
			if strings.Contains(err.Error(), "no_fuel") || strings.Contains(err.Error(), "nsufficient fuel") {
				if autopilotUseFuelCells(ctx, client, out) {
					fmt.Fprintf(out, "  Retrying jump to %s...\n", step.Name) //nolint:errcheck
					result, err = client.Jump(ctx, step.SystemID)
				}
			}
			// The server ran the jump later than the client waited for it:
			// wait it out and re-read the position before sending anything.
			if errors.Is(err, game.ErrActionStartTimeout) && settleTimedOutJump(ctx, out, client, step.SystemID) {
				result, err = &game.JumpResult{SystemID: step.SystemID, SystemName: step.Name}, nil
			}
			if err != nil {
				return fmt.Errorf("jump %d/%d to %s failed: %w", i+1, totalJumps, step.Name, err)
			}
		}
		if result.Canceled {
			name := targetSystem
			if state := client.GetState(); state != nil {
				name = state.System.Name
			}
			fmt.Fprintf(out, "  Jump interrupted! Stopped in %s.\n", name) //nolint:errcheck
			return fmt.Errorf("autopilot interrupted at jump %d/%d (combat?)", i+1, totalJumps)
		}
		fmt.Fprintf(out, "  Arrived in %s\n", step.Name) //nolint:errcheck

		if deps.OnWaypoint != nil {
			if err := deps.OnWaypoint(ctx); err != nil {
				fmt.Fprintf(out, "  (waypoint capture failed: %v)\n", err) //nolint:errcheck
			}
		}

		// Optional per-arrival early-stop: lets a re-route watchdog halt the route at
		// this system so the caller can re-plan. Check errors are non-fatal (do not stop).
		if deps.WaypointCheck != nil {
			if stop, err := deps.WaypointCheck(ctx); err != nil {
				fmt.Fprintf(out, "  (waypoint check failed: %v)\n", err) //nolint:errcheck
			} else if stop {
				fmt.Fprintf(out, "  Waypoint check requested early stop at %s\n", step.Name) //nolint:errcheck
				return errAutopilotStopped
			}
		}
	}

	// Refresh full state so the caller's statusline shows the correct location.
	_ = client.GetStatus(ctx)
	fmt.Fprintf(out, "\n Arrived at %s in %s (%d jumps)\n", //nolint:errcheck
		targetSystem, FormatDuration(int(time.Since(startTime).Seconds())), totalJumps)

	if targetPOI != "" {
		return autopilotTravelToPOI(ctx, client, out, targetPOI)
	}
	return nil
}

// autopilotTravelToPOI travels to a named POI in the current system. If the server rejects
// the hop for insufficient fuel, it tops up in place (station refuel, then cargo fuel cells)
// and retries once. Without this, a hauler that arrives in the sell system low on fuel loops
// forever on the in-system sell hop — the multi-jump path refuels via ensureRouteFuel, but
// this intra-system path previously went straight to Travel with whatever fuel was left.
func autopilotTravelToPOI(ctx context.Context, client game.GameClient, out io.Writer, targetPOI string) error {
	// Standing at the destination is arrival. The server prices travel before it
	// measures it, so a zero-distance move is rejected outright at low fuel —
	// which turns "already there" into an unsatisfiable fuel requirement, and at a
	// station whose desk is dry there is no way out of it. Live 2026-08-13:
	// explorer-1 retried this 84 times against a sale it was docked on top of.
	if alreadyAtPOI(client, targetPOI) {
		fmt.Fprintf(out, "  Already at %s; no travel needed\n", targetPOI) //nolint:errcheck
		return nil
	}
	if err := destinationBattleCheck(ctx, client, out, targetPOI); err != nil {
		return err
	}
	fmt.Fprintf(out, "Traveling to POI: %s...\n", targetPOI) //nolint:errcheck
	waitOutRestart(ctx, out, client)
	waitOutHold(ctx, out, client)
	result, err := client.Travel(ctx, targetPOI)
	if err != nil && isInsufficientFuelErr(err) && refuelInPlace(ctx, client, out) {
		fmt.Fprintf(out, "  Refueled; retrying travel to %s...\n", targetPOI) //nolint:errcheck
		result, err = client.Travel(ctx, targetPOI)
	}
	if err != nil {
		return fmt.Errorf("travel to %s failed: %w", targetPOI, err)
	}
	if result.Canceled {
		return fmt.Errorf("travel to %s was interrupted", targetPOI)
	}
	fmt.Fprintf(out, "  Arrived at %s\n", result.POI) //nolint:errcheck
	return nil
}

// alreadyAtPOI reports whether the ship is standing at targetPOI. An unknown
// current POI is deliberately NOT treated as a match: "we don't know where we
// are" and "we are there" look identical in a zero value, and guessing arrival
// on missing data strands a worker at the wrong POI with nothing in the log to
// say so.
func alreadyAtPOI(client game.GameClient, targetPOI string) bool {
	if targetPOI == "" {
		return false
	}
	state := client.GetState()
	if state == nil {
		return false
	}
	// state.CurrentPOI follows every jump and in-system arrival;
	// Player.CurrentPOI is refreshed only by get_status, so after a hop it can
	// still name the POI we just left. Prefer the fresh one.
	here := state.CurrentPOI
	if here == "" {
		here = state.Player.CurrentPOI
	}
	if here == "" {
		return false
	}
	return strings.EqualFold(here, targetPOI)
}

// isInsufficientFuelErr reports whether a travel/jump error is the server's out-of-fuel
// rejection. Matches the same substrings the jump path keys on.
func isInsufficientFuelErr(err error) bool {
	s := err.Error()
	return strings.Contains(s, "no_fuel") || strings.Contains(s, "nsufficient fuel")
}

// refuelInPlace forces a fuel top-up for an in-system hop the server rejected for insufficient
// fuel: it docks at the current station if needed, station-refuels, and falls back to burning
// cargo fuel cells when no station refuel is available. Returns true if a refuel action
// succeeded, so the caller should retry the hop.
func refuelInPlace(ctx context.Context, client game.GameClient, out io.Writer) bool {
	if state := client.GetState(); state != nil {
		if !state.IsDocked() {
			waitOutRestart(ctx, out, client)
			waitOutHold(ctx, out, client)
			if err := client.Dock(ctx); err != nil {
				fmt.Fprintf(out, "  Fuel low and cannot dock to refuel (%v)\n", err) //nolint:errcheck
			}
		}
		if s := client.GetState(); s != nil && s.IsDocked() {
			if err := client.Refuel(ctx); err != nil {
				fmt.Fprintf(out, "  Station refuel failed: %v\n", err) //nolint:errcheck
			} else {
				_ = client.GetStatus(ctx)
				if s2 := client.GetState(); s2 != nil {
					fNow, mNow := s2.GetFuel()
					fmt.Fprintf(out, "  Refueled at station: %.0f/%.0f\n", fNow, mNow) //nolint:errcheck
				}
				return true
			}
		}
	}
	// Station refuel unavailable or failed — fall back to cargo fuel cells.
	return autopilotUseFuelCells(ctx, client, out)
}

// parseFuelEstimates extracts fuel info from the cached find_route response.
func parseFuelEstimates(client game.GameClient) (fuelPerJump, estimatedFuel, fuelAvailable int) {
	raw := client.GetRawJSON("_last")
	if raw == nil {
		return 0, 0, 0
	}
	var resp struct {
		FuelPerJump   int `json:"fuel_per_jump"`
		EstimatedFuel int `json:"estimated_fuel"`
		FuelAvailable int `json:"fuel_available"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return 0, 0, 0
	}
	return resp.FuelPerJump, resp.EstimatedFuel, resp.FuelAvailable
}

// autopilotUseFuelCells uses all fuel_cell items in cargo. Returns true if any
// were used.
func autopilotUseFuelCells(ctx context.Context, client game.GameClient, out io.Writer) bool {
	state := client.GetState()
	if state == nil {
		return false
	}
	used := false
	for _, item := range state.Ship.Cargo {
		if !strings.Contains(strings.ToLower(item.ItemID), "fuel_cell") || item.Quantity < 1 {
			continue
		}
		qty := int(item.Quantity)
		fmt.Fprintf(out, "  Fuel low — using %d %s from cargo...\n", qty, item.ItemID) //nolint:errcheck
		if err := client.RawCommand(ctx, "use_item", map[string]any{
			"item_id":  item.ItemID,
			"quantity": qty,
		}); err != nil {
			fmt.Fprintf(out, "  Warning: use_item %s failed: %v\n", item.ItemID, err) //nolint:errcheck
			continue
		}
		settle(ctx, game.SleepQuick)
		used = true
	}
	if used {
		// Refresh state — RawCommand doesn't update internal fuel/cargo state.
		_ = client.GetStatus(ctx)
		settle(ctx, game.SleepQuick)
		if state = client.GetState(); state != nil && state.MaxFuel > 0 {
			fmt.Fprintf(out, "  Fuel now: %.0f/%.0f (%.0f%%)\n", state.Fuel, state.MaxFuel, (state.Fuel/state.MaxFuel)*100) //nolint:errcheck
		}
	}
	return used
}

// autopilotRefuelIfNeeded uses fuel_cell items from cargo when fuel is below 10%.
func autopilotRefuelIfNeeded(ctx context.Context, client game.GameClient, out io.Writer) {
	state := client.GetState()
	if state == nil || state.MaxFuel == 0 {
		return
	}
	fuelPct := (state.Fuel / state.MaxFuel) * 100
	if fuelPct >= 10 {
		return
	}
	for _, item := range state.Ship.Cargo {
		if !strings.Contains(strings.ToLower(item.ItemID), "fuel_cell") || item.Quantity < 1 {
			continue
		}
		fmt.Fprintf(out, "  Fuel low (%.0f%%) — using %s from cargo...\n", fuelPct, item.ItemID) //nolint:errcheck
		if err := client.RawCommand(ctx, "use_item", map[string]any{"item_id": item.ItemID}); err != nil {
			fmt.Fprintf(out, "  Warning: use_item %s failed: %v\n", item.ItemID, err) //nolint:errcheck
			return
		}
		settle(ctx, game.SleepQuick)
		_ = client.GetStatus(ctx)
		settle(ctx, game.SleepQuick)
		if state = client.GetState(); state != nil && state.MaxFuel > 0 {
			fmt.Fprintf(out, "  Fuel now: %.0f/%.0f (%.0f%%)\n", state.Fuel, state.MaxFuel, (state.Fuel/state.MaxFuel)*100) //nolint:errcheck
		}
		return
	}
	fmt.Fprintf(out, "  WARNING: Fuel low (%.0f%%) and no fuel cells in cargo!\n", fuelPct) //nolint:errcheck
}

// FormatDuration formats seconds as "Xm Ys", "Xm", or "Xs".
func FormatDuration(seconds int) string {
	if seconds < 60 {
		return fmt.Sprintf("%ds", seconds)
	}
	m := seconds / 60
	s := seconds % 60
	if s == 0 {
		return fmt.Sprintf("%dm", m)
	}
	return fmt.Sprintf("%dm %ds", m, s)
}
