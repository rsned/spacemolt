package main

import (
	"testing"
	"time"
)

// The Knotwork stop, 2026-12-23. Started at luminous_frame, the walk followed
// deadwater -> knotwork and then surveyed the three dead-end spokes off
// knotwork (tinsel, spare_room, plumb_line -> lampblack). Every spoke returns
// through knotwork, so knotwork was chosen as the next hop four times, and the
// old per-system revisit cap (3) stopped the run at tinsel with "phantom edge"
// -- while the route it was on, back to short_haul, was entirely real.
//
// A hub is not a loop. The walk must finish the spokes and head back out.
func TestWalkGuard_HubWithDeadEndSpokesIsNotStuck(t *testing.T) {
	stored := map[string][]string{
		"luminous_frame": {"short_haul", "afterglare", "deadwater"},
		"afterglare":     {"luminous_frame", "deadwater"},
		"deadwater":      {"luminous_frame", "afterglare", "knotwork"},
		"knotwork":       {"deadwater", "tinsel", "spare_room", "plumb_line"},
		"tinsel":         {"knotwork"},
		"spare_room":     {"knotwork"},
		"plumb_line":     {"knotwork", "lampblack"},
		"lampblack":      {"plumb_line"},
		"short_haul":     {"luminous_frame", "beyond"},
		"beyond":         {"short_haul"},
	}
	fresh := time.Now().UTC()
	visited := map[string]bool{"luminous_frame": true}
	elig := systemEligible{
		visitedThisRun: visited,
		now:            time.Now().UTC(),
		// afterglare was surveyed recently, so the walk goes deadwater-first.
		surveyed: map[string]time.Time{"afterglare": fresh},
	}

	guard := newWalkGuard()
	at := "luminous_frame"
	seq := []string{at}
	for range 30 {
		hop, target, _, ok := nextHopToward(stored, at, elig)
		if !ok {
			break
		}
		if n, stuck := guard.stuck(at, target); stuck {
			t.Fatalf("declared stuck at %s toward %s (%d times); walk %v", at, target, n, seq)
		}
		at = hop
		visited[at] = true
		seq = append(seq, at)
	}

	for _, want := range []string{"tinsel", "spare_room", "lampblack", "short_haul", "beyond"} {
		if !visited[want] {
			t.Fatalf("never reached %s; walk %v", want, seq)
		}
	}
}

// A real loop still stops: standing in the same system, planning toward the
// same target, over and over, means the target is never reached.
func TestWalkGuard_RepeatedSameTargetIsStuck(t *testing.T) {
	guard := newWalkGuard()
	for i := 1; i <= autoExploreMaxRepeats; i++ {
		if _, stuck := guard.stuck("horizon", "gsc_0010"); stuck {
			t.Fatalf("stuck after only %d plans", i)
		}
	}
	n, stuck := guard.stuck("horizon", "gsc_0010")
	if !stuck || n != autoExploreMaxRepeats+1 {
		t.Fatalf("stuck=%v n=%d, want stuck at %d", stuck, n, autoExploreMaxRepeats+1)
	}
	// A different target from the same system is fresh progress.
	if _, stuck := guard.stuck("horizon", "deep_range"); stuck {
		t.Fatal("new target counted against the old one")
	}
}
