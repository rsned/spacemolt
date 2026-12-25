package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/game/serverapi"
)

// ErrBattleAtDestination is returned by an in-system hop whose destination
// POI has a battle running: arriving there joins it (v0.767.0 battles are per
// POI). The caller's task fails and is retried on its next pass, so the ship
// waits where it is until the fight is over.
var ErrBattleAtDestination = errors.New("battle at destination")

// battleAtPOI returns the id of the battle running at poi according to a raw
// get_system reply, or "" when there is none or the reply does not decode.
func battleAtPOI(rawSystem []byte, poi string) string {
	if len(rawSystem) == 0 || poi == "" {
		return ""
	}
	var resp serverapi.GetSystemResponse
	if err := json.Unmarshal(rawSystem, &resp); err != nil {
		return ""
	}
	for _, b := range resp.ActiveBattles {
		if b.POIID != "" && strings.EqualFold(b.POIID, poi) {
			return b.BattleID
		}
	}
	return ""
}

// destinationBattleCheck refreshes get_system and fails the hop when a battle
// runs at targetPOI. A failed get_system read is fail-open: an unreadable
// system must not strand every in-system move.
func destinationBattleCheck(ctx context.Context, client game.GameClient, out io.Writer, targetPOI string) error {
	if err := client.GetSystem(ctx); err != nil {
		fmt.Fprintf(out, "  battle check: get_system failed (%v); traveling anyway\n", err) //nolint:errcheck
		return nil //nolint:nilerr // fail-open: an unreadable system must not strand every in-system move
	}
	id := battleAtPOI(client.GetRawJSON("system"), targetPOI)
	if id == "" {
		return nil
	}
	fmt.Fprintf(out, "  ⚔️  battle %s running at %s; holding off until it ends\n", id, targetPOI) //nolint:errcheck
	return fmt.Errorf("%w: battle %s at %s", ErrBattleAtDestination, id, targetPOI)
}
