package game

import (
	"testing"
)

func TestRecordMines_SightingThenClear(t *testing.T) {
	c := &Client{state: &State{CurrentSystem: "ascella"}}
	poi := POI{ID: "ascella_star", Name: "Ascella Star"}
	payload := map[string]any{"mines": []any{
		map[string]any{"mine_type": "proximity_mine", "tier": 2, "count": 3, "yours": 1},
		map[string]any{"mine_type": "void_mines", "tier": 1, "count": 1},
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
	payload := map[string]any{"mines": []any{map[string]any{"mine_type": "m", "tier": 1, "count": 2, "yours": 2}}}
	if got := c.recordMinesLocked(POI{ID: "p"}, payload); got != "" || len(c.state.MinesSeen) != 0 {
		t.Fatalf("own mines: alert=%q seen=%v", got, c.state.MinesSeen)
	}
}
