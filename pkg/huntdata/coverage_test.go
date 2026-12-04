package huntdata

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func scoreAll(ss []Sortie) []Scored {
	var out []Scored
	for _, s := range ss {
		out = append(out, ScoreSortie(s)...)
	}
	return out
}

func TestBuildCoverageCounts(t *testing.T) {
	a := endedSortie("a", "pirate-5", day(9, 0))
	a.Decisions[0].OptionID, a.Decisions[0].Source, a.Decisions[0].Epsilon = "reloads_4", "explore", 0.15
	b := endedSortie("b", "pirate-6", day(10, 0))
	b.Result = "returned_dry"
	delete(b.Outcomes, 2)          // target unscored
	b.Decisions[2].OptionID = "zz" // return invalid
	c := endedSortie("c", "pirate-7", day(11, 0))
	c.Ended, c.EndState, c.Result = false, nil, ""
	c.Decisions = c.Decisions[:1] // one provision, unscored
	ss := []Sortie{a, b, c}
	m := NewManifest(ss, day(23, 0))
	m.Provisional = true
	cov := BuildCoverage(ss, scoreAll(ss), m, ReadStats{Files: 3, Lines: 20})

	if cov.Sorties != 3 || cov.EndedSorties != 2 || cov.Results["no_quarry"] != 1 || cov.Results["returned_dry"] != 1 {
		t.Errorf("sorties: %+v", cov)
	}
	p, tg, r := cov.Kinds["provision"], cov.Kinds["target"], cov.Kinds["return"]
	if p.Decisions != 3 || p.Scored != 2 || p.Unscored != 1 || p.Explored != 1 || p.ExploredScored != 1 || p.Chosen["reloads_4"] != 1 || p.Chosen["reloads_2"] != 2 {
		t.Errorf("provision = %+v", p)
	}
	if tg.Decisions != 2 || tg.Scored != 1 || tg.Unscored != 1 || tg.Chosen["rule"] != 2 {
		t.Errorf("target = %+v", tg)
	}
	if r.Decisions != 2 || r.Scored != 1 || r.Invalid != 1 {
		t.Errorf("return = %+v", r)
	}
	if cov.TargetSpecies["belt_grazer"] != 2 || cov.Read.Files != 3 {
		t.Errorf("species %v read %+v", cov.TargetSpecies, cov.Read)
	}
	total := 0
	for _, n := range p.BySplit {
		total += n
	}
	if total != 2 { // the unended sortie's decision has no split
		t.Errorf("provision by split = %v", p.BySplit)
	}
}

func exploredSorties(n int, targetN int) []Sortie {
	var ss []Sortie
	for i := range n {
		s := endedSortie(fmt.Sprintf("e%04d", i), "pirate-5", day(0, 0).Add(time.Duration(i)*time.Minute))
		for j := range s.Decisions {
			if j == 1 && i >= targetN {
				continue
			}
			s.Decisions[j].Source, s.Decisions[j].Epsilon = "explore", 0.15
		}
		ss = append(ss, s)
	}
	return ss
}

func TestBuildCoverageFreezeReadiness(t *testing.T) {
	ss := exploredSorties(500, 500)
	cov := BuildCoverage(ss, scoreAll(ss), NewManifest(ss, day(23, 0)), ReadStats{})
	if !cov.ReadyToFreeze || len(cov.ShortOf) != 0 || cov.FreezeFloor != 500 {
		t.Errorf("ready=%v short=%v", cov.ReadyToFreeze, cov.ShortOf)
	}
	ss = exploredSorties(500, 499)
	cov = BuildCoverage(ss, scoreAll(ss), NewManifest(ss, day(23, 0)), ReadStats{})
	if cov.ReadyToFreeze || len(cov.ShortOf) != 1 || cov.ShortOf["target"] != 1 {
		t.Errorf("ready=%v short=%v", cov.ReadyToFreeze, cov.ShortOf)
	}
}

func TestBuildCoverageUnknownKind(t *testing.T) {
	s := endedSortie("a", "pirate-5", day(9, 0))
	s.Decisions[0].Kind = "ground"
	ss := []Sortie{s}
	cov := BuildCoverage(ss, scoreAll(ss), NewManifest(ss, day(23, 0)), ReadStats{})
	if cov.UnknownKinds["ground"] != 1 || cov.Kinds["ground"] != nil || cov.Kinds["provision"].Decisions != 0 {
		t.Errorf("unknown %v kinds %v", cov.UnknownKinds, cov.Kinds)
	}
}

func TestCoverageTextIsStable(t *testing.T) {
	ss := exploredSorties(20, 20)
	cov := BuildCoverage(ss, scoreAll(ss), NewManifest(ss, day(23, 0)), ReadStats{})
	text := cov.Text()
	if text != cov.Text() {
		t.Fatal("Text differs between calls")
	}
	for _, want := range []string{"provision", "return", "target", "500", "no_quarry"} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
}
