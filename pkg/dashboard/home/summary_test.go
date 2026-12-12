package home

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestSummary_Counts(t *testing.T) {
	e := newEnv(t)
	for _, a := range []string{"a1", "a2", "a3"} {
		_ = os.Mkdir(filepath.Join(e.src.AgentsDir, a), 0o755)
	}
	_ = os.WriteFile(filepath.Join(e.src.AgentsDir, "note.txt"), nil, 0o644)
	for _, f := range []string{"x-fleet.yaml", "y-fleet.yaml"} {
		_ = os.WriteFile(filepath.Join(e.src.OvermindDir, f), nil, 0o644)
	}
	e.src.Procs = func() ([]string, error) {
		return []string{
			"bin/worker --agent a1 --fleet x",
			"bin/worker --agent a22 --fleet x", // must not match a2
			"bin/overmind --socket s --fleet data/overmind/x-fleet.yaml --status-file z",
		}, nil
	}
	e.exec(t, `INSERT INTO agent_profile (player_id, credits, captured_at) VALUES ('p1',100,?),('p2',200,?)`, ts(0), ts(0))
	e.exec(t, `INSERT INTO faction_profile (faction_id, treasury, owned_bases, captured_at) VALUES (?,5000,2,?)`, testFaction, ts(0))

	s, err := ComputeSummary(context.Background(), e.src, e.store)
	if err != nil {
		t.Fatal(err)
	}
	if s.AgentsTotal != 3 || s.AgentsRunning != 1 {
		t.Errorf("agents %d/%d", s.AgentsRunning, s.AgentsTotal)
	}
	if s.AgentCredits != 300 || s.Treasury != 5000 {
		t.Errorf("credits %d treasury %d", s.AgentCredits, s.Treasury)
	}
	if s.FleetsTotal != 2 || s.FleetsRunning != 1 {
		t.Errorf("fleets %d/%d", s.FleetsRunning, s.FleetsTotal)
	}
	if s.Bases["stations"] != 2 {
		t.Errorf("bases %v", s.Bases)
	}
}

func TestSummary_EmptyDB(t *testing.T) {
	e := newEnv(t)
	s, err := ComputeSummary(context.Background(), e.src, e.store)
	if err != nil {
		t.Fatal(err)
	}
	if s.AgentsTotal != 0 || s.AgentCredits != 0 || s.Treasury != 0 || s.FleetsTotal != 0 || len(s.Bases) != 0 {
		t.Errorf("not zero: %+v", s)
	}
	if _, ok := s.AsOf["treasury"]; ok {
		t.Error("treasury should have no as-of on an empty db")
	}
}
