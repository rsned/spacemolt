package spec

import (
	"fmt"
	"slices"
	"sort"

	"github.com/rsned/spacemolt/pkg/persona/enroll"
	"gopkg.in/yaml.v3"
)

// Token budgets and example-count bounds enforced by Lint.
const (
	MaxPromptTokens = 400
	MaxCrewTokens   = 250
	MinExamples     = 5
	MaxExamples     = 8
)

// Problem is one lint finding.
type Problem struct{ Pilot, Field, Msg string }

// EstimateTokens is the rough token count used for budgets.
func EstimateTokens(s string) int { return (len(s) + 3) / 4 }

// Lint checks a persona (and its crew, if any) against the archetype table.
// known reports whether an agent id exists. The prompt and crew budgets use a
// yaml.Marshal of the section as a proxy for the real rendering (Task 6).
func Lint(p Persona, c *Crew, arch map[string]Archetype, known func(agentID string) bool) []Problem {
	var out []Problem
	add := func(field, format string, args ...any) {
		out = append(out, Problem{Pilot: p.ID, Field: field, Msg: fmt.Sprintf(format, args...)})
	}

	if p.Enabled && slices.Contains(enroll.Denylist, p.ID) {
		add("enabled", "%q is denylisted and must not have an enabled persona", p.ID)
	}
	if b, err := yaml.Marshal(p.Prompt); err != nil {
		add("prompt", "cannot marshal prompt for budget check: %v", err)
	} else if n := EstimateTokens(string(b)); n > MaxPromptTokens {
		add("prompt", "prompt is ~%d tokens, budget %d", n, MaxPromptTokens)
	}
	if n := len(p.Prompt.Examples); n < MinExamples || n > MaxExamples {
		add("prompt.examples", "%d examples, want %d-%d", n, MinExamples, MaxExamples)
	}
	if c != nil {
		if b, err := yaml.Marshal(c); err != nil {
			add("crew.card", "cannot marshal crew %q for budget check: %v", c.ID, err)
		} else if n := EstimateTokens(string(b)); n > MaxCrewTokens {
			add("crew.card", "crew %q is ~%d tokens, budget %d", c.ID, n, MaxCrewTokens)
		}
	}

	ids := make([]string, 0, len(p.Relationships))
	for id := range p.Relationships {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if !known(id) {
			add("relationships."+id, "unknown agent %q", id)
		}
	}

	a, ok := arch[p.Archetype]
	if !ok {
		add("archetype", "unknown archetype %q", p.Archetype)
		return out
	}
	allowed := make(map[string]bool, len(a.Moves))
	for _, m := range a.Moves {
		allowed[m] = true
	}
	moves := make([]string, 0, len(p.Policy.MoveWeights))
	for m := range p.Policy.MoveWeights {
		moves = append(moves, m)
	}
	sort.Strings(moves)
	for _, m := range moves {
		if !allowed[m] {
			add("policy.move_weights."+m, "move %q not allowed for archetype %q", m, p.Archetype)
		}
	}
	return out
}

// CheckDoctrine reports a Problem when the persona names a doctrine whose
// deck under root (the personas directory) does not load.
func CheckDoctrine(p Persona, root string) []Problem {
	if p.Doctrine == "" {
		return nil
	}
	if _, err := LoadDoctrine(root, p.Doctrine); err != nil {
		return []Problem{{Pilot: p.ID, Field: "doctrine", Msg: fmt.Sprintf("doctrine %q: %v", p.Doctrine, err)}}
	}
	return nil
}

// CheckID reports a Problem when a persona's id is empty or differs from the
// directory (agent id) it was loaded from.
func CheckID(p Persona, dirID string) []Problem {
	switch {
	case p.ID == "":
		return []Problem{{Pilot: dirID, Field: "id", Msg: "id is empty"}}
	case p.ID != dirID:
		return []Problem{{Pilot: dirID, Field: "id", Msg: fmt.Sprintf("id %q does not match directory %q", p.ID, dirID)}}
	}
	return nil
}
