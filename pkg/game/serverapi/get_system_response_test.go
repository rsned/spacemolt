package serverapi

import (
	"encoding/json"
	"testing"
)

func TestDecodeGetSystemActiveBattle(t *testing.T) {
	raw := `{
		"action": "get_system",
		"security_status": "high",
		"system": {"id": "sol", "name": "Sol"},
		"active_battle": [{
			"battle_id": "batt_123",
			"poi_id": "sol_belt",
			"sides": [
				{"side_id": 0, "player_count": 2, "faction_id": "fac_a"},
				{"side_id": 1, "player_count": 1}
			],
			"participants": [
				{"player_id": "p1", "username": "Alice", "side_id": 0, "faction_id": "fac_a", "ship_class": "frigate", "is_npc": false},
				{"player_id": "npc1", "username": "Raider", "side_id": 1, "is_npc": true}
			]
		}, {
			"battle_id": "batt_456",
			"poi_id": "sol_central",
			"sides": [],
			"participants": []
		}]
	}`
	var r GetSystemResponse
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		t.Fatal(err)
	}
	// v0.767.0: one battle per POI, so active_battle is a list.
	if len(r.ActiveBattles) != 2 {
		t.Fatalf("expected 2 active battles, got %d", len(r.ActiveBattles))
	}
	if r.ActiveBattles[1].BattleID != "batt_456" || r.ActiveBattles[1].POIID != "sol_central" {
		t.Errorf("battle[1]: got %+v", r.ActiveBattles[1])
	}
	ab := r.ActiveBattles[0]
	if ab.BattleID != "batt_123" || ab.POIID != "sol_belt" {
		t.Errorf("battle[0] id/poi: got %q/%q", ab.BattleID, ab.POIID)
	}
	if len(ab.Sides) != 2 || ab.Sides[0].SideID != 0 || ab.Sides[0].PlayerCount != 2 || ab.Sides[0].FactionID != "fac_a" {
		t.Errorf("sides: got %+v", ab.Sides)
	}
	if ab.Sides[1].SideID != 1 || ab.Sides[1].FactionID != "" {
		t.Errorf("side[1] (no faction): got %+v", ab.Sides[1])
	}
	if len(ab.Participants) != 2 {
		t.Fatalf("participants: got %d", len(ab.Participants))
	}
	if p := ab.Participants[0]; p.PlayerID != "p1" || p.Username != "Alice" || p.SideID != 0 || p.ShipClass != "frigate" || p.IsNPC {
		t.Errorf("participant[0]: got %+v", p)
	}
	if p := ab.Participants[1]; p.SideID != 1 || !p.IsNPC {
		t.Errorf("participant[1] (npc): got %+v", p)
	}
}

func TestDecodeGetSystemNoActiveBattle(t *testing.T) {
	raw := `{"action":"get_system","security_status":"low","system":{"id":"sol","name":"Sol"}}`
	var r GetSystemResponse
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.ActiveBattles) != 0 {
		t.Errorf("expected no ActiveBattles when absent, got %+v", r.ActiveBattles)
	}
}
