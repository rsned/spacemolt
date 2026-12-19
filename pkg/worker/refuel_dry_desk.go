package worker

import (
	"context"
	"fmt"
	"time"
)

// dryDeskHoldOff is how long a station whose fuel desk answered dry is left
// alone by the standing "refuel". An outpost under construction has no fuel
// source at all, and the idle script refuels every pass: explorer-1, pinned at
// the Luminous Frame gate outpost, logged ~3,300 station_fuel_empty failures
// on 12-18. An hour still notices a station that comes online.
const dryDeskHoldOff = time.Hour

// dryDeskState remembers, per station POI, when its desk was last found dry.
type dryDeskState struct {
	until map[string]time.Time
}

// standingRefuel is the "refuel" verb: a station refuel that skips a desk
// known to be dry. Only dry-desk failures are remembered; any other failure
// (not docked, rate limit, lost connection) is retried next pass as before.
func (d *WorkerDispatch) standingRefuel(ctx context.Context) error {
	now := time.Now
	if d.dryDeskNow != nil {
		now = d.dryDeskNow
	}
	poi := ""
	if st := d.Client.GetState(); st != nil {
		poi = st.CurrentPOI
	}

	d.dryDeskMu.Lock()
	until, known := d.dryDesks.until[poi]
	d.dryDeskMu.Unlock()
	if poi != "" && known && now().Before(until) {
		return nil
	}

	err := d.Client.Refuel(ctx)
	if poi == "" || !deskIsDry(err) {
		return err
	}
	d.dryDeskMu.Lock()
	if d.dryDesks.until == nil {
		d.dryDesks.until = map[string]time.Time{}
	}
	d.dryDesks.until[poi] = now().Add(dryDeskHoldOff)
	d.dryDeskMu.Unlock()
	if d.Out != nil {
		fmt.Fprintf(d.Out, "refuel: station %s has no fuel; not asking again for %s\n", poi, dryDeskHoldOff) //nolint:errcheck
	}

	return err
}
