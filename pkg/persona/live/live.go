// Package live answers, from files on disk, whether a pilot's worker is really
// running, connected and in normal service. It fails closed: any doubt yields
// "not live" with a reason token.
package live

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rsned/spacemolt/pkg/persona/presence"
)

// DefaultMaxAge is how old a presence file may be before it counts as stale.
const DefaultMaxAge = 2 * time.Minute

// leaseFile is the play_as lease name inside an agent directory (mirrors
// game.DisplacedLeasePath without importing pkg/game).
const leaseFile = "play_as.lease"

// Reason tokens returned by Live.
const (
	ReasonNoPresence     = "no_presence"
	ReasonStalePresence  = "stale_presence"
	ReasonPIDDead        = "pid_dead"
	ReasonPaused         = "paused"
	ReasonDraining       = "draining"
	ReasonQuiesced       = "quiesced"
	ReasonDisconnected   = "disconnected"
	ReasonPlayAsLease    = "play_as_lease"
	ReasonNoFleetEntry   = "no_fleet_entry"
	ReasonMultipleFleets = "multiple_fleet_entries"
	ReasonRemoved        = "removed"
	ReasonQuarantined    = "quarantined"
	ReasonUnhealthy      = "unhealthy"
	ReasonStatusUnread   = "fleet_status_unreadable"
)

// Resolver decides pilot liveness.
type Resolver struct {
	AgentsDir   string
	OvermindDir string
	// MaxAge bounds presence age; zero means DefaultMaxAge.
	MaxAge time.Duration
	// PIDAlive reports whether a process exists; nil checks /proc/<pid>.
	PIDAlive func(int) bool
	// Stat checks the play_as lease; nil uses os.Stat. Tests inject it.
	Stat func(string) (os.FileInfo, error)
}

func (r Resolver) maxAge() time.Duration {
	if r.MaxAge > 0 {
		return r.MaxAge
	}
	return DefaultMaxAge
}

func defaultPIDAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	_, err := os.Stat(filepath.Join("/proc", strconv.Itoa(pid)))
	return err == nil
}

func (r Resolver) fresh(p presence.Presence, now time.Time) bool {
	d := now.Sub(p.WrittenAt)
	m := r.maxAge()
	return d <= m && d >= -m
}

// Live reports whether the agent's worker is live now; when not, the second
// value is the reason token.
func (r Resolver) Live(agentID string, now time.Time) (bool, string) {
	dir := filepath.Join(r.AgentsDir, agentID)
	p, err := presence.Read(dir)
	if err != nil {
		return false, ReasonNoPresence
	}
	if !r.fresh(p, now) {
		return false, ReasonStalePresence
	}
	alive := r.PIDAlive
	if alive == nil {
		alive = defaultPIDAlive
	}
	if !alive(p.PID) {
		return false, ReasonPIDDead
	}
	switch {
	case p.Paused:
		return false, ReasonPaused
	case p.Status.Drained:
		return false, ReasonDraining
	case p.Status.Quiesced:
		return false, ReasonQuiesced
	case p.Status.Disconnected, p.Status.Displaced:
		return false, ReasonDisconnected
	}
	stat := r.Stat
	if stat == nil {
		stat = os.Stat
	}
	if _, err := stat(filepath.Join(dir, leaseFile)); !errors.Is(err, os.ErrNotExist) {
		// Present (nil) or unknowable (any other error): fail closed.
		return false, ReasonPlayAsLease
	}
	return r.fleetReason(agentID)
}

type fleetFile struct {
	Removed []string `json:"removed"`
	Workers []struct {
		AgentID     string          `json:"agent_id"`
		Healthy     bool            `json:"healthy"`
		Quarantined json.RawMessage `json:"quarantined"`
	} `json:"workers"`
}

func quarantineSet(raw json.RawMessage) bool {
	switch strings.TrimSpace(string(raw)) {
	case "", "null", "false", `""`, "[]", "{}", "0":
		return false
	}
	return true
}

func (r Resolver) fleetReason(agentID string) (bool, string) {
	matches, err := filepath.Glob(filepath.Join(r.OvermindDir, "*-status.json"))
	if err != nil {
		return false, ReasonStatusUnread
	}
	var (
		entries     int
		removed     bool
		healthy     bool
		quarantined bool
	)
	for _, path := range matches {
		base := filepath.Base(path)
		if base == "fleet-watch-status.json" {
			continue
		}
		b, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue // vanished between glob and read
		}
		if err != nil {
			return false, ReasonStatusUnread
		}
		var ff fleetFile
		if json.Unmarshal(b, &ff) != nil {
			return false, ReasonStatusUnread
		}
		for _, id := range ff.Removed {
			if id == agentID {
				removed = true
			}
		}
		for _, w := range ff.Workers {
			if w.AgentID != agentID {
				continue
			}
			entries++
			healthy = w.Healthy
			quarantined = quarantineSet(w.Quarantined)
		}
	}
	switch {
	case entries > 1:
		return false, ReasonMultipleFleets
	case entries == 0 && removed:
		return false, ReasonRemoved
	case entries == 0:
		return false, ReasonNoFleetEntry
	case quarantined:
		return false, ReasonQuarantined
	case !healthy:
		return false, ReasonUnhealthy
	}
	return true, ""
}

// minFrozenPilots is how many pilots must ever have written presence before
// their silence can be read as a fleet freeze.
const minFrozenPilots = 3

// FleetFrozen reports whether more than half of the agents that have ever
// written presence now have stale or unreadable presence, which is how an
// IP-block freeze (SIGSTOPped workers) shows up. Agents that never wrote
// presence (newly enrolled, worker not restarted yet) are left out, and fewer
// than minFrozenPilots such agents never count as a freeze.
func (r Resolver) FleetFrozen(agents []string, now time.Time) bool {
	seen, bad := 0, 0
	for _, id := range agents {
		p, err := presence.Read(filepath.Join(r.AgentsDir, id))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		seen++
		if err != nil || !r.fresh(p, now) {
			bad++
		}
	}
	return seen >= minFrozenPilots && bad*2 > seen
}
