package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/game/serverapi"
)

// Faction-posted needs (operator, 2026-12-05). Conjunction Junction has no
// mission board (get_missions is refused), but the faction can post its own
// missions there, listed by faction_list_missions. A hunter docked at CJ with
// creature parts in its hold hands in every posted delivery it can fill from
// that hold, before the rest is banked. It does not go hunting for one: the
// home grounds bring the parts in anyway, and the mission is how the faction
// pays the hunter for them.

// huntFactionHandInsPerDock bounds the hand-ins of one docking: each is three
// commands, and a pass must not sit at the dock working through a long list.
const huntFactionHandInsPerDock = 5

// huntFactionMissions is the faction_list_missions reply as seen live
// 2026-12-05 (the catalog struct predates reward_credits and difficulty).
type huntFactionMissions struct {
	Missions []struct {
		TemplateID    string                       `json:"template_id"`
		Title         string                       `json:"title"`
		Type          string                       `json:"type"`
		Difficulty    int                          `json:"difficulty"`
		RewardCredits int                          `json:"reward_credits"`
		Objectives    []serverapi.MissionObjective `json:"objectives"`
	} `json:"missions"`
}

// huntAppendFactionMissions adds the faction's posted missions to a board
// read at Conjunction Junction, as board entries the Station Need path can
// parse (the posted template id is what accept_mission takes). A failed or
// empty read adds nothing.
func huntAppendFactionMissions(ctx context.Context, deps HuntDeps, out io.Writer, board *serverapi.GetMissionsResponse) {
	st := deps.Client.GetState()
	if st == nil || !huntAtStation(ctx, deps.KB, st, haulDumpPOI) {
		return
	}
	if err := deps.Client.FactionListMissions(ctx); err != nil {
		fmt.Fprintf(out, "hunt: faction missions: %v\n", err) //nolint:errcheck
		return
	}
	var list huntFactionMissions
	if raw := deps.Client.GetRawJSON("faction_missions"); len(raw) == 0 || json.Unmarshal(raw, &list) != nil {
		return
	}
	for _, m := range list.Missions {
		if m.TemplateID == "" {
			continue
		}
		board.Missions = append(board.Missions, serverapi.MissionBoardEntry{
			MissionID: m.TemplateID, TemplateID: m.TemplateID, Type: m.Type, Title: m.Title,
			Difficulty: m.Difficulty, Rewards: &serverapi.MissionRewards{Credits: m.RewardCredits},
			Objectives: m.Objectives,
		})
	}
}

// huntFactionHandIn accepts and completes the faction's posted deliveries the
// hold can already fill. Call it docked with no sortie open. Every failure is
// logged and ends the step; the pass goes on.
func huntFactionHandIn(ctx context.Context, deps HuntDeps, out io.Writer, who string) {
	st := deps.Client.GetState()
	if st == nil || !huntAtStation(ctx, deps.KB, st, haulDumpPOI) {
		return
	}
	holds := func() map[string]int {
		held := map[string]int{}
		if s := deps.Client.GetState(); s != nil {
			for _, c := range s.Ship.Cargo {
				if !huntBankIsReserved(ctx, deps.KB, c.ItemID) && huntIsCreatureDrop(ctx, deps.KB, c.ItemID) {
					held[c.ItemID] += int(c.Quantity)
				}
			}
		}
		return held
	}
	if len(holds()) == 0 {
		return // nothing to hand in: do not ask the server every pass
	}
	if err := deps.Client.FactionListMissions(ctx); err != nil {
		fmt.Fprintf(out, "hunt[%s]: faction missions: %v\n", who, err) //nolint:errcheck
		return
	}
	var list huntFactionMissions
	if raw := deps.Client.GetRawJSON("faction_missions"); len(raw) == 0 || json.Unmarshal(raw, &list) != nil {
		return
	}
	done := 0
	for _, m := range list.Missions {
		if m.Type != "delivery" || m.TemplateID == "" || len(m.Objectives) != 1 || m.Objectives[0].Type != "deliver_item" {
			continue
		}
		o := m.Objectives[0]
		for o.Quantity > 0 && holds()[o.ItemID] >= o.Quantity && done < huntFactionHandInsPerDock {
			activeID, _, ok := huntAcceptMission(ctx, deps, out, serverapi.MissionBoardEntry{MissionID: m.TemplateID, Title: m.Title})
			if !ok {
				return
			}
			if err := deps.Client.CompleteMission(ctx, activeID); err != nil {
				fmt.Fprintf(out, "hunt[%s]: faction mission %s (%s): complete failed: %v; held for next pass\n", who, m.TemplateID, m.Title, err) //nolint:errcheck
				return
			}
			done++
			fmt.Fprintf(out, "hunt[%s]: handed in %d %s for faction mission %q, %d cr\n", who, o.Quantity, o.ItemID, m.Title, m.RewardCredits) //nolint:errcheck
			_ = deps.sleep(ctx, game.SleepTick)
			if err := deps.Client.GetCargo(ctx); err != nil {
				return // hold unknown: do not hand in against a stale count
			}
		}
	}
}
