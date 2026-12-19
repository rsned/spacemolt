package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/game/serverapi"
)

// LocationEffectsSink stores a POI's get_poi location_effects
// (knowledge.SQLiteKB implements it).
type LocationEffectsSink interface {
	RememberLocationEffects(ctx context.Context, poiID string, effects []serverapi.POILocationEffect, tick int64) error
}

// poiRawClient is what saveGateEffects reads: the state and the last get_poi
// reply.
type poiRawClient interface {
	GetState() *game.State
	GetRawJSON(key string) []byte
}

// saveGateEffects keeps the location_effects of the get_poi read the mine
// gate just made on arrival at a new POI. checkedBefore is the state's
// MinesCheckedPOI before the gate ran: a change to the current POI means the
// gate read it, so the cached "poi" reply is that POI's. Nothing is sent to
// the server. Errors are logged, never returned: this is capture, not control.
func saveGateEffects(ctx context.Context, out io.Writer, client any, checkedBefore string, sink LocationEffectsSink) {
	c, ok := client.(poiRawClient)
	if !ok || sink == nil {
		return
	}
	st := c.GetState()
	if st == nil || st.CurrentPOI == "" || st.MinesCheckedPOI != st.CurrentPOI || checkedBefore == st.CurrentPOI {
		return
	}
	raw := c.GetRawJSON("poi")
	if raw == nil {
		return
	}
	var resp serverapi.GetPOIResponse
	if err := json.Unmarshal(raw, &resp); err != nil || resp.POI.ID != st.CurrentPOI || len(resp.LocationEffects) == 0 {
		return
	}
	if err := sink.RememberLocationEffects(ctx, resp.POI.ID, resp.LocationEffects, currentTick(st)); err != nil && out != nil {
		fmt.Fprintf(out, "location effects: save %s: %v\n", resp.POI.ID, err) //nolint:errcheck
	}
}
