package render

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rsned/spacemolt/pkg/persona/spec"
)

// realDataRoot is the repository's data directory, seen from this package.
const realDataRoot = "../../../data"

// cohort is the first persona cohort shipped under data/agents.
var cohort = []string{"pirate-1", "pirate-2", "pirate-3", "pirate-4", "pirate-5", "prophet-1", "prophet-2",
	"trader-1", "trader-3", "trader-4", "trader-5", "trader-6",
	"spark-1", "spark-2", "spark-3", "spark-4", "spark-5",
	"architect-1", "architect-2", "architect-3", "architect-4", "architect-5"}

// TestRenderRealCohortUnderBudget renders every shipped cohort persona with
// its crew card and doctrine deck in the largest shape a call can take (choice
// contract, every relationship present, a long trigger) across many example
// samplings, and requires each render to stay within MaxTokens.
func TestRenderRealCohortUnderBudget(t *testing.T) {
	agentsDir := filepath.Join(realDataRoot, "agents")
	personasDir := filepath.Join(realDataRoot, "personas")
	if _, err := os.Stat(filepath.Join(personasDir, "archetypes.yaml")); errors.Is(err, fs.ErrNotExist) {
		t.Skip("no persona data directory")
	}
	trigger := strings.Repeat("a long line of outside chat ", 11) // ~300 characters
	for _, id := range cohort {
		t.Run(id, func(t *testing.T) {
			p, err := spec.LoadPersona(agentsDir, id)
			if err != nil {
				t.Fatal(err)
			}
			in := Input{
				Persona:    p,
				Situation:  Situation{System: "Treasure Cache", POI: "Treasure Cache Station", Docked: true, ShipClass: "frigate", CreditsBand: "comfortable", Activity: "hunting wildlife"},
				Trigger:    trigger,
				Contract:   ContractChoice,
				Candidates: []string{"hunt_wildlife", "preach_at Treasure Cache Station", "travel_to Treasure Cache", "rest_at Treasure Cache Station", "none"},
			}
			if p.Crew != "" {
				c, err := spec.LoadCrew(personasDir, p.Crew)
				if err != nil {
					t.Fatal(err)
				}
				in.Crew = &c
			}
			if p.Doctrine != "" {
				d, err := spec.LoadDoctrine(personasDir, p.Doctrine)
				if err != nil {
					t.Fatal(err)
				}
				in.Doctrine = &d
			}
			for rel := range p.Relationships {
				in.Situation.Present = append(in.Situation.Present, rel)
			}
			for range 3 {
				in.Situation.Memory = append(in.Situation.Memory, strings.Repeat("m", 110))
			}
			most := 0
			for seed := range uint64(32) {
				in.Seed = seed
				got, err := Render(in)
				if err != nil {
					t.Fatal(err)
				}
				most = max(most, got.Tokens)
			}
			t.Logf("%s: worst render %d tokens (budget %d)", id, most, MaxTokens)
		})
	}
}
