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
)

// A hunt errand is a one-off trip the operator leaves for a hunter: a file
// <agentsDir>/<agent>/hunt-errand.json naming a station. Between sorties the
// hunter flies there on a policed route and docks; docked there it banks (and,
// beside a marketbot, gifts) its parts and deletes the file. It exists to
// empty storage at a station the hunter no longer passes through (operator,
// 2026-12-05: 7,000 parts at First Step after hunting moved home).
const (
	huntErrandFile = "hunt-errand.json"
	// huntErrandMaxAttempts is how many failed legs an errand survives; after
	// that it is dropped so an unreachable station cannot hold a hunter.
	huntErrandMaxAttempts = 3
)

type huntErrand struct {
	System   string `json:"system"`
	POI      string `json:"poi"`
	Attempts int    `json:"attempts,omitempty"`
}

func huntErrandPath(deps HuntDeps) string {
	dir := huntAgentDir(deps)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, huntErrandFile)
}

// huntRunErrand works the hunter's errand, if it has one. Call it docked with
// no sortie open. It reports whether the hunter left the station (the pass is
// over; the next one starts wherever the leg ended).
func huntRunErrand(ctx context.Context, deps HuntDeps, out io.Writer, who string,
	fly func(ctx context.Context, deps HuntDeps, out io.Writer, home bool, systemID, poiID string) error) bool {
	path := huntErrandPath(deps)
	if path == "" {
		return false
	}
	raw, err := os.ReadFile(path) //nolint:gosec // path is under the agent's own directory
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(out, "hunt[%s]: errand unreadable: %v\n", who, err) //nolint:errcheck
		}
		return false
	}
	drop := func(why string) {
		fmt.Fprintf(out, "hunt[%s]: errand %s\n", who, why) //nolint:errcheck
		if err := os.Remove(path); err != nil {
			fmt.Fprintf(out, "hunt[%s]: errand file not removed: %v\n", who, err) //nolint:errcheck
		}
	}
	var e huntErrand
	if json.Unmarshal(raw, &e) != nil || e.System == "" || e.POI == "" {
		drop("dropped: the file names no system and poi")
		return false
	}
	st := deps.Client.GetState()
	if st == nil {
		return false
	}
	if st.Doc && st.CurrentPOI == e.POI {
		huntBankAtDock(ctx, deps, out, who, nil)
		drop(fmt.Sprintf("to %s done", e.POI))
		return false
	}
	if e.Attempts >= huntErrandMaxAttempts {
		drop(fmt.Sprintf("to %s dropped after %d failed leg(s)", e.POI, e.Attempts))
		return false
	}
	fmt.Fprintf(out, "hunt[%s]: errand: flying to %s/%s\n", who, e.System, e.POI) //nolint:errcheck
	publishActivity(deps.SetActivity, "Hunt · errand to "+e.POI)
	if err := fly(ctx, deps, out, false, e.System, e.POI); err != nil {
		e.Attempts++
		fmt.Fprintf(out, "hunt[%s]: errand leg to %s failed (%d/%d): %v\n", who, e.POI, e.Attempts, huntErrandMaxAttempts, err) //nolint:errcheck
		if b, mErr := json.Marshal(e); mErr == nil {
			_ = os.WriteFile(path, b, 0o600)
		}
		huntEscapeBattle(ctx, deps, out, who, "on an errand", err)
	}
	return true
}
