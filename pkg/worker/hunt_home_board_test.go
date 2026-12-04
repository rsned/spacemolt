package worker

import (
	"io"
	"testing"
	"time"
)

// A home hunter reads a board on its first sortie end and then once every
// huntHomeBoardEvery; the sorties in between end at home.
func TestHuntHomeSortieEndsAtBoardOncePerInterval(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)
	deps := HuntDeps{AgentID: "pirate-5", AgentsDir: t.TempDir(), NowFn: func() time.Time { return now }}

	if !huntHomeSortieEndsAtBoard(deps, io.Discard) {
		t.Fatal("first home sortie must end at a board")
	}
	now = now.Add(huntHomeBoardEvery - time.Minute)
	if huntHomeSortieEndsAtBoard(deps, io.Discard) {
		t.Fatal("a sortie inside the interval must end at home")
	}
	now = now.Add(time.Minute)
	if !huntHomeSortieEndsAtBoard(deps, io.Discard) {
		t.Fatal("a sortie at the interval must end at a board")
	}
	if huntHomeSortieEndsAtBoard(deps, io.Discard) {
		t.Fatal("the board visit must restart the interval")
	}
}

// Finding a job starts the search over, so the next home spell reads a board
// first.
func TestHuntRoamFoundJobClearsTheHomeBoardTime(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)
	deps := HuntDeps{AgentID: "pirate-5", AgentsDir: t.TempDir(), NowFn: func() time.Time { return now }}
	huntHomeSortieEndsAtBoard(deps, io.Discard)
	r := huntLoadRoam(deps, io.Discard)
	r.Visited = []string{"sol"}
	huntSaveRoam(deps, io.Discard, r)
	huntRoamFoundJob(deps, io.Discard)
	if !huntHomeSortieEndsAtBoard(deps, io.Discard) {
		t.Fatal("after a job the next home sortie must end at a board")
	}
}
