package worker

import (
	"context"
	"errors"
	"testing"

	"github.com/rsned/spacemolt/pkg/game"
)

type dockFake struct {
	game.GameClient // embedded; unimplemented methods panic if called
	err             error
	calls           int
}

func (d *dockFake) Dock(context.Context) error { d.calls++; return d.err }

// TestDockIdempotentTreatsAlreadyDockedAsSuccess pins the postcondition: the
// caller wants to BE docked, and "Already docked" means it is.
//
// Live 2026-08-23: mission_explore's return-dock treated that refusal as a
// failure and returned before missionComplete, so a finished exploration
// mission ("0 leg(s) remaining") could never retire. 22 agents across
// mission-learn and unlock looped on it at tick cadence -- 1,481 and 1,468
// "held for next pass" lines in a single log tail -- the same livelock that
// burned 47 hours on johnny_cab.
func TestDockIdempotentTreatsAlreadyDockedAsSuccess(t *testing.T) {
	ctx := t.Context()

	f := &dockFake{err: errors.New("Already docked")}
	if err := dockIdempotent(ctx, f); err != nil {
		t.Errorf("Already docked is the desired postcondition, want nil, got %v", err)
	}
	if f.calls != 1 {
		t.Errorf("want exactly one Dock call, got %d", f.calls)
	}

	// A server phrasing that embeds the reason must still be tolerated.
	f = &dockFake{err: errors.New("action_error: Already docked at sol_central")}
	if err := dockIdempotent(ctx, f); err != nil {
		t.Errorf("wrapped Already docked must be tolerated, got %v", err)
	}

	// Real failures must still propagate -- this must not become a blanket
	// "ignore dock errors", which would hide a genuinely refused dock.
	for _, msg := range []string{"docking refused: no permission", "not_docked", "ship destroyed"} {
		f = &dockFake{err: errors.New(msg)}
		if err := dockIdempotent(ctx, f); err == nil {
			t.Errorf("real dock failure %q must propagate, got nil", msg)
		}
	}

	// Success stays success.
	f = &dockFake{}
	if err := dockIdempotent(ctx, f); err != nil {
		t.Errorf("successful dock must return nil, got %v", err)
	}
}

// seqDockFake refuses the first len(errs) docks with errs, then succeeds.
type seqDockFake struct {
	game.GameClient
	errs  []error
	calls int
}

func (d *seqDockFake) Dock(context.Context) error {
	d.calls++
	if d.calls <= len(d.errs) {
		return d.errs[d.calls-1]
	}
	return nil
}

const customsDockRefusal = "[CUSTOMS] Federation Customs - Levy Tariff Line holds you with a warp scrambler for a customs inspection, so you cannot dock. The hold ends when the inspection ends."

// TestDockIdempotentWaitsOutACustomsHold pins the dock retry: a customs
// station scans a ship as it arrives and refuses the dock until the
// inspection ends, so the dock is tried again each tick rather than failing
// the task.
//
// Live 2026-12-31: craftsman-3's craft_node and deliver at a customs station
// both failed "travel to station ... holds you ... so you cannot dock" on
// every visit; the hold lasts about three ticks.
func TestDockIdempotentWaitsOutACustomsHold(t *testing.T) {
	settleNoSleep(t)
	hold := errors.New(customsDockRefusal)
	f := &seqDockFake{errs: []error{hold, hold, hold}}
	if err := dockIdempotent(t.Context(), f); err != nil {
		t.Fatalf("dock after the hold cleared: want nil, got %v", err)
	}
	if f.calls != 4 {
		t.Errorf("want 4 Dock calls (3 refused, 1 accepted), got %d", f.calls)
	}
}

// TestDockIdempotentHoldRetryIsBounded: a hold that never ends still returns
// the refusal instead of looping forever.
func TestDockIdempotentHoldRetryIsBounded(t *testing.T) {
	settleNoSleep(t)
	hold := errors.New(customsDockRefusal)
	errs := make([]error, 10*holdWaitTicks)
	for i := range errs {
		errs[i] = hold
	}
	f := &seqDockFake{errs: errs}
	if err := dockIdempotent(t.Context(), f); err == nil {
		t.Fatal("an endless hold must surface the refusal, got nil")
	}
	if f.calls != holdWaitTicks+1 {
		t.Errorf("want %d Dock calls, got %d", holdWaitTicks+1, f.calls)
	}
}

// TestDockIdempotentHoldThenAlreadyDocked: a retry that finds the ship docked
// is the postcondition, as on the first try.
func TestDockIdempotentHoldThenAlreadyDocked(t *testing.T) {
	settleNoSleep(t)
	f := &seqDockFake{errs: []error{errors.New(customsDockRefusal), errors.New("Already docked")}}
	if err := dockIdempotent(t.Context(), f); err != nil {
		t.Fatalf("want nil, got %v", err)
	}
}
