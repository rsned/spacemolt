package service

import (
	"testing"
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
