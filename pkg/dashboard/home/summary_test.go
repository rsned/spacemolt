package home

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSummary_Counts(t *testing.T) {
	e := newEnv(t)
	for i, a := range []string{"a1", "a2", "a3"} {
		d := filepath.Join(e.src.AgentsDir, a)
		_ = os.Mkdir(d, 0o755)
		if i < 2 {
			_ = os.WriteFile(filepath.Join(d, "credentials.json"), []byte(`{"player_id":"p`+string(rune('1'+i))+`"}`), 0o600)
		}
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

func TestSummary_CreditsOnlyOurAgentsOldestAge(t *testing.T) {
	e := newEnv(t)
	for id, pid := range map[string]string{"a1": "p1", "a2": "p2", "a3": "", "a4": "bad"} {
		d := filepath.Join(e.src.AgentsDir, id)
		_ = os.Mkdir(d, 0o755)
		body := `{"username":"u","password":"secret","player_id":"` + pid + `"}`
		if id == "a4" {
			body = "not json"
		}
		_ = os.WriteFile(filepath.Join(d, "credentials.json"), []byte(body), 0o600)
	}
	e.src.Procs = func() ([]string, error) {
		return []string{"bin/worker --agent a1 --fleet x", "bin/worker --agent a2 --fleet x"}, nil
	}
	e.exec(t, `INSERT INTO agent_profile (player_id, credits, captured_at) VALUES ('p1',100,?),('p2',200,?),('npc',99999,?)`,
		ts(time.Minute), ts(5*time.Hour), ts(0))
	s, err := ComputeSummary(context.Background(), e.src, e.store)
	if err != nil {
		t.Fatal(err)
	}
	if s.AgentCredits != 300 {
		t.Errorf("credits %d", s.AgentCredits)
	}
	if want := testNow.Add(-5 * time.Hour); !s.AsOf["credits"].Equal(want) {
		t.Errorf("age %v want oldest %v", s.AsOf["credits"], want)
	}
}

// The credits age ignores agents without a running worker, but their
// credits are still summed.
func TestSummary_CreditsAgeOnlyRunningAgents(t *testing.T) {
	e := newEnv(t)
	for id, pid := range map[string]string{"a1": "p1", "a2": "p2", "a3": "p3"} {
		d := filepath.Join(e.src.AgentsDir, id)
		_ = os.Mkdir(d, 0o755)
		_ = os.WriteFile(filepath.Join(d, "credentials.json"), []byte(`{"player_id":"`+pid+`"}`), 0o600)
	}
	e.src.Procs = func() ([]string, error) {
		return []string{"bin/worker --agent a1 --fleet x", "bin/worker --agent a2 --fleet x"}, nil
	}
	e.exec(t, `INSERT INTO agent_profile (player_id, credits, captured_at) VALUES ('p1',100,?),('p2',200,?),('p3',400,?)`,
		ts(time.Minute), ts(10*time.Minute), ts(48*time.Hour))
	s, err := ComputeSummary(context.Background(), e.src, e.store)
	if err != nil {
		t.Fatal(err)
	}
	if s.AgentCredits != 700 {
		t.Errorf("credits %d, want 700 (stopped agent still summed)", s.AgentCredits)
	}
	if want := testNow.Add(-10 * time.Minute); !s.AsOf["credits"].Equal(want) {
		t.Errorf("age %v want oldest running %v", s.AsOf["credits"], want)
	}
}
