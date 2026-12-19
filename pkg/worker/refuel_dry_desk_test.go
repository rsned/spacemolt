package worker

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/game"
)

// An outpost under construction has no fuel source; the idle script's refuel
// hit it every pass (explorer-1 at Luminous Frame: 3,300 failures, 12-18).
func TestRefuelSkipsKnownDryDesk(t *testing.T) {
	fc := &fakeClient{state: &game.State{CurrentPOI: "outpost"}, refuelErr: errors.New("station_fuel_empty: This station's fuel reserves are depleted.")}
	now := time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC)
	d := &WorkerDispatch{Client: fc, Out: io.Discard, dryDeskNow: func() time.Time { return now }}
	ctx := context.Background()

	if err := d.Run(ctx, []string{"refuel"}); err == nil {
		t.Fatal("first refuel at a dry desk: want the server's error, got nil")
	}
	if err := d.Run(ctx, []string{"refuel"}); err != nil {
		t.Fatalf("second refuel inside the hold-off: want a silent skip, got %v", err)
	}
	if n := countCalls(fc.calls, "refuel"); n != 1 {
		t.Fatalf("refuel sent %d times, want 1", n)
	}

	// Another station is not covered by this one's dry desk.
	fc.state.CurrentPOI = "elsewhere"
	_ = d.Run(ctx, []string{"refuel"})
	if n := countCalls(fc.calls, "refuel"); n != 2 {
		t.Fatalf("refuel at another station: sent %d total, want 2", n)
	}

	// After the hold-off the desk is asked again (a station may get fuel).
	fc.state.CurrentPOI = "outpost"
	now = now.Add(dryDeskHoldOff + time.Minute)
	_ = d.Run(ctx, []string{"refuel"})
	if n := countCalls(fc.calls, "refuel"); n != 3 {
		t.Fatalf("refuel after hold-off: sent %d total, want 3", n)
	}
}

// Other failures (rate limit, not docked) are not remembered.
func TestRefuelOtherErrorsNotRemembered(t *testing.T) {
	fc := &fakeClient{state: &game.State{CurrentPOI: "sol"}, refuelErr: errors.New("not_docked")}
	d := &WorkerDispatch{Client: fc, Out: io.Discard}
	_ = d.Run(context.Background(), []string{"refuel"})
	_ = d.Run(context.Background(), []string{"refuel"})
	if n := countCalls(fc.calls, "refuel"); n != 2 {
		t.Fatalf("refuel sent %d times, want 2", n)
	}
}
