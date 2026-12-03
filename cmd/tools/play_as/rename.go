package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/rsned/spacemolt/pkg/game"
)

const renameUsage = "usage: rename <player|ship|station> <name...>  (rename ship with no name clears it)"

// renameCommand turns the play_as shorthand `rename <target> <name...>` into
// the server command that does it since v0.743.0 removed `rename`:
// player -> set_status username (once every 7 days), ship -> name_ship,
// station -> station set_name. A ship's name may be empty, which clears it;
// a player or station always needs a name.
func renameCommand(parts []string) (command string, payload map[string]any, err error) {
	if len(parts) < 2 {
		return "", nil, fmt.Errorf("%s", renameUsage)
	}
	target := strings.ToLower(parts[1])
	name := strings.Join(parts[2:], " ")
	switch target {
	case "player", "ship", "station":
	default:
		return "", nil, fmt.Errorf("unknown rename target %q; %s", parts[1], renameUsage)
	}
	if name == "" && target != "ship" {
		return "", nil, fmt.Errorf("rename %s needs a name; %s", target, renameUsage)
	}
	switch target {
	case "player":
		return "set_status", map[string]any{"username": name}, nil
	case "ship":
		return "name_ship", map[string]any{"name": name}, nil
	default:
		return "station", map[string]any{"action": "set_name", "name": name}, nil
	}
}

// syncRenamedUsername reads the pilot's name back from the server after a
// pilot rename and records it in this agent's credentials.json. The server's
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
