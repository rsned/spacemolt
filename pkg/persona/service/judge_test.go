package service

import (
	"math"
	"testing"

	"github.com/rsned/spacemolt/pkg/persona/budget"
	"github.com/rsned/spacemolt/pkg/persona/guard"
	"github.com/rsned/spacemolt/pkg/persona/spec"
)

// I4: the judge has three outcomes; an unusable answer is judge_error, not
// insult, and is counted under its own reason.
func TestJudgeOutcomes(t *testing.T) {
	for _, tc := range []struct {
		says, violation, drop string
		send                  bool
	}{
		{"No.", "", "", true},
		{"no", "", "", true},
		{"Yes — insulting", violationInsult, "guard", false},
		{"   ", violationJudgeError, violationJudgeError, false},
		{"%%% lorem", violationJudgeError, violationJudgeError, false},
	} {
		t.Run(tc.says, func(t *testing.T) {
			e := newEnv(t, ModeShadow)
			e.claude.judgeSays = tc.says
			e.chatRun("pid-x", "Rando", "Blackbeard, who are you?")
			ds := e.decisions()
			if len(ds) != 2 {
				t.Fatalf("decisions %+v", ds)
			}
			d := ds[0]
			var v []string
			if tc.violation != "" {
				v = []string{tc.violation}
			}
			if d.WouldSend != tc.send || d.DropReason != tc.drop || len(d.Violations) != len(v) || (len(v) == 1 && d.Violations[0] != v[0]) {
				t.Fatalf("decision %+v", d)
			}
			dropped := e.dropped()
			if tc.drop != "" && dropped["claude:"+tc.drop] != 1 {
				t.Fatalf("dropped %+v", dropped)
			}
			if tc.violation == violationJudgeError && dropped["claude:guard"] != 0 {
				t.Fatalf("judge error counted as a guard drop: %+v", dropped)
			}
		})
	}
}

// A judge answer reporting no usage settles at the judge's estimate, not $0.
func TestJudgeZeroUsageSettlesAtEstimate(t *testing.T) {
	e := newEnv(t, ModeShadow)
	e.claude.judgeNoUsage = true
	e.chatRun("pid-x", "Rando", "Blackbeard, who are you?")
	ds := e.decisions()
	if len(ds) != 2 || !ds[0].WouldSend {
		t.Fatalf("decisions %+v", ds)
	}
	price := budget.DefaultPrices()["claude-haiku-5-5"]
	reply := price.Cost(300, 12)
	est := price.Cost(spec.EstimateTokens(ds[0].Output)+judgePromptTokens, guard.JudgeMaxTokens)
	if got := ds[0].CostUSD - reply; got < est*0.999 || got > est*1.001 {
		t.Fatalf("judge cost %v, want the estimate %v", got, est)
	}
}

func TestValidateRejectsBadAmounts(t *testing.T) {
	for name, mut := range map[string]func(*Config){
		"negative price":     func(c *Config) { c.Prices["claude-haiku-5-5"] = budget.Price{InPerMTok: -0.1, OutPerMTok: 0.5} },
		"NaN price":          func(c *Config) { c.Prices["x"] = budget.Price{InPerMTok: math.NaN(), OutPerMTok: 0.5} },
		"infinite price":     func(c *Config) { c.Prices["x"] = budget.Price{InPerMTok: 0.1, OutPerMTok: math.Inf(1)} },
		"negative daily":     func(c *Config) { c.Ledger.DailyUSD = map[string]float64{"claude": -1} },
		"NaN daily":          func(c *Config) { c.Ledger.DailyUSD = map[string]float64{"claude": math.NaN()} },
		"infinite per pilot": func(c *Config) { c.Ledger.PerPilotDailyUSD = math.Inf(1) },
		"negative per pilot": func(c *Config) { c.Ledger.PerPilotDailyUSD = -0.25 },
	} {
		c := DefaultConfig()
		c.Prices = budget.DefaultPrices()
		mut(&c)
		if err := c.Validate(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if err := DefaultConfig().Validate(); err != nil {
		t.Fatalf("defaults rejected: %v", err)
	}
}
