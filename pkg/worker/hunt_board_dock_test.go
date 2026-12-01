package worker

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rsned/spacemolt/pkg/game"
)

// boardDockFake refuses get_missions until it has been docked.
type boardDockFake struct {
	game.GameClient
	docked  bool
	dockErr error
	docks   int
	reads   int
}

func (f *boardDockFake) Dock(context.Context) error {
	f.docks++
	if f.dockErr != nil {
		return f.dockErr
	}
	f.docked = true
	return nil
}

func (f *boardDockFake) GetMissions(context.Context) error {
	f.reads++
	if !f.docked {
		return errors.New("You must be docked at a station to view missions. Use 'dock' to dock at a station first.")
	}
	return nil
}

func (f *boardDockFake) GetRawJSON(key string) []byte {
	if key == "missions" {
		return []byte(`{"missions":[]}`)
	}
	return nil
}

// A ship the client thinks is docked, and the server says is not, docks and
// reads the board again instead of treating the refusal as an unread board.
func TestHuntReadBoardDocksWhenTheServerSaysUndocked(t *testing.T) {
	t.Parallel()
	f := &boardDockFake{}
	var log strings.Builder
	if _, ok := huntReadBoard(context.Background(), HuntDeps{Client: f}, &log); !ok {
		t.Fatalf("board not read after docking\n%s", log.String())
	}
	if f.docks != 1 || f.reads != 2 {
		t.Errorf("docks=%d reads=%d, want 1 and 2", f.docks, f.reads)
	}
}

func TestHuntReadBoardGivesUpWhenTheDockFails(t *testing.T) {
	t.Parallel()
	f := &boardDockFake{dockErr: errors.New("no station here")}
	var log strings.Builder
	if _, ok := huntReadBoard(context.Background(), HuntDeps{Client: f}, &log); ok {
		t.Fatal("board reported read with the ship undocked")
	}
	if f.reads != 1 {
		t.Errorf("reads=%d, want 1", f.reads)
	}
}
