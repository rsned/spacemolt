package game

import (
	"testing"

	"github.com/rsned/spacemolt/internal/protocol"
)

// v0.767.0: fleeing a battle lands the ship at another POI in the system, and
// the server says so with a location_update push. The state must follow, or
// the next pass travels from the POI the ship left.
func TestHandleResponse_LocationUpdateMovesShip(t *testing.T) {
	c := newHandleResponseTestClient("sol")
	c.state.CurrentSystem = "sol"
	c.state.System.ID = "sol"
	c.state.CurrentPOI = "sol_belt"
	c.state.Doc = true

	c.handleResponse(protocol.Response{Type: protocol.TypeLocationUpdate, Payload: payloadMarshal(t, map[string]any{
		"message": "You fled the battle.", "poi_id": "sol_ice_field", "poi_name": "Sol Ice Field", "system_id": "sol",
	})})

	st := c.GetState()
	if st.CurrentPOI != "sol_ice_field" || st.System.ShipPOI != "sol_ice_field" {
		t.Errorf("poi = %q / ship_poi %q, want sol_ice_field", st.CurrentPOI, st.System.ShipPOI)
	}
	if st.CurrentSystem != "sol" || st.Doc {
		t.Errorf("system %q docked %v, want sol undocked", st.CurrentSystem, st.Doc)
	}
}

// A payload with no poi_id changes nothing.
func TestHandleResponse_LocationUpdateWithoutPOIKeepsState(t *testing.T) {
	c := newHandleResponseTestClient("sol")
	c.state.CurrentPOI = "sol_belt"
	c.handleResponse(protocol.Response{Type: protocol.TypeLocationUpdate, Payload: payloadMarshal(t, map[string]any{"message": "?"})})
	if got := c.GetState().CurrentPOI; got != "sol_belt" {
		t.Errorf("poi = %q, want sol_belt", got)
	}
}
