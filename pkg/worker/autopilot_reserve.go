package worker

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/knowledge"
)

// routeReserve is the fuel a route should keep beyond its jump estimate: one
// spare jump, plus one more for the in-system hop to targetPOI when there is
// one (find_route does not price it). Zero when the jump cost is unknown.
func routeReserve(fuelPerJump int, targetPOI string) int {
	if fuelPerJump <= 0 {
		return 0
	}
	if targetPOI != "" {
		return 2 * fuelPerJump
	}
	return fuelPerJump
}

// pendingRetries bounds waitOutPending: a jump settles within a couple of
// ticks, so five tick-long waits clear anything but a genuinely stuck action.
const pendingRetries = 5

// shipBusy reports whether err is the server saying the ship cannot act yet
// because an earlier action is still settling: "action pending" while a
// queued action finishes, or "You are not in a system" while a jump is in
// flight (live 2026-12-03, explorer-3's deliver). Both clear within ticks.
func shipBusy(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "action pending") || strings.Contains(msg, "not in a system")
}

// waitOutPending runs act, and while the server answers that the ship is
// still busy (see shipBusy), waits a tick and tries again. Any other error,
// or the last busy one, is returned.
func waitOutPending(ctx context.Context, act func() error) error {
	return waitOutBusy(ctx, pendingRetries, act)
}

// jumpSettleRetries bounds a wait that may start mid-jump: one jump takes
// about six ticks (~60s live), so twelve tick-long waits cover a full jump
// plus the arrival settle.
const jumpSettleRetries = 12

// waitOutBusy is waitOutPending with an explicit retry budget.
func waitOutBusy(ctx context.Context, retries int, act func() error) error {
	var err error
	for range retries {
		if err = act(); err == nil || !shipBusy(err) {
			return err
		}
		settle(ctx, game.SleepTick)
		if ctx.Err() != nil {
			return err
		}
	}
	return err
}

// refuelStopIfShort tops up at the station in systemID when the ship holds
// less than need, the fuel the rest of the route plus its reserve calls for.
// Best effort: no usable station, a dry desk or a failed hop leaves the ship
// to fly on as before. Each system is tried at most once per route.
//
// cheaperAhead, when set, is asked whether the fuel aboard reaches a cheaper
// pump further along the route (cheaperPumpAhead); the stop is then passed up.
func refuelStopIfShort(ctx context.Context, kb knowledge.Base, client game.GameClient, out io.Writer, systemID string, need int, unlocked bool, tried map[string]bool, cheaperAhead func(poi string, fuel float64) (string, bool)) {
	if kb == nil || systemID == "" || tried[systemID] {
		return
	}
	// Prefer a station known to sell fuel; fall back to any usable one when
	// the KB has no service list for this system's stations.
	poi := refuelStationPOI(ctx, kb, systemID, unlocked)
	if poi == "" {
		poi = haulUsableStationPOI(ctx, kb, systemID, unlocked)
	}
	if poi == "" {
		return
	}
	// Jump arrivals do not refresh the cached fuel, so re-read it here, where
	// a stop is possible (trader-8, 11-15: every check read its departure 89
	// and it flew a 34-jump route past five refuel stations to 5/110).
	_ = client.GetStatus(ctx)
	st := client.GetState()
	if st == nil {
		return
	}
	fuel, maxFuel := st.GetFuel()
	if fuel >= float64(need) || fuel >= maxFuel {
		return
	}
	if cheaperAhead != nil {
		if next, ok := cheaperAhead(poi, fuel); ok {
			fmt.Fprintf(out, "  Fuel %.0f is short of the %d the rest of the route needs; passing %s for the cheaper pump at %s\n", fuel, need, poi, next) //nolint:errcheck
			return
		}
	}
	tried[systemID] = true
	fmt.Fprintf(out, "  Fuel %.0f is short of the %d the rest of the route needs; refuelling at %s\n", fuel, need, poi) //nolint:errcheck
	if !st.IsDocked() {
		waitOutHold(ctx, out, client)
		if err := waitOutPending(ctx, func() error { _, err := client.Travel(ctx, poi); return err }); err != nil {
			fmt.Fprintf(out, "  refuel stop: travel to %s failed: %v; flying on\n", poi, err) //nolint:errcheck
			return
		}
		if err := waitOutPending(ctx, func() error { return client.Dock(ctx) }); err != nil {
			fmt.Fprintf(out, "  refuel stop: dock at %s failed: %v; flying on\n", poi, err) //nolint:errcheck
			return
		}
	}
	if err := waitOutPending(ctx, func() error { return client.Refuel(ctx) }); err != nil {
		fmt.Fprintf(out, "  refuel stop: refuel at %s failed: %v; flying on\n", poi, err) //nolint:errcheck
		return
	}
	_ = client.GetStatus(ctx)
	if s := client.GetState(); s != nil {
		f2, m2 := s.GetFuel()
		fmt.Fprintf(out, "  Refueled at %s: %.0f/%.0f\n", poi, f2, m2) //nolint:errcheck
	}
}

// routeFuelFeasible reports whether a route of len(refuelAt) jumps at perJump
// fuel each can be flown starting with fuel in a tank of tank, when the ship
// fills up wherever refuelAt[i] is true (the system it is in before jump i;
// refuelAt[0] is the origin). Reaching the station is an in-system hop, so a
// stop only counts when the ship arrives with at least perJump fuel left (the
// same one-hop allowance routeReserve makes).
func routeFuelFeasible(fuel, tank, perJump int, refuelAt []bool) bool {
	for _, stop := range refuelAt {
		if stop && fuel >= perJump {
			fuel = tank
		}
		fuel -= perJump
		if fuel < 0 {
			return false
		}
	}
	return true
}

// refuelStationPOI is a station POI in systemID the ship may dock at whose
// base is KNOWN to sell fuel (the "refuel" service). "" when there is none.
func refuelStationPOI(ctx context.Context, kb knowledge.Base, systemID string, unlocked bool) string {
	if kb == nil {
		return ""
	}
	pois, err := kb.GetPOIs(ctx, systemID)
	if err != nil {
		return ""
	}
	for _, p := range pois {
		if p.Type != "station" {
			continue
		}
		base, berr := kb.GetBaseByPOI(ctx, p.ID)
		if berr != nil || base == nil || base.IsOutpost() || (!base.PublicAccess && !unlocked) {
			continue
		}
		if base.Services["refuel"] {
			return p.ID
		}
	}
	return ""
}

// cheaperPumpMarginJumps is the fuel, in jumps, a ship must have left over on
// reaching a cheaper pump to pass up the one it is at: the in-system hop to
// the station and one spare.
const cheaperPumpMarginJumps = 2

// cheaperPumpAhead is the nearest public empire station among the systems
// ahead (in route order; ahead[0] is one jump away) that is known to charge
// less per unit than poi and that fuel reaches with cheaperPumpMarginJumps to
// spare. Player stations ahead never count: they may be dry or closed. An
// unknown price at either end never passes up a stop.
func cheaperPumpAhead(ctx context.Context, kb knowledge.Base, priceAt FuelPriceAt, poi string, fuel float64, perJump int, ahead []string) (string, bool) {
	if priceAt == nil || perJump <= 0 {
		return "", false
	}
	here, ok := priceAt(poi)
	if !ok {
		return "", false
	}
	for i, systemID := range ahead {
		if fuel < float64((i+1+cheaperPumpMarginJumps)*perJump) {
			break
		}
		next := refuelStationPOI(ctx, kb, systemID, false)
		if !huntFuelStation(ctx, kb, next) {
			continue
		}
		if price, known := priceAt(next); known && price < here {
			return next, true
		}
	}
	return "", false
}
