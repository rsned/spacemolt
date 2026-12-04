// Package huntdata turns the hunt fleet's decision records
// (data/agents/<agent>/hunt-decisions/*.jsonl) into a training dataset:
// decisions scored against their outcomes, chat-format examples, a frozen
// train/validation/test split and a coverage report.
package huntdata

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rsned/spacemolt/pkg/huntdecide"
)

// Cutoff is the training cutoff: records before it predate fixes to the hunt
// worker and are never used.
var Cutoff = time.Date(2026, 11, 24, 16, 27, 0, 0, time.FixedZone("PST", -8*3600))

// Record types.
const (
	TypeDecision    = "decision"
	TypeOutcome     = "outcome"
	TypeSortieStart = "sortie_start"
	TypeSortieEnd   = "sortie_end"
)

// Record is one line of a hunt-decisions file, of any type.
type Record struct {
	Type         string              `json:"type"`
	At           time.Time           `json:"at"`
	SortieID     string              `json:"sortie_id"`
	Seq          int                 `json:"seq,omitempty"`
	Kind         huntdecide.Kind     `json:"kind,omitempty"`
	Phase        string              `json:"phase,omitempty"`
	State        *huntdecide.State   `json:"state,omitempty"`
	Options      []huntdecide.Option `json:"options,omitempty"`
	OptionID     string              `json:"option_id,omitempty"`
	RuleOptionID string              `json:"rule_option_id,omitempty"`
	Source       string              `json:"source,omitempty"`
	Epsilon      float64             `json:"epsilon,omitempty"`
	Result       string              `json:"result,omitempty"`
	Data         map[string]any      `json:"data,omitempty"`
}

// Sortie is every record of one sortie.
type Sortie struct {
	ID, AgentID string
	Start, End  time.Time
	Result      string
	Ended       bool
	EndState    *huntdecide.State
	Decisions   []Record       // in seq order
	Outcomes    map[int]Record // by the seq of the decision they answer
	// Pursuits are the outcomes written with seq 0: a re-engagement of a
	// creature that bolted, tied to its decision by creature id.
	Pursuits []Record
}

// ReadStats counts what ReadSorties read and dropped.
type ReadStats struct {
	Files        int `json:"files"`
	Lines        int `json:"lines"`
	Malformed    int `json:"malformed"`
	BeforeCutoff int `json:"before_cutoff"`
}

// ReadSorties reads agentsDir/*/hunt-decisions/*.jsonl, drops records before
// cutoff and groups the rest by sortie, sorted by start time then id. A line
// that is not a record is counted and skipped.
func ReadSorties(agentsDir string, cutoff time.Time) ([]Sortie, ReadStats, error) {
	var stats ReadStats
	files, err := filepath.Glob(filepath.Join(agentsDir, "*", "hunt-decisions", "*.jsonl"))
	if err != nil {
		return nil, stats, err
	}
	slices.Sort(files)

	by := map[string]*Sortie{}
	started := map[string]bool{}
	for _, path := range files {
		stats.Files++
		agent := filepath.Base(filepath.Dir(filepath.Dir(path)))
		if err := readFile(path, func(line []byte) {
			stats.Lines++
			var r Record
			if json.Unmarshal(line, &r) != nil || r.SortieID == "" || r.At.IsZero() {
				stats.Malformed++
				return
			}
			if r.At.Before(cutoff) {
				stats.BeforeCutoff++
				return
			}
			s := by[r.SortieID]
			if s == nil {
				s = &Sortie{ID: r.SortieID, AgentID: agent, Start: r.At, Outcomes: map[int]Record{}}
				by[r.SortieID] = s
			}
			switch r.Type {
			case TypeSortieStart:
				s.Start, started[s.ID] = r.At, true
			case TypeSortieEnd:
				s.End, s.Result, s.Ended, s.EndState = r.At, r.Result, true, r.State
			case TypeDecision:
				s.Decisions = append(s.Decisions, r)
			case TypeOutcome:
				if r.Seq == 0 {
					s.Pursuits = append(s.Pursuits, r)
				} else {
					s.Outcomes[r.Seq] = r
				}
			}
			if !started[s.ID] && r.At.Before(s.Start) {
				s.Start = r.At
			}
		}); err != nil {
			return nil, stats, fmt.Errorf("%s: %w", path, err)
		}
	}

	out := make([]Sortie, 0, len(by))
	for _, s := range by {
		slices.SortStableFunc(s.Decisions, func(a, b Record) int { return cmp.Compare(a.Seq, b.Seq) })
		out = append(out, *s)
	}
	slices.SortFunc(out, func(a, b Sortie) int {
		return cmp.Or(a.Start.Compare(b.Start), strings.Compare(a.ID, b.ID))
	})
	return out, stats, nil
}

// readFile calls fn with each non-blank line of path.
func readFile(path string, fn func(line []byte)) error {
	f, err := os.Open(path) //nolint:gosec // path comes from a glob under the agents directory
	if err != nil {
		return err
	}
	defer f.Close() //nolint:errcheck
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 4<<20)
	for sc.Scan() {
		if line := bytes.TrimSpace(sc.Bytes()); len(line) > 0 {
			fn(line)
		}
	}
	return sc.Err()
}
