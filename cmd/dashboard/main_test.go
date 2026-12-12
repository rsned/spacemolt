package main

import "testing"

func TestDefaults_MarketCraftDisabled(t *testing.T) {
	cfg := dashboardDefaults()
	for id, ent := range cfg.Modules {
		want := id != "market" && id != "craft"
		if ent.Enabled != want {
			t.Errorf("module %s enabled = %v, want %v", id, ent.Enabled, want)
		}
	}
	for _, id := range []string{"lines", "stations", "overmind", "market", "craft"} {
		if _, ok := cfg.Modules[id]; !ok {
			t.Errorf("module %s missing from defaults", id)
		}
	}
}
