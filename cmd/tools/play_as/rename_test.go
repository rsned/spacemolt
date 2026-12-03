package main

import (
	"testing"
)

func TestRenamePayload(t *testing.T) {
	cases := []struct {
		parts   []string
		want    map[string]any
		wantErr bool
	}{
		{[]string{"rename", "player", "Billy", "Blackbeard"}, map[string]any{"target": "player", "name": "Billy Blackbeard"}, false},
		{[]string{"rename", "station", "Conjunction", "Junction"}, map[string]any{"target": "station", "name": "Conjunction Junction"}, false},
		{[]string{"rename", "ship"}, map[string]any{"target": "ship", "name": ""}, false}, // clears the ship name
		{[]string{"rename", "player"}, nil, true}, // a player needs a name
		{[]string{"rename", "station"}, nil, true},
		{[]string{"rename", "drone", "x"}, nil, true},
		{[]string{"rename"}, nil, true},
	}
	for _, c := range cases {
		got, err := renamePayload(c.parts)
		if (err != nil) != c.wantErr {
			t.Errorf("%v: err = %v, wantErr %v", c.parts, err, c.wantErr)
			continue
		}
		if c.wantErr {
			continue
		}
		if got["target"] != c.want["target"] || got["name"] != c.want["name"] {
			t.Errorf("%v: payload = %v, want %v", c.parts, got, c.want)
		}
	}
}
