package service

import (
	"fmt"
	"strings"

	"github.com/rsned/spacemolt/pkg/mbox"
	"github.com/rsned/spacemolt/pkg/persona/guard"
	"github.com/rsned/spacemolt/pkg/persona/model"
	"github.com/rsned/spacemolt/pkg/persona/render"
	"github.com/rsned/spacemolt/pkg/persona/spec"
)

// RequestInput is everything that decides the text a pilot's model is sent.
type RequestInput struct {
	Persona    spec.Persona
	Crew       *spec.Crew
	Doctrine   *spec.Doctrine
	Situation  render.Situation
	Trigger    string // from one of the *TriggerText helpers
	Candidates []string
	Contract   render.Contract
	Seed       uint64
	NameFor    func(agentID string) string
}

// BuildRequest is the one place a model request is built: shadow mode and the
// offline eval both call it, so an eval sees the prompt production would send.
// The returned Prompt is also what token accounting uses.
func BuildRequest(in RequestInput) (render.Prompt, model.Request, error) {
	prompt, err := render.Render(render.Input{
		Persona: in.Persona, Crew: in.Crew, Doctrine: in.Doctrine,
		Situation: in.Situation, Trigger: in.Trigger, Candidates: in.Candidates,
		Contract: in.Contract, Seed: in.Seed, NameFor: in.NameFor,
	})
	if err != nil {
		return prompt, model.Request{}, err
	}
	maxTok := replyMaxTokens
	if in.Contract == render.ContractChoice {
		maxTok = choiceMaxTokens
	}
	return prompt, model.Request{System: prompt.System, User: prompt.User, MaxTokens: maxTok, Contract: in.Contract}, nil
}

// GuardInput is what the reply guard needs to know about one line beyond the
// service configuration.
type GuardInput struct {
	Channel       string   // where the line would go (length limit)
	OutsideTarget string   // outside sender being answered, or ""
	OutsideNames  []string // outside senders the line must not mention
	Recent        []string // the pilot's recent would-send lines, oldest first
}

// ReplyGuardContext is the one place the production guard.ReplyCtx is built:
// shadow mode and the offline eval both call it, so an eval's GUARD column
// applies the lexicon (and channel length limits) production applies.
func ReplyGuardContext(cfg Config, in GuardInput) guard.ReplyCtx {
	return guard.ReplyCtx{
		Channel: in.Channel, OutsideTarget: in.OutsideTarget, OutsideNames: in.OutsideNames,
		Recent: in.Recent, Lexicon: cfg.Lexicon,
	}
}

// ChatTriggerText describes outside chat to the model. Sender names and
// content are both typed by players; render sanitises and quotes the result.
func ChatTriggerText(msgs []mbox.Message) string {
	lines := make([]string, 0, len(msgs))
	for _, m := range msgs {
		lines = append(lines, m.Sender+": "+m.Content)
	}
	return strings.Join(lines, " | ")
}

// KillTriggerText describes a wildlife kill event.
func KillTriggerText(event map[string]any) string {
	what := fmt.Sprint(event["species"])
	if n, _ := event["creature_name"].(string); n != "" {
		what += " (" + n + ")"
	}
	return fmt.Sprintf("You just killed a %s. Boast about it to your own crew on the faction channel.", what)
}

// ArrivalTriggerText describes arriving docked at a station. poi is the
// station's display name, or "" when none is known.
func ArrivalTriggerText(system, poi string) string {
	return fmt.Sprintf("You have just arrived in %s and are docked at %s.", system, stationName(poi))
}

// HeartbeatTriggerText describes a quiet moment docked at a station. poi is
// the station's display name, or "" when none is known.
func HeartbeatTriggerText(poi string) string {
	return fmt.Sprintf("Some quiet time has passed. You are docked at %s.", stationName(poi))
}

func stationName(poi string) string {
	if poi == "" {
		return "a station"
	}
	return poi
}
