package main

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/rsned/spacemolt/pkg/persona/declog"
	"github.com/rsned/spacemolt/pkg/persona/eval"
	"github.com/rsned/spacemolt/pkg/persona/model"
	"github.com/rsned/spacemolt/pkg/persona/render"
	"github.com/rsned/spacemolt/pkg/persona/service"
)

// evalTier is the tier every recorded eval answer carries, so the review
// page can filter eval rows apart from live ones.
const evalTier = "eval"

// evalDecision turns one eval answer into a decision record. It is never a
// would-send line: the service reads only would-send reply records back as
// recent lines and exchange depth, so eval rows cannot leak into live prompts.
func evalDecision(now time.Time, c eval.Case, r eval.Result, cfg service.Config) declog.Decision {
	d := declog.Decision{
		Type:         "decision",
		ID:           declog.NewID(now),
		At:           now,
		Pilot:        c.Pilot,
		Tier:         evalTier,
		Model:        r.Model,
		Shadow:       true,
		Contract:     string(c.Contract),
		InputTokens:  r.InputTokens,
		OutputTokens: r.OutputTokens,
		LatencyMS:    r.Latency.Milliseconds(),
		DropReason:   "eval:" + r.Outcome,
		Trigger: declog.TriggerRec{
			Kind:   string(c.Trigger.Kind),
			System: c.Situation.System,
			POI:    c.Situation.POI,
		},
	}
	if d.Contract == "" {
		d.Contract = string(render.ContractReply)
	}
	for _, m := range c.Trigger.Messages {
		d.Trigger.OutsideText = append(d.Trigger.OutsideText, m.Sender+": "+m.Content)
	}
	if p, ok := cfg.Prices[r.Model]; ok {
		d.CostUSD = float64(r.InputTokens)*p.InPerMTok/1e6 + float64(r.OutputTokens)*p.OutPerMTok/1e6
	}
	if c.Contract == render.ContractChoice {
		if _, choice, err := model.ParseChoice(r.Output, c.Candidates); err == nil {
			d.Choice = choice
		} else {
			d.Output = r.Output
		}
	} else {
		d.Output = r.Output
	}
	return d
}

// recordEval appends every answered case to its pilot's decision log under
// agentsDir and returns how many records it wrote.
func recordEval(agentsDir string, cases []eval.Case, rep eval.Report, cfg service.Config, now time.Time) (int, error) {
	byName := make(map[string]eval.Case, len(cases))
	for _, c := range cases {
		byName[c.Name] = c
	}
	logs := map[string]*declog.Log{}
	n := 0
	for _, r := range rep.Results {
		c, ok := byName[r.Case]
		if !ok || r.Output == "" {
			continue
		}
		l := logs[c.Pilot]
		if l == nil {
			l = declog.NewLog(filepath.Join(agentsDir, c.Pilot))
			logs[c.Pilot] = l
		}
		d := evalDecision(now, c, r, cfg)
		if err := l.Append(now, &d); err != nil {
			return n, fmt.Errorf("record %s: %w", r.Case, err)
		}
		n++
	}
	return n, nil
}
