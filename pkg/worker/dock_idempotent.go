package worker

import (
	"context"
	"strings"

	"github.com/rsned/spacemolt/pkg/game"
)

// dockIdempotent docks and treats an "Already docked" refusal as success.
//
// Every caller of Dock wants the same postcondition -- the ship is docked --
// and "Already docked" reports that it is. Treating that as a failure turns a
// satisfied goal into an error, and when the caller's next step only runs on
// success, the work never completes and retries forever.
//
// That is not hypothetical. mission_explore's return-dock aborted on it, so a
// finished exploration mission ("0 leg(s) remaining") could never retire:
// route -> "already at target" -> dock -> "Already docked" -> held for next
// pass -> repeat every tick. Measured 2026-08-23, 22 agents across
// mission-learn and unlock were in that loop, 1,481 and 1,468 "held for next
// pass" lines in one log tail each; the same defect burned 47 hours on
// johnny_cab and is the family in [[reference_sell_leg_dock_gap]].
//
// Deliberately narrow: only the "Already docked" refusal is swallowed. Every
// other failure -- refused permission, a destroyed ship -- still propagates,
// so this cannot become a blanket "ignore dock errors".
//
// A dock refused by a hold (a customs station scans a ship as it arrives and
// refuses the dock until the inspection ends, about three ticks) is tried
// again each tick, for at most holdWaitTicks, so arriving at a customs
// station does not fail the task (live 2026-12-31: craftsman-3's craft_node
// and deliver failed on every visit to one).
func dockIdempotent(ctx context.Context, c game.GameClient) error {
	err := c.Dock(ctx)
	for range holdWaitTicks {
		if !isHoldRefusal(err) {
			break
		}
		settle(ctx, game.SleepTick)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err = c.Dock(ctx)
	}
	if err != nil && !strings.Contains(err.Error(), "Already docked") {
		return err
	}
	return nil
}

// isHoldRefusal reports whether err is the server refusing a move because a
// hold is on the ship ("... holds you with a warp scrambler ...").
func isHoldRefusal(err error) bool {
	return err != nil && strings.Contains(err.Error(), "holds you")
}
