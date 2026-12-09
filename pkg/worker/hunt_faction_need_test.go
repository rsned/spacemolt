package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/game/serverapi"
)

// factionFake is a hunter docked with a hold, a faction mission list, and a
// server that accepts and completes those missions, taking the cargo.
type factionFake struct {
	game.GameClient
	state     *game.State
	list      string
	active    []string // accepted template ids, in order
	completed []string
	listReads int
}

func (f *factionFake) GetState() *game.State          { return f.state }
func (f *factionFake) GetCargo(context.Context) error { return nil }
func (f *factionFake) FactionListMissions(context.Context) error {
	f.listReads++
	return nil
}

func (f *factionFake) GetRawJSON(key string) []byte {
	switch key {
	case "faction_missions":
		return []byte(f.list)
	case "active_missions":
		ms := make([]map[string]any, 0, len(f.active))
		for i, id := range f.active {
			ms = append(ms, map[string]any{"mission_id": fmt.Sprintf("act-%d", i), "template_id": id, "title": "Fresh Meat"})
		}
		b, _ := json.Marshal(map[string]any{"missions": ms, "total_count": len(ms), "max_missions": 5})
		return b
	}
	return nil
}

func (f *factionFake) AcceptMission(_ context.Context, id string) error {
	f.active = append(f.active, id)
	return nil
}
func (f *factionFake) GetActiveMissions(context.Context) error { return nil }

func (f *factionFake) CompleteMission(_ context.Context, id string) error {
	f.completed = append(f.completed, id)
	f.active = nil
	for i := range f.state.Ship.Cargo {
		if f.state.Ship.Cargo[i].ItemID == "drifter_hide" {
			f.state.Ship.Cargo[i].Quantity -= 2
		}
	}
	return nil
}

const factionList = `{"count":1,"max_posted":3,"missions":[{"difficulty":5,"objectives":[{"item_id":"drifter_hide","quantity":2,"system_id":"cloverfield","target_base_id":"cj_base","type":"deliver_item"}],"reward_credits":100,"template_id":"faction_abc","title":"Fresh Meat","type":"delivery"}]}`

func factionDeps(t *testing.T, f *factionFake) HuntDeps {
	t.Helper()
	return HuntDeps{
		Client: f, KB: newDropsKB(t),
		sleep: func(context.Context, time.Duration) error { return nil },
	}
}

// Docked at Conjunction Junction with the part aboard, a hunter accepts and
// completes the faction's posted delivery until the hold runs short.
func TestHuntFactionHandInFillsPostedDeliveriesFromTheHold(t *testing.T) {
	t.Parallel()
	f := &factionFake{state: bankDockedAt(haulDumpPOI, map[string]float64{"drifter_hide": 5, "iron_ore": 40}), list: factionList}
	var out strings.Builder
	huntFactionHandIn(context.Background(), factionDeps(t, f), &out, "pirate-x")
	if len(f.completed) != 2 {
		t.Fatalf("completed = %v, want two hand-ins of 2 from a hold of 5\n%s", f.completed, out.String())
	}
	if !strings.Contains(out.String(), `handed in 2 drifter_hide for faction mission "Fresh Meat", 100 cr`) {
		t.Errorf("output lacks the hand-in line:\n%s", out.String())
	}
}

func TestHuntFactionHandInOnlyAtHomeAndOnlyWithParts(t *testing.T) {
	t.Parallel()
	for name, st := range map[string]*game.State{
		"elsewhere":      bankDockedAt("elsewhere", map[string]float64{"drifter_hide": 5}),
		"no parts":       bankDockedAt(haulDumpPOI, map[string]float64{"iron_ore": 40}),
		"too few aboard": bankDockedAt(haulDumpPOI, map[string]float64{"drifter_hide": 1}),
	} {
		f := &factionFake{state: st, list: factionList}
		huntFactionHandIn(context.Background(), factionDeps(t, f), io.Discard, "pirate-x")
		if len(f.active) != 0 || len(f.completed) != 0 {
			t.Errorf("%s: accepted %v completed %v, want nothing", name, f.active, f.completed)
		}
		if name != "too few aboard" && f.listReads != 0 {
			t.Errorf("%s: read the faction list %d time(s), want none", name, f.listReads)
		}
	}
}

func TestHuntFactionHandInIsBoundedPerDock(t *testing.T) {
	t.Parallel()
	f := &factionFake{state: bankDockedAt(haulDumpPOI, map[string]float64{"drifter_hide": 100}), list: factionList}
	huntFactionHandIn(context.Background(), factionDeps(t, f), io.Discard, "pirate-x")
	if len(f.completed) != huntFactionHandInsPerDock {
		t.Errorf("completed %d, want the per-dock bound %d", len(f.completed), huntFactionHandInsPerDock)
	}
}

// At Conjunction Junction the faction's posted missions join the board as
// entries the Station Need path reads: accept id, reward, objective.
func TestHuntAppendFactionMissionsAtHome(t *testing.T) {
	t.Parallel()
	f := &factionFake{state: bankDockedAt(haulDumpPOI, nil), list: factionList}
	var board serverapi.GetMissionsResponse
	huntAppendFactionMissions(context.Background(), factionDeps(t, f), io.Discard, &board)
	if len(board.Missions) != 1 {
		t.Fatalf("missions = %v, want one", board.Missions)
	}
	e := board.Missions[0]
	if e.MissionID != "faction_abc" || e.Type != "delivery" || e.Difficulty != 5 || e.Rewards.Credits != 100 ||
		len(e.Objectives) != 1 || e.Objectives[0].ItemID != "drifter_hide" || e.Objectives[0].SystemID != "cloverfield" {
		t.Errorf("entry = %+v", e)
	}
	n, ok := huntParseNeed(e, nil, func(string) []string { return []string{"drifter"} })
	if !ok || !n.home() || n.Reward != 100 || huntNeedDifficulty(n, e.Difficulty) != 0 {
		t.Errorf("need = %+v ok=%v, want a home need admitted at difficulty 0", n, ok)
	}

	away := &factionFake{state: bankDockedAt("elsewhere", nil), list: factionList}
	board = serverapi.GetMissionsResponse{}
	huntAppendFactionMissions(context.Background(), factionDeps(t, away), io.Discard, &board)
	if len(board.Missions) != 0 || away.listReads != 0 {
		t.Errorf("away from home: %d mission(s), %d read(s), want none", len(board.Missions), away.listReads)
	}
}

// A need delivered anywhere else keeps the difficulty cap.
func TestHuntNeedDifficultyOnlyWaivedAtHome(t *testing.T) {
	t.Parallel()
	if got := huntNeedDifficulty(huntNeed{SystemID: "first_step"}, 5); got != 5 {
		t.Errorf("difficulty = %d, want 5 kept", got)
	}
	if (huntNeed{}).home() {
		t.Error("a need with no delivery system is not a home need")
	}
}
