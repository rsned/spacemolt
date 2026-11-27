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
	"github.com/rsned/spacemolt/pkg/game/serverapi"
	"github.com/rsned/spacemolt/pkg/knowledge"
	"github.com/rsned/spacemolt/pkg/navigation"
)

// Tow modes: what the salvage yard does with the towed wreck.
const (
	towModeScrap = "scrap"
	towModeSell  = "sell"
)

// ValidateTowMode checks a --tow-mode value: empty (scrap), scrap or sell.
func ValidateTowMode(mode string) error {
	switch mode {
	case "", towModeScrap, towModeSell:
		return nil
	}
	return fmt.Errorf("unknown tow mode %q (want %s or %s)", mode, towModeScrap, towModeSell)
}

// DefaultTowHomeBaseID is Cloverfield's base id, the tow role's default home.
const DefaultTowHomeBaseID = "c976fa7df53c87f9616165d7d411b41a"

// TowDeps wires one tow trip.
type TowDeps struct {
	Client game.GameClient
	KB     knowledge.Base
	Out    io.Writer
	// AgentID is this worker, recorded as SeenBy on the sightings it writes.
	AgentID string
	// Mode is towModeScrap (default) or towModeSell.
	Mode string
	// HomeBaseID is the faction's home station: delivered there, the hold's
	// loot and the scrap output go to faction storage.
	HomeBaseID       string
	AvoidSystemsPath string
	// Now is the clock for the fresh-carcass guard; nil means time.Now.
	Now func() time.Time
}

func (d TowDeps) out() io.Writer {
	if d.Out == nil {
		return io.Discard
	}
	return d.Out
}

func (d TowDeps) now() time.Time {
	if d.Now == nil {
		return time.Now()
	}
	return d.Now()
}

func (d TowDeps) autopilot(ctx context.Context, system, poi string) error {
	if st := d.Client.GetState(); st != nil && st.Doc {
		if err := d.Client.Undock(ctx); err != nil {
			return fmt.Errorf("undock: %w", err)
		}
	}
	return Autopilot(ctx, AutopilotDeps{Client: d.Client, Out: d.out(), KB: d.KB, AvoidSystemsPath: d.AvoidSystemsPath}, system, poi)
}

// towSystem is the ship's current system id.
func towSystem(st *game.State) string { return cmp.Or(st.System.ID, st.CurrentSystem) }

// TowTrip makes one trip: fly to the best open ship wreck, sweep its POI
// (loot carcasses, record the rest), tow the wreck to a salvage yard and scrap
// or sell it there. A ship already towing goes straight to delivery. Nothing
// to tow logs and returns nil; the dispatch loop paces the next try.
//
// Towing is read from the player's towing_wreck_id (State.Player.TowingWreckID);
// a get_wrecks entry towed by our own player id counts as well.
func TowTrip(ctx context.Context, deps TowDeps) error {
	out := deps.out()
	store, ok := deps.KB.(knowledge.WreckSightingStore)
	if !ok {
		return errors.New("tow: knowledge base has no wreck sighting store")
	}
	// The cached towing_wreck_id is only as fresh as the last player
	// payload; re-read it before trusting it either way.
	statusErr := deps.Client.GetStatus(ctx)
	if statusErr != nil {
		fmt.Fprintf(out, "tow: get_status: %v; using cached state\n", statusErr) //nolint:errcheck
	}
	st := deps.Client.GetState()
	if st == nil {
		return errors.New("tow: no cached state")
	}
	towing := st.Player.TowingWreckID
	if towing == "" && statusErr != nil {
		// get_status failed, so the cached payload may be stale: the KB
		// remembers what this player put on its line. A fresh status with
		// no towing_wreck_id is the truth and overrides the KB.
		towing = towKBTow(ctx, store, st.Player.ID)
	}
	if towEscapeBattle(ctx, deps, store, towing, nil) {
		return fmt.Errorf("tow: %w", ErrFleeingBattle)
	}
	if towing != "" {
		fmt.Fprintf(out, "tow: already towing %s; delivering\n", towing) //nolint:errcheck
		return towDeliver(ctx, deps, store, towing)
	}

	yards, err := store.SalvageYards(ctx)
	if err != nil {
		return fmt.Errorf("tow: salvage yards: %w", err)
	}
	if len(yards) == 0 {
		fmt.Fprintln(out, "tow: no salvage yard known") //nolint:errcheck
		return nil
	}
	sightings, err := store.OpenWreckSightings(ctx, st.CurrentTick)
	if err != nil {
		return fmt.Errorf("tow: open wreck sightings: %w", err)
	}
	target, ok := towPickTarget(ctx, deps, st, sightings)
	if !ok {
		fmt.Fprintln(out, "tow: no towable wreck") //nolint:errcheck
		return nil
	}
	s := target.Sighting
	fmt.Fprintf(out, "tow: target %s (%s, salvage %d) at %s, %d jump(s)\n", s.WreckID, s.ShipClass, s.SalvageValue, s.POIID, target.Jumps) //nolint:errcheck
	if terr := deps.autopilot(ctx, s.SystemID, s.POIID); terr != nil {
		if towEscapeBattle(ctx, deps, store, "", terr) {
			return fmt.Errorf("tow: %w", ErrFleeingBattle)
		}
		if towRouteRefused(terr) {
			// The movement gates will refuse this route on every trip.
			fmt.Fprintf(out, "tow: route to %s refused (%v); marked %s\n", s.WreckID, terr, towStatusSkip) //nolint:errcheck
			towMark(ctx, deps, store, s.WreckID, towStatusSkip)
		}
		return fmt.Errorf("tow: transit to %s: %w", s.POIID, terr)
	}
	if towEscapeBattle(ctx, deps, store, "", nil) {
		return fmt.Errorf("tow: %w", ErrFleeingBattle)
	}

	wrecks, err := towReadWrecks(ctx, deps)
	if err != nil {
		return fmt.Errorf("tow: %w", err)
	}
	selfID := ""
	if st := deps.Client.GetState(); st != nil {
		selfID = st.Player.ID
	}
	if i := slices.IndexFunc(wrecks, func(w serverapi.Wreck) bool { return selfID != "" && w.TowedByPlayerID == selfID }); i >= 0 {
		towSweepPOI(ctx, deps, wrecks, wrecks[i].ID)
		fmt.Fprintf(out, "tow: get_wrecks shows we already tow %s; delivering\n", wrecks[i].ID) //nolint:errcheck
		return towDeliver(ctx, deps, store, wrecks[i].ID)
	}
	towSweepPOI(ctx, deps, wrecks, s.WreckID)

	i := slices.IndexFunc(wrecks, func(w serverapi.Wreck) bool { return w.ID == s.WreckID })
	if i < 0 || wrecks[i].TowedByPlayerID != "" {
		fmt.Fprintf(out, "tow: %s is gone or already in tow; marked gone\n", s.WreckID) //nolint:errcheck
		towMark(ctx, deps, store, s.WreckID, "gone")
		return nil
	}
	if err := deps.Client.TowWreck(ctx, s.WreckID); err != nil {
		switch {
		case towOwnTowErr(err):
			// Our own line is already busy: the target is fine, deliver
			// whatever we are towing.
			own := towKBTow(ctx, store, selfID)
			fmt.Fprintf(out, "tow: tow_wreck %s refused (%v): already towing %q; delivering\n", s.WreckID, err, own) //nolint:errcheck
			return towDeliver(ctx, deps, store, own)
		case towGoneErr(err):
			fmt.Fprintf(out, "tow: tow_wreck %s refused (%v); marked gone\n", s.WreckID, err) //nolint:errcheck
			towMark(ctx, deps, store, s.WreckID, "gone")
			return nil
		case !towSkippableRefusal(ctx, err):
			// Transport, context, battle, position or fuel trouble: the
			// target may be fine, so keep it open and let the next trip
			// retry -- up to towMaxTowFailures in a row, then skip it.
			towCountFailure(ctx, deps, store, s.WreckID)
			if towEscapeBattle(ctx, deps, store, "", err) {
				return fmt.Errorf("tow: %w", ErrFleeingBattle)
			}
			return fmt.Errorf("tow: tow_wreck %s: %w", s.WreckID, err)
		default:
			// Any other server refusal (a hull tier the catalog got wrong,
			// say) would repeat on every trip: take the row out of the open set.
			fmt.Fprintf(out, "tow: tow_wreck %s refused (%v); marked %s\n", s.WreckID, err, towStatusSkip) //nolint:errcheck
			towMark(ctx, deps, store, s.WreckID, towStatusSkip)
			return nil
		}
	}
	fmt.Fprintf(out, "tow: towing %s\n", s.WreckID) //nolint:errcheck
	// Keep the row open but towed by us, so no other looter flies for it.
	row := knowledge.WreckSightingFromAPI(wrecks[i], deps.AgentID, towTick(deps), deps.now())
	row.TowedBy = selfID
	if err := store.UpsertWreckSightings(ctx, []knowledge.WreckSighting{row}); err != nil {
		fmt.Fprintf(out, "tow: record tow of %s: %v\n", s.WreckID, err) //nolint:errcheck
	}
	return towDeliver(ctx, deps, store, s.WreckID)
}

// towPickTarget chooses the wreck to fly for, from the ship's hull tier and
// the jump distance to each sighting's system.
func towPickTarget(ctx context.Context, deps TowDeps, st *game.State, sightings []knowledge.WreckSighting) (towTarget, bool) {
	if len(sightings) == 0 {
		return towTarget{}, false
	}
	classes, err := deps.KB.GetShipClasses(ctx)
	if err != nil {
		fmt.Fprintf(deps.out(), "tow: ship classes: %v\n", err) //nolint:errcheck
		return towTarget{}, false
	}
	tierOf := make(map[string]int, len(classes))
	for _, c := range classes {
		tierOf[c.ID] = c.Tier
	}
	ownTier, ok := tierOf[st.Ship.ClassID]
	if !ok {
		fmt.Fprintf(deps.out(), "tow: own hull %q has no catalog tier\n", st.Ship.ClassID) //nolint:errcheck
		return towTarget{}, false
	}
	systems := make([]string, 0, len(sightings))
	for _, s := range sightings {
		systems = append(systems, s.SystemID)
	}
	jumps := towJumps(ctx, deps, towSystem(st), systems)
	ticksPerJump := int64(missionJumpTicks(shipSpeed(deps.Client)))
	return pickTowTarget(sightings, ownTier, tierOf, jumps, st.CurrentTick, ticksPerJump)
}

// towDeliver flies the towed wreck to a salvage yard, docks, and scraps or
// sells it. A failure keeps the tow and returns the error: the next trip
// starts with the wreck still on the line and tries again.
func towDeliver(ctx context.Context, deps TowDeps, store knowledge.WreckSightingStore, wreckID string) error {
	out := deps.out()
	st := deps.Client.GetState()
	if st == nil {
		return errors.New("tow: no cached state")
	}
	yards, err := store.SalvageYards(ctx)
	if err != nil {
		return fmt.Errorf("tow: salvage yards: %w", err)
	}
	systems := make([]string, 0, len(yards))
	for _, y := range yards {
		systems = append(systems, y.SystemID)
	}
	jumps := towJumps(ctx, deps, towSystem(st), systems)
	yards = slices.Clone(yards) // trimmed below; never the store's slice
	// A yard whose route the movement gates refuse (an avoided hop or a
	// stronghold the KB map did not show) drops out and the next yard is
	// tried in the same trip; the tow stays on the line throughout.
	var yard knowledge.SalvageYard
	for range len(yards) {
		var ok bool
		yard, ok = pickSalvageYard(yards, jumps, deps.HomeBaseID)
		if !ok {
			return fmt.Errorf("tow: no reachable salvage yard from %s for %s", towSystem(st), wreckID)
		}
		fmt.Fprintf(out, "tow: delivering %s to %s (%s)\n", wreckID, cmp.Or(yard.BaseName, yard.BaseID), yard.SystemID) //nolint:errcheck
		err := deps.autopilot(ctx, yard.SystemID, yard.POIID)
		if err == nil {
			break
		}
		if towEscapeBattle(ctx, deps, store, wreckID, err) {
			return fmt.Errorf("tow: %w", ErrFleeingBattle)
		}
		if !towRouteRefused(err) {
			return fmt.Errorf("tow: transit to %s: %w", yard.POIID, err)
		}
		fmt.Fprintf(out, "tow: route to yard %s refused (%v); trying another yard\n", yard.POIID, err) //nolint:errcheck
		yards = slices.DeleteFunc(yards, func(y knowledge.SalvageYard) bool { return y.BaseID == yard.BaseID })
		if len(yards) == 0 {
			return fmt.Errorf("tow: no reachable salvage yard from %s for %s: %w", towSystem(st), wreckID, err)
		}
	}
	if towEscapeBattle(ctx, deps, store, wreckID, nil) {
		return fmt.Errorf("tow: %w", ErrFleeingBattle)
	}
	if err := dockIdempotent(ctx, deps.Client); err != nil {
		return fmt.Errorf("tow: dock at %s: %w", yard.POIID, err)
	}
	verb, act := "scrap_wreck", deps.Client.ScrapWreck
	if deps.Mode == towModeSell {
		verb, act = "sell_wreck", deps.Client.SellWreck
	}
	if err := act(ctx); err != nil {
		if towNotTowingErr(err) {
			// The tow already ended (a scrap whose reply we missed, or a
			// stale towing_wreck_id): nothing on the line to deliver.
			fmt.Fprintf(out, "tow: %s refused (%v): nothing in tow; %s marked taken\n", verb, err, nonEmpty(wreckID, "wreck")) //nolint:errcheck
			towMark(ctx, deps, store, wreckID, "taken")
			return nil
		}
		if serr := deps.Client.GetStatus(ctx); serr != nil {
			fmt.Fprintf(out, "tow: get_status after %s: %v; using cached state\n", verb, serr) //nolint:errcheck
		}
		if st := deps.Client.GetState(); st != nil && st.Player.TowingWreckID == "" {
			// The yard refused and the state shows nothing on the line:
			// whatever the wording, there is no tow to deliver. Clear the
			// row so the next trip does not repeat an empty delivery.
			fmt.Fprintf(out, "tow: %s refused (%v) and nothing is in tow; %s marked gone\n", verb, err, nonEmpty(wreckID, "wreck")) //nolint:errcheck
			towMark(ctx, deps, store, wreckID, "gone")
			return nil
		}
		return fmt.Errorf("tow: %s %s at %s: %w", verb, wreckID, yard.POIID, err)
	}
	fmt.Fprintf(out, "tow: %s %s at %s\n", verb, wreckID, cmp.Or(yard.BaseName, yard.BaseID)) //nolint:errcheck
	towMark(ctx, deps, store, wreckID, "taken")
	if deps.HomeBaseID != "" && (yard.BaseID == deps.HomeBaseID || yard.POIID == deps.HomeBaseID) {
		towDepositHome(ctx, deps)
	}
	return nil
}

// towDepositHome moves the hold's loot and scrap output into faction storage
// at the home yard: cargo to personal storage, then the FactionDepositAll
// sweep the haul-leftovers path relies on. Errors are logged; the trip itself
// already succeeded.
func towDepositHome(ctx context.Context, deps TowDeps) {
	out := deps.out()
	if err := deps.Client.GetCargo(ctx); err != nil {
		fmt.Fprintf(out, "tow: deposit: get_cargo: %v; using cached hold\n", err) //nolint:errcheck
	}
	st := deps.Client.GetState()
	if st == nil {
		return
	}
	for _, c := range st.Ship.Cargo {
		qty := int(c.Quantity)
		if qty <= 0 || huntBankIsReserved(ctx, deps.KB, c.ItemID) {
			continue
		}
		if err := deps.Client.DepositItemsPayload(ctx, map[string]any{
			"item_id": c.ItemID, "quantity": qty, "source": "cargo", "target": "self",
		}); err != nil {
			fmt.Fprintf(out, "tow: deposit %s x%d: %v\n", c.ItemID, qty, err) //nolint:errcheck
		}
	}
	skip, ok := towReservedStorage(ctx, deps)
	if !ok {
		fmt.Fprintln(out, "tow: deposit: storage unread; faction sweep skipped") //nolint:errcheck
		return
	}
	n, err := FactionDepositAll(ctx, deps.Client, skip)
	if err != nil {
		fmt.Fprintf(out, "tow: %v\n", err) //nolint:errcheck
	}
	fmt.Fprintf(out, "tow: moved %d item type(s) to faction storage\n", n) //nolint:errcheck
}

// towReservedStorage is the skip set for the faction sweep: every item in
// personal storage here that huntBankIsReserved keeps (fuel, repair stock,
// ammo, consumables), so the sweep leaves the ship's own supplies alone.
// false when storage could not be read: no sweep then.
func towReservedStorage(ctx context.Context, deps TowDeps) (map[string]bool, bool) {
	if err := deps.Client.ViewStorage(ctx); err != nil {
		fmt.Fprintf(deps.out(), "tow: deposit: view_storage: %v\n", err) //nolint:errcheck
		return nil, false
	}
	held, _ := consignHeld(deps.Client.GetRawJSON("storage"))
	skip := map[string]bool{}
	for id := range held {
		if huntBankIsReserved(ctx, deps.KB, id) {
			skip[id] = true
		}
	}
	return skip, true
}

// towSweepPOI loots the cargo at the POI into the hold, before tow_wreck:
// the target's first (it is ours to take, fresh or not), then every other
// carcass and ship wreck in get_wrecks order, skipping one in someone else's
// tow and any seen within towFreshCarcassAge (left to its killer). Ship wreck
// modules are not lootable in space and stay on the wreck. It records every
// wreck it saw.
func towSweepPOI(ctx context.Context, deps TowDeps, wrecks []serverapi.Wreck, target string) {
	out := deps.out()
	store, ok := deps.KB.(knowledge.WreckSightingStore)
	if !ok || len(wrecks) == 0 {
		return
	}
	now := deps.now()
	known := map[string]knowledge.WreckSighting{}
	if rows, err := store.OpenWreckSightings(ctx, towTick(deps)); err == nil {
		for _, r := range rows {
			known[r.WreckID] = r
		}
	}
	free := 0.0
	selfID := ""
	if st := deps.Client.GetState(); st != nil {
		free = st.Ship.CargoCapacity - st.Ship.CargoUsed
		selfID = st.Player.ID
	}
	order := make([]serverapi.Wreck, 0, len(wrecks))
	if i := slices.IndexFunc(wrecks, func(w serverapi.Wreck) bool { return w.ID == target }); i >= 0 {
		order = append(order, wrecks[i])
	}
	for _, w := range wrecks {
		if w.ID != target {
			order = append(order, w)
		}
	}
	wrecks = order
	tick := towTick(deps)
	rows := make([]knowledge.WreckSighting, 0, len(wrecks))
	for _, w := range wrecks {
		looted := map[string]float64{}
		othersTow := w.TowedByPlayerID != "" && w.TowedByPlayerID != selfID
		if len(w.Cargo) > 0 && !othersTow {
			seen := knowledge.WreckSighting{SeenAt: known[w.ID].SeenAt}
			if seen.SeenAt.IsZero() {
				if t, err := time.Parse(time.RFC3339, w.CreatedAt); err == nil {
					seen.SeenAt = t
				}
			}
			if w.ID != target && !towCarcassFree(seen, now) {
				fmt.Fprintf(out, "tow: wreck %s is fresh; leaving it to its killer\n", w.ID) //nolint:errcheck
			} else {
				for _, it := range w.Cargo {
					qty := min(it.Quantity, free)
					if qty <= 0 {
						fmt.Fprintf(out, "tow: hold full; leaving %.0f %s on wreck %s\n", it.Quantity, it.ItemID, w.ID) //nolint:errcheck
						break
					}
					if err := deps.Client.LootWreck(ctx, w.ID, it.ItemID, qty); err != nil {
						fmt.Fprintf(out, "tow: loot %.0f %s from %s: %v\n", qty, it.ItemID, w.ID, err) //nolint:errcheck
						continue
					}
					free -= qty
					looted[it.ItemID] += qty
					fmt.Fprintf(out, "tow: looted %.0f %s from %s wreck %s\n", qty, it.ItemID, w.Type, w.ID) //nolint:errcheck
				}
			}
		}
		if len(looted) > 0 {
			rest := make([]serverapi.CargoItem, 0, len(w.Cargo))
			for _, it := range w.Cargo {
				it.Quantity -= looted[it.ItemID]
				if it.Quantity > 0 {
					rest = append(rest, it)
				}
			}
			w.Cargo = rest
		}
		// SeenAt is now; the store keeps the first sighting's seen_at on
		// conflict, which is what the fresh-carcass guard reads.
		row := knowledge.WreckSightingFromAPI(w, deps.AgentID, tick, now)
		if w.Type == huntWreckTypeCreature && len(w.Cargo) == 0 {
			row.Status = "taken"
		}
		rows = append(rows, row)
	}
	if err := store.UpsertWreckSightings(ctx, rows); err != nil {
		fmt.Fprintf(out, "tow: record wreck sightings: %v\n", err) //nolint:errcheck
	}
}

// towReadWrecks runs get_wrecks at the current POI and parses the reply.
func towReadWrecks(ctx context.Context, deps TowDeps) ([]serverapi.Wreck, error) {
	if err := deps.Client.GetWrecks(ctx); err != nil {
		return nil, fmt.Errorf("get_wrecks: %w", err)
	}
	raw := deps.Client.GetRawJSON("wrecks")
	if len(raw) == 0 {
		return nil, nil
	}
	var resp serverapi.GetWrecksResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("parse wrecks: %w", err)
	}
	return resp.Wrecks, nil
}

// towStatusSkip takes a wreck out of the open set after a tow_wreck refusal
// that is neither "gone" nor about our own line, an unflyable route, or
// towMaxTowFailures failed attempts. It is sticky: a later sighting does not
// reopen it (UpsertWreckSightings).
const towStatusSkip = "skip"

// towMaxTowFailures is how many consecutive tow_wreck failures of any kind a
// wreck gets before it is marked skip.
const towMaxTowFailures = 3

// towCountFailure records a failed tow_wreck and marks the wreck skip once it
// reaches towMaxTowFailures. A canceled trip does not count.
func towCountFailure(ctx context.Context, deps TowDeps, store knowledge.WreckSightingStore, wreckID string) {
	if ctx.Err() != nil {
		return
	}
	n, err := store.RecordWreckTowFailure(ctx, wreckID)
	if err != nil {
		fmt.Fprintf(deps.out(), "tow: count tow failure on %s: %v\n", wreckID, err) //nolint:errcheck
		return
	}
	if n >= towMaxTowFailures {
		fmt.Fprintf(deps.out(), "tow: tow_wreck %s failed %d times in a row; marked %s\n", wreckID, n, towStatusSkip) //nolint:errcheck
		towMark(ctx, deps, store, wreckID, towStatusSkip)
	}
}

// towGoneErr reports whether a tow_wreck refusal means the wreck is no longer
// there to take (despawned, salvaged, or on someone else's line). The server
// wording is unmeasured.
func towGoneErr(err error) bool {
	m := strings.ToLower(err.Error())
	return strings.Contains(m, "not found") || strings.Contains(m, "no such") ||
		strings.Contains(m, "being towed") || strings.Contains(m, "towed by")
}

// towOwnTowErr reports whether a tow_wreck refusal is about our own line
// already being in use, which says nothing about the target.
func towOwnTowErr(err error) bool {
	m := strings.ToLower(err.Error())
	return strings.Contains(m, "already towing") || strings.Contains(m, "you are already") ||
		strings.Contains(m, "you are towing") || strings.Contains(m, "you are currently towing")
}

// towTransientCodes are *game.ServerError codes the client synthesizes or that
// pass with time; they never say anything about the wreck.
var towTransientCodes = map[string]bool{"send_failed": true, "rate_limited": true, "": true}

// towTransientWords mark a server refusal about the ship's own situation
// (battle, docking, distance, fuel, power, a busy action queue), which a
// later trip can get past.
var towTransientWords = []string{
	"battle", "dock", "range", "too far", "fuel", "power", "energy", "cooldown",
	"busy", "pending", "timeout", "timed out", "try again", "rate limit",
}

// towSkippableRefusal reports whether a tow_wreck error is a server refusal
// about the wreck itself, worth taking the target out of the open set for.
// Only a *game.ServerError with a server-sent code counts (the client
// delivers transport failures as code send_failed, and context and other
// errors are not ServerErrors at all), and only when ctx is still live and
// the refusal is not about the ship's own battle, position, fuel or queue.
func towSkippableRefusal(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		return false
	}
	var se *game.ServerError
	if !errors.As(err, &se) || towTransientCodes[se.Code] {
		return false
	}
	m := strings.ToLower(se.Code + " " + se.Message)
	for _, w := range towTransientWords {
		if strings.Contains(m, w) {
			return false
		}
	}
	return true
}

// towNotTowingErr reports whether a scrap/sell refusal means nothing is in tow.
func towNotTowingErr(err error) bool {
	m := strings.ToLower(err.Error())
	return strings.Contains(m, "not towing") || strings.Contains(m, "no tow") ||
		strings.Contains(m, "no wreck in tow") || strings.Contains(m, "nothing in tow")
}

// towKBTow is the open sighting this player has on its line, or "".
func towKBTow(ctx context.Context, store knowledge.WreckSightingStore, selfID string) string {
	if selfID == "" {
		return ""
	}
	// No expiry filter: a wreck on our own line is ours whatever its timer.
	rows, err := store.OpenWreckSightings(ctx, 0)
	if err != nil {
		return ""
	}
	for _, r := range rows {
		if r.TowedBy == selfID {
			return r.WreckID
		}
	}
	return ""
}

func towTick(deps TowDeps) int64 {
	if st := deps.Client.GetState(); st != nil {
		return st.CurrentTick
	}
	return 0
}

func towMark(ctx context.Context, deps TowDeps, store knowledge.WreckSightingStore, wreckID, status string) {
	if wreckID == "" {
		return
	}
	if err := store.MarkWreckSighting(ctx, wreckID, status); err != nil {
		fmt.Fprintf(deps.out(), "tow: mark %s %s: %v\n", wreckID, status, err) //nolint:errcheck
	}
}

// towEscapeBattle sends the flee stance when the ship is in a battle (the
// cached InBattle flag, or cause refused in_battle) and reports whether it
// was. A flee refused because of the tow (the server's wording is unmeasured;
// matched on "tow") drops the wreck -- release_tow, flee again -- and records
// it open where it was dropped. towing is the wreck on the line, if known
// (empty falls back to State.Player.TowingWreckID).
func towEscapeBattle(ctx context.Context, deps TowDeps, store knowledge.WreckSightingStore, towing string, cause error) bool {
	out := deps.out()
	st := deps.Client.GetState()
	if (st == nil || !st.InBattle) && !huntInBattleErr(cause) {
		return false
	}
	where := "an unknown POI"
	if st != nil {
		where = nonEmpty(st.CurrentPOI, towSystem(st))
		towing = cmp.Or(towing, st.Player.TowingWreckID)
	}
	flee := func() error {
		return deps.Client.Battle(ctx, "stance", map[string]any{"stance": battleStanceFlee})
	}
	err := flee()
	if err != nil && notInBattle(err) {
		fmt.Fprintf(out, "tow: in-battle flag was stale (%v)\n", err) //nolint:errcheck
		return false
	}
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "tow") {
		fmt.Fprintf(out, "tow: flee refused while towing (%v); releasing the tow\n", err) //nolint:errcheck
		if rerr := deps.Client.ReleaseTow(ctx); rerr != nil {
			fmt.Fprintf(out, "tow: release_tow: %v\n", rerr) //nolint:errcheck
		} else if towing != "" {
			towReopen(ctx, deps, store, towing)
		}
		err = flee()
	}
	if err != nil {
		fmt.Fprintf(out, "tow: CAUGHT IN A BATTLE at %s; flee stance failed: %v\n", where, err) //nolint:errcheck
		return true
	}
	fmt.Fprintf(out, "tow: CAUGHT IN A BATTLE at %s; fleeing\n", where) //nolint:errcheck
	return true
}

// towReopen records a released wreck open, untowed, at the ship's position.
func towReopen(ctx context.Context, deps TowDeps, store knowledge.WreckSightingStore, wreckID string) {
	st := deps.Client.GetState()
	if st == nil {
		return
	}
	row := knowledge.WreckSighting{WreckID: wreckID}
	if rows, err := store.OpenWreckSightings(ctx, 0); err == nil {
		if i := slices.IndexFunc(rows, func(r knowledge.WreckSighting) bool { return r.WreckID == wreckID }); i >= 0 {
			row = rows[i]
		}
	}
	row.POIID, row.SystemID, row.TowedBy, row.Status = st.CurrentPOI, towSystem(st), "", "open"
	row.SeenTick, row.SeenAt, row.SeenBy = st.CurrentTick, deps.now(), deps.AgentID
	if err := store.UpsertWreckSightings(ctx, []knowledge.WreckSighting{row}); err != nil {
		fmt.Fprintf(deps.out(), "tow: reopen %s: %v\n", wreckID, err) //nolint:errcheck
	}
}

// towRouteRefused reports whether an Autopilot error is a movement-gate
// refusal (avoid list or stronghold) that will repeat on every attempt.
func towRouteRefused(err error) bool {
	return errors.Is(err, ErrRouteThroughAvoided) || errors.Is(err, ErrRouteThroughStronghold)
}

// towJumps is the jump distance from the ship's system to each of systems
// over the KB map with the avoided systems and the strongholds this agent may
// not enter taken out (the same gates Autopilot applies), so a target or yard
// behind one is unreachable. Unreachable systems are absent or RouteInf.
func towJumps(ctx context.Context, deps TowDeps, from string, systems []string) map[string]int {
	if from == "" {
		return nil
	}
	conns, err := deps.KB.GetConnections(ctx)
	if err != nil || len(conns) == 0 {
		return nil
	}
	avoid := map[string]string{}
	maps.Copy(avoid, loadAvoidSystems(deps.AvoidSystemsPath))
	for ref := range strongholdRefsForRoute(ctx, deps.KB, deps.Client, io.Discard) {
		avoid[strings.ToLower(ref)] = "pirate stronghold"
	}
	graph := navigation.JumpGraphFromConnections(conns)
	if len(avoid) > 0 {
		graph = withoutAvoided(graph, from, avoid)
	}
	return navigation.BFSJumps(graph, from, systems)
}
