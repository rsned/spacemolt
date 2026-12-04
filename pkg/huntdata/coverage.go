package huntdata

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/rsned/spacemolt/pkg/huntdecide"
)

// FreezeFloor is how many explored, scored decisions each kind needs before
// the split is frozen (operator decision 2026-12-04).
const FreezeFloor = 500

// trainedKinds are the decision kinds the dataset covers.
var trainedKinds = []huntdecide.Kind{huntdecide.KindProvision, huntdecide.KindReturn, huntdecide.KindTarget}

// KindCoverage counts one decision kind. Chosen is by option id for
// provision and return, and "rule" or "not_rule" for target.
type KindCoverage struct {
	Decisions      int            `json:"decisions"`
	Scored         int            `json:"scored"`
	Unscored       int            `json:"unscored"`
	Invalid        int            `json:"invalid"`
	Explored       int            `json:"explored"`
	ExploredScored int            `json:"explored_scored"`
	BySplit        map[string]int `json:"by_split"`
	Chosen         map[string]int `json:"chosen"`
}

// Coverage says how much data there is and where it is thin.
type Coverage struct {
	Read           ReadStats                `json:"read"`
	Sorties        int                      `json:"sorties"`
	EndedSorties   int                      `json:"ended_sorties"`
	Results        map[string]int           `json:"results"`
	SortiesBySplit map[string]int           `json:"sorties_by_split"`
	Kinds          map[string]*KindCoverage `json:"kinds"`
	UnknownKinds   map[string]int           `json:"unknown_kinds"`
	TargetSpecies  map[string]int           `json:"target_species"`
	FreezeFloor    int                      `json:"freeze_floor"`
	ReadyToFreeze  bool                     `json:"ready_to_freeze"`
	ShortOf        map[string]int           `json:"short_of"`
}

// BuildCoverage counts sorties and scored decisions under manifest m.
func BuildCoverage(sorties []Sortie, scored []Scored, m Manifest, rs ReadStats) Coverage {
	c := Coverage{
		Read: rs, Sorties: len(sorties), Results: map[string]int{}, SortiesBySplit: map[string]int{},
		Kinds: map[string]*KindCoverage{}, UnknownKinds: map[string]int{}, TargetSpecies: map[string]int{},
		FreezeFloor: FreezeFloor, ShortOf: map[string]int{},
	}
	for _, k := range trainedKinds {
		c.Kinds[string(k)] = &KindCoverage{BySplit: map[string]int{}, Chosen: map[string]int{}}
	}
	splitOf := make(map[string]string, len(sorties))
	for _, s := range sorties {
		if !s.Ended {
			continue
		}
		c.EndedSorties++
		c.Results[s.Result]++
		splitOf[s.ID] = m.Split(s)
		c.SortiesBySplit[splitOf[s.ID]]++
	}
	for _, sc := range scored {
		k := c.Kinds[string(sc.Kind)]
		if k == nil {
			c.UnknownKinds[string(sc.Kind)]++
			continue
		}
		k.Decisions++
		switch sc.Status {
		case StatusScored:
			k.Scored++
		case StatusInvalid:
			k.Invalid++
		default:
			k.Unscored++
		}
		if sc.Explored {
			k.Explored++
			if sc.Status == StatusScored {
				k.ExploredScored++
			}
		}
		if split := splitOf[sc.SortieID]; split != SplitNone {
			k.BySplit[split]++
		}
		if sc.Kind != huntdecide.KindTarget {
			k.Chosen[sc.OptionID]++
			continue
		}
		if sc.OptionID == sc.RuleOptionID {
			k.Chosen["rule"]++
		} else {
			k.Chosen["not_rule"]++
		}
		for _, o := range sc.Decision.Options {
			if species, ok := o.Features["species"].(string); ok && o.ID == sc.OptionID {
				c.TargetSpecies[species]++
			}
		}
	}
	for name, k := range c.Kinds {
		if short := FreezeFloor - k.ExploredScored; short > 0 {
			c.ShortOf[name] = short
		}
	}
	c.ReadyToFreeze = len(c.ShortOf) == 0
	return c
}

// Text is the report as plain text, in a fixed order.
func (c Coverage) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "records: %d file(s), %d line(s), %d malformed, %d before the cutoff\n",
		c.Read.Files, c.Read.Lines, c.Read.Malformed, c.Read.BeforeCutoff)
	fmt.Fprintf(&b, "sorties: %d (%d ended)\n", c.Sorties, c.EndedSorties)
	fmt.Fprintf(&b, "  by result: %s\n", counts(c.Results))
	fmt.Fprintf(&b, "  by split:  %s\n", counts(c.SortiesBySplit))
	for _, name := range slices.Sorted(maps.Keys(c.Kinds)) {
		k := c.Kinds[name]
		fmt.Fprintf(&b, "%s: %d decision(s): %d scored, %d unscored, %d invalid; %d explored (%d scored)\n",
			name, k.Decisions, k.Scored, k.Unscored, k.Invalid, k.Explored, k.ExploredScored)
		fmt.Fprintf(&b, "  by split: %s\n", counts(k.BySplit))
		fmt.Fprintf(&b, "  chosen:   %s\n", counts(k.Chosen))
	}
	if len(c.UnknownKinds) > 0 {
		fmt.Fprintf(&b, "unknown kinds (skipped): %s\n", counts(c.UnknownKinds))
	}
	fmt.Fprintf(&b, "target species engaged: %s\n", counts(c.TargetSpecies))
	if c.ReadyToFreeze {
		fmt.Fprintf(&b, "freeze: READY, every kind has %d explored, scored decisions\n", c.FreezeFloor)
	} else {
		fmt.Fprintf(&b, "freeze: NOT READY, floor is %d explored, scored decisions per kind; short by: %s\n", c.FreezeFloor, counts(c.ShortOf))
	}
	return b.String()
}

// counts renders m as "key=n" pairs in key order.
func counts(m map[string]int) string {
	if len(m) == 0 {
		return "none"
	}
	parts := make([]string, 0, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		name := k
		if name == "" {
			name = "(none)"
		}
		parts = append(parts, fmt.Sprintf("%s=%d", name, m[k]))
	}
	return strings.Join(parts, " ")
}
