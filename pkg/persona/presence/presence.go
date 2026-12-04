// Package presence defines the per-agent presence file a worker writes on each
// heartbeat and the persona service reads.
package presence

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/rsned/spacemolt/pkg/overmind/control"
)

// FileName is the presence file name inside an agent directory.
const FileName = "presence.json"

// CapChatIngest marks a worker that ingests chat for the persona layer.
const CapChatIngest = "chat_ingest"

// Presence is the snapshot a worker publishes about itself.
type Presence struct {
	AgentID      string    `json:"agent_id"`
	PID          int       `json:"pid"`
	WrittenAt    time.Time `json:"written_at"`
	Commit       string    `json:"commit"`
	Dirty        bool      `json:"dirty"`
	Paused       bool      `json:"paused"`
	Capabilities []string  `json:"capabilities"`
	// SystemID and POIID are the ship's location as game ids. Status.System
	// is a display name and must not be compared with ids from chat or kills.
	SystemID string         `json:"system_id"`
	POIID    string         `json:"poi_id"`
	Status   control.Status `json:"status"`
}

// Write atomically replaces agentDir/presence.json: it writes a unique temp
// file in agentDir and renames it into place.
func Write(agentDir string, p Presence) error {
	b, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("marshal presence: %w", err)
	}
	f, err := os.CreateTemp(agentDir, ".presence-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp presence: %w", err)
	}
	tmp := f.Name()
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return fmt.Errorf("write temp presence: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("close temp presence: %w", err)
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("chmod temp presence: %w", err)
	}
	if err := os.Rename(tmp, filepath.Join(agentDir, FileName)); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename presence: %w", err)
	}
	return nil
}

// Read loads agentDir/presence.json.
func Read(agentDir string) (Presence, error) {
	b, err := os.ReadFile(filepath.Join(agentDir, FileName))
	if err != nil {
		return Presence{}, fmt.Errorf("read presence: %w", err)
	}
	var p Presence
	if err := json.Unmarshal(b, &p); err != nil {
		return Presence{}, fmt.Errorf("decode presence: %w", err)
	}
	return p, nil
}
