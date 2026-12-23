package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/rsned/spacemolt/pkg/game"
)

// drone_collect empties a ship-hosted drone set and delivers the haul.
//
// The drones run `IF cargo_full() TRANSFER ELSE MINE END`, and TRANSFER only
// fires while the host ship sits at the drones' POI. On 2026-12-22 both
// exotic_matter sets (miningbot_0100 at Ironpeak, miningbot_0101 at Alula) had
// been full for hours because the host was docked a jump away and collection
// was a hand-run play_as loop. This verb is that loop: read the roster
// remotely, fly out only when the trip is worth it, wait for the hand-off,
// then deliver what is aboard with the ordinary deliver path.

// droneCollectPoll is how often the roster is re-read while waiting for the
// drones at the POI to hand over.
const droneCollectPoll = game.SleepTick

// droneCollectMaxWait bounds the wait at the POI. A drone hands over within a
// tick or two of the host arriving; anything slower is stuck and must not hold
// the worker.
const droneCollectMaxWait = game.SleepTravelMaxWait

// droneRow is one drone from get_drones.
type droneRow struct {
	POI      string `json:"poi_id"`
	CargoPct int    `json:"cargo_pct"`
}

// parseDroneRoster decodes the raw get_drones payload.
func parseDroneRoster(raw []byte) ([]droneRow, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("get_drones returned no payload")
	}
	var resp struct {
		Drones []droneRow `json:"drones"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("decode drone roster: %w", err)
	}
	return resp.Drones, nil
}

// droneCollectDeps are drone_collect's side effects, injected for tests.
type droneCollectDeps struct {
	Out     io.Writer
	Roster  func(ctx context.Context) ([]droneRow, error)
	GoTo    func(ctx context.Context, system, poi string) error
	Wait    func(ctx context.Context, d time.Duration)
	Deliver func(ctx context.Context) error
	// Aboard reports how much of the item is already in the hold.
	Aboard func(ctx context.Context) (int, error)
}

// fullAt counts the drones at poi and how many of them are full.
func fullAt(rows []droneRow, poi string) (full, total int) {
	for _, r := range rows {
		if r.POI != poi {
			continue
		}
		total++
		if r.CargoPct >= 100 {
			full++
		}
	}
	return full, total
}

// droneCollect flies to system/poi when a majority of the drones there are
// full, waits (at most maxWait) for the full ones to hand over, then delivers.
// collected is false when the trip was skipped as not yet worth it.
func droneCollect(ctx context.Context, deps droneCollectDeps, system, poi string, maxWait time.Duration) (collected bool, err error) {
	out := deps.Out
	if out == nil {
		out = io.Discard
	}
	// A haul left aboard by a failed delivery (a customs hold blocked the dock
	// on 2026-12-23) goes first: a pass that skips the trip must not strand it.
	n, err := deps.Aboard(ctx)
	if err != nil {
		return false, fmt.Errorf("drone_collect: %w", err)
	}
	if n > 0 {
		fmt.Fprintf(out, "drone_collect: %d left aboard from an earlier pass; delivering first\n", n) //nolint:errcheck
		if dErr := deps.Deliver(ctx); dErr != nil {
			return false, fmt.Errorf("drone_collect: leftover: %w", dErr)
		}
	}
	rows, err := deps.Roster(ctx)
	if err != nil {
		return false, fmt.Errorf("drone_collect: %w", err)
	}
	full, total := fullAt(rows, poi)
	if total == 0 {
		return false, fmt.Errorf("drone_collect: no drones deployed at %s", poi)
	}
	if full*2 <= total {
		fmt.Fprintf(out, "drone_collect: %d/%d drones full at %s; not worth the trip yet\n", full, total, poi) //nolint:errcheck
		return false, nil
	}
	fmt.Fprintf(out, "drone_collect: %d/%d drones full at %s; collecting\n", full, total, poi) //nolint:errcheck
	if goErr := deps.GoTo(ctx, system, poi); goErr != nil {
		return false, fmt.Errorf("drone_collect: fly to %s/%s: %w", system, poi, goErr)
	}
	for waited := time.Duration(0); waited < maxWait; waited += droneCollectPoll {
		deps.Wait(ctx, droneCollectPoll)
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if rows, err = deps.Roster(ctx); err != nil {
			return false, fmt.Errorf("drone_collect: %w", err)
		}
		if full, _ = fullAt(rows, poi); full == 0 {
			break
		}
	}
	if full > 0 {
		fmt.Fprintf(out, "drone_collect: %d drone(s) still full after %s; delivering what arrived\n", full, maxWait) //nolint:errcheck
	}
	if dErr := deps.Deliver(ctx); dErr != nil {
		return true, fmt.Errorf("drone_collect: %w", dErr)
	}
	return true, nil
}

// DroneCollect is the worker verb: drone_collect SYSTEM POI ITEM TO RECIPIENT.
// TO/RECIPIENT are deliver's: a base id and "faction", "self" or an agent id.
func (d *WorkerDispatch) DroneCollect(ctx context.Context, system, poi, item, to, recipient string) error {
	_, err := droneCollect(ctx, droneCollectDeps{
		Out: d.Out,
		Roster: func(ctx context.Context) ([]droneRow, error) {
			if err := d.Client.GetDrones(ctx); err != nil {
				return nil, fmt.Errorf("get_drones: %w", err)
			}
			return parseDroneRoster(d.Client.GetRawJSON("drones"))
		},
		GoTo: func(ctx context.Context, system, poi string) error {
			return Autopilot(ctx, AutopilotDeps{Client: d.Client, Out: d.Out, KB: d.KB}, system, poi)
		},
		Wait: settle,
		Aboard: func(ctx context.Context) (int, error) {
			if err := d.Client.GetCargo(ctx); err != nil {
				return 0, fmt.Errorf("get_cargo: %w", err)
			}
			return cargoCount(d.Client.GetState(), item), nil
		},
		Deliver: func(ctx context.Context) error {
			if err := d.Client.GetCargo(ctx); err != nil {
				return fmt.Errorf("get_cargo: %w", err)
			}
			qty := cargoCount(d.Client.GetState(), item)
			if qty == 0 {
				fmt.Fprintf(d.Out, "drone_collect: no %s aboard after the hand-off\n", item) //nolint:errcheck
				return nil
			}
			return d.Deliver(ctx, item, qty, "", to, recipient)
		},
	}, system, poi, droneCollectMaxWait)
	return err
}
