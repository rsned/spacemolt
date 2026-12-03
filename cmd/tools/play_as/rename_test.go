package main

import (
	"reflect"
	"testing"
)

func TestRenameCommand(t *testing.T) {
	t.Parallel()
	tests := []struct {
		parts   []string
		command string
		payload map[string]any
		wantErr bool
	}{
		{[]string{"rename", "player", "Billy", "Blackbeard"}, "set_status", map[string]any{"username": "Billy Blackbeard"}, false},
		{[]string{"rename", "Player", "Billy"}, "set_status", map[string]any{"username": "Billy"}, false},
		{[]string{"rename", "station", "Conjunction", "Junction"}, "station", map[string]any{"action": "set_name", "name": "Conjunction Junction"}, false},
		{[]string{"rename", "ship", "Old", "Faithful"}, "name_ship", map[string]any{"name": "Old Faithful"}, false},
		{[]string{"rename", "ship"}, "name_ship", map[string]any{"name": ""}, false}, // clears the ship name
		{[]string{"rename", "player"}, "", nil, true},                                 // a player needs a name
		{[]string{"rename", "station"}, "", nil, true},
		{[]string{"rename", "drone", "x"}, "", nil, true},
		{[]string{"rename"}, "", nil, true},
	}
	for _, tt := range tests {
		command, payload, err := renameCommand(tt.parts)
		if (err != nil) != tt.wantErr {
			t.Errorf("renameCommand(%q) err = %v, wantErr %v", tt.parts, err, tt.wantErr)
			continue
		}
		if command != tt.command || !reflect.DeepEqual(payload, tt.payload) {
			t.Errorf("renameCommand(%q) = %q %v, want %q %v", tt.parts, command, payload, tt.command, tt.payload)
		}
	}
}
