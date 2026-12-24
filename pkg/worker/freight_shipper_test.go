package worker

import (
	"encoding/json"
	"testing"

	"github.com/rsned/spacemolt/pkg/game/serverapi"
)

// The board listing carries the shipper as {kind, id, name}; v0.831's Santa
// presents are posted by "Santa's Logistics Network", so the freight log needs
// the name to show which contracts are theirs.
func TestFreightShipperLabel(t *testing.T) {
	var c serverapi.ShipmentContract
	raw := `{"id":"c1","shipper":{"kind":"npc","id":"santa_logistics","name":"Santa's Logistics Network"}}`
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got, want := freightShipperLabel(&c), "Santa's Logistics Network"; got != want {
		t.Errorf("named shipper = %q, want %q", got, want)
	}

	c.Shipper.Name = ""
	if got, want := freightShipperLabel(&c), "npc:santa_logistics"; got != want {
		t.Errorf("unnamed shipper = %q, want %q", got, want)
	}

	c.Shipper = nil
	if got, want := freightShipperLabel(&c), "unknown"; got != want {
		t.Errorf("missing shipper = %q, want %q", got, want)
	}
}
