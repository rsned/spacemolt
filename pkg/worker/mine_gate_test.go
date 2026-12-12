package worker

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/game/serverapi"
	"github.com/rsned/spacemolt/pkg/knowledge"
)

// mineState is an undocked ship at ascella_star with a station POI and a belt.
func mineState() *game.State {
	return &game.State{
		CurrentPOI: "ascella_star",
		System: game.SystemData{ID: "ascella", POIs: []game.POI{
			{ID: "ascella_star", Name: "Ascella Star", Position: game.Position{X: 0, Y: 0}},
			{ID: "ascella_belt", Name: "Ascella Belt", Position: game.Position{X: 1, Y: 0}},
			{ID: "ironbelt", Name: "Ironbelt Range", HasBase: true, BaseID: "b1", Position: game.Position{X: 3, Y: 0}},
		}},
	}
}

func sighting(poi string, hostile int, at time.Time) game.MineSighting {
	return game.MineSighting{POIID: poi, Hostile: hostile, SeenAt: at,
		Groups: []serverapi.VisibleMineGroup{{MineType: "standard_mines", Count: hostile}}}
}

// fakeMineClient returns read on GetPOI, recording the call.
type fakeMineClient struct {
	read  *game.State
	calls int
}

func (f *fakeMineClient) GetPOI(context.Context) error { f.calls++; return nil }
func (f *fakeMineClient) GetState() *game.State        { return f.read }

func TestMineGate_ChecksNewPOIOnceAndLeaves(t *testing.T) {
	now := time.Now()
	st := mineState()
	read := mineState()
	read.MinesCheckedPOI = "ascella_star"
	read.MinesSeen = map[string]game.MineSighting{"ascella_star": sighting("ascella_star", 3, now)}
	fc := &fakeMineClient{read: read}
	r := &recRunner{}

	err := mineGate(context.Background(), io.Discard, fc, nil, st, now, []string{"mine"}, r.run)
	if !errors.Is(err, ErrHazardEscape) {
		t.Fatalf("err = %v, want ErrHazardEscape", err)
	}
	if fc.calls != 1 {
		t.Fatalf("get_poi calls = %d, want 1", fc.calls)
	}
	if len(r.calls) != 2 || r.calls[0][1] != "ironbelt" || r.calls[1][0] != "dock" {
		t.Fatalf("escape = %v, want travel ironbelt + dock", r.calls)
	}
}

func TestMineGate_SkipsCheckWhenAlreadyRead(t *testing.T) {
	now := time.Now()
	st := mineState()
	st.MinesCheckedPOI = "ascella_star"
	fc := &fakeMineClient{read: st}
	r := &recRunner{}
	if err := mineGate(context.Background(), io.Discard, fc, nil, st, now, []string{"mine"}, r.run); err != nil {
		t.Fatal(err)
	}
	if fc.calls != 0 || len(r.calls) != 0 {
		t.Fatalf("calls=%d runs=%v, want none", fc.calls, r.calls)
	}
}

func TestMineGate_NoCheckDockedOrMoving(t *testing.T) {
	now := time.Now()
	fc := &fakeMineClient{read: mineState()}
	st := mineState()
	st.Doc = true
	_ = mineGate(context.Background(), io.Discard, fc, nil, st, now, []string{"sell", "ore"}, (&recRunner{}).run)
	st = mineState()
	_ = mineGate(context.Background(), io.Discard, fc, nil, st, now, []string{"travel", "ironbelt"}, (&recRunner{}).run)
	if fc.calls != 0 {
		t.Fatalf("get_poi calls = %d, want 0 when docked or moving", fc.calls)
	}
}

func TestMineGate_RefusesKnownMinedPOI(t *testing.T) {
	now := time.Now()
	st := mineState()
	st.MinesCheckedPOI = "ascella_star"
	st.MinesSeen = map[string]game.MineSighting{"ascella_belt": sighting("ascella_belt", 2, now.Add(-time.Hour))}
	r := &recRunner{}
	if err := mineGate(context.Background(), io.Discard, nil, nil, st, now, []string{"travel", "Ascella Belt"}, r.run); !errors.Is(err, ErrHazardRefused) {
		t.Fatalf("travel to mined belt: err = %v, want ErrHazardRefused", err)
	}
	// An old sighting no longer blocks.
	st.MinesSeen["ascella_belt"] = sighting("ascella_belt", 2, now.Add(-mineMemory-time.Minute))
	if err := mineGate(context.Background(), io.Discard, nil, nil, st, now, []string{"travel", "ascella_belt"}, r.run); err != nil {
		t.Fatalf("stale sighting: err = %v, want nil", err)
	}
}

func TestMineRefuge_SkipsMinedPOIs(t *testing.T) {
	now := time.Now()
	st := mineState()
	st.System.POIs = st.System.POIs[:2] // no station
	st.MinesSeen = map[string]game.MineSighting{"ascella_belt": sighting("ascella_belt", 1, now)}
	if got := mineRefuge(context.Background(), nil, st, now); got != nil {
		t.Fatalf("refuge = %v, want nil (only other POI is mined)", got)
	}
}

// fakeMineIntel returns one reading at poi.
type fakeMineIntel struct {
	poi     string
	reading knowledge.IntelMineReading
}

func (f fakeMineIntel) IntelMinesAt(_ context.Context, poiID string) (knowledge.IntelMineReading, bool, error) {
	if poiID != f.poi {
		return knowledge.IntelMineReading{}, false, nil
	}
	return f.reading, f.reading.Hostile > 0, nil
}

func intelAt(poi string, hostile int, tick int64) fakeMineIntel {
	return fakeMineIntel{poi: poi, reading: knowledge.IntelMineReading{POIID: poi, SystemID: "ascella", Hostile: hostile,
		Groups: []serverapi.IntelMineGroup{{MineType: "proximity_mines", Count: hostile}}, ReadAtTick: tick}}
}

func TestMineGate_IntelRefusesUnvisitedPOI(t *testing.T) {
	now := time.Now()
	st := mineState()
	st.CurrentTick = 10_000
	st.MinesCheckedPOI = "ascella_star"
	var out strings.Builder
	err := mineGate(context.Background(), &out, nil, intelAt("ascella_belt", 4, 9_900), st, now,
		[]string{"travel", "ascella_belt"}, (&recRunner{}).run)
	if !errors.Is(err, ErrHazardRefused) {
		t.Fatalf("err = %v, want ErrHazardRefused from intel", err)
	}
	if !strings.Contains(out.String(), "faction intel") {
		t.Fatalf("log %q does not name faction intel", out.String())
	}
}

func TestMineGate_IntelIgnoresStaleAndUnverified(t *testing.T) {
	now := time.Now()
	st := mineState()
	st.CurrentTick = 10_000
	st.MinesCheckedPOI = "ascella_star"
	staleTick := st.CurrentTick - int64(mineMemory/game.SleepTick) - 1
	for name, intel := range map[string]fakeMineIntel{
		"stale":          intelAt("ascella_belt", 4, staleTick),
		"hand-submitted": intelAt("ascella_belt", 4, 0),
	} {
		if err := mineGate(context.Background(), io.Discard, nil, intel, st, now,
			[]string{"travel", "ascella_belt"}, (&recRunner{}).run); err != nil {
			t.Fatalf("%s reading: err = %v, want nil", name, err)
		}
	}
}

func TestMineGate_OwnClearReadBeatsIntel(t *testing.T) {
	now := time.Now()
	st := mineState()
	st.CurrentTick = 10_000
	st.MinesCheckedPOI = "ascella_star" // our ship read it: no mines
	r := &recRunner{}
	if err := mineGate(context.Background(), io.Discard, nil, intelAt("ascella_star", 4, 9_990), st, now,
		[]string{"mine"}, r.run); err != nil || len(r.calls) != 0 {
		t.Fatalf("err=%v runs=%v, want our clear reading to win", err, r.calls)
	}
}
