package worker

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/rsned/spacemolt/pkg/navigation"
)

func TestHuntLoadBeatReadsTheAgentFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	deps := HuntDeps{AgentID: "pirate-5", AgentsDir: dir}
	if got := huntLoadBeat(deps, io.Discard); got != "" {
		t.Fatalf("no file: beat %q, want none", got)
	}
	if err := os.MkdirAll(filepath.Join(dir, "pirate-5"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pirate-5", huntBeatFile), []byte(`{"system":"haven"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := huntLoadBeat(deps, io.Discard); got != "haven" {
		t.Fatalf("beat %q, want haven", got)
	}
}

// A beat hunter goes to the nearest unvisited beat station at any distance,
// never home, and reports nothing once the round is done.
func TestHuntBeatMoveWorksTheBeatStations(t *testing.T) {
	t.Parallel()
	// cloverfield - a - b - haven - traders_rest
	graph := navigation.JumpGraph{
		huntHomeSystem: {"a"}, "a": {huntHomeSystem, "b"}, "b": {"a", "haven"},
		"haven": {"b", "traders_rest"}, "traders_rest": {"haven"},
	}
	stations := []string{"haven", "traders_rest"}

	kind, target := huntBeatMove(graph, huntHomeSystem, stations, huntRoam{})
	if kind != huntMoveStation || target != "haven" {
		t.Fatalf("from home: %s %s, want station haven", kind, target)
	}
	kind, target = huntBeatMove(graph, "haven", stations, huntRoam{Visited: []string{"haven"}})
	if kind != huntMoveStation || target != "traders_rest" {
		t.Fatalf("from haven: %s %s, want station traders_rest", kind, target)
	}
	if kind, target = huntBeatMove(graph, "traders_rest", stations, huntRoam{Visited: stations}); kind != "" {
		t.Fatalf("round done: %s %s, want no move", kind, target)
	}
}
