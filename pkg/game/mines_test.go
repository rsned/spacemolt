package game

import (
	"testing"
)

func TestRecordMines_SightingThenClear(t *testing.T) {
	c := &Client{state: &State{CurrentSystem: "ascella"}}
	poi := POI{ID: "ascella_star", Name: "Ascella Star"}
	payload := map[string]any{"mines": []any{
		map[string]any{"mine_type": "proximity_mine", "count": 3, "yours": 1},
		map[string]any{"mine_type": "void_mines", "count": 1},
	}}
	alert := c.recordMinesLocked(poi, payload)
	s, ok := c.state.MinesSeen["ascella_star"]
	if !ok || s.Hostile != 3 || c.state.MinesCheckedPOI != "ascella_star" {
		t.Fatalf("sighting = %+v ok=%v checked=%q", s, ok, c.state.MinesCheckedPOI)
	}
	if alert == "" {
		t.Fatal("want an alert line")
	}
	if got := c.recordMinesLocked(poi, map[string]any{}); got != "" {
		t.Fatalf("clear read alerted: %q", got)
	}
	if _, ok := c.state.MinesSeen["ascella_star"]; ok {
		t.Fatal("read with no mines should clear the sighting")
	}
}

func TestRecordMines_OnlyOursIsQuiet(t *testing.T) {
	c := &Client{state: &State{}}
	payload := map[string]any{"mines": []any{map[string]any{"mine_type": "m", "count": 2, "yours": 2}}}
	if got := c.recordMinesLocked(POI{ID: "p"}, payload); got != "" || len(c.state.MinesSeen) != 0 {
		t.Fatalf("own mines: alert=%q seen=%v", got, c.state.MinesSeen)
	}
}

// Travel and jump arrivals list the mines the ship sees (v0.774.0); a list
// records a sighting and marks the POI checked, an arrival without one clears.
func TestArrivalMines(t *testing.T) {
	c := NewClient("wss://test.example.com", "testuser", "testtoken", nil)
	c.state.CurrentSystem = "ascella"
	c.state.System.POIs = []POI{{ID: "ascella_belt", Name: "Ascella Belt"}}
	c.parseTravelAction(map[string]any{"action": "arrived", "poi_id": "ascella_belt",
		"mines": []any{map[string]any{"mine_type": "proximity_mines", "count": 2}}})
	s, ok := c.state.MinesSeen["ascella_belt"]
	if !ok || s.Hostile != 2 || s.POIName != "Ascella Belt" || c.state.MinesCheckedPOI != "ascella_belt" {
		t.Fatalf("after mined arrival: %+v ok=%v checked=%q", s, ok, c.state.MinesCheckedPOI)
	}
	c.parseActionResult(map[string]any{"command": "travel", "result": map[string]any{"action": "arrived", "poi_id": "ascella_belt"}})
	if _, ok := c.state.MinesSeen["ascella_belt"]; ok {
		t.Fatal("arrival with no mines listed should clear the sighting")
	}
}
