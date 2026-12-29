package worker

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/rsned/spacemolt/pkg/game"
)

// jumpSettleTicks bounds the wait for a jump the client gave up on: the same
// cap the client puts on a jump it did see start.
const jumpSettleTicks = int(game.SleepJumpMaxWait / game.SleepTick)

// jumpSettler is what settleTimedOutJump needs of the game client.
type jumpSettler interface {
	GetState() *game.State
	GetStatus(ctx context.Context) error
}

// settleTimedOutJump waits out a jump whose start the client stopped waiting
// for (game.ErrActionStartTimeout). The server still holds such a jump queued
// and runs it later; a command sent meanwhile is refused as "already pending",
// and the jump's late result is read as the result of the next command. So
// nothing else may be sent until the ship's position is known again: each
// tick this re-reads status, and it reports true once the ship sits in
// target. It reports false when the wait runs out or ctx ends.
func settleTimedOutJump(ctx context.Context, out io.Writer, client jumpSettler, target string) bool {
	fmt.Fprintf(out, "  jump to %s not confirmed in time; re-reading position until it resolves\n", target) //nolint:errcheck
	for i := range jumpSettleTicks {
		settle(ctx, game.SleepTick)
		if ctx.Err() != nil {
			return false
		}
		_ = client.GetStatus(ctx)
		st := client.GetState()
		if st == nil || st.Traveling {
			continue
		}
		if strings.EqualFold(st.System.ID, target) || strings.EqualFold(st.System.Name, target) {
			fmt.Fprintf(out, "  ship is in %s after %d tick(s); continuing\n", target, i+1) //nolint:errcheck
			return true
		}
	}
	fmt.Fprintf(out, "  ship still not in %s after %d ticks\n", target, jumpSettleTicks) //nolint:errcheck
	return false
}
