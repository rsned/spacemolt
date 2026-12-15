package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/rsned/spacemolt/pkg/galaxy"
	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/handoff"
	"github.com/rsned/spacemolt/pkg/knowledge"
	"github.com/rsned/spacemolt/pkg/market"
	"github.com/rsned/spacemolt/pkg/navigation"
)

// DefaultHaulPoolLimit caps how many available opportunities a hauler considers.
// GetOpportunities orders by gross_profit DESC, so a small limit returns only the
// highest-gross (and typically most distant) opportunities. With a reposition-distance
// cap (DefaultHaulMaxJumps), nearby-but-lower-gross opportunities must be in the pool or
// the cap would drop the whole pool and the hauler would idle — so the pool is generous.
const DefaultHaulPoolLimit = 500

// DefaultHaulMaxJumps caps how far (in jumps from the hauler's current system) a buy
// station may be for its opportunity to be considered. Repositioning halfway across the
// galaxy for one large payday wastes more time and fuel than several nearby hauls of
// comparable margin, so the fleet nets more from many short hops. 0 in a request means
// "use this default"; the pure ranker treats maxJumps<=0 as no cap (for tests).
const DefaultHaulMaxJumps = 5

// HaulAnyDistanceNet releases DefaultHaulMaxJumps for a single opportunity whose
// net-of-fuel profit clears this bar.
//
// The distance cap's premise -- "several nearby hauls of comparable margin" -- silently
// fails when the available pool concentrates in one region and the fleet is somewhere
// else. Then there is no nearby haul to prefer, every candidate is outside the radius,
// and the cap turns a temporary geographic mismatch into an indefinite idle: the hauler
// cannot earn its way back, because everything that would pay for the trip is beyond the
// radius that lets it see anything at all. Observed live 2026-07-27 with 18 of 21 haulers
// 7-17 jumps from nova_terra_central while all 30 available opportunities bought there.
//
// The bar is deliberately high (the fuel_cell / power_cell / trade_authenticator tier),
// so crossing the galaxy stays exceptional rather than becoming the default and leaving
// the fleet permanently in transit earning nothing. Fuel barely dents this tier -- ~15
// jumps at 8 units and 8 credits/unit is under 1,000 credits against a six-figure gross
// -- so in practice the release tracks gross.
const HaulAnyDistanceNet = 100_000

// haulNearTieFraction: opportunities within this fraction of the top gross profit
// are reordered by proximity/chaining rather than raw profit.
const haulNearTieFraction = 0.10

// Stability boost: a route that has appeared in several consecutive scan cycles is
// durable supply/demand and far likelier to still be there on arrival, so it gets a
// bounded boost to its ranking gross. This is a BOOST, not a filter — a one-shot
// spread still competes, just from behind. Each consecutive cycle adds
// haulStabilityPerCycle, capped at haulStabilityCap cycles (so a streak can lift
// ranking gross by at most +50%, never dwarfing a much larger fresh spread).
const (
	haulStabilityPerCycle = 0.10
	haulStabilityCap      = 5
)

// stabilityBoost maps a cycles_seen streak to a ranking-gross multiplier (1.0 for a
// first sighting, up to 1.5 for a streak at or beyond the cap).
func stabilityBoost(cyclesSeen int) float64 {
	n := cyclesSeen - 1
	if n < 0 {
		n = 0
	}
	if n > haulStabilityCap {
		n = haulStabilityCap
	}
	return 1 + float64(n)*haulStabilityPerCycle
}

// Pre-buy profit gate (see docs/superpowers/specs/2026-06-25-hauler-prebuy-profit-gate.md).
// At buy time the live spread must clear BOTH thresholds or the buy is skipped and the
// row is left claimed. Guards against acting on a stale/collapsed spread (the trader-3
// loss, 2026-06-24: bought 2654, sold 2631).
const (
	haulMinMargin    = 0.03   // (sellBid-liveAsk)/liveAsk
	haulMinNetProfit = 1000.0 // (sellBid-liveAsk)*qty
	// Small-hold ships (CargoCapacity below haulSmallHoldCap) can't move enough units to
	// clear haulMinNetProfit even on fat margins, so they idle on otherwise-good deals
	// (full-log gate analysis 2026-06-26: ~343 rejects were fat margin / net<1000). Until
	// cargo expanders raise their holds, they clear a reduced floor so they close trades.
	haulSmallHoldCap       = 100.0
	haulSmallHoldNetProfit = 250.0
)

// netProfitFloor returns the minimum net profit a haul must clear, reduced for
// small-hold ships that cannot physically move enough units to make haulMinNetProfit.
func netProfitFloor(cargoCap float64) float64 {
	if cargoCap > 0 && cargoCap < haulSmallHoldCap {
		return haulSmallHoldNetProfit
	}
	return haulMinNetProfit
}

// haulGate decides whether to execute a claimed haul given freshly-read station
// prices. It takes the live ask at the buy station and the latest bid at the sell
// station, sizes the buy on the live ask, and requires the live spread — net of the
// haul-leg fuel cost (fuelCost; the approach leg is a sunk cost, the hauler is
// already docked at the buy station) — to clear BOTH haulMinMargin and
// haulMinNetProfit. ok is false (with a human-readable reason) when a price is
// missing, the buy is unaffordable, or the spread is too thin.
//
// asks is the ascending ask ladder for opp.ItemID at opp.FromStationID (from
// OpportunityStore.GetAskLadder, best-effort — a fetch failure or empty book is
// passed as nil/empty). When non-empty, the intended qty (sized on best-ask) is
// depth-walked via market.CostToAcquire and the gate re-prices on the volume-weighted
// average fill instead of top-of-book, so a thin book past the first level rejects
// (or would size down) rather than assuming best-ask holds for the whole quantity.
// A nil/empty ladder falls back to the pre-existing best-ask-only behavior — no
// worse than before this hardening when the ladder is unavailable.
func haulGate(opp market.ArbitrageOpportunity, prices []market.ItemStationPrice, cargoFree, cargoCap, credits, fuelCost float64, asks []market.AskLevel) (qty, liveAsk, sellBid float64, ok bool, reason string) {
	var haveAsk, haveBid bool
	for _, p := range prices {
		if p.StationID == opp.FromStationID && p.HasSell {
			liveAsk, haveAsk = p.BestAsk, true
		}
		if p.StationID == opp.ToStationID && p.HasBuy {
			sellBid, haveBid = p.BestBid, true
		}
	}
	// A consigned route has no buy leg: the goods are already ours at the
	// source, so there is no ask to read and nothing to pay for. It is still
	// gated on real demand at the destination, like any other row.
	if opp.IsConsigned() {
		if !haveBid {
			return 0, 0, sellBid, false, "no live bid at sell station"
		}
		qty = sizeConsigned(opp, cargoFree)
		if qty < 1 {
			return qty, 0, sellBid, false, fmt.Sprintf("nothing consigned to load (qty=%.0f)", qty)
		}
		net := sellBid*qty - fuelCost
		if floor := netProfitFloor(cargoCap); net < floor {
			return qty, 0, sellBid, false,
				fmt.Sprintf("net %.0f below floor %.0f", net, floor)
		}

		return qty, 0, sellBid, true, ""
	}
	if !haveAsk || liveAsk <= 0 {
		return 0, liveAsk, sellBid, false, "no live ask at buy station"
	}
	if !haveBid {
		return 0, liveAsk, sellBid, false, "no live bid at sell station"
	}
	// Keep the haul leg's fuel money out of the buy: sizing on the whole
	// wallet left trucker-07 with 1 credit after a 20,000 buy at Mera
	// Sanctum, unable to refuel for the 18-jump delivery (2026-11-10).
	qty = sizeBuy(opp, cargoFree, max(credits-fuelCost, 0), liveAsk)
	if qty < 1 {
		return qty, liveAsk, sellBid, false, fmt.Sprintf("unaffordable/no cargo (qty=%.0f)", qty)
	}
	if len(asks) > 0 {
		_, filled, avgAsk, enough := market.CostToAcquire(asks, qty)
		if !enough || filled <= 0 || avgAsk <= 0 {
			return qty, avgAsk, sellBid, false, "insufficient ask depth at buy station"
		}
		liveAsk = avgAsk // gate margin/net on the real fill price, not top-of-book
	}
	margin := (sellBid - liveAsk) / liveAsk
	net := (sellBid-liveAsk)*qty - fuelCost
	floor := netProfitFloor(cargoCap)
	if margin < haulMinMargin || net < floor {
		return qty, liveAsk, sellBid, false, fmt.Sprintf("spread too thin (margin=%.1f%%, net=%.0f after fuel=%.0f, floor=%.0f)", margin*100, net, fuelCost, floor)
	}
	return qty, liveAsk, sellBid, true, ""
}

// buildNameToID maps a system reference (as carried by arbitrage rows) to a system
// id from the KB; the jump graph keys on ids. market.db's stations.system_name is
// inconsistent — some rows store the display name ("Sol"), others the id form
// ("alpha_centauri") — so every system is indexed under BOTH its display name and
// its id (id→id is identity), letting an opportunity resolve either way. Last write
// wins on the (rare) duplicate key.
func buildNameToID(systems []knowledge.System) map[string]string {
	m := make(map[string]string, len(systems)*2)
	for _, s := range systems {
		if s.ID != "" {
			m[s.ID] = s.ID
		}
		if s.Name != "" {
			m[s.Name] = s.ID
		}
	}
	return m
}

// buildStrongholdRefs returns the set of system references (both display name and
// id, mirroring buildNameToID's dual keying) that are pirate strongholds. A hauler
// with no pirate standing is destroyed at a stronghold, so a lucrative standing buy
// order there — Crix Stronghold posts fat fuel_cell/salvage_metal orders — must never
// be claimed as a haul destination. shuttle.go excludes strongholds the same way.
func buildStrongholdRefs(systems []knowledge.System) map[string]bool {
	m := make(map[string]bool, len(systems))
	for _, s := range systems {
		if !s.IsStronghold {
			continue
		}
		if s.ID != "" {
			m[s.ID] = true
		}
		if s.Name != "" {
			m[s.Name] = true
		}
	}
	return m
}

// strongholdRefsFor returns the stronghold system references THIS agent must
// avoid, which is all of them until it holds the pirate unlock and none of them
// afterwards.
//
// The guard below was written when no agent could dock at a stronghold, so it
// applied to everyone. That is now a real cost: on 2026-08-12 the three most
// valuable opportunities on the board were stronghold-destined (144,480 /
// 123,280 / 81,360), and strongholds carried 25% of available gross from 16% of
// the rows at 1.8x the average margin -- from just two of nine strongholds,
// both lit up that day. Eleven agents can dock there safely.
//
// Capability is read from the LIVE standings rather than a roster flag, so an
// agent that banks the unlock mid-run picks it up on the next pass and one that
// somehow loses it is guarded again immediately.
//
// A state we cannot read is treated as LOCKED. Assuming a capability we cannot
// see is exactly how a hauler flies into a stronghold that destroys it, and the
// asymmetry is stark: guessing locked costs one skipped route, guessing
// unlocked costs the ship and its cargo.
func strongholdRefsFor(st *game.State, systems []knowledge.System) map[string]bool {
	if smugglingUnlocked(st) {
		return nil
	}

	return buildStrongholdRefs(systems)
}

// dropStrongholdPrices removes candidate markets sitting in a pirate stronghold,
// returning the survivors and the distinct stronghold references dropped (for
// logging). An empty stronghold set is a no-op — an agent holding the pirate
// unlock may trade there, and those markets are the richest on the board.
//
// This is the re-route's counterpart to dropStrongholdOpps. The claimed
// opportunity is filtered when it is picked, but haulSellLeg re-routes to a
// fresh market mid-haul when demand at the destination thins, and that
// replacement used to skip every stronghold check: haulFindReroute ranks purely
// on realizable proceeds. A stronghold market prices well precisely BECAUSE
// nobody safely trades there, so the re-route was drawn to the most dangerous
// destination available and flew agents that cannot dock there into being
// attacked on sight. Six of the haul fleet's twelve recorded ship losses are at
// zaniah; salvager-4 and salvager-9 were re-routed to it ten seconds apart on
// 2026-08-19 and died 100 seconds apart.
//
// Keyed by both system id and name because buildStrongholdRefs registers both:
// 7 strongholds are dual-named between base id and poi id, so an id-only match
// silently misses them.
func dropStrongholdPrices(prices []market.BestPrice, strongholds map[string]bool) (kept []market.BestPrice, dropped []string) {
	if len(strongholds) == 0 {
		return prices, nil
	}
	kept = make([]market.BestPrice, 0, len(prices))
	seen := make(map[string]bool)
	for _, p := range prices {
		ref := ""
		switch {
		case p.SystemID != "" && strongholds[p.SystemID]:
			ref = p.SystemID
		case p.SystemName != "" && strongholds[p.SystemName]:
			ref = p.SystemName
		}
		if ref == "" {
			kept = append(kept, p)
			continue
		}
		if !seen[ref] {
			seen[ref] = true
			dropped = append(dropped, ref)
		}
	}
	return kept, dropped
}

// dropStrongholdOpps removes opportunities whose buy- or sell-system is a pirate
// stronghold, returning the survivors and the distinct stronghold system references
// that were dropped (for logging). An empty stronghold set is a no-op. Both legs are
// checked: a hauler must travel to the buy system to load and the sell system to
// unload, so either being a stronghold is fatal.
// dropContrabandOpps removes opportunities for contraband items (KB category
// "contraband"), returning the survivors and the distinct items dropped. It is
// applied only to haulers without smuggling clearance: customs fines and
// seizures, plus markets that refuse the goods, made those runs pure loss
// (trader-5, 0.42M in the week to 2026-12-15). An item the KB does not know is
// kept, as contrabandAboard does.
func dropContrabandOpps(ctx context.Context, kb knowledge.Base, opps []market.ArbitrageOpportunity) (kept []market.ArbitrageOpportunity, dropped []string) {
	verdict := map[string]bool{}
	for _, o := range opps {
		bad, seen := verdict[o.ItemID]
		if !seen {
			it, err := kb.GetItem(ctx, o.ItemID)
			bad = err == nil && it != nil && it.Category == "contraband"
			verdict[o.ItemID] = bad
			if bad {
				dropped = append(dropped, o.ItemID)
			}
		}
		if !bad {
			kept = append(kept, o)
		}
	}
	return kept, dropped
}

func dropStrongholdOpps(opps []market.ArbitrageOpportunity, strongholds map[string]bool) (kept []market.ArbitrageOpportunity, dropped []string) {
	if len(strongholds) == 0 {
		return opps, nil
	}
	kept = make([]market.ArbitrageOpportunity, 0, len(opps))
	seen := make(map[string]bool)
	for _, o := range opps {
		switch {
		case strongholds[o.ToSystemName]:
			if !seen[o.ToSystemName] {
				seen[o.ToSystemName] = true
				dropped = append(dropped, o.ToSystemName)
			}
		case strongholds[o.FromSystemName]:
			if !seen[o.FromSystemName] {
				seen[o.FromSystemName] = true
				dropped = append(dropped, o.FromSystemName)
			}
		default:
			kept = append(kept, o)
		}
	}
	return kept, dropped
}

// rankedOpp pairs an opportunity with its resolved routing facts.
type rankedOpp struct {
	opp       market.ArbitrageOpportunity
	buySysID  string
	sellSysID string // "" if unresolved
	jumps     int    // current -> buySys (approach leg)
	haulJumps int    // buySys -> sellSys (-1 = unmeasured/unresolved)
	chain     bool   // sellSys at/adjacent to another opp's buySys
}

// RankHaulOpportunities orders available opportunities best-first for a hauler at
// currentSystemID. Primary order is net-of-fuel profit descending — gross profit minus
// the fuel cost of the approach leg (current->buy) and the haul leg (buy->sell), priced
// at fuelPerJump*priceOf(buy station) — lifted by the route's stability boost.
// fuelPerJump<=0 or a nil priceOf disables the fuel model (net == effective gross), the
// graceful-degradation path for callers with no fuel data. Opportunities within
// haulNearTieFraction of the top net are instead ordered by reposition cost (jumps
// current->buy), then a chaining bonus (sell at/adjacent to another opp's buy), then
// id. Opportunities whose buy-system name does not resolve to a known system id, or
// whose buy-system is unreachable, are dropped. When maxJumps > 0, any opportunity
// whose buy-system is more than maxJumps from currentSystemID is also dropped (maxJumps
// <= 0 disables the cap) — UNLESS its net-of-fuel profit clears HaulAnyDistanceNet, which
// releases the cap for that one opportunity so a fat-tier run is never abandoned merely
// for being far. Independently, any opportunity whose haul leg (buy->sell) exceeds
// HaulMaxHaulJumps is dropped as a hard backstop, regardless of maxJumps or the release.
func RankHaulOpportunities(opps []market.ArbitrageOpportunity, currentSystemID string, nameToID map[string]string, graph navigation.JumpGraph, maxJumps int, fuelPerJump int, priceOf func(stationID string) float64) []market.ArbitrageOpportunity {
	resolved := make([]rankedOpp, 0, len(opps))
	buyTargets := make([]string, 0, len(opps))
	for _, o := range opps {
		buyID, ok := nameToID[o.FromSystemName]
		if !ok || buyID == "" {
			continue // can't route to the buy station
		}
		resolved = append(resolved, rankedOpp{opp: o, buySysID: buyID, sellSysID: nameToID[o.ToSystemName]})
		buyTargets = append(buyTargets, buyID)
	}
	if len(resolved) == 0 {
		return nil
	}

	dist := navigation.BFSJumps(graph, currentSystemID, buyTargets)

	// netOfFuel is gross minus the fuel for both legs (approach + haul), priced at the buy
	// station. Deliberately carries NO stability boost: a streak is a ranking convenience
	// and must not by itself unlock a cross-galaxy trip.
	netOfFuel := func(r rankedOpp) float64 {
		if fuelPerJump <= 0 || priceOf == nil {
			return r.opp.GrossProfit
		}
		jumps := r.jumps
		if r.haulJumps > 0 {
			jumps += r.haulJumps
		}
		return r.opp.GrossProfit - float64(jumps*fuelPerJump)*priceOf(r.opp.FromStationID)
	}

	reach := make([]rankedOpp, 0, len(resolved))
	for _, r := range resolved {
		d, ok := dist[r.buySysID]
		if !ok || d >= navigation.RouteInf {
			continue
		}
		tooFar := maxJumps > 0 && d > maxJumps
		// Cheap pre-filter: fuel only ever subtracts, so gross bounds net from above. A
		// too-far opportunity that cannot clear the release bar even at full gross is
		// dropped here, before paying for the haul-leg BFS below.
		if tooFar && r.opp.GrossProfit < HaulAnyDistanceNet {
			continue
		}
		r.jumps = d
		// Haul leg (buy->sell): measure when the sell system resolves and is reachable.
		// Drop candidates whose haul leg exceeds the hard backstop. Leave haulJumps=-1
		// (unmeasured) when the sell system is unknown/unreachable — never dropped, no fuel.
		r.haulJumps = -1
		if r.sellSysID != "" {
			hd := navigation.BFSJumps(graph, r.buySysID, []string{r.sellSysID})
			if hj, hok := hd[r.sellSysID]; hok && hj < navigation.RouteInf {
				if hj > HaulMaxHaulJumps {
					continue
				}
				r.haulJumps = hj
			}
		}
		// Distance cap, applied only now that the whole trip can be priced: a fat-tier
		// opportunity is worth crossing the galaxy for even though a mid-tier one is not.
		if tooFar && netOfFuel(r) < HaulAnyDistanceNet {
			continue
		}
		reach = append(reach, r)
	}
	if len(reach) == 0 {
		return nil
	}

	for i := range reach {
		reach[i].chain = sellChains(reach[i], reach, graph)
	}

	// effNet is the ranking value: net of both legs' fuel, lifted by the stability streak.
	effNet := func(r rankedOpp) float64 {
		return netOfFuel(r) * stabilityBoost(r.opp.CyclesSeen)
	}

	maxNet := 0.0
	for _, r := range reach {
		if v := effNet(r); v > maxNet {
			maxNet = v
		}
	}
	threshold := maxNet * (1 - haulNearTieFraction)

	band := make([]rankedOpp, 0, len(reach))
	rest := make([]rankedOpp, 0, len(reach))
	for _, r := range reach {
		if effNet(r) >= threshold {
			band = append(band, r)
		} else {
			rest = append(rest, r)
		}
	}

	sort.SliceStable(band, func(i, j int) bool {
		if band[i].jumps != band[j].jumps {
			return band[i].jumps < band[j].jumps
		}
		if band[i].chain != band[j].chain {
			return band[i].chain // chaining opp sorts first
		}
		if band[i].opp.CyclesSeen != band[j].opp.CyclesSeen {
			return band[i].opp.CyclesSeen > band[j].opp.CyclesSeen // durable route first
		}
		return band[i].opp.ID < band[j].opp.ID
	})
	sort.SliceStable(rest, func(i, j int) bool {
		if ni, nj := effNet(rest[i]), effNet(rest[j]); ni != nj {
			return ni > nj
		}
		if rest[i].jumps != rest[j].jumps {
			return rest[i].jumps < rest[j].jumps
		}
		return rest[i].opp.ID < rest[j].opp.ID
	})

	out := make([]market.ArbitrageOpportunity, 0, len(reach))
	for _, r := range band {
		out = append(out, r.opp)
	}
	for _, r := range rest {
		out = append(out, r.opp)
	}
	return out
}

// sellChains reports whether r's sell-system is at or within one jump of any OTHER
// opportunity's buy-system (so the next run starts near r's drop-off).
func sellChains(r rankedOpp, all []rankedOpp, graph navigation.JumpGraph) bool {
	if r.sellSysID == "" {
		return false
	}
	for _, other := range all {
		if other.opp.ID == r.opp.ID {
			continue
		}
		if other.buySysID == r.sellSysID {
			return true
		}
		for _, nb := range graph[r.sellSysID] {
			if nb == other.buySysID {
				return true
			}
		}
	}
	return false
}

// sizeBuy returns how many units to buy: the opportunity quantity, capped by free
// cargo space and by what credits afford at askEach. Returns 0 when nothing is
// affordable or askEach is non-positive.
// TODO(logistics): cargoFree is treated as a unit count; per-unit item volume
// is not modeled (deferred with the spec's logistics-realism phase).
// sizeConsigned caps a consigned load by the hold alone. Credits are
// irrelevant -- there is nothing to buy -- so a broke hauler must still be
// able to run one, and that is the point of the separate path.
func sizeConsigned(opp market.ArbitrageOpportunity, cargoFree float64) float64 {
	qty := opp.Quantity
	if cargoFree < qty {
		qty = cargoFree
	}
	if qty < 0 {
		qty = 0
	}

	return qty
}

func sizeBuy(opp market.ArbitrageOpportunity, cargoFree, credits, askEach float64) float64 {
	if askEach <= 0 {
		return 0
	}
	qty := opp.Quantity
	if cargoFree < qty {
		qty = cargoFree
	}
	if affordable := math.Floor(credits / askEach); affordable < qty {
		qty = affordable
	}
	if qty < 0 {
		qty = 0
	}
	return qty
}

// OpportunityStore is the subset of *market.Collector the hauler needs. Defining it
// here keeps the engine testable with a fake and leaves pkg/market unmodified.
type OpportunityStore interface {
	GetOpportunities(ctx context.Context, status string, limit int) ([]market.ArbitrageOpportunity, error)
	GetClaimedByAgent(ctx context.Context, agentID string) ([]market.ArbitrageOpportunity, error)
	ClaimOpportunity(ctx context.Context, id int, agentID string) (bool, error)
	ReleaseOpportunity(ctx context.Context, id int, agentID string) (bool, error)
	CompleteOpportunity(ctx context.Context, id int, agentID string) (bool, error)
	ScanArbitrage(ctx context.Context, opts market.ScanOptions) (market.ScanResult, error)
	AdmitConsignClaim(ctx context.Context, book market.BookKey, candidates []market.BookCandidate, agentID string, wantUnits float64, expiresIn time.Duration) (market.AdmitResult, error)
	AdmitBookClaim(ctx context.Context, book market.BookKey, candidates []market.BookCandidate, agentID string, capN int, expiresIn time.Duration) (market.AdmitResult, error)
	SettleBookClaim(ctx context.Context, claimID int64, agentID string, boughtUnits float64) error
	CompleteBookClaim(ctx context.Context, claimID int64, agentID string) error
	ReleaseBookClaim(ctx context.Context, claimID int64, agentID string) error
	GetActiveBookClaim(ctx context.Context, itemID, fromStation, agentID string) (int64, bool, error)
	InvalidateBook(ctx context.Context, itemID, fromStation, agentID, reason string) error
	MarkUnbuyable(ctx context.Context, itemID, agentID, reason string) error
	ReapExpiredBookClaims(ctx context.Context) (int, error)
	GetItemStationPrices(ctx context.Context, itemID string) ([]market.ItemStationPrice, error)
	GetAskLadder(ctx context.Context, itemID, stationID string) ([]market.AskLevel, error)
	GetStationOrders(ctx context.Context, stationID, itemID string) ([]market.Order, error)
	FindBestPrices(ctx context.Context, itemID, side string, limit int) ([]market.BestPrice, error)
	RecordHaulResult(ctx context.Context, r market.HaulResult) error
	LastBuyCost(ctx context.Context, agentID, itemID string) (float64, bool, error)
}

// loadAvailable returns available opportunities, running one ScanArbitrage to
// refresh the pool when it is empty (haulers are the periodic scan trigger). Scan
// uses default options; it is idempotent under the write lock, so a redundant scan
// from concurrent haulers is harmless.
func loadAvailable(ctx context.Context, store OpportunityStore, limit int) ([]market.ArbitrageOpportunity, error) {
	// Free cap slots held by book claims whose hauler died mid-run (best-effort; the
	// cap count already ignores expired rows, so a reap failure is non-fatal).
	if _, err := store.ReapExpiredBookClaims(ctx); err != nil {
		_ = err // non-fatal: stale rows still age out of the cap count via expires_at
	}
	opps, err := store.GetOpportunities(ctx, "available", limit)
	if err != nil {
		return nil, fmt.Errorf("haul: get opportunities: %w", err)
	}
	if len(opps) > 0 {
		return opps, nil
	}
	// Zero-value options inherit the scanner's defaults (MinProfit/MinPrice/Limit);
	// hauler thresholds track whatever the scanner team sets.
	if _, err = store.ScanArbitrage(ctx, market.ScanOptions{}); err != nil {
		return nil, fmt.Errorf("haul: scan arbitrage: %w", err)
	}
	opps, err = store.GetOpportunities(ctx, "available", limit)
	if err != nil {
		return nil, fmt.Errorf("haul: get opportunities (post-scan): %w", err)
	}
	return opps, nil
}

// claimBest claims the first opportunity in ranked order still available. ok=false
// means every candidate was taken by another hauler first.
func claimBest(ctx context.Context, store OpportunityStore, ranked []market.ArbitrageOpportunity, agentID string) (market.ArbitrageOpportunity, bool, error) {
	for _, o := range ranked {
		ok, err := store.ClaimOpportunity(ctx, o.ID, agentID)
		if err != nil {
			return market.ArbitrageOpportunity{}, false, fmt.Errorf("haul: claim %d: %w", o.ID, err)
		}
		if ok {
			return o, true, nil
		}
	}
	return market.ArbitrageOpportunity{}, false, nil
}

// haulBookClaimTTL bounds how long a book claim occupies a cap slot if the hauler
// never settles/releases it (crash mid-run); the reaper frees it after this.
const haulBookClaimTTL = 6 * time.Hour

// bookCap is the number of concurrent haulers a book can supply: one ship-load per
// claimant, ceil(source depth / ship cargo). Always >= 1.
func bookCap(sourceUnits, cargoCap float64) int {
	if cargoCap < 1 || sourceUnits <= 0 {
		return 1
	}
	return max(1, int(math.Ceil(sourceUnits/cargoCap)))
}

// bookKey groups ranked opportunities by their book (item + source station).
type bookKey struct {
	item, from string
	consigned  bool
}

// claimBestBook walks ranked opportunities book-by-book (best-first) and admits the
// hauler onto the first book with a free cap slot, letting AdmitBookClaim assign a
// fanned-out destination. Books already attempted this pass are skipped. ok=false means
// every reachable book was at capacity or fully claimed.
//
// A consigned book is admitted on units instead: its stock is finite and shared by
// every route, so the claim reserves one hold's worth and the returned route is sized
// to the reservation. sizeOf gives an item's cargo size; nil means 1.
func claimBestBook(ctx context.Context, store OpportunityStore, ranked []market.ArbitrageOpportunity, agentID string, cargoCap float64, sizeOf func(string) float64) (market.ArbitrageOpportunity, int64, bool, error) {
	attempted := map[bookKey]bool{}
	for _, top := range ranked {
		bk := bookKey{top.ItemID, top.FromStationID, top.IsConsigned()}
		if attempted[bk] {
			continue
		}
		attempted[bk] = true

		var cands []market.BookCandidate
		var srcUnits float64
		for _, o := range ranked {
			if o.ItemID == bk.item && o.FromStationID == bk.from && o.IsConsigned() == bk.consigned {
				cands = append(cands, market.BookCandidate{OppID: o.ID, ToStationID: o.ToStationID})
				srcUnits = o.SourceUnits // identical across a book's rows
			}
		}
		book := market.BookKey{ItemID: bk.item, FromStationID: bk.from}
		var res market.AdmitResult
		var err error
		if bk.consigned {
			size := 1.0
			if sizeOf != nil {
				size = max(sizeOf(bk.item), 1)
			}
			res, err = store.AdmitConsignClaim(ctx, book, cands, agentID, math.Floor(cargoCap/size), haulBookClaimTTL)
		} else {
			res, err = store.AdmitBookClaim(ctx, book, cands, agentID, bookCap(srcUnits, cargoCap), haulBookClaimTTL)
		}
		if err != nil {
			return market.ArbitrageOpportunity{}, 0, false, fmt.Errorf("haul: admit book %s/%s: %w", bk.item, bk.from, err)
		}
		if !res.OK {
			continue // book full or all rows claimed; try the next book
		}
		for _, o := range ranked {
			if o.ID == res.OppID {
				if bk.consigned {
					o.Quantity = res.Units
				}
				return o, res.ClaimID, true, nil
			}
		}
	}
	return market.ArbitrageOpportunity{}, 0, false, nil
}

// compile-time check that the real collector satisfies the engine's store.
var _ OpportunityStore = (*market.Collector)(nil)

// HaulDeps are the injected collaborators for one Haul step.
type HaulDeps struct {
	Client    game.GameClient
	KB        knowledge.Base
	Market    OpportunityStore
	Out       io.Writer // nil -> io.Discard
	AgentID   string    // claim owner
	PoolLimit int       // 0 -> DefaultHaulPoolLimit
	MaxJumps  int       // 0 -> DefaultHaulMaxJumps; reposition-distance cap (jumps) to a buy station
	// RecaptureBuyMarket refreshes the current (buy) station's market into the store
	// so the pre-buy gate prices against a real-time ask. nil skips the live capture
	// (tests seed prices directly via the store).
	RecaptureBuyMarket func(ctx context.Context) error
	// Now returns the current wall-clock time (nil -> time.Now). Injected for deterministic tests.
	Now func() time.Time
	// Treasury rate-limits faction-treasury rescue withdrawals across haul passes
	// (held per worker process). nil disables the rescue path.
	Treasury *treasuryRescue
	// FuelPrices supplies captured station fuel prices for net-of-fuel ranking and
	// gating. nil disables fuel accounting (ranking/gating fall back to gross-only).
	FuelPrices FuelPriceSource
	// SetActivity publishes a short human-readable "current activity" string for
	// the fleet status page (nil in tests). Best-effort; set when a haul is
	// claimed, cleared ("") when the pass finds no work.
	SetActivity func(string)
	// Desert tracks consecutive dry passes so a hauler parked where the board has
	// nothing widens its search and, failing that, relocates to an empire capital.
	// Held per worker process alongside Treasury; nil disables the escape and keeps
	// the fixed radius, which is what every non-haul caller wants.
	Desert *haulDesert
	// NominateForUnlock offers this hauler for a loan to the unlock fleet after a
	// delivery lands it in nebula space without the pirate unlock — the one place
	// the chain is cheap to run. nil disables the whole path, which is the default
	// for every fleet that is not haul.
	NominateForUnlock func(ctx context.Context, stationID, systemID string) error
	// Handoff is the shared stock-handoff queue a consigned route's gift
	// travels through: the hauler requests it on claim, the collector's
	// HandoffPass fulfills it. nil makes every consigned route unrunnable.
	Handoff *handoff.Queue
}

// haulActivityLabel renders a claimed opportunity as the status-page activity line,
// capping the shown quantity to what the ship will actually attempt (min of ship cargo
// and book depth) alongside the book's total source depth, so it never shows a
// physically impossible order-book quantity.
// haulCargoCap reads the active hull's cargo capacity, 0 when state is
// unreadable (which haulActivityLabel treats as "no slice cap known").
func haulCargoCap(deps HaulDeps) float64 {
	if deps.Client == nil {
		return 0
	}
	if st := deps.Client.GetState(); st != nil {
		return st.Ship.CargoCapacity
	}
	return 0
}

func haulActivityLabel(opp market.ArbitrageOpportunity, cargoCap float64) string {
	item := opp.ItemName
	if item == "" {
		item = opp.ItemID
	}
	from := opp.FromStationName
	if from == "" {
		from = opp.FromStationID
	}
	to := opp.ToStationName
	if to == "" {
		to = opp.ToStationID
	}
	slice := opp.SourceUnits
	if cargoCap > 0 && cargoCap < slice {
		slice = cargoCap
	}
	return fmt.Sprintf("Opportunity #%d · buying up to %.0f of %.0f %s · %s → %s",
		opp.ID, slice, opp.SourceUnits, item, from, to)
}

// haulMetrics accumulates per-leg stamps (wall + game tick) and pricing across one fresh
// haul, for a haul_results row written on completion. A nil *haulMetrics (resumed hauls,
// where earlier legs happened in a prior process) disables recording.
type haulMetrics struct {
	jumps                                   int
	buyPrice, sellPrice, qty                float64
	claimedAt, arrivedSrcAt, boughtAt       time.Time
	arrivedDstAt, soldAt                    time.Time
	claimedTick, arrivedSrcTick, boughtTick int64
	arrivedDstTick, soldTick                int64
}

func haulNow(deps HaulDeps) time.Time {
	if deps.Now != nil {
		return deps.Now()
	}
	return time.Now()
}

func haulTick(deps HaulDeps) int64 {
	if st := deps.Client.GetState(); st != nil {
		return st.GetTick()
	}
	return 0
}

// rfc formats t as a UTC RFC3339 string for a haul_results leg stamp.
func rfc(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// Haul performs one hauling step: load available opportunities (scanning if the
// pool is empty), rank them for the current system, claim the best reachable one,
// and run it (buy -> transit -> sell -> complete). On any mid-run failure it logs
// and returns nil so the worker idles and retries; the claimed row is left claimed
// (harmless — the spread regenerates on the next scan).
func Haul(ctx context.Context, deps HaulDeps) error {
	out := deps.Out
	if out == nil {
		out = io.Discard
	}
	// Clear last pass's activity up front so the idle-return paths (no opps, all
	// claimed, stronghold-only) report blank; the claim site below sets it.
	publishActivity(deps.SetActivity, "")
	// A disconnected worker cannot buy, sell, or route. Claiming a book now would
	// only churn it: every FindRoute/command fails instantly with a transport
	// "not connected" error (no network round-trip), so the claim→fail→release
	// cycle spins the book-claim table thousands of times a minute during a
	// reconnect. Skip the pass; the standing loop's idle interval paces the retry
	// and the reconnect gate restores the connection.
	if !deps.Client.IsConnected() {
		fmt.Fprintln(out, "haul: game connection down; skipping pass until reconnected") //nolint:errcheck
		return nil
	}
	if deps.Market == nil {
		fmt.Fprintln(out, "haul: market collector not configured; skipping") //nolint:errcheck
		return nil
	}
	if deps.KB == nil {
		fmt.Fprintln(out, "haul: no knowledge base; skipping") //nolint:errcheck
		return nil
	}
	limit := deps.PoolLimit
	if limit <= 0 {
		limit = DefaultHaulPoolLimit
	}
	maxJumps := deps.MaxJumps
	if maxJumps <= 0 {
		maxJumps = DefaultHaulMaxJumps
	}
	// A hauler in an opportunity desert searches wider each patience window; the
	// radius snaps back the moment it claims anything.
	baseJumps := maxJumps
	maxJumps = deps.Desert.radius(baseJumps)
	state := deps.Client.GetState()
	if state == nil || state.System.ID == "" {
		fmt.Fprintln(out, "haul: current system unknown; skipping") //nolint:errcheck
		return nil
	}
	current := state.System.ID

	systems, err := deps.KB.GetSystems(ctx)
	if err != nil {
		return fmt.Errorf("haul: get systems: %w", err)
	}
	conns, err := deps.KB.GetConnections(ctx)
	if err != nil {
		return fmt.Errorf("haul: get connections: %w", err)
	}
	nameToID := buildNameToID(systems)
	// Per-agent: an agent holding the pirate unlock may work stronghold routes,
	// which are the richest on the board. Everyone else still avoids them.
	strongholds := strongholdRefsFor(deps.Client.GetState(), systems)
	if len(strongholds) == 0 {
		fmt.Fprintln(out, "haul: pirate unlock held; stronghold routes are in play this pass") //nolint:errcheck
	}
	// Wildlife/hostile danger zones apply to EVERYONE: no unlock makes a
	// kill zone safe. Unioned with the (per-agent) stronghold set, the pair
	// gates claim-resume, endpoint drops, and route-safety below.
	hazards := unionRefs(strongholds, dangerRefsFor(ctx, deps.KB, out))
	graph := navigation.JumpGraphFromConnections(conns)

	// Danger-aware galaxy graph for stranded-worker recovery + route-safety checks.
	// Best-effort: on a build failure, fall back to the legacy (danger-blind) path so
	// hauling is never blocked by a graph hiccup.
	galGraph := &galaxy.GalaxyGraph{}
	if gerr := galGraph.BuildFromDB(ctx, deps.KB); gerr != nil {
		fmt.Fprintf(out, "haul: galaxy graph build failed: %v; recovery + route-safety disabled this pass\n", gerr) //nolint:errcheck
		galGraph = nil
	}

	// Per-pass fuel model for net-of-fuel ranking/gating. Probe fuel_per_jump once
	// (ship-constant, tick-free) via any reachable neighbor of current.
	probeTarget := ""
	for _, nb := range graph[current] {
		probeTarget = nb
		break
	}
	fuelPerJump := haulFuelPerJump(ctx, deps.Client, probeTarget)
	priceOf := buildPriceOf(ctx, deps.FuelPrices)
	fuel := haulFuel{perJump: fuelPerJump, priceOf: priceOf, graph: graph, avoid: hazards}

	// Resume before claiming anything new: if this agent already holds a claim (its
	// process restarted mid-haul, leaving the in-memory active opp behind but the claim
	// row intact), finish that haul first. runClaimedHaul skips the buy leg when the
	// goods are already aboard, so a resumed haul continues to its sell leg. The
	// distance cap does not apply here — once claimed (and possibly bought) the haul is
	// committed regardless of how far the legs are.
	held, err := deps.Market.GetClaimedByAgent(ctx, deps.AgentID)
	if err != nil {
		return fmt.Errorf("haul: get claimed: %w", err)
	}
	if len(held) > 0 {
		// A claim made before the stronghold guard (or carried across a restart) must
		// not be resumed into a stronghold — abandon it and fall through to liquidate
		// any cargo aboard and re-evaluate against safe opportunities.
		if hazards[held[0].ToSystemName] || hazards[held[0].FromSystemName] {
			return abandonClaim(ctx, deps, out, held[0], "stronghold or danger-zone destination")
		}
		// An EXPIRED claim must not be resumed. The sweep only expires rows in the
		// available pool, so a claim held by a stopped or quarantined agent sits in
		// 'claimed' indefinitely with its stale prices — and the resume path would
		// fly the agent back to the destination that stranded it in the first place.
		// Live 2026-08-14/15: explorer-1 and trader-10 were released from quarantine
		// and each immediately resumed a two-day-old claim straight back into the
		// stronghold it had just been towed out of. Release it and re-evaluate
		// against the live board instead.
		if haulClaimExpired(held[0], haulNow(deps)) {
			return abandonClaim(ctx, deps, out, held[0], fmt.Sprintf("claim expired %s", held[0].ExpiresAt))
		}
		fmt.Fprintf(out, "haul: resuming claimed opp %d (%s)\n", held[0].ID, held[0].ItemID) //nolint:errcheck
		// Republish the activity label. Haul clears it up front each pass so the
		// idle-return paths read blank, and only the fresh-claim site below set it
		// again -- so the label died the moment the buy leg finished and the run
		// switched to this resume path, which is every pass of a multi-jump haul
		// but the first. A loaded hauler then looked identical to an idle one on
		// the board (hauler-0, 1900/1900 aboard, blank; 2026-09-19).
		publishActivity(deps.SetActivity, haulActivityLabel(held[0], haulCargoCap(deps)))
		// Recover the book-claim id so a resumed completion still frees the cap slot
		// (0 when none is found — safe: the >0 guards degrade to TTL cleanup).
		resumedClaimID, _, gerr := deps.Market.GetActiveBookClaim(ctx, held[0].ItemID, held[0].FromStationID, deps.AgentID)
		if gerr != nil {
			fmt.Fprintf(out, "haul: resume book-claim lookup failed: %v\n", gerr) //nolint:errcheck
		}
		return runClaimedHaul(ctx, deps, out, held[0], nameToID, nil, fuel, resumedClaimID)
	}

	// Recovery: a claimless hauler stranded in a system with no accessible station of
	// its own cannot trade, refuel, or deposit there — it just idles and burns
	// restarts (e.g. salvager-5 in Struve 1321, a station-less Lawless dead-end).
	// Route it out to the nearest stronghold-free station before evaluating any
	// opportunities. Runs after the claim-resume above so a committed haul is never
	// interrupted.
	if galGraph != nil {
		if rescued, rerr := haulRecoverIfStranded(ctx, deps, out, galGraph, current, systems); rerr != nil {
			fmt.Fprintf(out, "haul: recovery check error: %v\n", rerr) //nolint:errcheck
		} else if rescued {
			return nil
		}
	}

	// A gift this hauler never collected is stranded in its storage at the source,
	// out of the offer and out of every route. Take it back before new work.
	if recoverConsignGifts(ctx, deps, out, func(c context.Context, id string) (string, string, error) {
		return resolveBase(c, deps.KB, id)
	}) {
		return nil
	}

	// With no active haul, any cargo in the hold is leftover (a prior run's goods) and
	// blocks every buy. Liquidate it first; if it acted this pass, idle and re-evaluate
	// next pass with a freer hold.
	if liquidateCargo(ctx, deps, out) {
		return nil
	}
	if haulDumpLeftovers(ctx, deps, out) {
		return nil
	}

	// Idle with an empty hold: a low wallet now is genuine fumes (not capital tied
	// up in cargo), so this is the safe point to pull a treasury rescue before the
	// next buy leg.
	deps.Treasury.maybe(ctx, deps.Client, out, haulNow(deps))

	opps, err := loadAvailable(ctx, deps.Market, limit)
	if err != nil {
		return err
	}
	if len(opps) == 0 {
		fmt.Fprintln(out, "haul: no opportunities available; idling") //nolint:errcheck
		return haulDesertEscape(ctx, deps, out, graph, systems, current)
	}

	// Broke: a buy run cannot buy, and flying to one burns the tank with no
	// way to refuel (trucker-07 and trucker-04 ran dry this way, 2026-11-11,
	// each needing a fuel rescue). Only consigned runs, which need no capital,
	// stay in play; with none, stay docked and ask the banker.
	// Only while docked: idling in open space would trip the stall watchdog,
	// so an undocked broke hauler still flies its next leg to a station.
	if st := deps.Client.GetState(); st != nil && st.IsDocked() && st.Credits < creditRequestThreshold {
		consigned := opps[:0]
		for _, o := range opps {
			if o.IsConsigned() {
				consigned = append(consigned, o)
			}
		}
		opps = consigned
		if len(opps) == 0 {
			fmt.Fprintf(out, "haul: broke (%.0f credits); no consigned run, idling docked for a credit top-up\n", st.Credits) //nolint:errcheck
			if r, ok := deps.Client.(CreditRequester); ok {
				r.RequestCredits(ctx, fmt.Sprintf("haul: broke (%.0f credits), cannot fund a buy", st.Credits))
			}
			return nil
		}
	}

	// Never route a no-standing hauler into a pirate stronghold, however juicy the
	// standing buy orders posted there look. Drop stronghold-endpoint opportunities
	// before ranking/claiming.
	opps, droppedHazards := dropStrongholdOpps(opps, hazards)
	if len(droppedHazards) > 0 {
		fmt.Fprintf(out, "haul: skipped stronghold/danger-zone destination(s) %s\n", strings.Join(droppedHazards, ", ")) //nolint:errcheck
	}
	if len(opps) == 0 {
		fmt.Fprintln(out, "haul: only stronghold/danger-zone opportunities available; idling") //nolint:errcheck
		return nil
	}

	if !smugglingUnlocked(deps.Client.GetState()) {
		var droppedContraband []string
		opps, droppedContraband = dropContrabandOpps(ctx, deps.KB, opps)
		if len(droppedContraband) > 0 {
			fmt.Fprintf(out, "haul: no smuggling clearance; skipped contraband %s\n", strings.Join(droppedContraband, ", ")) //nolint:errcheck
		}
		if len(opps) == 0 {
			fmt.Fprintln(out, "haul: only contraband opportunities available; idling") //nolint:errcheck
			return nil
		}
	}

	ranked := RankHaulOpportunities(opps, current, nameToID, graph, maxJumps, fuelPerJump, priceOf)
	if len(ranked) == 0 {
		fmt.Fprintf(out, "haul: no opportunities within %d jumps; idling\n", maxJumps) //nolint:errcheck
		return haulDesertEscape(ctx, deps, out, graph, systems, current)
	}

	// Route-safety: drop opportunities whose shortest path — the reposition leg
	// (current->buy) or the haul leg (buy->sell) — crosses a pirate stronghold.
	// dropStrongholdOpps above removed stronghold ENDPOINTS; this removes stronghold
	// WAYPOINTS, the deep-Lawless detours that have stranded and destroyed haulers
	// (the Crix-stronghold route). A stronghold anywhere on the path is a
	// ship-destruction risk no spread justifies.
	if galGraph != nil {
		safe, dropped, blockers := filterStrongholdRoutes(ranked, current, nameToID, galGraph.FindPath, hazards)
		if len(dropped) > 0 {
			fmt.Fprintf(out, "haul: skipped %d opportunity(ies) routing through %s: %s\n", len(dropped), strings.Join(blockers, ", "), strings.Join(dropped, ", ")) //nolint:errcheck
		}
		ranked = safe
		if len(ranked) == 0 {
			fmt.Fprintf(out, "haul: all reachable opportunities route through %s; idling\n", strings.Join(blockers, ", ")) //nolint:errcheck
			return nil
		}
	}

	cargoCap := 0.0
	if st := deps.Client.GetState(); st != nil {
		cargoCap = st.Ship.CargoCapacity
	}
	opp, bookClaimID, ok, err := claimBestBook(ctx, deps.Market, ranked, deps.AgentID, cargoCap,
		func(item string) float64 { return itemUnitSize(ctx, deps.KB, item) })
	if err != nil {
		return err
	}
	if !ok {
		fmt.Fprintln(out, "haul: all candidate books at capacity; idling") //nolint:errcheck
		return nil
	}

	publishActivity(deps.SetActivity, haulActivityLabel(opp, cargoCap))
	// Work found: the drought is over and the radius returns to base.
	deps.Desert.worked()

	m := &haulMetrics{claimedAt: haulNow(deps), claimedTick: haulTick(deps)}
	if buySys := nameToID[opp.FromSystemName]; buySys != "" {
		if sellSys := nameToID[opp.ToSystemName]; sellSys != "" {
			toBuy := navigation.BFSJumps(graph, current, []string{buySys})
			toSell := navigation.BFSJumps(graph, buySys, []string{sellSys})
			m.jumps = toBuy[buySys] + toSell[sellSys]
		}
	}
	return runClaimedHaul(ctx, deps, out, opp, nameToID, m, fuel, bookClaimID)
}

// haulRecoverIfStranded routes the worker to the nearest station it can use when
// it is stranded in a system with no such station of its own -- where it cannot
// trade, refuel, or deposit and would otherwise idle and burn restarts (e.g.
// salvager-5 in Struve 1321, a station-less Lawless dead-end). Returns
// rescued=true when it issued a relocation, so the caller ends the pass and
// re-evaluates next pass.
//
// Which stations count depends on the agent. An agent without the pirate unlock
// gets the query databot uses, which excludes strongholds and non-public
// stations. An agent holding the unlock can dock at a stronghold, so it counts:
// salvager-8 sat at Sheratan's star with 23 fuel looping on an 11-jump route
// beside Thane Keep's fuel desk (2026-11-06), and on 2026-11-03 it was hauled
// off Sable Port, a station it was docked at.
func haulRecoverIfStranded(ctx context.Context, deps HaulDeps, out io.Writer, galGraph *galaxy.GalaxyGraph, current string, systems []knowledge.System) (bool, error) {
	st := deps.Client.GetState()
	unlocked := smugglingUnlocked(st)
	near, err := galaxy.FindNearestStation(ctx, deps.KB, galGraph, current, 1, unlocked)
	if err != nil {
		return false, fmt.Errorf("nearest station: %w", err)
	}
	if len(near) == 0 {
		return false, nil
	}
	// current already has a usable station (Hops 0). Off-station in a stronghold
	// is the one such case that needs help: autopilot refuels only when docked,
	// so a low tank there can never leave.
	if near[0].Hops == 0 || near[0].SystemID == current {
		if !unlocked || st.Doc || !buildStrongholdRefs(systems)[current] {
			return false, nil
		}

		return haulDockAtStronghold(ctx, deps, out, current), nil
	}
	dest := near[0]
	name := dest.SystemName
	if name == "" {
		name = dest.SystemID
	}
	// FindNearestByPOIType never fills NearestResult.POIs for a POI-type
	// lookup, so dest.POIs[0] was always empty and the relocation stopped in
	// open space. Resolve the dockable station the way hunt recovery does.
	station := haulUsableStationPOI(ctx, deps.KB, dest.SystemID, unlocked)
	fmt.Fprintf(out, "haul: stranded in station-less %s; relocating to nearest usable station %s (%s, %d jump(s))\n", current, name, dest.SystemID, dest.Hops) //nolint:errcheck
	if aerr := haulAutopilot(ctx, deps, out, dest.SystemID, station, nil); aerr != nil {
		fmt.Fprintf(out, "haul: relocation transit failed: %v; will retry next pass\n", aerr) //nolint:errcheck
		return true, nil
	}
	if derr := dockIdempotent(ctx, deps.Client); derr != nil {
		fmt.Fprintf(out, "haul: relocation dock at %s failed: %v\n", station, derr) //nolint:errcheck
	}
	return true, nil
}

// haulDockAtStronghold moves an unlocked agent to the station in its current
// stronghold, docks and refuels. It reports whether it acted.
func haulDockAtStronghold(ctx context.Context, deps HaulDeps, out io.Writer, current string) bool {
	station := haulUsableStationPOI(ctx, deps.KB, current, true)
	if station == "" {
		return false
	}
	fmt.Fprintf(out, "haul: off-station in stronghold %s; docking at %s\n", current, station) //nolint:errcheck
	if aerr := haulAutopilot(ctx, deps, out, current, station, nil); aerr != nil {
		fmt.Fprintf(out, "haul: stronghold transit failed: %v; will retry next pass\n", aerr) //nolint:errcheck
		return true
	}
	if derr := dockIdempotent(ctx, deps.Client); derr != nil {
		fmt.Fprintf(out, "haul: stronghold dock at %s failed: %v\n", station, derr) //nolint:errcheck
		return true
	}
	if rerr := RefuelAndSync(ctx, deps.Client, out, "haul stronghold dock"); rerr != nil {
		fmt.Fprintf(out, "haul: stronghold refuel at %s failed: %v\n", station, rerr) //nolint:errcheck
	}
	return true
}

// haulUsableStationPOI is missionStationPOI for an agent that may hold the
// pirate unlock: a stronghold's station is stored non-public, which is the
// door the unlock opens, so strongholds fall back to any non-outpost station.
func haulUsableStationPOI(ctx context.Context, kb knowledge.Base, systemID string, unlocked bool) string {
	if station, _ := missionStationPOI(ctx, kb, systemID); station != "" || !unlocked {
		return station
	}
	pois, err := kb.GetPOIs(ctx, systemID)
	if err != nil {
		return ""
	}
	for _, p := range pois {
		if p.Type != "station" {
			continue
		}
		if base, berr := kb.GetBaseByPOI(ctx, p.ID); berr == nil && base != nil && !base.IsOutpost() {
			return p.ID
		}
	}
	return ""
}

// filterStrongholdRoutes returns the opportunities whose shortest route avoids every
// pirate stronghold on BOTH legs (current->buy reposition and buy->sell haul), plus
// the ids of those dropped. pathOf is GalaxyGraph.FindPath, injected so the check is
// unit-testable without a populated graph. A lookup error or unknown endpoint is
// treated as "clear" so a graph gap never blocks hauling — the endpoint guard
// (dropStrongholdOpps) remains the backstop. strongholds is keyed by both system id
// and name, so the id-keyed FindPath.Path matches.
func filterStrongholdRoutes(ranked []market.ArbitrageOpportunity, current string, nameToID map[string]string, pathOf func(from, to string, weighted bool) (galaxy.Route, error), strongholds map[string]bool) (safe []market.ArbitrageOpportunity, dropped, blockers []string) {
	// Which hazard systems actually did the blocking. Reported so the idle
	// line can name them: "strongholds/danger zones" told an operator nothing
	// and actively misled -- on 2026-09-21 the fleet idled on one stale danger
	// zone while the wording pointed at strongholds, which were impossible
	// (every hauler held the unlock, and all 9 strongholds are dead ends).
	hit := map[string]bool{}
	clear := func(from, to string) bool {
		if from == "" || to == "" || from == to {
			return true
		}
		route, err := pathOf(from, to, false)
		if err != nil {
			return true // no path / unknown system — do not drop on a lookup failure
		}
		ok := true
		for _, sys := range route.Path {
			if strongholds[sys] {
				hit[sys] = true
				ok = false
			}
		}

		return ok
	}
	for _, o := range ranked {
		buy := nameToID[o.FromSystemName]
		sell := nameToID[o.ToSystemName]
		if clear(current, buy) && clear(buy, sell) {
			safe = append(safe, o)
			continue
		}
		dropped = append(dropped, fmt.Sprintf("%d:%s", o.ID, o.ItemID))
	}
	for sys := range hit {
		blockers = append(blockers, sys)
	}
	sort.Strings(blockers)

	return safe, dropped, blockers
}

// abandonClaim releases opp's claim back to the available pool and logs reason. Used on
// PRE-buy abandons so an opportunity the hauler decides not to act on (unroutable, gate
// rejected, dock failed, …) does not leak its claim out of the pool. Post-buy abandons
// instead KEEP the claim (see haulSellLeg) so the goods-bearing haul can be resumed.
// haulClaimExpired reports whether opp's claim window has closed. An unparseable
// or empty expires_at is treated as NOT expired: a stamp we cannot read is not
// evidence that the claim is dead, and wrongly releasing a live claim mid-haul
// would strand cargo the agent is already carrying.
func haulClaimExpired(opp market.ArbitrageOpportunity, now time.Time) bool {
	if opp.ExpiresAt == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339, opp.ExpiresAt)
	if err != nil {
		return false
	}
	return now.After(t)
}

func abandonClaim(ctx context.Context, deps HaulDeps, out io.Writer, opp market.ArbitrageOpportunity, reason string) error {
	if _, err := deps.Market.ReleaseOpportunity(ctx, opp.ID, deps.AgentID); err != nil {
		fmt.Fprintf(out, "haul: opp %d %s; release failed: %v\n", opp.ID, reason, err) //nolint:errcheck
		return nil
	}
	fmt.Fprintf(out, "haul: opp %d %s; released\n", opp.ID, reason) //nolint:errcheck
	return nil
}

// abandonCollapsed handles a pre-buy abandon caused by the source book being gone at
// arrival (confirmed by the live recapture): it invalidates the book so no further
// hauler is drawn in (expiring the book's available rows and this hauler's own claimed
// row), releases this hauler's book-claim cap slot, and logs. Unlike abandonClaim it
// does NOT return the row to the available pool.
func abandonCollapsed(ctx context.Context, deps HaulDeps, out io.Writer, opp market.ArbitrageOpportunity, bookClaimID int64, reason string) error {
	if err := deps.Market.InvalidateBook(ctx, opp.ItemID, opp.FromStationID, deps.AgentID, reason); err != nil {
		fmt.Fprintf(out, "haul: opp %d collapse (%s); invalidate failed: %v\n", opp.ID, reason, err) //nolint:errcheck
	}
	if bookClaimID > 0 {
		if err := deps.Market.ReleaseBookClaim(ctx, bookClaimID, deps.AgentID); err != nil {
			fmt.Fprintf(out, "haul: opp %d release book claim failed: %v\n", opp.ID, err) //nolint:errcheck
		}
	}
	fmt.Fprintf(out, "haul: opp %d source collapsed (%s); book invalidated\n", opp.ID, reason) //nolint:errcheck
	return nil
}

// askGoneMarker is the server saying nobody at this station sells the item: the
// ask the route was built on no longer exists.
const askGoneMarker = "item_not_available"

// isAskGoneErr reports whether a buy failed because the source book is empty.
// Releasing such a route hands it straight back to the pool, and the hauler
// standing at the station reclaims it. salvager-7 did that every 30 seconds on
// 2026-11-05 for 14 reinforced_bulkhead that were no longer for sale.
func isAskGoneErr(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), askGoneMarker)
}

// invalidItemMarker is the server's rejection of an item id the market cannot trade.
// It arrives as `invalid_item: Unknown item '<id>'.` — a permanent property of the
// item, not of this station, this book, or this hauler.
const invalidItemMarker = "invalid_item"

// isUnbuyableItemErr reports whether a buy failure means the item can never be bought
// through the market, as opposed to the transient failures (credits, cargo, a thin
// book) that justify returning the row to the pool for someone else to try.
func isUnbuyableItemErr(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), invalidItemMarker)
}

// abandonUnbuyable handles a buy the server refused because the item is not tradeable.
// Releasing the row would put it straight back at the top of the pool — it prices as a
// fat opportunity precisely because nobody can ever fill it — so the fleet re-claims and
// re-fails it every pass: 150 failed buys on one item in an evening, 105 of them by a
// single hauler. The item is blocked at the SCANNER instead, because every scan cycle
// expires and rebuilds the pool, so expiring rows alone cannot hold.
func abandonUnbuyable(ctx context.Context, deps HaulDeps, out io.Writer, opp market.ArbitrageOpportunity, bookClaimID int64, reason string) error {
	if err := deps.Market.MarkUnbuyable(ctx, opp.ItemID, deps.AgentID, reason); err != nil {
		fmt.Fprintf(out, "haul: opp %d unbuyable %s; block failed: %v\n", opp.ID, opp.ItemID, err) //nolint:errcheck
	}
	if bookClaimID > 0 {
		if err := deps.Market.ReleaseBookClaim(ctx, bookClaimID, deps.AgentID); err != nil {
			fmt.Fprintf(out, "haul: opp %d release book claim failed: %v\n", opp.ID, err) //nolint:errcheck
		}
	}
	fmt.Fprintf(out, "haul: opp %d %s is not tradeable (%s); item blocked from scanning\n", opp.ID, opp.ItemID, reason) //nolint:errcheck
	return nil
}

// releaseBookAnd releases the hauler's book-claim slot (best-effort) then delegates to
// abandonClaim for a "my problem" pre-buy abandon (unroutable/dock/credits), which
// returns the per-row claim to the pool for other haulers.
func releaseBookAnd(ctx context.Context, deps HaulDeps, out io.Writer, opp market.ArbitrageOpportunity, bookClaimID int64, reason string) error {
	if bookClaimID > 0 {
		if err := deps.Market.ReleaseBookClaim(ctx, bookClaimID, deps.AgentID); err != nil {
			fmt.Fprintf(out, "haul: opp %d release book claim failed: %v\n", opp.ID, err) //nolint:errcheck
		}
	}
	return abandonClaim(ctx, deps, out, opp, reason)
}

// haulMovingStations are sell/buy stations whose home system changes over time:
// Outerrim's mobile_capital hyperspace-jumps to another of its systems (~once a
// day). An opportunity records the system the station occupied when it was
// discovered, so after a jump that ToSystemName is stale — routing a hauler there
// strands it (it retries the now-empty system every pass until the stall watchdog
// kills it, leaking the claim for hours). Their sell system is resolved live from
// the server's router instead. See assist.go, which boards the same capital.
var haulMovingStations = map[string]bool{"mobile_capital": true}

// haulResolveSellSystem returns the system id to route to for opp's sell station.
// For a fixed station this is the static system-name -> id lookup. For a moving
// station (haulMovingStations) it asks the server's router where the station is
// right now — the last hop of the route to it — so the hauler chases the capital to
// its current system rather than stranding where the opportunity was discovered.
// It re-resolves on every pass, so even a jump mid-transit self-heals: the next
// pass routes to the new location. Falls back to the static id when the live lookup
// fails, so a transient router error never routes worse than the pre-fix behaviour.
func haulResolveSellSystem(ctx context.Context, deps HaulDeps, opp market.ArbitrageOpportunity, nameToID map[string]string) string {
	static := nameToID[opp.ToSystemName]
	if !haulMovingStations[opp.ToStationID] {
		return static
	}
	if route, err := deps.Client.FindRoute(ctx, opp.ToStationID); err == nil && len(route) > 0 {
		if sys := route[len(route)-1].SystemID; sys != "" {
			return sys
		}
	}
	// Live lookup failed. If we are already docked at the moving station, our current
	// system is its current system; otherwise fall back to the (possibly stale) static id.
	if st := deps.Client.GetState(); st != nil && st.CurrentPOI == opp.ToStationID && st.System.ID != "" {
		return st.System.ID
	}
	return static
}

// runClaimedHaul executes a claimed opportunity. Any error is logged and swallowed
// (returns nil) so the worker stays alive. If the goods are already aboard (a haul
// resumed after its process restarted post-buy), it skips the buy leg and goes straight
// to selling. Otherwise it transits to the buy station, re-prices both legs against
// fresh data and applies haulGate (skipping unless the live spread clears both the
// margin and net-profit thresholds), buys, then sells. PRE-buy abandons release the
// claim back to the pool; POST-buy abandons keep it claimed for resumption.
func runClaimedHaul(ctx context.Context, deps HaulDeps, out io.Writer, opp market.ArbitrageOpportunity, nameToID map[string]string, m *haulMetrics, fuel haulFuel, bookClaimID int64) error {
	buySys := nameToID[opp.FromSystemName]
	sellSys := haulResolveSellSystem(ctx, deps, opp, nameToID)
	if buySys == "" {
		return releaseBookAnd(ctx, deps, out, opp, bookClaimID, fmt.Sprintf("buy system %q unresolved", opp.FromSystemName))
	}
	if sellSys == "" {
		return releaseBookAnd(ctx, deps, out, opp, bookClaimID, fmt.Sprintf("sell system %q unresolved", opp.ToSystemName))
	}

	// Resume: goods already aboard (interrupted after a successful buy) -> skip the buy
	// leg and go straight to delivery, instead of buying a second load.
	if aboard := cargoQty(deps.Client.GetState(), opp.ItemID); aboard > 0 {
		fmt.Fprintf(out, "haul: opp %d %s: resuming with %.0f aboard -> sell @%s\n", opp.ID, opp.ItemID, aboard, opp.ToStationName) //nolint:errcheck
		if m == nil {
			// The buy leg ran in an earlier pass and was not measured, but the
			// sale still has to be recorded, loss or not: cost basis is the
			// opportunity's buy price, the sell price comes from the real fill.
			m = &haulMetrics{buyPrice: opp.BuyPrice, sellPrice: opp.SellPrice, qty: aboard}
			if t, err := time.Parse(time.RFC3339, opp.ClaimedAt); err == nil {
				m.claimedAt = t
			}
		}
		return haulSellLeg(ctx, deps, out, opp, sellSys, m, bookClaimID)
	}

	fmt.Fprintf(out, "haul: opp %d %s: buy %.0f @%s -> sell @%s\n", opp.ID, opp.ItemID, opp.Quantity, opp.FromStationName, opp.ToStationName) //nolint:errcheck

	if opp.IsConsigned() {
		// Ask the collector for the goods before flying, so its gift lands
		// while this hauler is in transit rather than after it arrives.
		var hold float64
		if st := deps.Client.GetState(); st != nil {
			hold = st.Ship.CargoCapacity
		}
		if err := requestConsignGift(ctx, deps, opp, hold); err != nil {
			return releaseBookAnd(ctx, deps, out, opp, bookClaimID, err.Error())
		}
	}

	if err := haulAutopilot(ctx, deps, out, buySys, opp.FromStationID, nil); err != nil {
		return releaseBookAnd(ctx, deps, out, opp, bookClaimID, fmt.Sprintf("transit to buy failed: %v", err))
	}
	// Autopilot leaves the ship at the station POI but undocked. Dock explicitly so the
	// live recapture (view_market) can run — unlike buy/sell, view_market does not
	// auto-dock, so without this the recapture fails and the gate falls back to stale
	// prices. A station whose POI has no dockable base releases the claim.
	if err := dockIdempotent(ctx, deps.Client); err != nil {
		return releaseBookAnd(ctx, deps, out, opp, bookClaimID, fmt.Sprintf("cannot dock at buy station %s: %v", opp.FromStationName, err))
	}
	state := deps.Client.GetState()
	if state == nil {
		return releaseBookAnd(ctx, deps, out, opp, bookClaimID, "no state at buy station")
	}
	if m != nil {
		m.arrivedSrcAt, m.arrivedSrcTick = haulNow(deps), haulTick(deps)
	}
	cargoFree := state.Ship.CargoCapacity - state.Ship.CargoUsed

	// Re-price against fresh data before committing: refresh the buy station market
	// live (best-effort — the hauler is standing here, so this is real-time and does
	// not depend on marketbot cadence), then gate on the live spread.
	if deps.RecaptureBuyMarket != nil {
		if rerr := deps.RecaptureBuyMarket(ctx); rerr != nil {
			fmt.Fprintf(out, "haul: opp %d buy-market recapture failed: %v; pricing on last capture\n", opp.ID, rerr) //nolint:errcheck
		}
	}
	prices, perr := deps.Market.GetItemStationPrices(ctx, opp.ItemID)
	if perr != nil {
		return releaseBookAnd(ctx, deps, out, opp, bookClaimID, fmt.Sprintf("price check failed: %v", perr))
	}
	// Best-effort ask ladder for depth-aware pricing: a fetch failure must not abort
	// the buy, it just falls back to the pre-existing best-ask-only gate behavior.
	asks, aerr := deps.Market.GetAskLadder(ctx, opp.ItemID, opp.FromStationID)
	if aerr != nil {
		fmt.Fprintf(out, "haul: opp %d ask ladder fetch failed: %v; pricing on best ask\n", opp.ID, aerr) //nolint:errcheck
		asks = nil
	}
	haulJumps := 0
	if buySys != "" && sellSys != "" { // sellSys is live-resolved for moving stations
		if hj, ok := fuel.haulJumpsBetween(buySys, sellSys); ok {
			haulJumps = hj
		}
	}
	// Always reserve at least a full tank, even when the distance is unknown.
	haulLegCost := fuel.buyReserve(haulJumps, opp.FromStationID, state.Ship.MaxFuel)
	qty, liveAsk, sellBid, pass, reason := haulGate(opp, prices, cargoFree, state.Ship.CargoCapacity, state.GetCredits(), haulLegCost, asks)
	if !pass {
		// A missing live ask means the SOURCE book is gone — invalidate it so no other
		// hauler is drawn in. Every other gate failure (a thin/collapsed spread, which
		// may be demand-side at THIS destination; or an affordability/cargo shortfall)
		// is not proof the source is empty, so just return the row to the pool for
		// others rather than expiring the whole book's sibling destinations.
		if strings.HasPrefix(reason, "no live ask") {
			return abandonCollapsed(ctx, deps, out, opp, bookClaimID, reason)
		}
		return releaseBookAnd(ctx, deps, out, opp, bookClaimID, reason)
	}
	if opp.IsConsigned() {
		// The goods are ours in storage at this station once the collector's
		// gift lands. Load them instead of buying: the rest of the run --
		// travel, sell, settle, results -- is unchanged.
		moved, gerr := awaitConsignGift(ctx, deps, opp)
		switch {
		case errors.Is(gerr, errConsignSourceGone):
			return abandonCollapsed(ctx, deps, out, opp, bookClaimID, gerr.Error())
		case gerr != nil:
			return releaseBookAnd(ctx, deps, out, opp, bookClaimID, gerr.Error())
		}
		// The gate sized on unit count; the hold is measured in space.
		fits := math.Floor(cargoFree / itemUnitSize(ctx, deps.KB, opp.ItemID))
		qty = min(qty, float64(moved), fits)
		if qty < 1 {
			return releaseBookAnd(ctx, deps, out, opp, bookClaimID,
				fmt.Sprintf("nothing consigned fits (gifted %d, hold fits %.0f)", moved, fits))
		}
		if err := deps.Client.WithdrawItems(ctx, opp.ItemID, qty); err != nil {
			return releaseBookAnd(ctx, deps, out, opp, bookClaimID,
				fmt.Sprintf("withdraw failed: %v", err))
		}
		markConsignCollected(deps, out, opp)
	} else if err := deps.Client.Buy(ctx, opp.ItemID, qty); err != nil {
		if isUnbuyableItemErr(err) {
			return abandonUnbuyable(ctx, deps, out, opp, bookClaimID, err.Error())
		}
		if isAskGoneErr(err) {
			return abandonCollapsed(ctx, deps, out, opp, bookClaimID, err.Error())
		}
		return releaseBookAnd(ctx, deps, out, opp, bookClaimID, fmt.Sprintf("buy failed: %v", err))
	}
	// Settle: record the actual bought quantity so other haulers see the reduced book
	// remainder (source_units - SUM(bought_units)).
	if bookClaimID > 0 {
		if serr := deps.Market.SettleBookClaim(ctx, bookClaimID, deps.AgentID, qty); serr != nil {
			fmt.Fprintf(out, "haul: opp %d settle book claim failed: %v\n", opp.ID, serr) //nolint:errcheck
		}
	}
	if m != nil {
		m.boughtAt, m.boughtTick = haulNow(deps), haulTick(deps)
		m.buyPrice, m.sellPrice, m.qty = liveAsk, sellBid, qty
		// Prefer the ACTUAL buy fill over the gate's quoted ask when the response carries it.
		if px, ok := actualUnitPrice(deps.Client.GetRawJSON("buy"), "total_cost", "quantity"); ok {
			m.buyPrice = px
		}
	}

	return haulSellLeg(ctx, deps, out, opp, sellSys, m, bookClaimID)
}

// haulSellLeg transits to the sell station and sells the goods, completing the
// opportunity. The buy has already happened, so on any failure here the claim is KEPT
// (logged "leaving claimed") — the goods are aboard and the haul can be resumed to retry
// the sell leg on a later pass or after a restart.
func haulSellLeg(ctx context.Context, deps HaulDeps, out io.Writer, opp market.ArbitrageOpportunity, sellSys string, m *haulMetrics, bookClaimID int64) error {
	// Transit to the sell station. A per-jump watchdog checks the claimed destination's live
	// demand en route; if it has thinned below break-even, autopilot stops early and we
	// re-route once to a better live market before riding the rest out (Step 2 reaction).
	rerouted := false
	for {
		var check WaypointCheckFunc
		if !rerouted {
			check = func(ctx context.Context) (bool, error) {
				return haulSellWatchdog(ctx, deps, opp, m), nil
			}
		}
		err := haulAutopilot(ctx, deps, out, sellSys, opp.ToStationID, check)
		if errors.Is(err, errAutopilotStopped) {
			rerouted = true // one re-route attempt max, then ride it out to avoid thrashing
			if newSys, newStn, ok := haulFindReroute(ctx, deps, out, opp, m); ok {
				fmt.Fprintf(out, "haul: opp %d demand thinned mid-route; re-routing to %s @%s\n", opp.ID, newSys, newStn) //nolint:errcheck
				sellSys, opp.ToStationID = newSys, newStn
			} else {
				fmt.Fprintf(out, "haul: opp %d demand thinned mid-route; no better market, continuing to %s\n", opp.ID, opp.ToStationID) //nolint:errcheck
			}
			continue
		}
		if err != nil {
			fmt.Fprintf(out, "haul: opp %d transit to sell failed: %v; leaving claimed\n", opp.ID, err) //nolint:errcheck
			return nil
		}
		break
	}
	if m != nil {
		m.arrivedDstAt, m.arrivedDstTick = haulNow(deps), haulTick(deps)
	}

	// Dock before selling, exactly as the buy leg does. Autopilot leaves the ship
	// AT the station POI but undocked, and autopilotTravelToPOI returns early when
	// the ship is already standing there — so a resumed haul never travels and
	// never docks. Sell usually auto-docks and hid this, but where it does not the
	// sale fails "not_docked" forever: craftsman-1 looped on that at Korr Fortress
	// on 2026-08-15 holding 1,100 liquid hydrogen (~300k), killed by the stall
	// watchdog every 15 minutes until an operator docked it by hand.
	// Only dock when undocked — a docked ship returns "Already docked", which must
	// not abort a sale we are standing on top of.
	if st := deps.Client.GetState(); st != nil && !st.IsDocked() {
		if err := deps.Client.Dock(ctx); err != nil {
			fmt.Fprintf(out, "haul: opp %d cannot dock at sell station %s: %v; leaving claimed\n", opp.ID, opp.ToStationName, err) //nolint:errcheck
			return nil
		}
	}

	held := cargoQty(deps.Client.GetState(), opp.ItemID)
	if held <= 0 {
		fmt.Fprintf(out, "haul: opp %d nothing in cargo to sell; leaving claimed\n", opp.ID) //nolint:errcheck
		return nil
	}

	// On-arrival demand watchdog: if the destination's live buy book can no longer
	// absorb this cargo near break-even, list it at cost instead of dumping into a
	// market that evaporated mid-transit. Absent order data (nil) is not evidence of
	// dead demand — fall through to the normal sell (spec freshness rule).
	unitBuy := opp.BuyPrice
	if m != nil && m.buyPrice > 0 {
		unitBuy = m.buyPrice
	}
	// A consigned route (withdraw_then_sell) has a zero cost basis — the stock
	// was gifted — and the server rejects a sell order at price 0, which left
	// trader-8 re-posting every pass with the cargo aboard (2026-10-24). The
	// planned sell price is the only price the route ever had; list at that.
	if unitBuy <= 0 {
		unitBuy = opp.SellPrice
	}
	// Sell only what the destination's bids at or above the floor absorb, read
	// from a fresh capture. The old check summed the whole ladder from the last
	// capture (often hours old) and then sold the entire hold, so once real
	// bids had been taken the tail filled at 1-2 cr: silicon_ore 13,356 u for
	// 49k, reinforced_frame 1,095 u for 43k in the 28 days to 2026-12-15. What
	// the floor cannot place stays aboard and leaves by the leftover path.
	if deps.RecaptureBuyMarket != nil {
		if rerr := deps.RecaptureBuyMarket(ctx); rerr != nil {
			fmt.Fprintf(out, "haul: opp %d destination recapture failed (%v); using last capture\n", opp.ID, rerr) //nolint:errcheck
		}
	}
	floor := unitBuy * haulLiquidateFloor
	sellQty := min(held, bidDepthAtOrAbove(ctx, deps.Market, opp.ToStationID, opp.ItemID, floor))
	if sellQty < 1 {
		fmt.Fprintf(out, "haul: opp %d no bid at or above %.0f (cost %.0f) at %s; listing %.0f %s @cost\n", opp.ID, floor, unitBuy, opp.ToStationID, held, opp.ItemID) //nolint:errcheck
		return haulPostCostOrder(ctx, deps, out, opp, held, unitBuy, bookClaimID)
	}
	if sellQty < held {
		fmt.Fprintf(out, "haul: opp %d selling %.0f of %.0f %s (bids >= %.0f); keeping the rest\n", opp.ID, sellQty, held, opp.ItemID, floor) //nolint:errcheck
	}

	if c, ok := deps.Client.(interface{ ClearRawJSON(string) }); ok {
		c.ClearRawJSON("sell")
	}
	if err := deps.Client.Sell(ctx, opp.ItemID, sellQty); err != nil {
		if haulGoodsGone(err) {
			haulCompleteVanished(ctx, deps, out, opp, bookClaimID, err)
			return nil
		}
		fmt.Fprintf(out, "haul: opp %d sell failed: %v; leaving claimed\n", opp.ID, err) //nolint:errcheck
		return nil
	}
	if m != nil {
		m.soldAt, m.soldTick = haulNow(deps), haulTick(deps)
		// Record the ACTUAL sell fill, not the pre-trade quote: the market may have moved
		// between the gate's price check and this sell, turning a quoted gain into a real
		// loss. Falls back to the quoted sellPrice when the fill is unavailable.
		if px, ok := actualUnitPrice(deps.Client.GetRawJSON("sell"), "total_earned", "quantity_sold"); ok {
			m.sellPrice = px
		}
	}

	// Goods are already sold here; a CompleteOpportunity failure only leaves the
	// row 'claimed' (no success log). Harmless — the Phase-5b sweeper reclaims it.
	if _, err := deps.Market.CompleteOpportunity(ctx, opp.ID, deps.AgentID); err != nil {
		fmt.Fprintf(out, "haul: opp %d complete failed: %v\n", opp.ID, err) //nolint:errcheck
		return nil
	}
	if bookClaimID > 0 {
		if err := deps.Market.CompleteBookClaim(ctx, bookClaimID, deps.AgentID); err != nil {
			fmt.Fprintf(out, "haul: opp %d complete book claim failed: %v\n", opp.ID, err) //nolint:errcheck
		}
	}
	sold := sellQty
	if q, _, ok := soldFill(deps.Client.GetRawJSON("sell")); ok {
		sold = q
	}
	recordHaulResult(ctx, deps, out, opp, sold, m)
	fmt.Fprintf(out, "haul: opp %d complete (sold %.0f of %.0f %s)\n", opp.ID, sold, held, opp.ItemID) //nolint:errcheck
	nominateForUnlock(ctx, deps, out, sellSys, opp.ToStationID)
	return nil
}

// nominateForUnlock offers this hauler for a loan to the unlock fleet, but only
// from the one place the trip is nearly free: standing in nebula space having just
// finished a delivery.
//
// The pirate unlock is granted by a mission chain whose giver sits at
// treasure_cache_trading_post in nebula space. Sending an idle hauler there on
// purpose costs a 20+ jump deadhead each way, which is why no hauler has ever run
// it. A hauler that has just SOLD in nebula space is already there and, having
// just sold, is carrying nothing it could strand. Those two facts are the whole
// argument for the trip, so the trigger tests exactly them.
//
// A hauler that already holds the unlock has nothing to gain and is skipped —
// which is also what makes this converge: every graduate stops nominating, so the
// fleet drains its way to fully stronghold-capable and then goes quiet.
func nominateForUnlock(ctx context.Context, deps HaulDeps, out io.Writer, sellSys, stationID string) {
	if deps.NominateForUnlock == nil {
		return
	}
	if smugglingUnlocked(deps.Client.GetState()) {
		return // already capable; the loan would buy nothing
	}
	if !haulSystemInEmpire(ctx, deps, sellSys, unlockChainEmpire) {
		return
	}
	if err := deps.NominateForUnlock(ctx, stationID, sellSys); err != nil {
		if errors.Is(err, errAlreadyNominated) {
			return // expected on every delivery after the first; not news
		}
		fmt.Fprintf(out, "haul: unlock nomination failed: %v\n", err) //nolint:errcheck
		return
	}
	fmt.Fprintf(out, "haul: sold in %s space at %s without the pirate unlock; nominated for the unlock chain\n", unlockChainEmpire, stationID) //nolint:errcheck
}

// unlockChainEmpire is the region holding the unlock chain's giver
// (treasure_cache_trading_post, system treasure_cache). knowledge.System.Empire is
// the REGION field from get_system — not get_map's ownership field, which answers
// a different question. See reference_empire_field_semantics.
const unlockChainEmpire = "nebula"

// haulSystemInEmpire reports whether systemID belongs to empire. An unknown system
// or a KB failure answers false: the cost of a missed nomination is one deferred
// trip, while a wrong one sends a hauler across the map.
func haulSystemInEmpire(ctx context.Context, deps HaulDeps, systemID, empire string) bool {
	if systemID == "" || deps.KB == nil {
		return false
	}
	systems, err := deps.KB.GetSystems(ctx)
	if err != nil {
		return false
	}
	for _, s := range systems {
		if s.ID == systemID {
			return s.Empire == empire
		}
	}
	return false
}

// haulGoodsGone reports whether a sell/list failure means the goods are
// FACTUALLY ABSENT server-side (insufficient_items) rather than transiently
// unsellable. The client cargo cache can lie — a single-form create_sell_order
// escrow historically never updated it — and retrying a claim whose goods are
// gone livelocked ten workers for twenty minutes on 2026-08-31 (one futile
// undock/travel/dock/list cycle every pass until claim expiry).
func haulGoodsGone(err error) bool {
	return err != nil && strings.Contains(err.Error(), "insufficient_items")
}

// haulCompleteVanished closes out a claim whose goods the server says no
// longer exist: nothing is left to deliver, so complete the opportunity and
// free the book slot rather than leaving the claim to be resumed forever.
func haulCompleteVanished(ctx context.Context, deps HaulDeps, out io.Writer, opp market.ArbitrageOpportunity, bookClaimID int64, cause error) {
	fmt.Fprintf(out, "haul: opp %d goods gone server-side (%v); completing claim — nothing left to deliver\n", opp.ID, cause) //nolint:errcheck
	if _, err := deps.Market.CompleteOpportunity(ctx, opp.ID, deps.AgentID); err != nil {
		fmt.Fprintf(out, "haul: opp %d complete-vanished failed: %v\n", opp.ID, err) //nolint:errcheck
	}
	if bookClaimID > 0 {
		if err := deps.Market.CompleteBookClaim(ctx, bookClaimID, deps.AgentID); err != nil {
			fmt.Fprintf(out, "haul: opp %d complete book claim (vanished) failed: %v\n", opp.ID, err) //nolint:errcheck
		}
	}
}

// haulPostCostOrder lists held cargo at the buy price instead of dumping it into thin
// demand (watchdog Tier 3), then completes the claim so it is not re-hauled. The eventual
// fill is captured by the server action log; no haul_result is recorded here (no sale yet).
// A CreateSellOrder failure leaves the claim in place (best-effort, never strands cargo).
func haulPostCostOrder(ctx context.Context, deps HaulDeps, out io.Writer, opp market.ArbitrageOpportunity, held, unitBuy float64, bookClaimID int64) error {
	if !opp.IsConsigned() {
		return haulKeepForDump(ctx, deps, out, opp, held, bookClaimID)
	}
	payload := map[string]any{
		"item_id":    opp.ItemID,
		"quantity":   int(held),
		"price_each": int(math.Round(unitBuy)),
	}
	if err := deps.Client.CreateSellOrder(ctx, payload); err != nil {
		if haulGoodsGone(err) {
			haulCompleteVanished(ctx, deps, out, opp, bookClaimID, err)
			return nil
		}
		fmt.Fprintf(out, "haul: opp %d cost-order failed: %v; leaving claimed\n", opp.ID, err) //nolint:errcheck
		return nil
	}
	if _, err := deps.Market.CompleteOpportunity(ctx, opp.ID, deps.AgentID); err != nil {
		fmt.Fprintf(out, "haul: opp %d complete-after-cost-order failed: %v\n", opp.ID, err) //nolint:errcheck
	}
	if bookClaimID > 0 {
		if err := deps.Market.CompleteBookClaim(ctx, bookClaimID, deps.AgentID); err != nil {
			fmt.Fprintf(out, "haul: opp %d complete book claim (cost-order) failed: %v\n", opp.ID, err) //nolint:errcheck
		}
	}
	fmt.Fprintf(out, "haul: opp %d listed %.0f %s @cost %.0f (thin demand)\n", opp.ID, held, opp.ItemID, unitBuy) //nolint:errcheck
	return nil
}

// haulRerouteCandidates caps how many alternative buyer stations the re-route finder
// considers (FindBestPrices limit).
const haulRerouteCandidates = 10

// haulSellWatchdog reports whether the sell-leg autopilot should stop early because the
// claimed destination's live demand can no longer absorb the cargo aboard near break-even.
// Best-effort: missing cargo or order data returns false (do not stop) — matching the
// on-arrival watchdog's freshness rule.
func haulSellWatchdog(ctx context.Context, deps HaulDeps, opp market.ArbitrageOpportunity, m *haulMetrics) bool {
	held := cargoQty(deps.Client.GetState(), opp.ItemID)
	if held <= 0 {
		return false
	}
	orders, err := deps.Market.GetStationOrders(ctx, opp.ToStationID, opp.ItemID)
	if err != nil || !haulDestCaptured(ctx, deps, opp.ToStationID, orders) {
		return false
	}
	unitBuy := opp.BuyPrice
	if m != nil && m.buyPrice > 0 {
		unitBuy = m.buyPrice
	}
	return arrivalDecision(orders, held, unitBuy*held, watchdogConfig{}) == postCostOrder
}

// haulDestCaptured reports whether we have recent market data for stationID: directly (the
// item's book came back non-empty) or, when the item book is empty, by checking the station
// appears in the latest capture at all (a station-wide read). This distinguishes a captured
// station with zero buyers — genuine dead demand, so the watchdog acts — from a station we
// simply have no recent capture for, where the freshness rule says keep selling normally.
func haulDestCaptured(ctx context.Context, deps HaulDeps, stationID string, itemOrders []market.Order) bool {
	if len(itemOrders) > 0 {
		return true
	}
	all, err := deps.Market.GetStationOrders(ctx, stationID, "")
	return err == nil && len(all) > 0
}

// haulFindReroute looks for a better live destination for the cargo aboard when the claimed
// sell market has gone thin mid-transit. It compares candidate buyers (reachable within the
// jump budget) against continuing to the original destination, returning the new (system,
// station) when one clearly wins. ok=false means stay the course. Best-effort: any missing
// input (no KB, no state, empty cargo, no candidates) returns ok=false and never errors.
func haulFindReroute(ctx context.Context, deps HaulDeps, out io.Writer, opp market.ArbitrageOpportunity, m *haulMetrics) (sysID, stationID string, ok bool) {
	if deps.KB == nil {
		return "", "", false
	}
	state := deps.Client.GetState()
	if state == nil || state.System.ID == "" {
		return "", "", false
	}
	held := cargoQty(state, opp.ItemID)
	if held <= 0 {
		return "", "", false
	}
	unitBuy := opp.BuyPrice
	if m != nil && m.buyPrice > 0 {
		unitBuy = m.buyPrice
	}
	// What continuing to the original destination would net at its current demand.
	origOrders, _ := deps.Market.GetStationOrders(ctx, opp.ToStationID, opp.ItemID)
	continueNet := absorbableProceeds(origOrders, held) - unitBuy*held

	prices, err := deps.Market.FindBestPrices(ctx, opp.ItemID, "buy", haulRerouteCandidates)
	if err != nil || len(prices) == 0 {
		return "", "", false
	}
	// Never re-route into a pirate stronghold this agent may not enter. Computed
	// here rather than threaded down from the caller so the function that CHOOSES
	// a destination is the one responsible for not choosing a forbidden one; a
	// GetSystems read is cheap on a path that only runs when demand thins.
	if systems, serr := deps.KB.GetSystems(ctx); serr == nil {
		if strongholds := strongholdRefsFor(state, systems); len(strongholds) > 0 {
			kept, dropped := dropStrongholdPrices(prices, strongholds)
			if len(dropped) > 0 {
				fmt.Fprintf(out, "haul: opp %d re-route skipped stronghold market(s) %v\n", opp.ID, dropped) //nolint:errcheck
			}
			prices = kept
		}
	}
	// And never re-route into a wildlife/hostile danger zone — the goldcrest
	// deaths were exactly this shape of "best price on the board" trap.
	if dangers := dangerRefsFor(ctx, deps.KB, out); len(dangers) > 0 {
		kept, dropped := dropStrongholdPrices(prices, dangers)
		if len(dropped) > 0 {
			fmt.Fprintf(out, "haul: opp %d re-route skipped danger-zone market(s) %v\n", opp.ID, dropped) //nolint:errcheck
		}
		prices = kept
	}
	if len(prices) == 0 {
		return "", "", false
	}
	conns, err := deps.KB.GetConnections(ctx)
	if err != nil {
		return "", "", false
	}
	graph := navigation.JumpGraphFromConnections(conns)
	targets := make([]string, 0, len(prices))
	for _, p := range prices {
		targets = append(targets, p.SystemID)
	}
	jumps := navigation.BFSJumps(graph, state.System.ID, targets)
	target, found := bestReroute(held, unitBuy, prices, jumps, continueNet, rerouteConfig{})
	if !found || target.StationID == opp.ToStationID {
		return "", "", false
	}
	return target.SystemID, target.StationID, true
}

// actualUnitPrice extracts the true per-unit fill from a cached buy/sell response: the total
// credits moved (totalKey) divided by the quantity transacted (qtyKey). Returns ok=false when
// the response is absent or unparseable, so callers keep their pre-trade quote. This is what
// makes recorded prices — and therefore realized profit — reflect real fills instead of the
// gate's quote, letting a haul that the market moved against record as the loss it was.
func actualUnitPrice(raw []byte, totalKey, qtyKey string) (float64, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	var resp map[string]any
	if err := json.Unmarshal(unwrapActionResult(raw), &resp); err != nil {
		return 0, false
	}
	total, ok1 := resp[totalKey].(float64)
	qty, ok2 := resp[qtyKey].(float64)
	if !ok1 || !ok2 || qty <= 0 {
		return 0, false
	}
	return total / qty, true
}

// soldFill reads the quantity and credits of a sell reply. ok is false when
// the reply is missing, unreadable or reports no units sold.
func soldFill(raw []byte) (qty, total float64, ok bool) {
	if len(raw) == 0 {
		return 0, 0, false
	}
	var resp map[string]any
	if err := json.Unmarshal(unwrapActionResult(raw), &resp); err != nil {
		return 0, 0, false
	}
	qty, _ = resp["quantity_sold"].(float64)
	total, _ = resp["total_earned"].(float64)
	return qty, total, qty > 0
}

// recordHaulResult writes the real, cargo-capped outcome of a just-completed haul (with
// per-leg timing) to the store. A nil *haulMetrics (resumed haul) records nothing. soldQty
// is the quantity actually delivered; it falls back to the gate-sized qty when the metrics
// captured a different figure. A write failure is logged, not fatal — the haul is done.
func recordHaulResult(ctx context.Context, deps HaulDeps, out io.Writer, opp market.ArbitrageOpportunity, soldQty float64, m *haulMetrics) {
	if m == nil {
		return
	}
	qty := soldQty
	if qty <= 0 {
		qty = m.qty
	}
	rec := market.HaulResult{
		OppID: opp.ID, AgentID: deps.AgentID, ItemID: opp.ItemID, Qty: qty,
		BuyPricePaid: m.buyPrice, SellPriceGot: m.sellPrice,
		RealizedProfit: (m.sellPrice - m.buyPrice) * qty, JumpsTraveled: m.jumps,
		ClaimedAt: rfc(m.claimedAt), ArrivedSrcAt: rfc(m.arrivedSrcAt), BoughtAt: rfc(m.boughtAt),
		ArrivedDstAt: rfc(m.arrivedDstAt), SoldAt: rfc(m.soldAt),
		ClaimedTick: m.claimedTick, ArrivedSrcTick: m.arrivedSrcTick, BoughtTick: m.boughtTick,
		ArrivedDstTick: m.arrivedDstTick, SoldTick: m.soldTick, CreatedAt: rfc(haulNow(deps)),
	}
	if err := deps.Market.RecordHaulResult(ctx, rec); err != nil {
		fmt.Fprintf(out, "haul: opp %d record result failed: %v\n", opp.ID, err) //nolint:errcheck
	}
	// Contribute the treasury's cut of this haul's realized profit to the shared fund.
	depositProfitShare(ctx, deps.Client, out, rec.RealizedProfit)
}

// haulAutopilot routes to a station POI within a system, capturing each hop to the KB.
// An optional check (sell leg only) can request an early stop for mid-route re-routing;
// nil disables it.
func haulAutopilot(ctx context.Context, deps HaulDeps, out io.Writer, system, poi string, check WaypointCheckFunc) error {
	return Autopilot(ctx, AutopilotDeps{
		Client:        deps.Client,
		Out:           out,
		KB:            deps.KB,
		OnWaypoint:    func(ctx context.Context) error { return KBWaypointCapture(ctx, deps.Client, deps.KB) },
		WaypointCheck: check,
		// Haul is the first role opted into price-aware refuel timing: it jumps the
		// most, so it pays the most fuel, and its realized P&L is already tracked
		// per run. Other roles keep the legacy price-blind top-off until this is
		// proven not to strand anyone.
		FuelPriceAt: buildFuelPriceAt(ctx, deps.FuelPrices),
	}, system, poi)
}

// haulReservedCargo are item ids a hauler never liquidates (operational, not trade goods).
var haulReservedCargo = map[string]bool{"fuel_cell": true}

// stationPrice returns the price entry for stationID, or nil if the station is absent.
func stationPrice(prices []market.ItemStationPrice, stationID string) *market.ItemStationPrice {
	for i := range prices {
		if prices[i].StationID == stationID {
			return &prices[i]
		}
	}
	return nil
}

// liquidateCargo sells leftover (non-haul) cargo into an existing buy order at the
// current station -- a ready market, real money. An item with no buyer here stays
// aboard: since 2026-11-01 leftovers are carried to CRFT faction storage at
// Conjunction Junction (haulDumpLeftovers) instead of being listed at a discount.
// The buy gate sizes each purchase to free hold space, so carried leftovers only
// shrink the next buy. Returns true if it sold anything this pass.
func liquidateCargo(ctx context.Context, deps HaulDeps, out io.Writer) bool {
	state := deps.Client.GetState()
	if state == nil {
		return false
	}
	var items []game.CargoItem
	for _, c := range state.Ship.Cargo {
		if c.Quantity > 0 && !haulReservedCargo[c.ItemID] {
			items = append(items, c)
		}
	}
	if len(items) == 0 {
		return false
	}
	// Dock only if not already docked — a ship sitting at its station returns
	// "Already docked" from Dock(), which must not abort the liquidation.
	if !state.IsDocked() {
		if err := deps.Client.Dock(ctx); err != nil {
			fmt.Fprintf(out, "haul: cannot dock to liquidate %d stale cargo item(s): %v\n", len(items), err) //nolint:errcheck
			return false
		}
	}
	if deps.RecaptureBuyMarket != nil {
		if err := deps.RecaptureBuyMarket(ctx); err != nil {
			fmt.Fprintf(out, "haul: liquidate recapture failed: %v; pricing on last capture\n", err) //nolint:errcheck
		}
	}
	station := ""
	if s := deps.Client.GetState(); s != nil {
		station = s.CurrentPOI
	}
	acted := false
	for _, item := range items {
		prices, err := deps.Market.GetItemStationPrices(ctx, item.ItemID)
		if err != nil {
			fmt.Fprintf(out, "haul: liquidate price check %s failed: %v\n", item.ItemID, err) //nolint:errcheck
			continue
		}
		// Sell into a buyer at the current station (a ready market), but only
		// what the bids at or above the floor absorb: a spot sell walks the bid
		// ladder, and the tail filled at 1-2 cr (-4.9M in the week to 12-15).
		if here := stationPrice(prices, station); here != nil && here.HasBuy {
			basis, known, err := deps.Market.LastBuyCost(ctx, deps.AgentID, item.ItemID)
			if err != nil || !known || basis <= 0 {
				fmt.Fprintf(out, "haul: no cost basis for %.0f %s; carrying it for %s\n", item.Quantity, item.ItemID, haulDumpSystem) //nolint:errcheck
				continue
			}
			floor := basis * haulLiquidateFloor
			sellQty := min(item.Quantity, bidDepthAtOrAbove(ctx, deps.Market, station, item.ItemID, floor))
			if sellQty < 1 {
				fmt.Fprintf(out, "haul: no bid for %s at or above %.0f (cost %.0f) here; carrying it for %s\n", item.ItemID, floor, basis, haulDumpSystem) //nolint:errcheck
				continue
			}
			// Clear the slot first so an earlier sale's reply cannot pass for this one.
			if c, ok := deps.Client.(interface{ ClearRawJSON(string) }); ok {
				c.ClearRawJSON("sell")
			}
			if err := deps.Client.Sell(ctx, item.ItemID, sellQty); err != nil {
				fmt.Fprintf(out, "haul: liquidate sell %.0f %s failed: %v\n", sellQty, item.ItemID, err) //nolint:errcheck
				continue
			}
			// An accepted sell can fill nothing (live 2026-12-04: one real fill in
			// 301 "liquidations" by trader-8). Only a reported fill counts, or the
			// pass repeats forever with the cargo still aboard.
			qty, total, ok := soldFill(deps.Client.GetRawJSON("sell"))
			if !ok {
				fmt.Fprintf(out, "haul: liquidate sell %.0f %s filled nothing (bid @%.0f gone); carrying it for %s\n", sellQty, item.ItemID, here.BestBid, haulDumpSystem) //nolint:errcheck
				continue
			}
			fmt.Fprintf(out, "haul: liquidated %.0f %s into local buy order for %.0f cr (cost %.0f/u)\n", qty, item.ItemID, total, basis) //nolint:errcheck
			now := haulNow(deps).UTC().Format(time.RFC3339)
			if err := deps.Market.RecordHaulResult(ctx, market.HaulResult{
				AgentID: deps.AgentID, ItemID: item.ItemID, Qty: qty,
				BuyPricePaid: basis, SellPriceGot: total / qty, RealizedProfit: total - basis*qty,
				SoldAt: now,
			}); err != nil {
				fmt.Fprintf(out, "haul: record liquidation %s: %v\n", item.ItemID, err) //nolint:errcheck
			}
			acted = true
			continue
		}
		// No buyer here: carry it. Leftovers go to CRFT faction storage at
		// Conjunction Junction (haulDumpLeftovers) instead of a long-lived ask.
		fmt.Fprintf(out, "haul: no buyer for %.0f %s here; carrying it for %s\n", item.Quantity, item.ItemID, haulDumpSystem) //nolint:errcheck
	}
	return acted
}

// haulLiquidateFloor is the lowest price, as a share of cost basis, a leftover
// is spot-sold at: a small loss frees the hold, a dump at 1-2 cr does not.
const haulLiquidateFloor = 0.9

// bidDepthAtOrAbove sums the buy-order quantity for itemID at station priced at
// or above floor, from the latest captured book. 0 when the book is unknown.
func bidDepthAtOrAbove(ctx context.Context, store OpportunityStore, station, itemID string, floor float64) float64 {
	orders, err := store.GetStationOrders(ctx, station, itemID)
	if err != nil {
		return 0
	}
	depth := 0.0
	for _, o := range orders {
		if o.Side == "buy" && o.PriceEach >= floor { // the query is already item-filtered
			depth += o.Quantity
		}
	}
	return depth
}

// cargoQty returns how many units of itemID are in the ship's cargo (0 if none).
func cargoQty(state *game.State, itemID string) float64 {
	if state == nil {
		return 0
	}
	for _, c := range state.Ship.Cargo {
		if c.ItemID == itemID {
			return c.Quantity
		}
	}
	return 0
}

// Leftover cargo -- a failed arbitrage leg's goods, or anything else a hauler
// holds with no buyer at hand -- goes to CRFT faction storage at Conjunction
// Junction rather than a long-lived ask at cost: the odds and ends eventually
// come up in some crafting request (operator, 2026-11-01). The hauler carries
// them until its work brings it near Cloverfield, then detours and gifts them
// to the resident CRFT member there, whose faction_deposit_all sweep moves
// them into faction storage.
const (
	haulDumpSystem    = "cloverfield"
	haulDumpPOI       = "862e07fa76571d0a76cab3cbaf4046e7" // Conjunction Junction
	haulDumpRecipient = "miningbot_0000"
	// haulDumpRadius is how close (jumps) a hauler must be to detour.
	haulDumpRadius = 3
	// haulDumpHoldShare: leftovers filling more than this share of the hold go
	// regardless of distance, so one bad haul cannot hobble a hauler for days.
	haulDumpHoldShare = 0.5
)

// defaultHaulDumpUsername resolves the dump recipient's in-game name.
var defaultHaulDumpUsername = func() (string, error) { return UsernameFor("", haulDumpRecipient) }

// haulDumpUsername is a seam for tests.
var haulDumpUsername = defaultHaulDumpUsername

// haulKeepForDump closes a failed arbitrage leg without selling: the claim is
// completed so it is not re-hauled, and the goods stay aboard as leftovers.
func haulKeepForDump(ctx context.Context, deps HaulDeps, out io.Writer, opp market.ArbitrageOpportunity, held float64, bookClaimID int64) error {
	fmt.Fprintf(out, "haul: opp %d keeping %.0f %s for %s faction storage\n", opp.ID, held, opp.ItemID, haulDumpSystem) //nolint:errcheck
	if _, err := deps.Market.CompleteOpportunity(ctx, opp.ID, deps.AgentID); err != nil {
		fmt.Fprintf(out, "haul: opp %d complete-after-keep failed: %v\n", opp.ID, err) //nolint:errcheck
	}
	if bookClaimID > 0 {
		if err := deps.Market.CompleteBookClaim(ctx, bookClaimID, deps.AgentID); err != nil {
			fmt.Fprintf(out, "haul: opp %d complete book claim (keep) failed: %v\n", opp.ID, err) //nolint:errcheck
		}
	}
	return nil
}

// haulDumpLeftovers detours to Conjunction Junction and gifts every leftover
// (non-reserved) cargo item to haulDumpRecipient when the hauler is within
// haulDumpRadius jumps, or when leftovers fill more than haulDumpHoldShare of
// the hold. Returns true if it made the trip this pass.
func haulDumpLeftovers(ctx context.Context, deps HaulDeps, out io.Writer) bool {
	state := deps.Client.GetState()
	if state == nil {
		return false
	}
	var items []game.CargoItem
	leftover := 0.0
	for _, c := range state.Ship.Cargo {
		if c.Quantity > 0 && !haulReservedCargo[c.ItemID] {
			items = append(items, c)
			leftover += c.Quantity
		}
	}
	if len(items) == 0 {
		return false
	}
	route, err := deps.Client.FindRoute(ctx, haulDumpPOI)
	if err != nil {
		fmt.Fprintf(out, "haul: leftovers: route to %s: %v; carrying on\n", haulDumpSystem, err) //nolint:errcheck
		return false
	}
	heavy := state.Ship.CargoCapacity > 0 && leftover > haulDumpHoldShare*state.Ship.CargoCapacity
	if len(route) > haulDumpRadius && !heavy {
		return false
	}
	recipient, err := haulDumpUsername()
	if err != nil {
		fmt.Fprintf(out, "haul: leftovers: %v; carrying on\n", err) //nolint:errcheck
		return false
	}
	fmt.Fprintf(out, "haul: taking %d leftover item(s) (%.0f units) to %s, %d jump(s)\n", len(items), leftover, haulDumpSystem, len(route)) //nolint:errcheck
	if err := haulAutopilot(ctx, deps, out, haulDumpSystem, haulDumpPOI, nil); err != nil {
		fmt.Fprintf(out, "haul: leftovers: transit to %s failed: %v; will retry\n", haulDumpSystem, err) //nolint:errcheck
		return true
	}
	if err := deps.Client.Dock(ctx); err != nil && !strings.Contains(err.Error(), "Already docked") {
		fmt.Fprintf(out, "haul: leftovers: dock at %s failed: %v; will retry\n", haulDumpSystem, err) //nolint:errcheck
		return true
	}
	for _, c := range items {
		if err := deps.Client.SendGift(ctx, map[string]any{
			"recipient": recipient,
			"item_id":   c.ItemID,
			"quantity":  int(c.Quantity),
			"source":    "cargo",
		}); err != nil {
			fmt.Fprintf(out, "haul: leftovers: gift %.0f %s to %s failed: %v\n", c.Quantity, c.ItemID, haulDumpRecipient, err) //nolint:errcheck
			continue
		}
		fmt.Fprintf(out, "haul: leftovers: gave %.0f %s to %s\n", c.Quantity, c.ItemID, haulDumpRecipient) //nolint:errcheck
	}
	// send_gift does not update the cached hold. Without a fresh read the next
	// pass still sees the gifted goods and dumps them again, every gift failing
	// insufficient_cargo (trader-4, 2026-12-04).
	if err := deps.Client.GetCargo(ctx); err != nil {
		fmt.Fprintf(out, "haul: leftovers: cargo refresh failed: %v\n", err) //nolint:errcheck
	}
	return true
}
