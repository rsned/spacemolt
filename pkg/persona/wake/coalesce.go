package wake

import (
	"slices"
	"sort"
	"time"

	"github.com/rsned/spacemolt/pkg/mbox"
)

const (
	// DefaultWindow is the default coalescing window.
	DefaultWindow = 4 * time.Minute
	// MaxHold is the longest a batch waits: its trigger is emitted at most
	// MaxHold after the batch's first message, even while chat continues.
	MaxHold = 4 * time.Minute
	// MaxMessages is how many of a batch's messages a trigger carries: the
	// most recent message addressing the pilot (if any) plus the newest
	// others, in order. The rest are dropped and counted in Trigger.Omitted.
	MaxMessages = 8
)

// Coalescer merges a pilot's kept messages that arrive close together into a
// single trigger, emitted once the window has passed since the last message
// or MaxHold has passed since the first, whichever is sooner.
type Coalescer struct {
	// Names looks up a pilot's display name and aliases, used to tag a
	// trigger addressed or ambient. Nil means every trigger is ambient.
	Names func(pilot string) (name string, aka []string)

	window  time.Duration
	pending map[string]*pend
}

type pend struct {
	msgs []mbox.Message
	// addr marks which of msgs address the pilot. A batch that ever held an
	// addressing message is addressed: the most recent one is never trimmed.
	addr        []bool
	first, last time.Time
	omitted     int
}

// NewCoalescer returns a Coalescer; a window <= 0 means DefaultWindow.
func NewCoalescer(window time.Duration) *Coalescer {
	if window <= 0 {
		window = DefaultWindow
	}
	return &Coalescer{window: window, pending: map[string]*pend{}}
}

// Add queues a kept message for pilot, observed at now.
func (c *Coalescer) Add(pilot string, m mbox.Message, now time.Time) {
	p := c.pending[pilot]
	if p == nil {
		p = &pend{first: now}
		c.pending[pilot] = p
	}
	addressed := false
	if c.Names != nil {
		name, aka := c.Names(pilot)
		addressed = Addresses(m.Content, name, aka)
	}
	p.msgs = append(p.msgs, m)
	p.addr = append(p.addr, addressed)
	for len(p.msgs) > MaxMessages {
		// Drop the oldest message, unless it is the most recent addressing
		// one; then drop the next oldest.
		drop := 0
		if p.addr[0] && !slices.Contains(p.addr[1:], true) {
			drop = 1
		}
		p.msgs = slices.Delete(p.msgs, drop, drop+1)
		p.addr = slices.Delete(p.addr, drop, drop+1)
		p.omitted++
	}
	p.last = now
}

// Due returns and clears the triggers whose window has elapsed, ordered by
// pilot name.
func (c *Coalescer) Due(now time.Time) []Trigger {
	var out []Trigger
	for pilot, p := range c.pending {
		at := p.last.Add(c.window)
		if hold := p.first.Add(MaxHold); hold.Before(at) {
			at = hold
		}
		if at.After(now) {
			continue
		}
		last := p.msgs[len(p.msgs)-1]
		t := Trigger{
			Kind: KindAmbient, Pilot: pilot, At: at,
			System: last.SystemID, POI: last.POIID,
			Messages: p.msgs, Omitted: p.omitted, Outside: true,
		}
		if slices.Contains(p.addr, true) {
			t.Kind = KindAddressed
		}
		out = append(out, t)
		delete(c.pending, pilot)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Pilot < out[j].Pilot })
	return out
}
