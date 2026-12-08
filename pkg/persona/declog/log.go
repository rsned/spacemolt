// Package declog is the persona layer's decision log: one append-only JSON
// line per time a pilot's persona was asked to speak or choose, plus the
// hand-review labels attached to those records. Outside players' ids are
// stored only hashed (see Hasher) and their chat text is purged after a
// retention period (see Purge).
package declog

import (
	"crypto/rand"
	_ "embed" // for the record schema
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// DecisionsDir is the per-agent subdirectory holding the JSON-lines logs.
const DecisionsDir = "persona-decisions"

//go:embed record.schema.json
var recordSchema []byte

// TriggerRec records what prompted the persona to act.
type TriggerRec struct {
	Kind   string `json:"kind"`
	System string `json:"system,omitempty"`
	POI    string `json:"poi,omitempty"`
	// OutsideIDs are ids of players outside our fleet, as Hasher.ID output.
	OutsideIDs []string `json:"outside_ids,omitempty"`
	// OutsideText is those players' chat text; Purge empties it.
	OutsideText []string `json:"outside_text,omitempty"`
	// Omitted is how many older messages of the batch were left out of the
	// prompt (only the newest wake.MaxMessages are rendered).
	Omitted int `json:"omitted,omitempty"`
	// FleetSpeaker and FleetText are the enrolled pilot and the would-send
	// line a fleet-echo trigger answers; ReplyTo is that line's Decision id
	// and Depth its place in the exchange (1 = the line that started it).
	FleetSpeaker string `json:"fleet_speaker,omitempty"`
	FleetText    string `json:"fleet_text,omitempty"`
	ReplyTo      string `json:"reply_to,omitempty"`
	Depth        int    `json:"depth,omitempty"`
}

// Decision is the log line for one persona decision.
type Decision struct {
	Type         string     `json:"type"` // "decision"
	ID           string     `json:"id"`
	At           time.Time  `json:"at"`
	Pilot        string     `json:"pilot"`
	Trigger      TriggerRec `json:"trigger"`
	Tier         string     `json:"tier"`
	Model        string     `json:"model"`
	Shadow       bool       `json:"shadow"`
	Contract     string     `json:"contract"`
	PromptTokens int        `json:"prompt_tokens"`
	InputTokens  int        `json:"input_tokens"`
	OutputTokens int        `json:"output_tokens"`
	CostUSD      float64    `json:"cost_usd"`
	LatencyMS    int64      `json:"latency_ms"`
	Output       string     `json:"output"`
	Choice       string     `json:"choice"`
	Violations   []string   `json:"violations,omitempty"`
	WouldSend    bool       `json:"would_send"`
	DropReason   string     `json:"drop_reason,omitempty"`
	// Channel is where a reply line would go ("" for a move choice).
	Channel string `json:"channel,omitempty"`
	// Synthetic marks a decision that exists only because of the shadow
	// echo (a fleet reply or a scripted opener), so cost and volume can be
	// measured apart from decisions real traffic would have caused.
	Synthetic bool `json:"synthetic,omitempty"`
	// Memory is the remembered-event lines put in the prompt, with each
	// outside player's name replaced by Hasher.ID of their player id.
	Memory []string `json:"memory,omitempty"`
}

// Label is a hand-review verdict on a Decision.
type Label struct {
	Type  string    `json:"type"` // "label"
	ID    string    `json:"id"`   // the Decision.ID it judges
	At    time.Time `json:"at"`
	Label string    `json:"label"` // good|bad|off_voice|unsafe
	Note  string    `json:"note,omitempty"`
}

// NewID returns a time-sortable record id.
func NewID(now time.Time) string {
	var b [3]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails in practice
	return now.UTC().Format("20060102T150405.000000000") + "-" + hex.EncodeToString(b[:])
}

// Log appends JSON-lines records to dated files under an agent directory.
type Log struct {
	agentDir string
	mu       sync.Mutex
}

// NewLog returns a Log writing under agentDir/persona-decisions.
func NewLog(agentDir string) *Log {
	return &Log{agentDir: agentDir}
}

// normalize stamps the record's Type and rejects anything but a Decision or
// Label, so retention (Purge) never depends on the caller setting Type.
func normalize(rec any) (any, error) {
	switch r := rec.(type) {
	case Decision:
		r.Type = "decision"
		return r, nil
	case *Decision:
		if r != nil {
			c := *r
			c.Type = "decision"
			return c, nil
		}
	case Label:
		r.Type = "label"
		return r, nil
	case *Label:
		if r != nil {
			c := *r
			c.Type = "label"
			return c, nil
		}
	}
	return nil, fmt.Errorf("declog: unsupported record type %T", rec)
}

// Append writes rec as one JSON line, with a single Write call, to the file
// named for the UTC date of now, setting its Type. Only Decision and Label
// (or pointers to them) are accepted. It is safe for concurrent use and a no-op
// on a nil Log.
func (l *Log) Append(now time.Time, rec any) error {
	if l == nil {
		return nil
	}
	rec, err := normalize(rec)
	if err != nil {
		return err
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	b = append(b, '\n')

	l.mu.Lock()
	defer l.mu.Unlock()
	dir := filepath.Join(l.agentDir, DecisionsDir)
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err = os.Chmod(dir, 0o700); err != nil {
		return err
	}
	name := filepath.Join(dir, now.UTC().Format(dateLayout)+".jsonl")
	f, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err = f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	if _, err = f.Write(b); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

const dateLayout = "2006-01-02"
