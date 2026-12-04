package huntdata

import (
	"slices"
	"time"

	"github.com/rsned/spacemolt/pkg/huntdecide"
)

// Scored statuses.
const (
	StatusScored   = "scored"
	StatusUnscored = "unscored" // the outcome it needs is missing, or the kind has no score
	StatusInvalid  = "invalid"  // no options, or the choice is not one of them
)

// Results a sortie_end record carries that the scores read.
const (
	resultReturnedDry = "returned_dry"
	resultDestroyed   = "destroyed"
	// resultEngageFailed is the target outcome of an engagement the server
	// refused before any fight.
	resultEngageFailed = "engage_failed"
	optContinue        = "continue"
)

// Scored is one decision joined to the outcome it controls. Parts holds
// every input of Score, so a different weighting needs no second read.
type Scored struct {
	SortieID     string             `json:"sortie_id"`
	AgentID      string             `json:"agent_id"`
	Seq          int                `json:"seq"`
	Kind         huntdecide.Kind    `json:"kind"`
	At           time.Time          `json:"at"`
	OptionID     string             `json:"option_id"`
	RuleOptionID string             `json:"rule_option_id"`
	Source       string             `json:"source"`
	Epsilon      float64            `json:"epsilon"`
	Explored     bool               `json:"explored"`
	Propensity   float64            `json:"propensity"`
	Status       string             `json:"status"`
	HasScore     bool               `json:"has_score"`
	Score        float64            `json:"score"`
	Parts        map[string]float64 `json:"parts,omitempty"`
	Decision     Record             `json:"-"`
}

// ScoreSortie scores every decision of s, in seq order. Higher is better.
//
//	target:    killed - 2*hull_lost_frac - 0.01*ticks - 10*ship_lost
//	           (0 for an engagement that never started, part engage_failed),
//	           over the fight and any pursuit of the same creature after it
//	provision: kills - 5*ran_dry - credits_paid/100 - 0.1*unused_reloads
//	return:    kills_after - 10*destroyed_after
func ScoreSortie(s Sortie) []Scored {
	out := make([]Scored, 0, len(s.Decisions))
	for _, d := range s.Decisions {
		sc := Scored{
			SortieID: s.ID, AgentID: s.AgentID, Seq: d.Seq, Kind: d.Kind, At: d.At,
			OptionID: d.OptionID, RuleOptionID: d.RuleOptionID, Source: d.Source, Epsilon: d.Epsilon,
			Explored: d.Source == huntdecide.SourceExplore, Propensity: Propensity(d),
			Status: StatusUnscored, Decision: d,
		}
		if !slices.ContainsFunc(d.Options, func(o huntdecide.Option) bool { return o.ID == d.OptionID }) {
			sc.Status = StatusInvalid
			out = append(out, sc)
			continue
		}
		var parts map[string]float64
		switch d.Kind {
		case huntdecide.KindTarget:
			o, ok := s.Outcomes[d.Seq]
			// The worker fights the rule's pick when the decider's answer is
			// not a quarry: that fight says nothing about the logged choice.
			if id, _ := o.Data["creature_id"].(string); !ok || (id != "" && id != d.OptionID) {
				break
			}
			fights := []Record{o}
			for _, p := range s.Pursuits {
				if id, _ := p.Data["creature_id"].(string); id == d.OptionID && p.At.After(o.At) {
					fights = append(fights, p)
				}
			}
			parts = map[string]float64{"pursuits": float64(len(fights) - 1)}
			// An engagement the server refused (the creature had left) is a
			// wasted pick: scored, at nothing gained and nothing lost.
			if r, _ := o.Data["result"].(string); r == resultEngageFailed {
				parts["engage_failed"] = 1
			}
			for _, f := range fights {
				parts["killed"] = max(parts["killed"], num(f.Data, "killed"))
				parts["ship_lost"] = max(parts["ship_lost"], num(f.Data, "ship_lost"))
				parts["ticks"] += num(f.Data, "ticks")
				if maxHull := num(f.Data, "max_hull"); maxHull > 0 {
					parts["hull_lost_frac"] += max(0, num(f.Data, "hull_before")-num(f.Data, "hull_after")) / maxHull
				}
			}
			sc.Score = parts["killed"] - 2*parts["hull_lost_frac"] - 0.01*parts["ticks"] - 10*parts["ship_lost"]
		case huntdecide.KindProvision:
			if o, ok := s.Outcomes[d.Seq]; ok && s.Ended && s.EndState != nil {
				unused := 0
				for _, a := range s.EndState.Ammo {
					unused += a.Aboard
				}
				parts = map[string]float64{
					"kills": float64(s.EndState.Sortie.Kills), "ran_dry": flag(s.Result == resultReturnedDry),
					"credits_paid": num(o.Data, "credits_paid"), "unused_reloads": float64(unused),
				}
				sc.Score = parts["kills"] - 5*parts["ran_dry"] - parts["credits_paid"]/100 - 0.1*parts["unused_reloads"]
			}
		case huntdecide.KindReturn:
			if s.Ended && s.EndState != nil && d.State != nil {
				parts = map[string]float64{
					"kills_after":     float64(s.EndState.Sortie.Kills - d.State.Sortie.Kills),
					"destroyed_after": flag(s.Result == resultDestroyed),
					"went_home":       flag(d.OptionID != optContinue),
				}
				sc.Score = parts["kills_after"] - 10*parts["destroyed_after"]
			}
		}
		if parts != nil {
			sc.Parts, sc.HasScore, sc.Status = parts, true, StatusScored
		}
		out = append(out, sc)
	}
	return out
}

// Propensity is the probability the Explorer gave the logged choice: 1 when
// it could not have explored, else (1-epsilon) for the rule's pick plus
// epsilon/n for any explorable option.
func Propensity(d Record) float64 {
	n, ruleLocked, chosenExplorable := 0, false, false
	for _, o := range d.Options {
		if o.NoExplore {
			ruleLocked = ruleLocked || o.ID == d.RuleOptionID
			continue
		}
		n++
		chosenExplorable = chosenExplorable || o.ID == d.OptionID
	}
	if d.Epsilon <= 0 || ruleLocked || n < 2 {
		return 1
	}
	p := 0.0
	if d.OptionID == d.RuleOptionID {
		p += 1 - d.Epsilon
	}
	if chosenExplorable {
		p += d.Epsilon / float64(n)
	}
	return p
}

// num reads a number or a boolean (as 0 or 1) from an outcome's data; a
// missing key is 0.
func num(data map[string]any, key string) float64 {
	switch v := data[key].(type) {
	case float64:
		return v
	case bool:
		return flag(v)
	}
	return 0
}

func flag(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
