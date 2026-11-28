package main

import (
	"fmt"
	"strings"
)

// fleetPlayerActions take a player: as --player_id or as one plain argument.
var fleetPlayerActions = map[string]bool{"invite": true, "kick": true, "board": true}

// parseFleetArgs reads "fleet <action> [player | --player_id <id>]". A plain
// word after the action used to be dropped silently, so `fleet invite Name`
// sent an invite with no player; now it is the player for invite/kick/board
// and an error everywhere else.
func parseFleetArgs(parts []string) (action, playerID string, err error) {
	if len(parts) < 2 {
		return "", "", fmt.Errorf("usage: fleet <action> [player | --player_id <id>]")
	}
	action = parts[1]
	if action == "travel" {
		return "", "", fmt.Errorf("fleet has no travel action: the leader's plain `travel <poi>` moves the whole fleet")
	}
	flags, err := parseFlagArgs(parts[2:], "player_id")
	if err != nil {
		return "", "", err
	}
	if v, ok := flags["player_id"]; ok {
		playerID, _ = flagString(v)
	}
	var positional []string
	for i := 2; i < len(parts); i++ {
		if strings.HasPrefix(parts[i], "--") {
			if !strings.Contains(parts[i], "=") {
				i++ // skip the flag's value
			}
			continue
		}
		positional = append(positional, parts[i])
	}
	switch {
	case len(positional) == 0:
		return action, playerID, nil
	case !fleetPlayerActions[action]:
		return "", "", fmt.Errorf("fleet %s takes no argument (got %q)", action, strings.Join(positional, " "))
	case len(positional) > 1:
		return "", "", fmt.Errorf("fleet %s takes one player; quote a name with spaces", action)
	case playerID != "" && playerID != positional[0]:
		return "", "", fmt.Errorf("fleet %s: player given twice (%q and --player_id %q)", action, positional[0], playerID)
	}
	return action, positional[0], nil
}
