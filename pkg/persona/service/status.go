package service

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// LastTrigger is the most recent trigger seen for a pilot.
type LastTrigger struct {
	Kind string    `json:"kind"`
	At   time.Time `json:"at"`
}

// PilotStatus is one pilot's entry in persona-status.json.
type PilotStatus struct {
	Live           bool           `json:"live"`
	Reason         string         `json:"reason,omitempty"`
	LastTrigger    *LastTrigger   `json:"last_trigger,omitempty"`
	CountsToday    map[string]int `json:"counts_today"`
	DroppedToday   map[string]int `json:"dropped_today"`
	WouldSendToday int            `json:"would_send_today"`
	// MovesToday counts chosen moves (a choice other than none); speech is
	// counted in WouldSendToday.
	MovesToday int     `json:"moves_today"`
	SpendToday float64 `json:"spend_today"`
}

// FleetStatus is the fleet total.
type FleetStatus struct {
	CountsToday    map[string]int     `json:"counts_today"`
	DroppedToday   map[string]int     `json:"dropped_today"`
	WouldSendToday int                `json:"would_send_today"`
	MovesToday     int                `json:"moves_today"`
	SpendToday     float64            `json:"spend_today"`
	SpendByTier    map[string]float64 `json:"spend_by_tier,omitempty"`
}

// Status is persona-status.json.
type Status struct {
	WrittenAt time.Time               `json:"written_at"`
	Day       string                  `json:"day"` // UTC date the *_today fields cover
	Mode      string                  `json:"mode"`
	Frozen    bool                    `json:"frozen"`
	Pilots    map[string]*PilotStatus `json:"pilots"`
	Fleet     FleetStatus             `json:"fleet"`
}

func newPilotStatus() *PilotStatus {
	return &PilotStatus{CountsToday: map[string]int{}, DroppedToday: map[string]int{}}
}

// tally holds the day's counters; it is rebuilt into a Status on each write.
type tally struct {
	day    string
	pilots map[string]*PilotStatus
	// fleetDropped holds drops that belong to no single pilot.
	fleetDropped map[string]int
}

func newTally(day string) *tally {
	return &tally{day: day, pilots: map[string]*PilotStatus{}, fleetDropped: map[string]int{}}
}

func (t *tally) pilot(id string) *PilotStatus {
	p := t.pilots[id]
	if p == nil {
		p = newPilotStatus()
		t.pilots[id] = p
	}
	return p
}

// rollover starts fresh counters when now's UTC day differs from the tally's.
func (t *tally) rollover(now time.Time) {
	day := dayOf(now)
	if day == t.day {
		return
	}
	t.day = day
	t.fleetDropped = map[string]int{}
	for _, p := range t.pilots {
		p.CountsToday = map[string]int{}
		p.DroppedToday = map[string]int{}
		p.WouldSendToday = 0
		p.MovesToday = 0
		p.SpendToday = 0
	}
}

func (t *tally) trigger(pilot, kind string, at time.Time) {
	p := t.pilot(pilot)
	p.CountsToday[kind]++
	p.LastTrigger = &LastTrigger{Kind: kind, At: at}
}

// count adds one to pilot's count for kind without touching LastTrigger.
func (t *tally) count(pilot, kind string) {
	t.pilot(pilot).CountsToday[kind]++
}

func (t *tally) drop(pilot, reason string) {
	if pilot == "" {
		t.fleetDropped[reason]++
		return
	}
	t.pilot(pilot).DroppedToday[reason]++
}

// seedTally restores today's counters from an existing status file, so a
// restart does not lose the day's counts. Any problem yields a fresh tally.
func seedTally(path string, now time.Time) *tally {
	t := newTally(dayOf(now))
	b, err := os.ReadFile(path)
	if err != nil {
		return t
	}
	var s Status
	if json.Unmarshal(b, &s) != nil || s.Day != t.day {
		return t
	}
	for id, p := range s.Pilots {
		if p == nil {
			continue
		}
		if p.CountsToday == nil {
			p.CountsToday = map[string]int{}
		}
		if p.DroppedToday == nil {
			p.DroppedToday = map[string]int{}
		}
		t.pilots[id] = p
	}
	return t
}

// snapshot builds the Status for the given pilots (others are omitted).
func (t *tally) snapshot(now time.Time, mode string, frozen bool, pilots []string, byTier map[string]float64) Status {
	s := Status{
		WrittenAt: now.UTC(), Day: t.day, Mode: mode, Frozen: frozen,
		Pilots: map[string]*PilotStatus{},
		Fleet: FleetStatus{
			CountsToday: map[string]int{}, DroppedToday: map[string]int{},
			SpendByTier: byTier,
		},
	}
	for k, v := range t.fleetDropped {
		s.Fleet.DroppedToday[k] += v
	}
	ids := append([]string(nil), pilots...)
	sort.Strings(ids)
	for _, id := range ids {
		p := t.pilot(id)
		s.Pilots[id] = p
		for k, v := range p.CountsToday {
			s.Fleet.CountsToday[k] += v
		}
		for k, v := range p.DroppedToday {
			s.Fleet.DroppedToday[k] += v
		}
		s.Fleet.WouldSendToday += p.WouldSendToday
		s.Fleet.MovesToday += p.MovesToday
		s.Fleet.SpendToday += p.SpendToday
	}
	return s
}

// writeJSONAtomic writes v as indented JSON to path through a temp file in
// the same directory and a rename.
func writeJSONAtomic(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal %s: %w", filepath.Base(path), err)
	}
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(append(b, '\n')); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func dayOf(t time.Time) string { return t.UTC().Format("2006-01-02") }
