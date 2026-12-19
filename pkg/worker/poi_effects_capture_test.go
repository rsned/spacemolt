package worker

import (
	"context"
	"testing"

	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/game/serverapi"
)

type rawPOIClient struct {
	st  *game.State
	raw []byte
}

func (c rawPOIClient) GetState() *game.State       { return c.st }
func (c rawPOIClient) GetRawJSON(key string) []byte { return c.raw }

type effectsSink struct {
	poi   string
	saved []serverapi.POILocationEffect
}

func (s *effectsSink) RememberLocationEffects(_ context.Context, poiID string, e []serverapi.POILocationEffect, _ int64) error {
	s.poi, s.saved = poiID, e
	return nil
}

const driftwoodIVPOI = `{"kind":"normal","location_effects":[{"category":"Ice Melting","extra_output_pct":2,"labor_pct":0},
{"category":"Hydroponic Farming","extra_output_pct":0,"labor_pct":10,"speed_pct":-25}],"poi":{"id":"driftwood_iv","system_id":"driftwood"}}`

func TestSaveGateEffects(t *testing.T) {
	ctx := context.Background()
	at := &game.State{CurrentPOI: "driftwood_iv", MinesCheckedPOI: "driftwood_iv"}

	sink := &effectsSink{}
	saveGateEffects(ctx, nil, rawPOIClient{at, []byte(driftwoodIVPOI)}, "beid_star", sink)
	if sink.poi != "driftwood_iv" || len(sink.saved) != 2 || sink.saved[1].SpeedPct != -25 {
		t.Fatalf("a fresh gate read must be saved: %+v", sink)
	}

	for name, c := range map[string]struct {
		client any
		before string
	}{
		"gate did not read this POI": {rawPOIClient{&game.State{CurrentPOI: "driftwood_iv", MinesCheckedPOI: "beid_star"}, []byte(driftwoodIVPOI)}, "beid_star"},
		"already read before":        {rawPOIClient{at, []byte(driftwoodIVPOI)}, "driftwood_iv"},
		"cached reply is another POI": {rawPOIClient{&game.State{CurrentPOI: "x", MinesCheckedPOI: "x"}, []byte(driftwoodIVPOI)}, ""},
		"client without raw replies":  {struct{}{}, ""},
	} {
		sink := &effectsSink{}
		saveGateEffects(ctx, nil, c.client, c.before, sink)
		if sink.poi != "" {
			t.Errorf("%s: saved %+v", name, sink)
		}
	}
}
