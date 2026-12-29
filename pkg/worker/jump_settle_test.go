package worker

import (
	"context"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/game"
)

// lateJumpFake models a jump the server still holds queued when the client
// gives up on it: the ship reaches the target only after some status reads.
type lateJumpFake struct {
	state    *game.State
	arriveAt int // the status read on which the ship is in the target system
	target   string
	reads    int
}

func (l *lateJumpFake) GetState() *game.State { return l.state }

func (l *lateJumpFake) GetStatus(context.Context) error {
	l.reads++
	if l.arriveAt > 0 && l.reads >= l.arriveAt {
		l.state.System.ID = l.target
		l.state.Traveling = false
	}
	return nil
}

func settleNoSleep(t *testing.T) {
	t.Helper()
	prev := sleepFunc
	sleepFunc = func(context.Context, time.Duration) error { return nil }
	t.Cleanup(func() { sleepFunc = prev })
}

// Live 2026-12-28 (craftsman-5 at The Levy, trucker-118 twice): a jump was
// acked "pending", ran more than SleepActionStartTimeout later, and the worker
// had already dropped the route. Its late result was then read as the result
// of the next jump. A timed-out jump must be waited out and the ship's
// position re-read before anything else is sent.
func TestSettleTimedOutJumpSeesLateArrival(t *testing.T) {
	settleNoSleep(t)
	l := &lateJumpFake{state: &game.State{}, arriveAt: 4, target: "gliese_436"}
	l.state.System.ID = "the_levy"
	if !settleTimedOutJump(context.Background(), io.Discard, l, "gliese_436") {
		t.Fatal("ship arrived on the 4th read; want the jump counted as made")
	}
	if l.reads != 4 {
		t.Errorf("%d status reads, want 4 (stop at arrival)", l.reads)
	}
}

func TestSettleTimedOutJumpMatchesSystemName(t *testing.T) {
	settleNoSleep(t)
	l := &lateJumpFake{state: &game.State{}}
	l.state.System.ID, l.state.System.Name = "gliese_436", "Gliese 436"
	if !settleTimedOutJump(context.Background(), io.Discard, l, "Gliese 436") {
		t.Fatal("a ship already in the target system must count as arrived")
	}
}

// A ship still mid-jump has not arrived, whatever system its state names.
func TestSettleTimedOutJumpWaitsWhileTraveling(t *testing.T) {
	settleNoSleep(t)
	l := &lateJumpFake{state: &game.State{Traveling: true}}
	l.state.System.ID = "gliese_436"
	if settleTimedOutJump(context.Background(), io.Discard, l, "gliese_436") {
		t.Fatal("a ship still traveling must not count as arrived")
	}
}

// A jump that never happens releases the worker after a bounded wait.
func TestSettleTimedOutJumpIsBounded(t *testing.T) {
	settleNoSleep(t)
	l := &lateJumpFake{state: &game.State{}}
	l.state.System.ID = "the_levy"
	if settleTimedOutJump(context.Background(), io.Discard, l, "gliese_436") {
		t.Fatal("ship never left; want false")
	}
	if l.reads != jumpSettleTicks {
		t.Errorf("%d status reads, want %d", l.reads, jumpSettleTicks)
	}
}

// slowJumpFake times out the jump into slowAt once; the ship arrives there
// anyway, as the server runs the queued jump late.
type slowJumpFake struct {
	*burnFake
	slowAt string
	fired  bool
}

func (s *slowJumpFake) Jump(ctx context.Context, sys string) (*game.JumpResult, error) {
	if sys == s.slowAt && !s.fired {
		s.fired = true
		s.calls = append(s.calls, "jump-timeout:"+sys)
		s.state.System.ID = sys // the late jump lands; the next status read shows it
		return nil, game.ErrActionStartTimeout
	}
	return s.burnFake.Jump(ctx, sys)
}

// The route carries on after a timed-out jump the ship turned out to make,
// and the jump is not sent a second time.
func TestAutopilotContinuesAfterTimedOutJump(t *testing.T) {
	settleNoSleep(t)
	b, kb := routeFake(t, 100)
	s := &slowJumpFake{burnFake: b, slowAt: "s2"}
	if err := Autopilot(context.Background(), AutopilotDeps{Client: s, Out: io.Discard, KB: kb, AvoidSystemsPath: t.TempDir() + "/none.json"}, "s5", "s5_market"); err != nil {
		t.Fatalf("Autopilot: %v (calls %v)", err, b.calls)
	}
	if slices.Contains(b.calls, "jump:s2") {
		t.Errorf("calls %v: re-sent the jump the ship had already made", b.calls)
	}
	if !slices.Contains(b.calls, "jump:s3") || !slices.Contains(b.calls, "jump:s5") {
		t.Errorf("calls %v, want the route completed past s2", b.calls)
	}
}
