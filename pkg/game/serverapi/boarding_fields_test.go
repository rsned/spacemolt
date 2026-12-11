package serverapi

import (
	"encoding/json"
	"testing"
)

// Live get_ship 2026-12-11 on a Warmaul fitted with an assault_boarding_lock:
// boarding_capability is a boolean. As an int field the whole reply failed to
// parse ("cannot unmarshal bool into ... boarding_capability of type int").
func TestModule_BoardingFlagsAreBooleans(t *testing.T) {
	var m ShipModule
	raw := `{"id":"m1","type_id":"assault_boarding_lock","boarding_capability":true,"boarding_contact_defense":false,"latch_strength":18}`
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !m.BoardingCapability || m.BoardingContactDefense || m.LatchStrength != 18 {
		t.Errorf("got capability=%v contact=%v latch=%d", m.BoardingCapability, m.BoardingContactDefense, m.LatchStrength)
	}
}

// Board-stance reply, observed live 2026-12-11.
func TestStanceResponse_BoardEchoes(t *testing.T) {
	var r StanceResponse
	raw := `{"action":"stance","marines_requested":6,"message":"Boarding stance request queued.","stance":"board","target_id":"573b"}`
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		t.Fatal(err)
	}
	if r.MarinesRequested != 6 || r.TargetID != "573b" || r.Stance != "board" {
		t.Errorf("got %+v", r)
	}
}
