// Package fleetid indexes our own pilots by player_id so the persona layer can
// tell whether a chat sender is one of ours. Usernames are not reliable (they
// were renamed in bulk), so lookups key on player_id. Only username and
// player_id are ever read from credentials.json; secrets are never decoded.
package fleetid

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Identity maps player_id <-> agent id for the own fleet.
type Identity struct {
	byPlayer map[string]string // player_id -> agent id
	byAgent  map[string]string // agent id -> player_id
	names    map[string]string // agent id -> username
}

// creds decodes only the non-secret fields of credentials.json.
type creds struct {
	Username string `json:"username"`
	PlayerID string `json:"player_id"`
}

// Load reads <agentsDir>/*/credentials.json. Directories whose file is
// missing, empty, unparseable, or lacks player_id are skipped.
func Load(agentsDir string) (*Identity, error) {
	entries, err := os.ReadDir(agentsDir)
	if err != nil {
		return nil, fmt.Errorf("fleetid: read agents dir: %w", err)
	}
	id := &Identity{
		byPlayer: map[string]string{},
		byAgent:  map[string]string{},
		names:    map[string]string{},
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(agentsDir, e.Name(), "credentials.json"))
		if err != nil {
			continue
		}
		var c creds
		if json.Unmarshal(raw, &c) != nil || c.PlayerID == "" {
			continue
		}
		id.byPlayer[c.PlayerID] = e.Name()
		id.byAgent[e.Name()] = c.PlayerID
		id.names[e.Name()] = c.Username
	}
	return id, nil
}

// IsOwn reports whether playerID belongs to one of our agents.
func (i *Identity) IsOwn(playerID string) bool {
	_, ok := i.byPlayer[playerID]
	return ok
}

// AgentFor returns the agent id owning playerID.
func (i *Identity) AgentFor(playerID string) (string, bool) {
	a, ok := i.byPlayer[playerID]
	return a, ok
}

// PlayerFor returns the player_id of agentID.
func (i *Identity) PlayerFor(agentID string) (string, bool) {
	p, ok := i.byAgent[agentID]
	return p, ok
}

// NameFor returns the username recorded for agentID, or "" if unknown.
func (i *Identity) NameFor(agentID string) string {
	return i.names[agentID]
}
