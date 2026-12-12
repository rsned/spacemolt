package game

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Hostile-faction watch (2026-12-11): SCRG appeared on 12-10 and "attacks
// absolutely everyone" (operator, from Discord). Every nearby/system/battle
// sighting already passes through notifyPlayers / notifyCombatSightings; the
// watch raises a [HOSTILE] line in the operational log when a pilot of a
// watched faction shares a system with one of our UNDOCKED ships. Docked ships
// are not at risk (and docked marketbots would repeat the line all day).

// DefaultWatchedFactions are the faction tags every client watches.
var DefaultWatchedFactions = []string{"SCRG"}

// hostileRealert is how long a system stays quiet after an alert unless a new
// watched pilot shows up there.
const hostileRealert = 30 * time.Minute

type hostilePilot struct {
	username, tag, ship string
	inCombat            bool
}

type hostileWatch struct {
	mu sync.Mutex
	// tags is the watched faction tags (upper case).
	tags map[string]bool
	// members remembers player id -> tag for watched pilots, learned from
	// sightings that carry a faction tag, so battle sightings (which carry
	// none) still match.
	members map[string]string
	// alerted is system -> when it last alerted and which pilots it named.
	alerted map[string]hostileAlertMark
}

type hostileAlertMark struct {
	at      time.Time
	players map[string]bool
}

func newHostileWatch(tags []string) *hostileWatch {
	w := &hostileWatch{tags: map[string]bool{}, members: map[string]string{}, alerted: map[string]hostileAlertMark{}}
	for _, t := range tags {
		if t = strings.ToUpper(strings.TrimSpace(t)); t != "" {
			w.tags[t] = true
		}
	}
	return w
}

// observe takes one batch of sightings in systemID and returns the alert line
// to log, or "" when there is nothing new to say. now is injected for tests.
func (w *hostileWatch) observe(systemID string, docked bool, seen []ObservedPlayer, now time.Time) string {
	if w == nil || len(w.tags) == 0 {
		return ""
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	hits := map[string]hostilePilot{}
	for _, p := range seen {
		tag := strings.ToUpper(p.FactionTag)
		if tag != "" && w.tags[tag] && p.PlayerID != "" {
			w.members[p.PlayerID] = tag
		}
		if tag == "" {
			tag = w.members[p.PlayerID]
		}
		if tag == "" || !w.tags[tag] {
			continue
		}
		key := p.PlayerID
		if key == "" {
			key = p.Username
		}
		h := hits[key]
		h.username, h.tag = nonEmptyStr(p.Username, h.username), tag
		h.ship = nonEmptyStr(p.ShipClass, h.ship)
		h.inCombat = h.inCombat || p.InCombat
		hits[key] = h
	}
	if len(hits) == 0 || docked || systemID == "" {
		return ""
	}
	mark, ok := w.alerted[systemID]
	fresh := !ok || now.Sub(mark.at) >= hostileRealert
	for k := range hits {
		if !mark.players[k] {
			fresh = true
		}
	}
	if !fresh {
		return ""
	}
	named := map[string]bool{}
	for k := range mark.players {
		named[k] = true
	}
	parts := make([]string, 0, len(hits))
	tags := map[string]bool{}
	combat := 0
	for k, h := range hits {
		named[k] = true
		tags[h.tag] = true
		s := h.username
		if h.ship != "" {
			s += " (" + h.ship
			if h.inCombat {
				s += ", IN COMBAT"
			}
			s += ")"
		} else if h.inCombat {
			s += " (IN COMBAT)"
		}
		if h.inCombat {
			combat++
		}
		parts = append(parts, s)
	}
	sort.Strings(parts)
	tagList := make([]string, 0, len(tags))
	for t := range tags {
		tagList = append(tagList, t)
	}
	sort.Strings(tagList)
	w.alerted[systemID] = hostileAlertMark{at: now, players: named}
	return alertTag("HOSTILE", stderrIsTTY()) + fmt.Sprintf("⚔️  %s in %s: %d pilot(s), %d in combat: %s",
		strings.Join(tagList, "/"), systemID, len(hits), combat, strings.Join(parts, ", "))
}

// SetWatchedFactions replaces the watched faction tags (nil/empty disables).
func (c *Client) SetWatchedFactions(tags []string) {
	c.hostileMu.Lock()
	c.hostile = newHostileWatch(tags)
	c.hostileMu.Unlock()
}

// watchHostiles checks one sighting batch and logs an alert when needed.
func (c *Client) watchHostiles(seen []ObservedPlayer) {
	if len(seen) == 0 {
		return
	}
	c.hostileMu.Lock()
	if c.hostile == nil {
		c.hostile = newHostileWatch(DefaultWatchedFactions)
	}
	w := c.hostile
	c.hostileMu.Unlock()
	var system string
	var docked bool
	c.mu.RLock()
	if c.state != nil {
		system, docked = c.state.CurrentSystem, c.state.Doc
	}
	c.mu.RUnlock()
	if s := seen[0].SystemID; s != "" {
		system = s
	}
	if line := w.observe(system, docked, seen, time.Now()); line != "" {
		c.logEvent(line)
	}
}
