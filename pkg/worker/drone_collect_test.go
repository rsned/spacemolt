package worker

import (
	"context"
	"errors"
	"io"
	"slices"
	"testing"
	"time"
)

// collectHarness scripts drone_collect's four steps: each roster() call pops
// the next snapshot (the last repeats), and every step is recorded.
type collectHarness struct {
	rosters [][]droneRow
	calls   []string
	goErr   error
	aboard  int
}

func (h *collectHarness) deps() droneCollectDeps {
	return droneCollectDeps{
		Out: io.Discard,
		Roster: func(context.Context) ([]droneRow, error) {
			h.calls = append(h.calls, "roster")
			r := h.rosters[0]
			if len(h.rosters) > 1 {
				h.rosters = h.rosters[1:]
			}
			return r, nil
		},
		GoTo: func(_ context.Context, sys, poi string) error {
			h.calls = append(h.calls, "goto:"+sys+"/"+poi)
			return h.goErr
		},
		Wait:   func(context.Context, time.Duration) { h.calls = append(h.calls, "wait") },
		Aboard: func(context.Context) (int, error) { return h.aboard, nil },
		Deliver: func(context.Context) error {
			h.calls = append(h.calls, "deliver")
			return nil
		},
	}
}

func drones(poi string, pcts ...int) []droneRow {
	out := make([]droneRow, len(pcts))
	for i, p := range pcts {
		out[i] = droneRow{POI: poi, CargoPct: p}
	}
	return out
}

const ironpeakNode = "strange_matter_node"

// 2026-12-22: miningbot_0100's five drones sat full at strange_matter_node for
// hours because the TRANSFER script only hands over when the host is at the
// POI. Once most are full, fly there, wait for the hand-off, deliver.
func TestDroneCollectFliesWhenMostAreFull(t *testing.T) {
	h := &collectHarness{rosters: [][]droneRow{
		drones(ironpeakNode, 100, 100, 100, 40, 100),
		drones(ironpeakNode, 0, 0, 0, 45, 0),
	}}
	ok, err := droneCollect(context.Background(), h.deps(), "ironpeak", ironpeakNode, time.Minute)
	if err != nil || !ok {
		t.Fatalf("droneCollect = %v, %v; want collected", ok, err)
	}
	want := []string{"roster", "goto:ironpeak/" + ironpeakNode, "wait", "roster", "deliver"}
	if !slices.Equal(h.calls, want) {
		t.Errorf("calls %v, want %v", h.calls, want)
	}
}

// A mostly-empty set is not worth the trip: no flight, no delivery, no error
// (an hourly task that fails every hour is noise).
func TestDroneCollectSkipsWhenFewAreFull(t *testing.T) {
	h := &collectHarness{rosters: [][]droneRow{drones(ironpeakNode, 100, 100, 30, 20, 10)}}
	ok, err := droneCollect(context.Background(), h.deps(), "ironpeak", ironpeakNode, time.Minute)
	if err != nil || ok {
		t.Fatalf("droneCollect = %v, %v; want skipped without error", ok, err)
	}
	if !slices.Equal(h.calls, []string{"roster"}) {
		t.Errorf("calls %v, want roster only", h.calls)
	}
}

// Drones posted elsewhere do not count toward this POI's quorum, and a POI
// with none of ours is an operator error worth failing on.
func TestDroneCollectCountsOnlyThisPOI(t *testing.T) {
	roster := append(drones("elsewhere", 100, 100, 100), drones(ironpeakNode, 100, 10, 10)...)
	h := &collectHarness{rosters: [][]droneRow{roster}}
	if ok, err := droneCollect(context.Background(), h.deps(), "ironpeak", ironpeakNode, time.Minute); ok || err != nil {
		t.Errorf("1 of 3 full at the POI = %v, %v; want skipped", ok, err)
	}
	h = &collectHarness{rosters: [][]droneRow{drones("elsewhere", 100)}}
	if _, err := droneCollect(context.Background(), h.deps(), "ironpeak", ironpeakNode, time.Minute); err == nil {
		t.Error("no drones at the POI: want an error")
	}
}

// A drone that never hands over must not hold the worker forever: after
// maxWait it delivers whatever did arrive.
func TestDroneCollectBoundsTheWait(t *testing.T) {
	h := &collectHarness{rosters: [][]droneRow{drones(ironpeakNode, 100, 100, 100)}}
	ok, err := droneCollect(context.Background(), h.deps(), "ironpeak", ironpeakNode, 3*droneCollectPoll)
	if err != nil || !ok {
		t.Fatalf("droneCollect = %v, %v", ok, err)
	}
	waits := 0
	for _, c := range h.calls {
		if c == "wait" {
			waits++
		}
	}
	if waits != 3 || h.calls[len(h.calls)-1] != "deliver" {
		t.Errorf("calls %v: want 3 waits then deliver", h.calls)
	}
}

// A failed flight leaves the drones full; report it and deliver nothing.
func TestDroneCollectGoToFailure(t *testing.T) {
	h := &collectHarness{rosters: [][]droneRow{drones(ironpeakNode, 100, 100)}, goErr: errors.New("no route")}
	if _, err := droneCollect(context.Background(), h.deps(), "ironpeak", ironpeakNode, time.Minute); err == nil {
		t.Fatal("want the flight error")
	}
	if slices.Contains(h.calls, "deliver") {
		t.Errorf("delivered after a failed flight: %v", h.calls)
	}
}

func TestParseDroneRoster(t *testing.T) {
	raw := []byte(`{"drones":[{"cargo_pct":100,"poi_id":"anomalous_mineral_cluster","id":"a"},{"cargo_pct":4,"poi_id":"anomalous_mineral_cluster","id":"b"},{"cargo_pct":0,"poi_id":"","id":"c"}]}`)
	rows, err := parseDroneRoster(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[0].CargoPct != 100 || rows[1].POI != "anomalous_mineral_cluster" {
		t.Errorf("rows %+v", rows)
	}
	if _, err := parseDroneRoster(nil); err == nil {
		t.Error("empty payload: want an error")
	}
}

// 2026-12-23: a customs hold at Cargo Lanes blocked the dock, the gift failed,
// and the 125 exotic_matter stayed aboard. The next pass found the drones not
// yet full and skipped -- the haul would have sat in the hold indefinitely.
// Anything already aboard is delivered first, whatever the drones say.
func TestDroneCollectDeliversLeftoverFirst(t *testing.T) {
	h := &collectHarness{rosters: [][]droneRow{drones(ironpeakNode, 10, 10, 10)}, aboard: 125}
	ok, err := droneCollect(context.Background(), h.deps(), "ironpeak", ironpeakNode, time.Minute)
	if err != nil || ok {
		t.Fatalf("droneCollect = %v, %v; want skipped trip, no error", ok, err)
	}
	if !slices.Equal(h.calls, []string{"deliver", "roster"}) {
		t.Errorf("calls %v, want deliver then roster", h.calls)
	}
}
