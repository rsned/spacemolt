package huntdata

import (
	"math"
	"testing"

	"github.com/rsned/spacemolt/pkg/huntdecide"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// scoreOf scores s and returns the Scored for seq.
func scoreOf(t *testing.T, s Sortie, seq int) Scored {
	t.Helper()
	for _, sc := range ScoreSortie(s) {
		if sc.Seq == seq {
			return sc
		}
	}
	t.Fatalf("no scored decision with seq %d", seq)
	return Scored{}
}

func TestScoreTarget(t *testing.T) {
	s := endedSortie("s", "pirate-5", day(9, 0))
	s.Outcomes[2] = outcome("s", 2, day(9, 2), "target", map[string]any{
		"killed": true, "ticks": 3.0, "hull_before": 220.0, "hull_after": 209.0, "max_hull": 220.0, "ship_lost": false})
	sc := scoreOf(t, s, 2)
	if sc.Status != StatusScored || !sc.HasScore || !near(sc.Score, 1-2*0.05-0.03) || !near(sc.Parts["hull_lost_frac"], 0.05) {
		t.Errorf("scored = %+v", sc)
	}
}

func TestScoreTargetShipLost(t *testing.T) {
	s := endedSortie("s", "pirate-5", day(9, 0))
	s.Outcomes[2] = outcome("s", 2, day(9, 2), "target", map[string]any{"killed": false, "ticks": 8.0, "ship_lost": true})
	if sc := scoreOf(t, s, 2); !near(sc.Score, -10.08) {
		t.Errorf("score = %v", sc.Score)
	}
}

func TestScoreTargetWithoutOutcomeIsUnscored(t *testing.T) {
	s := endedSortie("s", "pirate-5", day(9, 0))
	delete(s.Outcomes, 2)
	if sc := scoreOf(t, s, 2); sc.Status != StatusUnscored || sc.HasScore {
		t.Errorf("scored = %+v", sc)
	}
}

func TestScoreProvision(t *testing.T) {
	s := endedSortie("s", "pirate-5", day(9, 0))
	s.Result = "returned_dry"
	s.EndState = stateWith(4, 2, 1)
	s.Outcomes[1] = outcome("s", 1, day(9, 0), "provision", map[string]any{"credits_paid": 30.0})
	if sc := scoreOf(t, s, 1); !near(sc.Score, 4-5-0.3-0.3) || sc.Parts["ran_dry"] != 1 || sc.Parts["unused_reloads"] != 3 {
		t.Errorf("scored = %+v", sc)
	}
}

func TestScoreProvisionUnendedSortieIsUnscored(t *testing.T) {
	s := endedSortie("s", "pirate-5", day(9, 0))
	s.Ended, s.EndState, s.Result = false, nil, ""
	if sc := scoreOf(t, s, 1); sc.Status != StatusUnscored {
		t.Errorf("status = %s", sc.Status)
	}
}

func TestScoreReturn(t *testing.T) {
	s := endedSortie("s", "pirate-5", day(9, 0))
	s.Decisions[2].State = stateWith(2)
	s.EndState = stateWith(5)
	if sc := scoreOf(t, s, 3); !near(sc.Score, 3) || sc.Parts["went_home"] != 0 || sc.Parts["kills_after"] != 3 {
		t.Errorf("scored = %+v", sc)
	}
}

func TestScoreReturnDestroyed(t *testing.T) {
	s := endedSortie("s", "pirate-5", day(9, 0))
	s.Decisions[2].State = stateWith(2)
	s.EndState = stateWith(2)
	s.Result = "destroyed"
	if sc := scoreOf(t, s, 3); !near(sc.Score, -10) {
		t.Errorf("score = %v", sc.Score)
	}
}

func TestScoreInvalidChoice(t *testing.T) {
	s := endedSortie("s", "pirate-5", day(9, 0))
	s.Decisions[1].OptionID = "zz"
	if sc := scoreOf(t, s, 2); sc.Status != StatusInvalid {
		t.Errorf("status = %s", sc.Status)
	}
	s.Decisions[0].Options = nil
	if sc := scoreOf(t, s, 1); sc.Status != StatusInvalid {
		t.Errorf("empty options status = %s", sc.Status)
	}
}

func TestScoreUnknownKindIsUnscored(t *testing.T) {
	s := endedSortie("s", "pirate-5", day(9, 0))
	s.Decisions[0].Kind = "ground"
	if sc := scoreOf(t, s, 1); sc.Status != StatusUnscored || sc.Kind != "ground" {
		t.Errorf("scored = %+v", sc)
	}
}

func TestPropensity(t *testing.T) {
	base := decision(huntdecide.KindProvision, "s", 1, day(9, 0), "reloads_2", "reloads_2", provisionOpts()...)
	cases := []struct {
		name string
		mut  func(*Record)
		want float64
	}{
		{"no exploration", func(*Record) {}, 1},
		{"chose the rule", func(r *Record) { r.Epsilon = 0.15 }, 0.85 + 0.05},
		{"chose another", func(r *Record) { r.Epsilon = 0.15; r.OptionID = "reloads_4"; r.Source = "explore" }, 0.05},
		{"rule option not explorable", func(r *Record) { r.Epsilon = 0.15; r.Options[1].NoExplore = true }, 1},
		{"one explorable", func(r *Record) { r.Epsilon = 0.15; r.Options[0].NoExplore = true; r.Options[2].NoExplore = true }, 1},
	}
	for _, c := range cases {
		r := base
		r.Options = provisionOpts()
		c.mut(&r)
		if got := Propensity(r); !near(got, c.want) {
			t.Errorf("%s: propensity = %v, want %v", c.name, got, c.want)
		}
	}
}

// A creature that bolts is re-engaged in a pursuit, and the worker writes
// that outcome with seq 0: 13 of 47 real "resolved, not killed" decisions
// ended in a pursuit kill.
func TestScoreTargetCreditsThePursuitKill(t *testing.T) {
	s := endedSortie("s", "pirate-5", day(9, 0))
	s.Outcomes[2] = outcome("s", 2, day(9, 2), "target", map[string]any{
		"creature_id": "crt_a", "killed": false, "ticks": 4.0, "hull_before": 220.0, "hull_after": 220.0, "max_hull": 220.0})
	s.Pursuits = []Record{
		outcome("s", 0, day(9, 1), "target", map[string]any{"creature_id": "crt_a", "pursuit": true, "killed": true, "ticks": 9.0}), // before the fight: not its pursuit
		outcome("s", 0, day(9, 3), "target", map[string]any{"creature_id": "crt_zz", "pursuit": true, "killed": true, "ticks": 9.0}),
		outcome("s", 0, day(9, 4), "target", map[string]any{
			"creature_id": "crt_a", "pursuit": true, "killed": true, "ticks": 2.0, "hull_before": 220.0, "hull_after": 198.0, "max_hull": 220.0}),
	}
	sc := scoreOf(t, s, 2)
	if sc.Parts["killed"] != 1 || sc.Parts["ticks"] != 6 || !near(sc.Parts["hull_lost_frac"], 0.1) || sc.Parts["pursuits"] != 1 {
		t.Errorf("parts = %v", sc.Parts)
	}
	if !near(sc.Score, 1-0.2-0.06) {
		t.Errorf("score = %v", sc.Score)
	}
}

// The worker fights the rule's pick when the decider's answer is not a
// quarry, and the record keeps the decider's answer.
func TestScoreTargetFoughtAnotherCreatureIsUnscored(t *testing.T) {
	s := endedSortie("s", "pirate-5", day(9, 0))
	s.Outcomes[2] = outcome("s", 2, day(9, 2), "target", map[string]any{"creature_id": "crt_b", "killed": true, "ticks": 3.0})
	if sc := scoreOf(t, s, 2); sc.Status != StatusUnscored || sc.HasScore {
		t.Errorf("scored = %+v", sc)
	}
}

// An engagement that never started (the creature had left) is a scored
// choice worth nothing, not a missing outcome.
func TestScoreTargetEngageFailedScoresZero(t *testing.T) {
	s := endedSortie("s", "pirate-5", day(9, 0))
	s.Outcomes[2] = outcome("s", 2, day(9, 2), "target", map[string]any{
		"creature_id": s.Decisions[1].OptionID, "result": "engage_failed", "killed": false, "ticks": 0.0})
	sc := scoreOf(t, s, 2)
	if sc.Status != StatusScored || !sc.HasScore || !near(sc.Score, 0) || !near(sc.Parts["engage_failed"], 1) {
		t.Errorf("scored = %+v", sc)
	}
}
