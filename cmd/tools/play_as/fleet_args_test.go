package main

import "testing"

func TestParseFleetArgs(t *testing.T) {
	tests := []struct {
		name       string
		parts      []string
		wantAction string
		wantPlayer string
		wantErr    bool
	}{
		{"status", []string{"fleet", "status"}, "status", "", false},
		{"invite positional name", []string{"fleet", "invite", "Defender 'Duel' Dawson"}, "invite", "Defender 'Duel' Dawson", false},
		{"invite flag", []string{"fleet", "invite", "--player_id", "p1"}, "invite", "p1", false},
		{"kick positional", []string{"fleet", "kick", "p2"}, "kick", "p2", false},
		{"board positional", []string{"fleet", "board", "p3"}, "board", "p3", false},
		{"both forms disagree", []string{"fleet", "invite", "p1", "--player_id", "p2"}, "", "", true},
		{"stray word on status", []string{"fleet", "status", "extra"}, "", "", true},
		{"travel is not a fleet action", []string{"fleet", "travel", "tinsel_shell"}, "", "", true},
		{"no action", []string{"fleet"}, "", "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			action, player, err := parseFleetArgs(tc.parts)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if err == nil && (action != tc.wantAction || player != tc.wantPlayer) {
				t.Fatalf("got (%q, %q), want (%q, %q)", action, player, tc.wantAction, tc.wantPlayer)
			}
		})
	}
}
