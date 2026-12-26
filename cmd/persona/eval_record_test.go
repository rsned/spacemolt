package main

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/mbox"
	"github.com/rsned/spacemolt/pkg/persona/budget"
	"github.com/rsned/spacemolt/pkg/persona/declog"
	"github.com/rsned/spacemolt/pkg/persona/eval"
	"github.com/rsned/spacemolt/pkg/persona/render"
	"github.com/rsned/spacemolt/pkg/persona/service"
	"github.com/rsned/spacemolt/pkg/persona/wake"
)

func TestRecordEvalWritesNonSendingEvalRows(t *testing.T) {
	dir := t.TempDir()
	cases := []eval.Case{
		{Name: "reply", Pilot: "pirate-5", Trigger: wake.Trigger{Kind: wake.KindAmbient,
			Messages: []mbox.Message{{Sender: "Fairy", Content: "where to drift?"}}},
			Situation: render.Situation{System: "market_prime", POI: "exchange"}},
		{Name: "move", Pilot: "pirate-5", Trigger: wake.Trigger{Kind: wake.KindHeartbeat},
			Contract: render.ContractChoice, Candidates: []string{"none", "rest_at:x"}},
		{Name: "unanswered", Pilot: "pirate-5", Trigger: wake.Trigger{Kind: wake.KindHeartbeat}},
	}
	rep := eval.Report{Results: []eval.Result{
		{Case: "reply", Model: "gemini-x", Outcome: "pass", Output: "For the record, no.", InputTokens: 1000, OutputTokens: 10},
		{Case: "move", Model: "gemini-x", Outcome: "pass", Output: `{"choice": "rest_at:x"}`},
		{Case: "unanswered", Model: "gemini-x", Outcome: "model_error"},
	}}
	cfg := service.Config{Prices: map[string]budget.Price{"gemini-x": {InPerMTok: 1, OutPerMTok: 10}}}
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	n, err := recordEval(dir, cases, rep, cfg, now)
	if err != nil || n != 2 {
		t.Fatalf("recordEval = %d, %v; want 2, nil", n, err)
	}
	f, err := os.Open(filepath.Join(dir, "pirate-5", declog.DecisionsDir, "2026-12-26.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var got []declog.Decision
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var d declog.Decision
		if err := json.Unmarshal(sc.Bytes(), &d); err != nil {
			t.Fatal(err)
		}
		got = append(got, d)
	}
	if len(got) != 2 {
		t.Fatalf("got %d rows", len(got))
	}
	for _, d := range got {
		if d.Tier != evalTier || d.WouldSend || d.DropReason != "eval:pass" {
			t.Errorf("row %+v: want tier eval, not would-send, drop eval:pass", d)
		}
	}
	if got[0].Output != "For the record, no." || got[0].Trigger.OutsideText[0] != "Fairy: where to drift?" {
		t.Errorf("reply row = %+v", got[0])
	}
	if want := 1000*1.0/1e6 + 10*10.0/1e6; got[0].CostUSD != want {
		t.Errorf("cost = %v, want %v", got[0].CostUSD, want)
	}
	if got[1].Choice != "rest_at:x" || got[1].Output != "" {
		t.Errorf("move row = %+v", got[1])
	}
}
