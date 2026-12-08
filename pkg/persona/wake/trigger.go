// Package wake decides, without a language model, which chat messages and
// game events are worth waking a pilot's persona for.
package wake

import (
	"time"

	"github.com/rsned/spacemolt/pkg/mbox"
)

// Kind classifies why a persona is being woken.
type Kind string

// Wake kinds.
const (
	KindAddressed Kind = "addressed"
	KindAmbient   Kind = "ambient"
	KindArrival   Kind = "arrival"
	KindKill      Kind = "kill"
	KindHeartbeat Kind = "heartbeat"
	KindCrew      Kind = "crew"
	KindAlert     Kind = "alert"
	// KindFleet is a would-send line of another enrolled pilot, echoed in
	// shadow mode so pilots can hear each other (see service echo.go).
	KindFleet Kind = "fleet"
	// KindOpener is a scripted occasion to say one unprompted line.
	KindOpener Kind = "opener"
)

// Trigger is one reason to wake one pilot.
type Trigger struct {
	Kind     Kind
	Pilot    string
	At       time.Time
	System   string
	POI      string
	Messages []mbox.Message
	// Omitted is how many older messages of the batch were dropped to keep
	// Messages at wake.MaxMessages.
	Omitted int
	Event   map[string]any
	// Outside is true when the trigger's messages come from a sender who is
	// not part of our own fleet.
	Outside bool
}

// Counts tallies triggers and drops for count mode.
type Counts struct {
	ByPilotKind map[string]map[Kind]int
	Dropped     map[string]int // by reason
}

// NewCounts returns an empty, ready-to-use Counts.
func NewCounts() *Counts {
	return &Counts{ByPilotKind: map[string]map[Kind]int{}, Dropped: map[string]int{}}
}

// AddTrigger records a trigger for its pilot and kind.
func (c *Counts) AddTrigger(t Trigger) {
	m := c.ByPilotKind[t.Pilot]
	if m == nil {
		m = map[Kind]int{}
		c.ByPilotKind[t.Pilot] = m
	}
	m[t.Kind]++
}

// AddDropped records a dropped message by reason.
func (c *Counts) AddDropped(reason string) { c.Dropped[reason]++ }
