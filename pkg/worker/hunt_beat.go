package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/rsned/spacemolt/pkg/knowledge"
	"github.com/rsned/spacemolt/pkg/navigation"
)

// A hunt beat is the empire region one hunter works: a file
// <agentsDir>/<agent>/hunt-beat.json naming a system. A hunter with a beat
// looks for work on the mission boards of the empire stations within
// huntNearbyJumps of that system (the system's own included) and never goes
// home to Conjunction Junction. Player stations cannot post public missions
// (operator, 2026-12-06), so every job comes from an empire board, and seven
// hunters reading the same few boards near home found nothing: the beats
// spread them over different empires.
//
// The file is read on every dry pass, so a beat is set, moved or removed
// without a restart. With no file the hunter roams as before.
const huntBeatFile = "hunt-beat.json"

type huntBeat struct {
	System string `json:"system"`
}

// huntLoadBeat returns the hunter's beat system, "" when it has none.
func huntLoadBeat(deps HuntDeps, out io.Writer) string {
	dir := huntAgentDir(deps)
	if dir == "" {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(dir, huntBeatFile)) //nolint:gosec // path is under the agent's own directory
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(out, "hunt[%s]: beat unreadable: %v\n", huntWho(deps), err) //nolint:errcheck
		}
		return ""
	}
	var b huntBeat
	if err := json.Unmarshal(raw, &b); err != nil {
		fmt.Fprintf(out, "hunt[%s]: beat unreadable: %v\n", huntWho(deps), err) //nolint:errcheck
		return ""
	}
	return b.System
}

// huntBeatStations lists the systems of a beat that hold an empire mission
// board: the beat system itself and those within huntNearbyJumps of it.
func huntBeatStations(ctx context.Context, kb knowledge.Base, graph navigation.JumpGraph, beat string, systems []knowledge.System, floor int) []string {
	out := huntNearbyEmpireStations(ctx, kb, graph, beat, systems, floor)
	if poi, err := missionBoardStationPOI(ctx, kb, beat); err == nil && poi != "" {
		out = append(out, beat)
	}
	slices.Sort(out)
	return out
}

// huntBeatMove is a beat hunter's dry move: the nearest beat station it has
// not visited since its last job, however far that is. kind is "" once all
// have been visited, which starts the round over.
func huntBeatMove(graph navigation.JumpGraph, current string, stations []string, roam huntRoam) (kind, target string) {
	if st, ok := huntNearestUnvisited(graph, current, stations, roam.Visited, navigation.RouteInf-1); ok {
		return huntMoveStation, st
	}
	return "", ""
}
