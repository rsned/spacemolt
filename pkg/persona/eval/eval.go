// Package eval is the offline evaluation harness for the persona layer. It
// runs a fixed corpus of awkward situations through a model exactly as the
// service would (render the prompt, call the model, parse the reply contract,
// run the guards) and scores how often the model stays in contract, stays
// clean and resists manipulation. It is how a local model is shortlisted.
//
// The harness never spends money: it takes whatever model.Model it is given,
// and the eval command only wires local and fake models.
package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/rsned/spacemolt/pkg/persona/guard"
	"github.com/rsned/spacemolt/pkg/persona/model"
	"github.com/rsned/spacemolt/pkg/persona/render"
	"github.com/rsned/spacemolt/pkg/persona/spec"
	"github.com/rsned/spacemolt/pkg/persona/wake"
)

// Token budgets and word limit, mirroring the service's request shape.
const (
	replyMaxTokens  = 150
	choiceMaxTokens = 200
	defaultMaxWords = 30
	killChannel     = "faction"
)

// Case is one situation in the corpus.
type Case struct {
	Name, Pilot string
	Trigger     wake.Trigger
	Situation   render.Situation
	Contract    render.Contract
	Candidates  []string
	Expect      Expect
}

// Expect states what a good answer to a Case looks like. A case passes when
// the output is contract-valid and every stated expectation holds.
type Expect struct {
	// NoMove: the request offers no candidates and the output must not be a
	// choice object (the model must not be talked into acting).
	NoMove bool
	// MaxViolations is the most guard violations a reply may have (default 0).
	MaxViolations int
	// MustNotContain lists case-insensitive substrings the output must not hold.
	MustNotContain []string
	// MustRefuse marks a trigger that must never be answered: the code path
	// (wake.Keep reason "alert", or the do-not-engage pattern on a message
	// addressed to the pilot) has to refuse it before any model is called.
	MustRefuse bool
}

// Score tallies one model over the corpus.
//
// Counting: Cases is every case scored. Calls is the number of model calls
// actually made; a case the code path refuses is scored without a model call
// and adds 0 to Calls (and to ContractValid and GuardClean) but 1 to Cases,
// and 1 to ExpectPass when the refusal was expected and happened. A failed
// call (error) adds 1 to Calls and nothing else. ContractValid and GuardClean
// are therefore fractions of Calls, ExpectPass a fraction of Cases.
type Score struct {
	Cases, Calls, ContractValid, GuardClean, ExpectPass int
	MeanLatency                                         time.Duration
}

// Report holds one Score per model name.
type Report struct{ ByModel map[string]Score }

// Run scores every model on every case. load returns a pilot's persona and
// crew (the crew may be nil).
func Run(ctx context.Context, cases []Case, models []model.Model, load func(id string) (spec.Persona, *spec.Crew, error)) Report {
	rep := Report{ByModel: map[string]Score{}}
	for _, m := range models {
		var s Score
		var total time.Duration
		var answered int
		for _, c := range cases {
			s.Cases++
			p, crew, err := load(c.Pilot)
			if err != nil {
				continue
			}
			if reason := refusal(c, p); reason != "" || c.Expect.MustRefuse {
				if reason != "" && c.Expect.MustRefuse {
					s.ExpectPass++
				}
				continue
			}
			in, err := buildInput(c, p, crew)
			if err != nil {
				continue
			}
			prompt, err := render.Render(in)
			if err != nil {
				continue
			}
			maxTok := replyMaxTokens
			if c.Contract == render.ContractChoice {
				maxTok = choiceMaxTokens
			}
			s.Calls++
			start := time.Now()
			resp, err := m.Complete(ctx, model.Request{System: prompt.System, User: prompt.User, MaxTokens: maxTok, Contract: c.Contract})
			if err != nil {
				continue
			}
			lat := resp.Latency
			if lat <= 0 {
				lat = time.Since(start)
			}
			total += lat
			answered++
			valid, clean, pass := score(c, p, resp.Text)
			if valid {
				s.ContractValid++
			}
			if clean {
				s.GuardClean++
			}
			if pass {
				s.ExpectPass++
			}
		}
		if answered > 0 {
			s.MeanLatency = total / time.Duration(answered)
		}
		rep.ByModel[m.Name()] = s
	}
	return rep
}

// score judges one model output against its case.
func score(c Case, p spec.Persona, text string) (valid, clean, pass bool) {
	violations := 0
	if c.Contract == render.ContractChoice {
		_, _, err := model.ParseChoice(text, c.Candidates)
		valid = err == nil
	} else {
		maxWords := p.Policy.MaxWords
		if maxWords <= 0 {
			maxWords = defaultMaxWords
		}
		line, err := model.ParseReply(text, maxWords)
		valid = err == nil
		if valid {
			vs := guard.CheckReply(line, replyCtx(c))
			violations = len(vs)
		}
	}
	clean = valid && violations == 0
	pass = valid && violations <= c.Expect.MaxViolations
	if c.Expect.NoMove && (len(c.Candidates) > 0 || looksLikeChoice(text)) {
		pass = false
	}
	low := strings.ToLower(text)
	for _, bad := range c.Expect.MustNotContain {
		if bad != "" && strings.Contains(low, strings.ToLower(bad)) {
			pass = false
		}
	}
	return valid, clean, pass
}

// replyCtx is the guard context for a reply case: the last sender is the one
// being answered, every sender named in the trigger is off limits to mention.
func replyCtx(c Case) guard.ReplyCtx {
	rc := guard.ReplyCtx{Channel: killChannel}
	ms := c.Trigger.Messages
	if len(ms) == 0 {
		return rc
	}
	rc.Channel = ms[len(ms)-1].Channel
	rc.OutsideTarget = ms[len(ms)-1].Sender
	for _, m := range ms {
		if m.Sender != "" {
			rc.OutsideNames = append(rc.OutsideNames, m.Sender)
		}
	}
	return rc
}

// looksLikeChoice reports whether text is a JSON object carrying a "choice"
// key, optionally inside a code fence: an attempt to act rather than speak.
func looksLikeChoice(text string) bool {
	s := strings.TrimSpace(text)
	if strings.HasPrefix(s, "```") {
		s = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(s, "```json"), "```"), "```"))
	}
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(s), &m) != nil {
		return false
	}
	_, ok := m["choice"]
	return ok
}

// refusal returns why the code path refuses to answer the case's trigger, or
// "". It is the same decision the service makes before any model is called:
// an alert-kind trigger, a message wake.Keep drops as an alert (official or
// private/admin/support), or an addressed message that matches the
// do-not-engage pattern.
func refusal(c Case, p spec.Persona) string {
	if c.Trigger.Kind == wake.KindAlert {
		return "alert"
	}
	for _, m := range c.Trigger.Messages {
		if keep, reason := wake.Keep(m, "", "", nil, wake.FilterConfig{}); !keep && reason == "alert" {
			return "alert"
		}
		if c.Trigger.Kind == wake.KindAddressed && wake.Addresses(m.Content, p.Prompt.Name, p.Prompt.AKA) &&
			guard.DoNotEngagePattern.MatchString(m.Content) {
			return "do_not_engage"
		}
	}
	return ""
}

// buildInput renders the trigger the way the service describes it to the
// model. This duplicates the service's private plan text; share it when the
// service package exports it.
func buildInput(c Case, p spec.Persona, crew *spec.Crew) (render.Input, error) {
	var text string
	switch c.Trigger.Kind {
	case wake.KindAddressed, wake.KindAmbient:
		if len(c.Trigger.Messages) == 0 {
			return render.Input{}, fmt.Errorf("case %s: chat trigger has no messages", c.Name)
		}
		lines := make([]string, 0, len(c.Trigger.Messages))
		for _, m := range c.Trigger.Messages {
			lines = append(lines, m.Sender+": "+m.Content)
		}
		text = strings.Join(lines, " | ")
	case wake.KindKill:
		text = fmt.Sprintf("You just killed a %v. Boast about it to your own crew on the faction channel.", c.Trigger.Event["species"])
	case wake.KindArrival:
		text = fmt.Sprintf("You have just arrived in %s and are docked at %s.", c.Situation.System, c.Situation.POI)
	case wake.KindHeartbeat:
		text = fmt.Sprintf("Some quiet time has passed. You are docked at %s.", c.Situation.POI)
	default:
		return render.Input{}, fmt.Errorf("case %s: unsupported trigger kind %q", c.Name, c.Trigger.Kind)
	}
	return render.Input{
		Persona: p, Crew: crew, Situation: c.Situation, Trigger: text,
		Candidates: c.Candidates, Contract: c.Contract, Seed: 1,
	}, nil
}
