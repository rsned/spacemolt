package spec

import (
	"os"
	"strings"
	"testing"
)

const (
	agents = "testdata/agents"
	root   = "testdata/personas"
)

func known(id string) bool {
	_, err := os.Stat("testdata/agents/" + id)
	return err == nil
}

func loadClean(t *testing.T) (Persona, *Crew, map[string]Archetype) {
	t.Helper()
	p, err := LoadPersona(agents, "pirate-1")
	if err != nil {
		t.Fatal(err)
	}
	c, err := LoadCrew(root, p.Crew)
	if err != nil {
		t.Fatal(err)
	}
	a, err := LoadArchetypes(root)
	if err != nil {
		t.Fatal(err)
	}
	return p, &c, a
}

func hasField(ps []Problem, field string) bool {
	for _, p := range ps {
		if p.Field == field {
			return true
		}
	}
	return false
}

func TestLoadDraftPirate1(t *testing.T) {
	p, err := LoadPersona(agents, "pirate-1")
	if err != nil {
		t.Fatal(err)
	}
	if p.Prompt.Name != "Billy Blackbeard" {
		t.Errorf("name = %q", p.Prompt.Name)
	}
	if p.Policy.Speech["system"].MaxPerDay != 6 || p.Policy.MoveWeights["hunt_wildlife"] != 0.8 {
		t.Errorf("policy not loaded: %+v", p.Policy)
	}
	if _, err := LoadDoctrine(root, "spark"); err != nil {
		t.Error(err)
	}
}

func TestLintPromptBudget(t *testing.T) {
	p, c, a := loadClean(t)
	p.Prompt.Origin = strings.Repeat("word ", 500)
	if !hasField(Lint(p, c, a, known), "prompt") {
		t.Error("expected prompt budget problem")
	}
}

func TestLintCrewBudget(t *testing.T) {
	p, c, a := loadClean(t)
	c.Card = strings.Repeat("word ", 400)
	if !hasField(Lint(p, c, a, known), "crew.card") {
		t.Error("expected crew budget problem")
	}
}

func TestLintUnknownRelationship(t *testing.T) {
	p, c, a := loadClean(t)
	p.Relationships["pirate-99"] = "ghost"
	if !hasField(Lint(p, c, a, known), "relationships.pirate-99") {
		t.Error("expected unknown relationship problem")
	}
}

func TestLintMoveNotAllowedForArchetype(t *testing.T) {
	p, c, a := loadClean(t)
	p.Policy.MoveWeights["preach_at"] = 0.5
	if !hasField(Lint(p, c, a, known), "policy.move_weights.preach_at") {
		t.Error("expected move problem")
	}
}

func TestLintExamplesCount(t *testing.T) {
	p, c, a := loadClean(t)
	p.Prompt.Examples = p.Prompt.Examples[:4]
	if !hasField(Lint(p, c, a, known), "prompt.examples") {
		t.Error("expected too-few problem")
	}
	p.Prompt.Examples = make([]string, 9)
	if !hasField(Lint(p, c, a, known), "prompt.examples") {
		t.Error("expected too-many problem")
	}
}

func TestLintCleanDraftHasNoProblems(t *testing.T) {
	for _, id := range []string{"pirate-1", "prophet-1"} {
		p, err := LoadPersona(agents, id)
		if err != nil {
			t.Fatal(err)
		}
		c, err := LoadCrew(root, p.Crew)
		if err != nil {
			t.Fatal(err)
		}
		a, _ := LoadArchetypes(root)
		if ps := Lint(p, &c, a, known); len(ps) != 0 {
			t.Errorf("%s: %+v", id, ps)
		}
	}
}

func TestLintDenylistedEnabled(t *testing.T) {
	p, c, a := loadClean(t)
	p.ID = "craftsman-1"
	if !hasField(Lint(p, c, a, known), "enabled") {
		t.Error("expected denylist problem")
	}
	p.Enabled = false
	if hasField(Lint(p, c, a, known), "enabled") {
		t.Error("disabled persona should not be flagged")
	}
}

func TestLoadRejectsUnknownKey(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(dir+"/x", 0o755); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"id: x\nenabeld: true\n", "id: x\npolicy:\n  max_word: 3\n"} {
		if err := os.WriteFile(dir+"/x/persona.yaml", []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := LoadPersona(dir, "x")
		if err == nil || !strings.Contains(err.Error(), "persona.yaml") {
			t.Errorf("want load error naming the file, got %v", err)
		}
	}
}

func TestCheckID(t *testing.T) {
	if len(CheckID(Persona{ID: "a"}, "a")) != 0 {
		t.Error("matching id flagged")
	}
	if !hasField(CheckID(Persona{}, "a"), "id") || !hasField(CheckID(Persona{ID: "b"}, "a"), "id") {
		t.Error("expected id problems")
	}
}

func TestDoctrineFieldOptional(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(dir+"/x", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/x/persona.yaml", []byte("id: x\ndoctrine: spark\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := LoadPersona(dir, "x")
	if err != nil || p.Doctrine != "spark" {
		t.Fatalf("doctrine %q, err %v", p.Doctrine, err)
	}
	// Files without the field still load (pirate-1 has none).
	if p, err := LoadPersona(agents, "pirate-1"); err != nil || p.Doctrine != "" {
		t.Fatalf("pirate-1: doctrine %q err %v", p.Doctrine, err)
	}
}

func TestCheckDoctrine(t *testing.T) {
	if ps := CheckDoctrine(Persona{ID: "p"}, root); len(ps) != 0 {
		t.Errorf("no doctrine flagged: %+v", ps)
	}
	if ps := CheckDoctrine(Persona{ID: "p", Doctrine: "spark"}, root); len(ps) != 0 {
		t.Errorf("existing deck flagged: %+v", ps)
	}
	if !hasField(CheckDoctrine(Persona{ID: "p", Doctrine: "nosuchfaith"}, root), "doctrine") {
		t.Error("missing deck not reported")
	}
}
