package huntdata

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/huntdecide"
)

var pst = time.FixedZone("PST", -8*3600)

// day returns a time on 2026-12-01 PST at hour:min.
func day(hour, minute int) time.Time { return time.Date(2026, 12, 1, hour, minute, 0, 0, pst) }

func opt(id string, noExplore bool, features map[string]any) huntdecide.Option {
	return huntdecide.Option{ID: id, Features: features, NoExplore: noExplore}
}

func stateWith(kills int, ammo ...int) *huntdecide.State {
	st := &huntdecide.State{AgentID: "pirate-5", ShipClass: "gauntlet", Hull: 285, MaxHull: 285, WorkerCommit: "abc", GameVersion: "v1",
		Weapons: []huntdecide.Weapon{{ModuleID: "mod1", TypeID: "autocannon_ii", AmmoType: "autocannon"}}}
	st.Sortie.Kills = kills
	for _, n := range ammo {
		st.Ammo = append(st.Ammo, huntdecide.Ammo{AmmoType: "autocannon", ItemID: "standard_rounds_box", Aboard: n})
	}
	return st
}

func decision(kind huntdecide.Kind, sortie string, seq int, at time.Time, chosen, rule string, opts ...huntdecide.Option) Record {
	return Record{Type: "decision", At: at, SortieID: sortie, Seq: seq, Kind: kind, State: stateWith(0),
		Options: opts, OptionID: chosen, RuleOptionID: rule, Source: "rule"}
}

func outcome(sortie string, seq int, at time.Time, phase string, data map[string]any) Record {
	return Record{Type: "outcome", At: at, SortieID: sortie, Seq: seq, Phase: phase, Data: data}
}

func provisionOpts() []huntdecide.Option {
	return []huntdecide.Option{
		opt("reloads_1", false, map[string]any{"reloads_per_weapon": 1.0}),
		opt("reloads_2", false, map[string]any{"reloads_per_weapon": 2.0}),
		opt("reloads_4", false, map[string]any{"reloads_per_weapon": 4.0}),
	}
}

func returnOpts() []huntdecide.Option {
	return []huntdecide.Option{
		opt("continue", false, map[string]any{"hull_frac": 0.9}),
		opt("rearm", false, map[string]any{"jumps_to_home": 3.0}),
		opt("repair", true, map[string]any{"hull_frac": 0.9}),
	}
}

func targetOpts() []huntdecide.Option {
	return []huntdecide.Option{
		opt("crt_a", false, map[string]any{"admissible": true, "species": "belt_grazer", "hull": 20.0, "max_hull": 60.0, "role": "grazer", "danger": 0.013917405644049164}),
		opt("crt_b", false, map[string]any{"admissible": true, "species": "belt_grazer", "hull": 60.0, "max_hull": 60.0, "role": "grazer", "danger": 0.013917405644049164}),
		opt("lev_x", true, map[string]any{"admissible": false, "species": "cloudwhale", "hull": 3501.0, "max_hull": 3501.0, "role": "grazer", "refused": "too_tough"}),
	}
}

func killOutcome(sortie string, seq int, at time.Time) Record {
	return outcome(sortie, seq, at, "target", map[string]any{
		"killed": true, "ticks": 3.0, "hull_before": 220.0, "hull_after": 220.0, "max_hull": 220.0, "ship_lost": false, "species": "belt_grazer",
	})
}

// endedSortie is a full sortie: provision, one target fight, one return
// check, ended no_quarry with one kill.
func endedSortie(id, agent string, start time.Time) Sortie {
	prov := decision(huntdecide.KindProvision, id, 1, start, "reloads_2", "reloads_2", provisionOpts()...)
	tgt := decision(huntdecide.KindTarget, id, 2, start.Add(time.Minute), "crt_a", "crt_a", targetOpts()...)
	ret := decision(huntdecide.KindReturn, id, 3, start.Add(2*time.Minute), "continue", "continue", returnOpts()...)
	return Sortie{
		ID: id, AgentID: agent, Start: start, End: start.Add(10 * time.Minute), Result: "no_quarry", Ended: true,
		EndState:  stateWith(1, 2),
		Decisions: []Record{prov, tgt, ret},
		Outcomes: map[int]Record{
			1: outcome(id, 1, start, "provision", map[string]any{"armed": true, "credits_paid": 0.0}),
			2: killOutcome(id, 2, start.Add(90*time.Second)),
		},
	}
}

// writeSortie writes s as record lines to dir/<agent>/hunt-decisions/<file>.
func writeSortie(t *testing.T, dir, file string, s Sortie) {
	t.Helper()
	recs := []Record{{Type: "sortie_start", At: s.Start, SortieID: s.ID, State: stateWith(0)}}
	for _, d := range s.Decisions {
		recs = append(recs, d)
		if o, ok := s.Outcomes[d.Seq]; ok {
			recs = append(recs, o)
		}
	}
	if s.Ended {
		recs = append(recs, Record{Type: "sortie_end", At: s.End, SortieID: s.ID, Result: s.Result, State: s.EndState})
	}
	writeRecords(t, dir, s.AgentID, file, recs, nil)
}

func writeRecords(t *testing.T, dir, agent, file string, recs []Record, rawLines []string) {
	t.Helper()
	p := filepath.Join(dir, agent, "hunt-decisions")
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(p, file), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close() //nolint:errcheck
	for _, r := range recs {
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(append(b, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	for _, l := range rawLines {
		if _, err := f.WriteString(l + "\n"); err != nil {
			t.Fatal(err)
		}
	}
}
