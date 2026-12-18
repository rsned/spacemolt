package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/rsned/spacemolt/internal/protocol"
	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/game/serverapi"
)

// lootErrKind is the loop's reaction to a failed loot.
type lootErrKind int

const (
	lootSkip  lootErrKind = iota // this wreck is gone/invalid; move on
	lootRetry                    // an action is still pending; wait and retry
	lootStop                     // the hold is full; nothing further can land
)

// buildLootPlan turns a get_wrecks reply into the ordered loot_wreck calls,
// one per wreck: richest wreck first (jettison cannisters carry no salvage
// value and so sort last). Each call names no item, so the server moves the
// whole wreck -- all cargo and all modules that fit -- in one action. Wrecks
// with neither cargo nor modules contribute nothing; a wreck towed by ANOTHER
// player is skipped and counted (its loot is in the tower's custody).
// onlyWreck narrows the plan to that wreck alone and overrides the towed skip
// (an explicit id means the operator knows better).
func buildLootPlan(resp serverapi.GetWrecksResponse, onlyWreck, selfID string) (plan []string, skippedTowed int) {
	wrecks := slices.Clone(resp.Wrecks)
	slices.SortStableFunc(wrecks, func(a, b serverapi.Wreck) int {
		return b.SalvageValue - a.SalvageValue
	})
	for _, w := range wrecks {
		if onlyWreck != "" && w.ID != onlyWreck {
			continue
		}
		if !wreckHasLoot(w) {
			continue
		}
		if onlyWreck == "" && w.TowedByPlayerID != "" && w.TowedByPlayerID != selfID {
			skippedTowed++
			continue
		}
		plan = append(plan, w.ID)
	}
	return plan, skippedTowed
}

// wreckHasLoot reports whether a wreck holds any cargo stack or module.
func wreckHasLoot(w serverapi.Wreck) bool {
	if len(w.Modules) > 0 {
		return true
	}
	for _, c := range w.Cargo {
		if c.ItemID != "" && c.Quantity > 0 {
			return true
		}
	}
	return false
}

// classifyLootErr maps a loot_wreck failure onto the loop's reaction. The
// server's phrasings drift between versions, so this matches substrings of
// the two families that change behavior — a full hold ("cargo … full",
// "cargo space") and a still-queued action ("pending", "queued") — and skips
// everything else.
func classifyLootErr(err error) lootErrKind {
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "cargo") && (strings.Contains(msg, "full") || strings.Contains(msg, "space")) {
		return lootStop
	}
	if strings.Contains(msg, "pending") || strings.Contains(msg, "queued") {
		return lootRetry
	}
	return lootSkip
}

// lootAllOutcome reads a whole-wreck loot's result frame, which arrives as an
// action_result envelope {"command":"loot_wreck","result":{...}} or flat.
// matched is false when the frame is missing, unparseable, or not a
// whole-wreck reply (a stale single-item frame has no "looted" list).
func lootAllOutcome(raw []byte) (out serverapi.LootWreckAllResponse, matched bool) {
	if len(raw) == 0 {
		return out, false
	}
	body := unwrapActionResult(raw)
	var probe struct {
		Looted json.RawMessage `json:"looted"`
	}
	if err := json.Unmarshal(body, &probe); err != nil || len(probe.Looted) == 0 {
		return out, false
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return out, false
	}
	return out, true
}

// lootRetryLimit bounds how often one wreck is retried while a previous
// action drains; each retry waits SleepShort, so the worst case per wreck is
// about one tick.
const lootRetryLimit = 3

// runLootAll is the `loot_all [wreck-id]` REPL command: refresh get_wrecks,
// record any wildlife carcasses (before looting changes them), then loot each
// wreck WHOLE (cargo and modules, one loot_wreck per wreck), richest first,
// until done or the hold is full. Loot executes on the next server tick, so
// successive wrecks are paced a tick apart; a still-pending action is retried
// after a short wait.
func runLootAll(ctx context.Context, client game.GameClient, onlyWreck string) error {
	var sink protocol.Response
	cctx := game.WithResultSink(ctx, &sink)
	if err := client.GetWrecks(cctx); err != nil {
		return fmt.Errorf("get_wrecks: %w", err)
	}
	raw := chooseResponseJSON(sink, client, "get_wrecks")
	if len(raw) == 0 {
		return fmt.Errorf("get_wrecks returned no data")
	}
	var resp serverapi.GetWrecksResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return fmt.Errorf("parse get_wrecks: %w", err)
	}

	captureCarcasses(ctx, client, globalKB, globalAgentID, capturedCarcasses, os.Stdout)
	recordWreckSightings(ctx, client, globalKB, globalAgentID, os.Stdout)

	selfID := ""
	if st := client.GetState(); st != nil {
		selfID = st.Player.ID
	}
	plan, skippedTowed := buildLootPlan(resp, onlyWreck, selfID)
	if len(plan) == 0 {
		if skippedTowed > 0 {
			fmt.Printf("Nothing lootable: %d wreck(s) towed by another player.\n", skippedTowed)
		} else {
			fmt.Println("Nothing lootable here.")
		}
		return nil
	}
	fmt.Printf("Looting %d wreck(s) whole, cargo and modules (richest first; one loot per tick)...\n", len(plan))
	if skippedTowed > 0 {
		fmt.Printf("  (skipping %d wreck(s) towed by another player)\n", skippedTowed)
	}

	looted, failed := 0, 0
	for i, wreckID := range plan {
		short := wreckID
		if len(short) > 8 {
			short = short[:8]
		}
		var lootSink protocol.Response
		var err error
		for attempt := 0; ; attempt++ {
			lootSink = protocol.Response{}
			lctx := game.WithResultSink(ctx, &lootSink)
			err = client.LootWreck(lctx, wreckID, "", 0)
			if err == nil || classifyLootErr(err) != lootRetry || attempt >= lootRetryLimit {
				break
			}
			time.Sleep(game.SleepShort)
		}
		if err != nil {
			fmt.Printf("  ✗ wreck %s: %v\n", short, err)
			if classifyLootErr(err) == lootStop {
				fmt.Printf("Cargo hold full — stopping with %d wreck(s) unlooted. (sell/deposit, then loot_all again)\n", len(plan)-i)
				break
			}
			failed++
			continue
		}
		// The transfer lands on the next tick; its action_result carries what
		// actually moved. Prefer the correlated frame, else the raw cache.
		out, matched := lootAllOutcome(chooseResponseJSON(lootSink, client, "loot_wreck"))
		if !matched {
			time.Sleep(game.SleepTick)
			out, matched = lootAllOutcome(client.GetRawJSON("loot_wreck"))
		}
		if !matched {
			looted++
			fmt.Printf("  ✓ wreck %s (submitted; result frame not seen)\n", short)
			continue
		}
		looted++
		fmt.Println(formatLootAll(short, out))
		if out.WreckEmpty {
			markEmptiedWreckTaken(ctx, globalKB, resp, wreckID, os.Stdout)
			continue
		}
		// Something stayed behind: the hold is full (or a module could not
		// move). Report and stop rather than hammer the next wreck.
		fmt.Printf("Wreck %s not emptied — hold is full or items were skipped; stopping with %d wreck(s) unlooted.\n", short, len(plan)-i-1)
		break
	}
	fmt.Printf("Looted %d wreck(s), %d failed.\n", looted, failed)
	return nil
}

// formatLootAll renders one whole-wreck loot: the stacks and modules moved,
// XP gained, and any module left behind with its reason.
func formatLootAll(short string, out serverapi.LootWreckAllResponse) string {
	var b strings.Builder
	fmt.Fprintf(&b, "  ✓ wreck %s:", short)
	if len(out.Looted) == 0 && len(out.LootedModules) == 0 {
		b.WriteString(" nothing moved")
	}
	for _, it := range out.Looted {
		fmt.Fprintf(&b, " %s x%d", it.ItemID, it.Quantity)
	}
	for _, m := range out.LootedModules {
		fmt.Fprintf(&b, " [module %s]", m.TypeID)
	}
	skills := make([]string, 0, len(out.XPGained))
	for skill := range out.XPGained {
		skills = append(skills, skill)
	}
	slices.Sort(skills)
	for _, skill := range skills {
		fmt.Fprintf(&b, " (+%s %s xp)", formatFloat(out.XPGained[skill]), skill)
	}
	for _, m := range out.Skipped {
		fmt.Fprintf(&b, "\n      ⊘ left %s: %s", m.TypeID, m.Reason)
	}
	return b.String()
}
