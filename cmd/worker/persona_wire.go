package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"github.com/rsned/spacemolt/pkg/buildinfo"
	"github.com/rsned/spacemolt/pkg/game/serverapi"
	"github.com/rsned/spacemolt/pkg/mbox"
	"github.com/rsned/spacemolt/pkg/overmind/control"
	"github.com/rsned/spacemolt/pkg/persona/presence"
)

// personaChatChannels are the channels a persona-enrolled pilot reads back
// on login and on each arrival: the ones the persona layer speaks into.
var personaChatChannels = []string{"system", "local", "faction"}

// personaChatPerChannel bounds one persona backfill per channel.
const personaChatPerChannel = 100

// personaAlertChannels are channels whose pushes are addressed to the pilot
// and must reach the operator, never only the persona layer.
var personaAlertChannels = []string{"private", "admin", "support"}

// personaAlertsFile is the alert log inside the agent directory.
const personaAlertsFile = "persona-alerts.jsonl"

// personaMboxOptions is the wiring for a persona-enrolled pilot whose agent
// directory is agentDir.
func personaMboxOptions(agentDir string) mboxOptions {
	return mboxOptions{
		label:     "persona mbox",
		backfill:  mbox.BackfillOptions{Channels: personaChatChannels, MaxPerChannel: personaChatPerChannel, ResetCursor: true},
		locate:    true,
		alertPath: filepath.Join(agentDir, personaAlertsFile),
	}
}

// enrolledSweepMboxOptions is the sweep wiring for a persona-enrolled sweep
// pilot: the sweep's own backfill, plus location stamps and alerts.
func enrolledSweepMboxOptions(agentDir string) mboxOptions {
	o := sweepMboxOptions()
	o.locate = true
	o.alertPath = filepath.Join(agentDir, personaAlertsFile)
	return o
}

// isPersonaAlert reports whether msg is addressed to the pilot: a private,
// admin or support message, or one an empire delivered officially.
func isPersonaAlert(msg serverapi.ChatMessage) bool {
	return msg.EmpireOfficial || slices.Contains(personaAlertChannels, msg.Channel)
}

// personaAlert is one line of persona-alerts.jsonl.
type personaAlert struct {
	At       time.Time `json:"at"`
	Channel  string    `json:"channel"`
	SenderID string    `json:"sender_id"`
	Sender   string    `json:"sender"`
	Content  string    `json:"content"`
}

// appendPersonaAlert appends msg to the alert log at path, stamped now.
func appendPersonaAlert(path string, msg serverapi.ChatMessage) error {
	b, err := json.Marshal(personaAlert{
		At:       time.Now().UTC(),
		Channel:  msg.Channel,
		SenderID: msg.SenderID,
		Sender:   msg.Sender,
		Content:  msg.Content,
	})
	if err != nil {
		return fmt.Errorf("marshal alert: %w", err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		_ = f.Close()
		return fmt.Errorf("append %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close %s: %w", path, err)
	}
	return nil
}

// systemChangeDetector reports an arrival: the first system it sees only
// primes it, and an empty system (state not yet known) is ignored.
type systemChangeDetector struct {
	last string
}

// Arrived records system and reports whether it differs from the last one.
func (d *systemChangeDetector) Arrived(system string) bool {
	if system == "" {
		return false
	}
	prev := d.last
	d.last = system
	return prev != "" && prev != system
}

// buildPresence is the presence snapshot for this process at now. It claims
// chat_ingest only when ingesting is set, i.e. the mbox is wired and storing
// pushes. AgentID is left for the caller: control.Status carries no agent id.
func buildPresence(status control.Status, paused, ingesting bool, now time.Time) presence.Presence {
	bi := buildinfo.Get()
	caps := []string{}
	if ingesting {
		caps = append(caps, presence.CapChatIngest)
	}
	return presence.Presence{
		PID:          os.Getpid(),
		WrittenAt:    now,
		Commit:       bi.Commit,
		Dirty:        bi.CodeDirty,
		Paused:       paused,
		Capabilities: caps,
		Status:       status,
	}
}

// personaWire is a persona-enrolled pilot's heartbeat work: publish presence
// and pull chat history on arrival.
type personaWire struct {
	agentID  string
	agentDir string
	logger   *log.Logger
	backfill func(context.Context) // nil when there is no arrival backfill
	// ingesting is set once wireMbox opened the mbox and is storing pushes.
	ingesting bool
	running   atomic.Bool
	arrivals  systemChangeDetector // touched only from the heartbeat loop
}

// triggerBackfill starts a chat backfill in the background unless one is
// already running; it never blocks the caller.
func (p *personaWire) triggerBackfill(ctx context.Context) {
	if p.backfill == nil || !p.running.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer p.running.Store(false)
		p.backfill(ctx)
	}()
}

// heartbeat writes presence and, when the ship has arrived in a new system,
// starts a backfill. Errors are logged, never fatal.
func (p *personaWire) heartbeat(ctx context.Context, status control.Status, paused bool, system string, now time.Time) {
	pr := buildPresence(status, paused, p.ingesting, now)
	pr.AgentID = p.agentID
	if err := presence.Write(p.agentDir, pr); err != nil {
		p.logger.Printf("warning: persona presence: %v", err)
	}
	if p.arrivals.Arrived(system) {
		p.triggerBackfill(ctx)
	}
}
