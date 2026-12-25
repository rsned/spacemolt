package worker

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rsned/spacemolt/pkg/assets"
	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/knowledge"
	"github.com/rsned/spacemolt/pkg/navigation"
)

// Fuel rules for hunters. The autopilot tops up for the way OUT when it
// leaves a dock; nothing looked at the way back, and nothing looked at all
// when a leg started at a station-less ground. On 2026-11-25, a day after
// every hunter was cleared for Lawless space (grounds 8 to 16 jumps out, few
// pumps), four of seven were stranded: pirate-7 and pirate-8 ran dry at
// grounds, pirate-10 docked at a mobile base that sells no fuel, and pirate-6
// could not pay for a tank. The two docked ones then undocked, failed the
// first jump and redocked every 30 seconds for a combined 1,700 sorties.
const (
	// huntFuelPerJumpDefault stands in when no find_route estimate is to
	// hand. A Gauntlet measures 7 a jump.
	huntFuelPerJumpDefault = 8
	// huntFuelReserveJumps is kept beyond the trip out and the trip from
	// there to a pump: jump estimates leave out in-system travel.
	huntFuelReserveJumps = 2
	// huntFuelStrandedJumps: a docked hunter holding less than this many
	// jumps of fuel, and unable to buy more, stays docked.
	huntFuelStrandedJumps = 2
	// huntFuelDefaultUnitPrice prices a unit of fuel when weighing a need
	// and the station's own price is not known. The fleet paid 11.6 on
	// average on 2026-11-25; after the devs cut empire fuel prices it paid
	// 1.9 (Outerrim) to 4.1 (Nebula) with tax on 2026-12-18. At the old 13
	// the check refused needs that paid, such as 614 cr for 11 jumps.
	huntFuelDefaultUnitPrice = 4
	// huntNeedRewardMargin is how far a need's reward must clear the fuel for
	// its trip (operator decision 2026-11-25). That day fuel took 72% of
	// hunter income and 27 of 94 needs paid less than they cost.
	huntNeedRewardMargin = 1.5
)

// errHuntOutOfFuelRange marks a destination the tank cannot reach and return
// from, even full.
var errHuntOutOfFuelRange = errors.New("out of fuel range")

// huntFuelPerJump is the last find_route estimate, or the default.
func huntFuelPerJump(deps HuntDeps) int {
	if per, _, _ := parseFuelEstimates(deps.Client); per > 0 {
		return per
	}
	return huntFuelPerJumpDefault
}

// huntNeedFuelCost prices the fuel for one trip of jumps jumps at the
// all-in price where the hunter is, or huntFuelDefaultUnitPrice.
func huntNeedFuelCost(deps HuntDeps, jumps int) int {
	units := float64(jumps * huntFuelPerJump(deps))
	return int(math.Ceil(units * huntFuelUnitPrice(deps)))
}

// huntFuelUnitPrice is the captured all-in fuel price at the hunter's POI,
// or huntFuelDefaultUnitPrice when there is none.
func huntFuelUnitPrice(deps HuntDeps) float64 {
	if deps.FuelPriceAt == nil || deps.Client == nil {
		return huntFuelDefaultUnitPrice
	}
	st := deps.Client.GetState()
	if st == nil || st.CurrentPOI == "" {
		return huntFuelDefaultUnitPrice
	}
	if price, ok := deps.FuelPriceAt(st.CurrentPOI); ok && price > 0 {
		return price
	}
	return huntFuelDefaultUnitPrice
}

// huntNeedTripJumps is the jumps a need's fuel is priced on: the one trip
// out to its ground and on to the delivery (trip), or the fleet's measured
// mean for the item when that is longer. A sortie searches ground after
// ground; on 2026-12-23..24 Krypton Bladder needs flew ~40 jumps on average
// (pirate-13 ~100) against a one-trip estimate near 20, and pirate-10's
// Junkyard Dog, at 19 fuel a jump, spent ~150k on fuel to earn 27k.
func huntNeedTripJumps(ctx context.Context, deps HuntDeps, itemID string, trip int) int {
	if deps.SortieJumps == nil || itemID == "" {
		return trip
	}
	if mean, ok := deps.SortieJumps(ctx, itemID); ok && mean > float64(trip) {
		return int(math.Ceil(mean))
	}
	return trip
}

// needSortieReader is the assets.Store read behind huntSortieJumpsFrom.
type needSortieReader interface {
	NeedSortieJumps(ctx context.Context, since time.Time) (map[string]assets.NeedSortieStat, error)
}

const (
	// huntSortieWindow is how far back the measured sortie lengths reach.
	huntSortieWindow = 7 * 24 * time.Hour
	// huntSortieTTL is how long one read of them is reused (the query
	// takes ~2.5s on the live ledger).
	huntSortieTTL = time.Hour
	// huntSortieMinSamples is the fewest completed needs an item's mean
	// needs before it is trusted.
	huntSortieMinSamples = 5
)

// huntSortieJumpsFrom is a HuntDeps.SortieJumps over r, read at most once per
// huntSortieTTL. A failed read keeps the last good one (or none).
func huntSortieJumpsFrom(r needSortieReader, now func() time.Time) func(ctx context.Context, itemID string) (float64, bool) {
	var (
		mu    sync.Mutex
		at    time.Time
		stats map[string]assets.NeedSortieStat
	)
	return func(ctx context.Context, itemID string) (float64, bool) {
		mu.Lock()
		defer mu.Unlock()
		t := now()
		if at.IsZero() || t.Sub(at) >= huntSortieTTL {
			if got, err := r.NeedSortieJumps(ctx, t.Add(-huntSortieWindow)); err == nil {
				stats = got
			}
			at = t
		}
		st, ok := stats[itemID]
		if !ok || st.Samples < huntSortieMinSamples {
			return 0, false
		}
		return st.MeanJumps, true
	}
}

// huntNeedPays reports whether reward clears fuelCost by
// huntNeedRewardMargin.
func huntNeedPays(reward, fuelCost int) bool {
	return float64(reward) >= huntNeedRewardMargin*float64(fuelCost)
}

// huntFuelStation reports whether poiID is a pump a hunter can count on: a
// public empire station offering refuel. Player stations, hives and mobile
// bases are left out on purpose. The KB lists refuel for Civitas (a mobile
// base, closed to outsiders) and for Hive Sulafat; the empire field is the
// one thing that separates them from a station that will actually serve.
func huntFuelStation(ctx context.Context, kb knowledge.Base, poiID string) bool {
	if kb == nil || poiID == "" {
		return false
	}
	base, err := kb.GetBaseByPOI(ctx, poiID)
	return err == nil && base != nil && base.PublicAccess && !base.IsOutpost() &&
		base.Empire != "" && base.Services["refuel"]
}

// huntNearestFuelStation is the fuel station fewest jumps from system `from`
// (0 when there is one in it), over every known connection.
func huntNearestFuelStation(ctx context.Context, kb knowledge.Base, from string) (systemID, poiID string, jumps int, ok bool) {
	if kb == nil || from == "" {
		return "", "", 0, false
	}
	conns, err := kb.GetConnections(ctx)
	if err != nil {
		return "", "", 0, false
	}
	return huntNearestFuelStationOn(ctx, kb, navigation.JumpGraphFromConnections(conns), from)
}

// huntNearestFuelStationOn is huntNearestFuelStation over graph.
func huntNearestFuelStationOn(ctx context.Context, kb knowledge.Base, graph navigation.JumpGraph, from string) (systemID, poiID string, jumps int, ok bool) {
	if kb == nil || from == "" {
		return "", "", 0, false
	}
	systems, err := kb.GetSystems(ctx)
	if err != nil {
		return "", "", 0, false
	}
	ids := make([]string, 0, len(systems))
	for _, s := range systems {
		ids = append(ids, s.ID)
	}
	dist := navigation.BFSJumps(graph, from, ids)
	dist[from] = 0
	slices.SortFunc(ids, func(a, b string) int {
		return cmp.Or(cmp.Compare(dist[a], dist[b]), strings.Compare(a, b))
	})
	for _, id := range ids {
		if dist[id] >= navigation.RouteInf {
			break
		}
		pois, perr := kb.GetPOIs(ctx, id)
		if perr != nil {
			continue
		}
		for _, p := range pois {
			if p.Type == huntPOITypeStation && huntFuelStation(ctx, kb, p.ID) {
				return id, p.ID, dist[id], true
			}
		}
	}
	return "", "", 0, false
}

// huntFuelNeed is the fuel a leg to systemID wants: the jumps out, the jumps
// from there to the nearest pump, and the reserve. Both legs are counted on
// the graph hunters actually fly (huntPolicedGraph: policed, no repeater or
// avoid-list systems); counted on the open map, detours made legs longer
// than the tank on 2026-12-24 and pirate-10 needed 15 tanker rescues in a
// day. ok is false when the KB cannot say (unknown position, no route, no
// pump known), which never blocks.
func huntFuelNeed(ctx context.Context, deps HuntDeps, from, systemID string) (need, out, back int, ok bool) {
	conns, err := deps.KB.GetConnections(ctx)
	if err != nil {
		return 0, 0, 0, false
	}
	systems, err := deps.KB.GetSystems(ctx)
	if err != nil {
		return 0, 0, 0, false
	}
	floor, barred := huntPoliceFloor(deps), huntBarredSystems(ctx, deps.KB)
	if from != systemID {
		d := navigation.BFSJumps(huntPolicedGraph(conns, systems, from, false, floor, barred), from, []string{systemID})[systemID]
		if d >= navigation.RouteInf {
			return 0, 0, 0, false
		}
		out = d
	}
	_, _, back, ok = huntNearestFuelStationOn(ctx, deps.KB, huntPolicedGraph(conns, systems, systemID, false, floor, barred), systemID)
	if !ok {
		return 0, 0, 0, false
	}
	return (out + back + huntFuelReserveJumps) * huntFuelPerJump(deps), out, back, true
}

// huntFuelGate runs before every hunter leg. A leg to a pump is the
// autopilot's business. For any other destination the tank must cover the
// way out and on to a pump: short of that it fills up where it is docked, or
// flies to the nearest pump first when it is not, and refuses the leg
// (errHuntOutOfFuelRange) when even that does not cover it.
func huntFuelGate(ctx context.Context, deps HuntDeps, out io.Writer, ap AutopilotDeps, systemID, poiID string) error {
	if deps.KB == nil || huntFuelStation(ctx, deps.KB, poiID) {
		return nil
	}
	st := deps.Client.GetState()
	if st == nil || st.System.ID == "" {
		return nil
	}
	fuel, maxFuel := st.GetFuel()
	if maxFuel <= 0 {
		return nil
	}
	need, outJ, backJ, ok := huntFuelNeed(ctx, deps, st.System.ID, systemID)
	if !ok || int(fuel) >= need {
		return nil
	}
	short := fmt.Errorf("%w: %s wants ~%d fuel (%d jump(s) out, %d on to a pump, %d spare), tank holds %d",
		errHuntOutOfFuelRange, poiID, need, outJ, backJ, huntFuelReserveJumps, int(maxFuel))
	if int(maxFuel) < need {
		return short
	}
	if !st.Doc {
		fsys, fpoi, _, fok := huntNearestFuelStation(ctx, deps.KB, st.System.ID)
		if !fok {
			return short
		}
		fmt.Fprintf(out, "hunt: fuel %d of %d is short of the ~%d this leg wants; refuelling at %s/%s first\n", //nolint:errcheck
			int(fuel), int(maxFuel), need, fsys, fpoi)
		if err := Autopilot(ctx, ap, fsys, fpoi); err != nil {
			return fmt.Errorf("refuel stop at %s: %w", fpoi, err)
		}
		if err := dockIdempotent(ctx, deps.Client); err != nil {
			return fmt.Errorf("dock to refuel at %s: %w", fpoi, err)
		}
	}
	if err := deps.Client.Refuel(ctx); err != nil {
		fmt.Fprintf(out, "hunt: refuel before the leg to %s failed: %v\n", poiID, err) //nolint:errcheck
	}
	if err := deps.Client.GetStatus(ctx); err != nil {
		return fmt.Errorf("get_status after refuelling: %w", err)
	}
	st = deps.Client.GetState()
	if st == nil {
		return nil
	}
	fuel, _ = st.GetFuel()
	// The need is measured again from where the ship now is.
	if need, _, _, ok = huntFuelNeed(ctx, deps, st.System.ID, systemID); ok && int(fuel) < need {
		return fmt.Errorf("%w: %s wants ~%d fuel and the tank has %d after refuelling", errHuntOutOfFuelRange, poiID, need, int(fuel))
	}
	return nil
}

// huntStrandedTried is when this process last tried to buy its way out of
// being stranded.
var huntStrandedTried time.Time

// huntStrandedAtDock reports a docked hunter that cannot leave: under
// huntFuelStrandedJumps of fuel and unable to buy more here. It stays docked,
// where an operator or an assist can reach it, instead of undocking into a
// jump that fails.
func huntStrandedAtDock(ctx context.Context, deps HuntDeps, out io.Writer, who string) bool {
	st := deps.Client.GetState()
	if st == nil || !st.Doc {
		return false
	}
	floor := huntFuelStrandedJumps * huntFuelPerJump(deps)
	fuel, maxFuel := st.GetFuel()
	if maxFuel <= 0 || int(fuel) >= floor {
		return false
	}
	// One refuel attempt per board-poll interval, not one per pass.
	now := huntNow(deps)
	if !huntStrandedTried.IsZero() && now.Sub(huntStrandedTried) < game.SleepMissionBoardPoll {
		return true
	}
	huntStrandedTried = now
	rerr := deps.Client.Refuel(ctx)
	if err := deps.Client.GetStatus(ctx); err == nil {
		if st = deps.Client.GetState(); st != nil {
			fuel, _ = st.GetFuel()
		}
	}
	if int(fuel) >= floor {
		return false
	}
	fmt.Fprintf(out, "hunt[%s]: STRANDED at %s: fuel %d of %d and none to be had here (%v); staying docked, operator action needed\n", //nolint:errcheck
		who, st.CurrentPOI, int(fuel), int(maxFuel), rerr)
	publishActivity(deps.SetActivity, "Hunt · no fuel")
	return true
}

// huntLegRefused returns the POI a "transit to <poi>: ..." error names when
// the leg was refused for reason, "" otherwise.
func huntLegRefused(err, reason error) string {
	if err == nil || !errors.Is(err, reason) {
		return ""
	}
	const marker = "transit to "
	msg := err.Error()
	i := strings.Index(msg, marker)
	if i < 0 {
		return ""
	}
	rest := msg[i+len(marker):]
	if end := strings.IndexAny(rest, ": "); end >= 0 {
		rest = rest[:end]
	}
	return rest
}

// huntHomeRefuelBelow is the tank fraction under which a docked hunter fills
// up at Conjunction Junction or at any cheap pump. Fuel at CJ is 3 cr a unit
// (operator, 2026-12-06).
const huntHomeRefuelBelow = 0.75

// huntCheapFuelAllIn is the most a pump may charge per unit, empire fuel tax
// included, for a docked hunter to fill up there before it needs to. Fuel tax
// is per empire, not per citizenship: 1 cr a unit at Outerrim stations, 2 at
// Voidborn, 4 at Crimson, 5 at Nebula, 6 at Solarian, 0 at player stations
// (hunter refuels, 2026-12-05 to 12-09). From 12-05 to 12-09 the hunters
// paid about 270,000 cr in fuel tax, mostly at Solarian, Nebula and Crimson
// stations on their beats; filling at cheap pumps on the way leaves less to
// buy there.
const huntCheapFuelAllIn = 10

// huntRefuelWhenCheap fills the tank of a docked hunter under
// huntHomeRefuelBelow when the station is home or its captured all-in price
// is at most huntCheapFuelAllIn. A refusal is logged and the pass goes on.
func huntRefuelWhenCheap(ctx context.Context, deps HuntDeps, out io.Writer, who string) {
	st := deps.Client.GetState()
	if st == nil || !st.Doc || st.CurrentPOI == "" {
		return
	}
	where := "at home"
	if st.CurrentPOI != huntHomePOI {
		if deps.FuelPriceAt == nil {
			return
		}
		price, ok := deps.FuelPriceAt(st.CurrentPOI)
		if !ok || price > huntCheapFuelAllIn {
			return
		}
		where = fmt.Sprintf("at %s (%.0f cr a unit with tax)", st.CurrentPOI, price)
	}
	fuel, maxFuel := st.GetFuel()
	if maxFuel <= 0 || fuel/maxFuel >= huntHomeRefuelBelow {
		return
	}
	if err := deps.Client.Refuel(ctx); err != nil {
		fmt.Fprintf(out, "hunt[%s]: refuel %s (fuel %d of %d): %v\n", who, where, int(fuel), int(maxFuel), err) //nolint:errcheck
		return
	}
	fmt.Fprintf(out, "hunt[%s]: refuelled %s from %d of %d\n", who, where, int(fuel), int(maxFuel)) //nolint:errcheck
}

// huntBountyTried is when this process last tried to pay a bounty, so a
// refused payment is retried once per board poll and not once per pass.
var huntBountyTried time.Time

// huntPayBounties clears each empire bounty the wallet covers. A bounty is
// unpaid tax (647 cr of Outerrim property tax on pirate-7, 2026-12-07), and
// an empire detains a pilot who docks while owing one (operator, 2026-12-08),
// so it is paid before the credits go on fuel. pay_bounty works anywhere and
// is all-or-nothing per empire.
func huntPayBounties(ctx context.Context, deps HuntDeps, out io.Writer, who string) {
	st := deps.Client.GetState()
	if st == nil {
		return
	}
	now := huntNow(deps)
	if !huntBountyTried.IsZero() && now.Sub(huntBountyTried) < game.SleepMissionBoardPoll {
		return
	}
	credits := int(st.Player.Credits)
	for _, empire := range slices.Sorted(maps.Keys(st.Player.Standings)) {
		owed := st.Player.Standings[empire].OutstandingBounty
		if owed <= 0 || owed > credits {
			continue
		}
		huntBountyTried = now
		if err := deps.Client.PayBounty(ctx, empire, ""); err != nil {
			fmt.Fprintf(out, "hunt[%s]: pay %s bounty of %d: %v\n", who, empire, owed, err) //nolint:errcheck
			continue
		}
		credits -= owed
		fmt.Fprintf(out, "hunt[%s]: paid %s bounty of %d\n", who, empire, owed) //nolint:errcheck
	}
}
