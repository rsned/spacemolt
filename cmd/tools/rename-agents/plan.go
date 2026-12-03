package main

import (
	"bufio"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Row is one line of the rename file: server_id │ old_username │ new_username.
type Row struct {
	PlayerID string
	OldName  string // as listed; the file truncates long names to 24 runes
	NewName  string
}

// ParseRenameFile reads the │-separated rename table. The header line (whose
// first column is "server_id") and blank lines are skipped; any other line
// must have three columns and a hex server id.
func ParseRenameFile(r io.Reader) ([]Row, error) {
	var rows []Row
	sc := bufio.NewScanner(r)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		cols := strings.Split(line, "│")
		if len(cols) != 3 {
			return nil, fmt.Errorf("line %d: want 3 │-separated columns, got %d", n, len(cols))
		}
		id := strings.TrimSpace(cols[0])
		if id == "server_id" {
			continue
		}
		if _, err := hex.DecodeString(id); err != nil || id == "" {
			return nil, fmt.Errorf("line %d: server id %q is not hex", n, id)
		}
		rows = append(rows, Row{
			PlayerID: id,
			OldName:  strings.TrimSpace(cols[1]),
			NewName:  strings.TrimSpace(cols[2]),
		})
	}
	return rows, sc.Err()
}

// Agent is one agent directory with a Clerk player id.
type Agent struct {
	ID       string // directory name under data/agents
	Username string // credentials.json username
}

// LoadAgents maps player_id -> agent from every agent's credentials.json.
// Empty, unparseable, or player_id-less files are skipped.
func LoadAgents(agentsDir string) (map[string]Agent, error) {
	entries, err := os.ReadDir(agentsDir)
	if err != nil {
		return nil, err
	}
	out := make(map[string]Agent)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(agentsDir, e.Name(), "credentials.json"))
		if err != nil {
			continue
		}
		var c struct {
			Username string `json:"username"`
			PlayerID string `json:"player_id"`
		}
		if json.Unmarshal(raw, &c) != nil || c.PlayerID == "" {
			continue
		}
		out[c.PlayerID] = Agent{ID: e.Name(), Username: c.Username}
	}
	return out, nil
}

// Status is what the tool will do (or did) with one row.
type Status string

const (
	StatusRename      Status = "rename"
	StatusDone        Status = "done"         // the agent already has the new name
	StatusNoAgent     Status = "no-agent"     // the server id is none of our agents
	StatusExcluded    Status = "excluded"     // --exclude (craftsman-1 by default)
	StatusBusy        Status = "busy"         // a worker or a play_as session holds it
	StatusOldMismatch Status = "old-mismatch" // stored name does not start with the listed old name
	StatusDuplicate   Status = "duplicate"    // an earlier row already claims this new name
	StatusRenamed     Status = "renamed"      // run result: success
	StatusFailed      Status = "failed"       // run result: server refused or error
)

// Step is one planned (and later executed) rename.
type Step struct {
	Row     Row
	AgentID string
	Current string
	Status  Status
	Note    string
}

// Plan classifies each row. busy returns a reason when the agent must not be
// logged into right now, or "" when it is free. Only StatusRename steps are
// executed.
func Plan(rows []Row, agents map[string]Agent, excluded map[string]bool, busy func(agentID string) string) []Step {
	claimed := make(map[string]bool) // lower-cased new names, server names are case-insensitive
	steps := make([]Step, 0, len(rows))
	for _, r := range rows {
		s := Step{Row: r}
		a, ok := agents[r.PlayerID]
		switch {
		case !ok:
			s.Status = StatusNoAgent
		case a.Username == r.NewName:
			s.AgentID, s.Current, s.Status = a.ID, a.Username, StatusDone
		default:
			s.AgentID, s.Current = a.ID, a.Username
			key := strings.ToLower(r.NewName)
			switch {
			case excluded[a.ID]:
				s.Status = StatusExcluded
			case r.NewName == "":
				s.Status, s.Note = StatusFailed, "empty new name"
			case claimed[key]:
				s.Status = StatusDuplicate
			case !strings.HasPrefix(a.Username, r.OldName) && !sweptID(a.Username):
				s.Status = StatusOldMismatch
				s.Note = fmt.Sprintf("listed old name %q", r.OldName)
			default:
				if why := busy(a.ID); why != "" {
					s.Status, s.Note = StatusBusy, why
				} else {
					s.Status = StatusRename
				}
			}
			if s.Status != StatusDuplicate {
				claimed[key] = true
			}
		}
		steps = append(steps, s)
	}
	return steps
}

// sweptID reports whether name is the 24-hex id the v0.741 name sweep gives a
// pilot whose name it rejected. Such a pilot no longer carries its listed old
// name, and is exactly the kind this tool exists to rename.
func sweptID(name string) bool {
	if len(name) != 24 {
		return false
	}
	_, err := hex.DecodeString(name)
	return err == nil
}
