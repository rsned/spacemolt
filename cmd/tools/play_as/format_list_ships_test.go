package main

import (
	"strings"
	"testing"
)

func TestFormatListShipsShowsCustomName(t *testing.T) {
	raw := []byte(`{"active_ship_id":"s1","active_ship_class":"Hauler","count":2,"ships":[
		{"ship_id":"s1","class_id":"hauler","class_name":"Hauler","custom_name":"both deez nutz","is_active":true,"location":"Sol","hull":"80/80","fuel":"10/10","modules":2},
		{"ship_id":"s2","class_id":"miner","class_name":"Miner","is_active":false,"location":"Sol","hull":"50/50","fuel":"5/5","modules":1}]}`)
	out := formatListShips(raw)
	if !strings.Contains(out, `Hauler "both deez nutz"`) {
		t.Errorf("custom name missing from output:\n%s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "s2") && strings.Contains(line, `"`) {
			t.Errorf("unnamed ship shows a name: %q", line)
		}
	}
}
