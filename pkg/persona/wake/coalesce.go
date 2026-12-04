package wake

import (
	"sort"
	"time"

	"github.com/rsned/spacemolt/pkg/mbox"
)

// DefaultWindow is the default coalescing window.
const DefaultWindow = 4 * time.Minute

// Coalescer merges a pilot's kept messages that arrive close together into a
// single trigger, emitted once the window has passed since the last message.
type Coalescer struct {
	// Names looks up a pilot's display name and aliases, used to tag a
	// trigger addressed or ambient. Nil means every trigger is ambient.
	Names func(pilot string) (name string, aka []string)

	window  time.Duration
	pending map[string]*pend
}

type pend struct {
	msgs []mbox.Message
	last time.Time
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
		p = &pend{}
		c.pending[pilot] = p
	}
	p.msgs = append(p.msgs, m)
	p.last = now
}

// Due returns and clears the triggers whose window has elapsed, ordered by
// pilot name.
func (c *Coalescer) Due(now time.Time) []Trigger {
	var out []Trigger
	for pilot, p := range c.pending {
		at := p.last.Add(c.window)
		if at.After(now) {
			continue
		}
		last := p.msgs[len(p.msgs)-1]
		t := Trigger{
			Kind: KindAmbient, Pilot: pilot, At: at,
			System: last.SystemID, POI: last.POIID,
			Messages: p.msgs, Outside: true,
		}
		if c.Names != nil {
			name, aka := c.Names(pilot)
			for _, m := range p.msgs {
				if Addresses(m.Content, name, aka) {
					t.Kind = KindAddressed
					break
				}
			}
		}
		out = append(out, t)
		delete(c.pending, pilot)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Pilot < out[j].Pilot })
	return out
}
