package huntdata

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func hourly(n int) []Sortie {
	var out []Sortie
	for i := range n {
		out = append(out, endedSortie(fmt.Sprintf("s%03d", i), "pirate-5", day(0, 0).Add(time.Duration(i)*time.Hour)))
	}
	return out
}

func TestNewManifestPutsTheLastFifthInTest(t *testing.T) {
	ss := hourly(10)
	m := NewManifest(ss, day(0, 0).Add(48*time.Hour))
	for i, s := range ss {
		if got := m.Split(s) == SplitTest; got != (i >= 8) {
			t.Errorf("sortie %d: test = %v", i, got)
		}
	}
}

func TestSplitUnendedSortieHasNoSplit(t *testing.T) {
	ss := hourly(10)
	m := NewManifest(ss, day(0, 0).Add(48*time.Hour))
	s := ss[0]
	s.Ended = false
	if got := m.Split(s); got != SplitNone {
		t.Errorf("split = %q", got)
	}
}

func TestSplitValidationIsStableByID(t *testing.T) {
	ss := hourly(250)
	m := NewManifest(ss, day(0, 0).Add(1000*time.Hour))
	first := map[string]string{}
	val := 0
	for _, s := range ss[:200] {
		first[s.ID] = m.Split(s)
		if first[s.ID] == SplitValidation {
			val++
		} else if first[s.ID] != SplitTrain {
			t.Fatalf("%s: split %q", s.ID, first[s.ID])
		}
	}
	if val < 5 || val > 40 {
		t.Errorf("validation = %d of 200", val)
	}
	slices.Reverse(ss)
	for _, s := range ss {
		if want, ok := first[s.ID]; ok && m.Split(s) != want {
			t.Errorf("%s moved split", s.ID)
		}
	}
}

func TestSplitPostFreeze(t *testing.T) {
	ss := hourly(10)
	frozen := day(0, 0).Add(48 * time.Hour)
	m := NewManifest(ss, frozen)
	late := endedSortie("late", "pirate-5", frozen.Add(time.Hour))
	if got := m.Split(late); got != SplitPostFreeze {
		t.Errorf("split = %q", got)
	}
	// Running at the freeze, ended after it: the frozen test set does not grow.
	straddle := endedSortie("straddle", "pirate-5", frozen.Add(-time.Minute))
	if got := m.Split(straddle); got != SplitPostFreeze {
		t.Errorf("straddling split = %q", got)
	}
	m.Provisional = true
	if got := m.Split(late); got != SplitTest {
		t.Errorf("provisional split = %q", got)
	}
}

func TestManifestRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "manifest.json")
	if _, ok, err := LoadManifest(p); ok || err != nil {
		t.Fatalf("missing file: ok=%v err=%v", ok, err)
	}
	m := NewManifest(hourly(10), day(0, 0).Add(48*time.Hour))
	if err := m.Save(p); err != nil {
		t.Fatal(err)
	}
	got, ok, err := LoadManifest(p)
	if !ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if !got.FrozenAt.Equal(m.FrozenAt) || !got.TestFrom.Equal(m.TestFrom) || !got.Cutoff.Equal(m.Cutoff) || got.ValidationMod != 10 || got.Provisional {
		t.Errorf("round trip = %+v, want %+v", got, m)
	}
}
