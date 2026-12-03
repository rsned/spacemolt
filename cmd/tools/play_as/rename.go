package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/rsned/spacemolt/pkg/game"
)

const renameUsage = "usage: rename <player|ship|station> <name...>  (rename ship with no name clears it)"

// renamePayload builds the rename (v0.742.0) payload from a play_as command
// line: rename <target> <name...>. A ship's name may be empty, which clears
// it; a player or station always needs a name.
func renamePayload(parts []string) (map[string]any, error) {
	if len(parts) < 2 {
		return nil, fmt.Errorf("%s", renameUsage)
	}
	target := strings.ToLower(parts[1])
	switch target {
	case "player", "ship", "station":
	default:
		return nil, fmt.Errorf("unknown rename target %q; %s", parts[1], renameUsage)
	}
	name := strings.Join(parts[2:], " ")
	if name == "" && target != "ship" {
		return nil, fmt.Errorf("rename %s needs a name; %s", target, renameUsage)
	}
	return map[string]any{"target": target, "name": name}, nil
}

// syncRenamedUsername reads the pilot's name back from the server after a
// player rename and records it in this agent's credentials.json. The server's
// answer is used rather than the requested name because a refused rename
// (rename_cooldown) leaves the old name in place.
func syncRenamedUsername(ctx context.Context, client game.GameClient) error {
	if err := client.GetStatus(ctx); err != nil {
		return fmt.Errorf("rename: read back status: %w", err)
	}
	state := client.GetState()
	if state == nil || state.Player.Username == "" {
		return fmt.Errorf("rename: status carried no username; update credentials.json by hand")
	}
	name := state.Player.Username
	changed, err := game.UpdateCredentialsUsername(filepath.Join("data", "agents", globalAgentID), name)
	if err != nil {
		return fmt.Errorf("rename: update credentials.json: %w", err)
	}
	if changed {
		fmt.Printf("credentials.json username -> %q (gifts and handoffs now address the new name)\n", name)
	} else {
		fmt.Printf("credentials.json already has %q\n", name)
	}
	return nil
}
