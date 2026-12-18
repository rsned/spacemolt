package mbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// customsSenderPrefix marks the empire customs NPCs whose scan/audit chatter
// filled ~70% of every mailbox (147k rows across 268 agents, 12-18).
const customsSenderPrefix = "[CUSTOMS]"

// SetOwnSenders registers our own fleet's in-game usernames. Their
// system/local broadcasts (marketbot ads, mostly) are not stored; their
// private and faction mail is. Pass nil to disable.
func (ing *Ingester) SetOwnSenders(names []string) {
	set := make(map[string]struct{}, len(names))
	for _, n := range names {
		if n != "" {
			set[n] = struct{}{}
		}
	}
	ing.ownMu.Lock()
	ing.own = set
	ing.ownMu.Unlock()
}

// isNoise reports whether a message is never worth storing: customs NPCs and
// our own fleet, on the public system/local channels only.
func (ing *Ingester) isNoise(channel, sender string) bool {
	if channel != "system" && channel != "local" {
		return false
	}
	if strings.HasPrefix(sender, customsSenderPrefix) {
		return true
	}
	ing.ownMu.RLock()
	_, own := ing.own[sender]
	ing.ownMu.RUnlock()
	return own
}

// FleetUsernames returns the in-game username from every
// <agentsDir>/*/credentials.json; unreadable files are skipped.
func FleetUsernames(agentsDir string) []string {
	files, _ := filepath.Glob(filepath.Join(agentsDir, "*", "credentials.json"))
	var out []string
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var c struct {
			Username string `json:"username"`
		}
		if json.Unmarshal(b, &c) == nil && c.Username != "" {
			out = append(out, c.Username)
		}
	}
	return out
}
