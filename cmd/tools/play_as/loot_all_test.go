package main

import (
	"errors"
	"slices"
	"testing"

	"github.com/rsned/spacemolt/pkg/game/serverapi"
)

func wreck(id, typ string, salvage int, towedBy string, cargo ...serverapi.CargoItem) serverapi.Wreck {
	return serverapi.Wreck{ID: id, Type: typ, SalvageValue: salvage, TowedByPlayerID: towedBy, Cargo: cargo}
}

// buildLootPlan turns a get_wrecks reply into one whole-wreck loot per wreck:
// richest first, skipping wrecks with neither cargo nor modules and wrecks
// towed by someone else (their loot is in the tower's custody). A wreck that
// holds only modules IS in the plan: whole-wreck loot takes modules too.
func TestBuildLootPlan(t *testing.T) {
	modsOnly := wreck("modsonly", "ship", 400, "")
	modsOnly.Modules = []serverapi.LootedModule{{ID: "m1", TypeID: "heavy_torpedo"}}
	resp := serverapi.GetWrecksResponse{Wrecks: []serverapi.Wreck{
		wreck("poor", "ship", 100, "", serverapi.CargoItem{ItemID: "scrap", Quantity: 2}),
		wreck("rich", "ship", 900, "",
			serverapi.CargoItem{ItemID: "gold_ore", Quantity: 10},
			serverapi.CargoItem{ItemID: "titanium_ore", Quantity: 4}),
		wreck("empty", "ship", 500, ""),
		modsOnly,
		wreck("towed", "ship", 700, "someone_else", serverapi.CargoItem{ItemID: "gem", Quantity: 1}),
		wreck("mine", "ship", 300, "me", serverapi.CargoItem{ItemID: "ice", Quantity: 5}),
		wreck("can", "jettison", 0, "", serverapi.CargoItem{ItemID: "fuel_cell", Quantity: 3}),
	}}
	plan, skipped := buildLootPlan(resp, "", "me")
	want := []string{"rich", "modsonly", "mine", "poor", "can"}
	if !slices.Equal(plan, want) {
		t.Errorf("plan = %v, want %v", plan, want)
	}
	if skipped != 1 { // only the foreign-towed wreck counts as skipped
		t.Errorf("skipped = %d, want 1", skipped)
	}
}

// A wreck-id argument narrows the plan to that wreck alone — even a
// foreign-towed one (explicit id = the operator knows better).
func TestBuildLootPlanSingleWreck(t *testing.T) {
	resp := serverapi.GetWrecksResponse{Wrecks: []serverapi.Wreck{
		wreck("a", "ship", 900, "", serverapi.CargoItem{ItemID: "gold_ore", Quantity: 10}),
		wreck("b", "ship", 100, "someone_else", serverapi.CargoItem{ItemID: "gem", Quantity: 1}),
	}}
	plan, skipped := buildLootPlan(resp, "b", "me")
	if !slices.Equal(plan, []string{"b"}) {
		t.Errorf("plan = %v", plan)
	}
	if skipped != 0 {
		t.Errorf("skipped = %d, want 0", skipped)
	}
}

// classifyLootErr decides the loop's reaction to a failed loot: a full hold
// ends the whole run, a still-pending action asks for a retry, anything else
// skips just that stack.
func TestClassifyLootErr(t *testing.T) {
	cases := []struct {
		err  error
		want lootErrKind
	}{
		{errors.New("Cargo hold is full"), lootStop},
		{errors.New("Not enough cargo space for that"), lootStop},
		{errors.New("You already have an action pending"), lootRetry},
		{errors.New("Action 'loot_wreck' already queued this tick"), lootRetry},
		{errors.New("Wreck not found"), lootSkip},
		{errors.New("Item not present in wreck"), lootSkip},
	}
	for _, c := range cases {
		if got := classifyLootErr(c.err); got != c.want {
			t.Errorf("classifyLootErr(%q) = %v, want %v", c.err, got, c.want)
		}
	}
}

// lootOutcome reads the request's true result from the action_result frame
// that lands a tick after the pending-ok (live craftsman-1 capture,
// 2026-08-30 19:04): {"command":"loot_wreck","result":{"action":"loot_wreck",
// "item_id":"iron_ore","quantity":11,"wreck_empty":false,...},"tick":...}.
// matched is false when the cached frame is for a different stack (stale) or
// unparseable — the loop then reports the submit-level ok only.
func TestLootAllOutcome(t *testing.T) {
	raw := []byte(`{"command":"loot_wreck","result":{"action":"loot_wreck","looted":[{"item_id":"scrap_rounds","quantity":40}],"looted_modules":[{"id":"m1","type_id":"heavy_torpedo","name":"Heavy Torpedo","type":"weapon"}],"skipped":[{"id":"m2","type_id":"assault_barracks","name":"Assault Barracks","type":"utility","reason":"no_space"}],"wreck_empty":false,"message":"ok","xp_gained":{"salvaging":12}},"tick":1755886}`)
	out, matched := lootAllOutcome(raw)
	if !matched || len(out.Looted) != 1 || out.Looted[0].Quantity != 40 || len(out.LootedModules) != 1 ||
		len(out.Skipped) != 1 || out.Skipped[0].Reason != "no_space" || out.WreckEmpty || out.XPGained["salvaging"] != 12 {
		t.Errorf("outcome = %+v matched %v", out, matched)
	}

	// The frame also arrives flat (no envelope) on some paths.
	flat := []byte(`{"action":"loot_wreck","looted":[],"wreck_empty":true,"message":"ok"}`)
	if out, matched = lootAllOutcome(flat); !matched || !out.WreckEmpty {
		t.Errorf("flat outcome = %+v matched %v", out, matched)
	}

	// A stale single-item frame has no looted list and must not match.
	single := []byte(`{"action":"loot_wreck","item_id":"gold_ore","quantity":3,"wreck_empty":true}`)
	if _, matched = lootAllOutcome(single); matched {
		t.Error("single-item frame matched")
	}
	if _, matched = lootAllOutcome(nil); matched {
		t.Error("empty cache matched")
	}
	if _, matched = lootAllOutcome([]byte("junk")); matched {
		t.Error("garbage matched")
	}
}
