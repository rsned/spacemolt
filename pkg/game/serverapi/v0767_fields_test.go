package serverapi

import (
	"encoding/json"
	"testing"
)

// Shapes from the v0.767.0 spec (server_docs/openapi.20261210.json).
func TestDecodeV0767Fields(t *testing.T) {
	var m MapSystem
	if err := json.Unmarshal([]byte(`{"system_id":"sol","battle_id":["b1","b2"]}`), &m); err != nil {
		t.Fatal(err)
	}
	if len(m.BattleIDs) != 2 || m.BattleIDs[0] != "b1" {
		t.Errorf("map battle_id: got %v", m.BattleIDs)
	}

	var p GetPOIResponse
	raw := `{"poi":{"id":"x"},"active_battle":{"battle_id":"b1","poi_id":"x"},
		"mines":[{"mine_type":"proximity_mine","tier":2,"count":3,"yours":1}],
		"location_effects":[{"category":"Cooking","extra_output_pct":2,"labor_pct":-5,"speed_pct":50}]}`
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	if p.ActiveBattle == nil || p.ActiveBattle.POIID != "x" {
		t.Errorf("poi active_battle: got %+v", p.ActiveBattle)
	}
	if len(p.Mines) != 1 || p.Mines[0].Count != 3 || p.Mines[0].Yours != 1 {
		t.Errorf("mines: got %+v", p.Mines)
	}
	if len(p.LocationEffects) != 1 || p.LocationEffects[0].SpeedPct != 50 || p.LocationEffects[0].LaborPct != -5 {
		t.Errorf("location_effects: got %+v", p.LocationEffects)
	}

	var b GetBaseResponse
	raw = `{"specialization":{"facility_id":"f1","facility_name":"Foundry","role":"foundry","tier":2},
		"category_modifiers":[{"category":"Smelting","extra_output_pct":4,"labor_pct":-10,"sources":["role","star"]}],
		"role_effects":{"armor_bonus":50}}`
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		t.Fatal(err)
	}
	if b.Specialization == nil || b.Specialization.Role != "foundry" || b.Specialization.Tier != 2 {
		t.Errorf("specialization: got %+v", b.Specialization)
	}
	if len(b.CategoryModifiers) != 1 || len(b.CategoryModifiers[0].Sources) != 2 {
		t.Errorf("category_modifiers: got %+v", b.CategoryModifiers)
	}
	if b.RoleEffects == nil || b.RoleEffects.ArmorBonus != 50 {
		t.Errorf("role_effects: got %+v", b.RoleEffects)
	}

	var l BattleLogEntry
	raw = `{"battle_id":"b1","artillery":[{"station_id":"s","station_name":"S","battery":"B","target_id":"t","damage_type":"kinetic","damage":40,"hit":true}],
		"mines":[{"mine_type":"m","target_id":"t","damage_type":"explosive","damage":12,"destroyed":true}],
		"battle_ended":{"poi_id":"x","outcome":"win"}}`
	if err := json.Unmarshal([]byte(raw), &l); err != nil {
		t.Fatal(err)
	}
	if len(l.Artillery) != 1 || !l.Artillery[0].Hit || len(l.Mines) != 1 || !l.Mines[0].Destroyed {
		t.Errorf("artillery/mines: got %+v / %+v", l.Artillery, l.Mines)
	}
	if l.BattleEnded == nil || l.BattleEnded.POIID != "x" {
		t.Errorf("battle_ended poi_id: got %+v", l.BattleEnded)
	}
}
