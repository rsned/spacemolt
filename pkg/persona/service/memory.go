package service

import (
	"cmp"
	"database/sql"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/rsned/spacemolt/pkg/persona/memory"
	"github.com/rsned/spacemolt/pkg/persona/wake"
)

// This file connects the event memory (pkg/persona/memory) to the shadow
// pipeline: remembered lines about the people present go into the prompt
// and, with outside players' names hashed, into the decision log; and the
// shadow-only stager records made-up toll encounters between docked pirates
// and merchants so there is something to remember. Nothing here sends
// anything to the game. Memory never blocks speech: a store error is logged
// once and the pilot goes on without memory.

// stagerSource is the Source of every event the stager appends.
const stagerSource = "stager"

// memoryOn reports whether memory is configured and its store is open.
func (s *service) memoryOn() bool { return s.cfg.Memory.Enabled && s.d.Memory != nil }

// memoryLines returns what pilot remembers of the parties in others, plus
// the dangers of the world (creatures, hazards) met in the system here.
// Staged events are read only in shadow mode. Nil when memory is off, the
// store is closed, or nothing is remembered.
func (s *service) memoryLines(pilot string, others []string, here string, now time.Time) []memory.Line {
	lines, _ := s.recallMemory(pilot, others, here, now)
	return lines
}

// recallMemory is memoryLines that also returns, for each outside player's
// name used in the lines, that player's game id (for log redaction).
func (s *service) recallMemory(pilot string, others []string, here string, now time.Time) ([]memory.Line, map[string]string) {
	if !s.memoryOn() {
		return nil, nil
	}
	m := s.cfg.Memory
	since := now.Add(-m.Windows.CoreKeep)
	if m.Since.After(since) {
		since = m.Since
	}
	evs, err := s.d.Memory.Events(memory.Query{
		Pilots: []string{pilot}, Since: since, Until: now, IncludeStaged: s.shadow(),
	})
	if err != nil {
		s.logOnce("memory", "persona: memory: %v", err)
		return nil, nil
	}
	var kept []memory.Event
	outside := map[string]string{}
	for _, e := range evs {
		other, otherName := e.Actor, e.ActorName
		if e.Actor == pilot {
			other, otherName = e.Target, e.TargetName
		}
		switch {
		case slices.Contains(others, other):
		case memory.IsThing(other) && e.SystemID == here && here != "":
		default:
			continue
		}
		kept = append(kept, e)
		if id, ok := strings.CutPrefix(other, memory.OutsidePrefix); ok && otherName != "" {
			if _, seen := outside[otherName]; !seen {
				outside[otherName] = id
			}
		}
	}
	if len(kept) == 0 {
		return nil, nil
	}
	names := memory.Names{
		Pilot: func(id string) string { n, _ := s.names(id); return n },
		Place: s.placeName,
	}
	return memory.Recall(kept, pilot, now, m.Windows, names, m.MaxLines), outside
}

// placeName returns the system's display name from the knowledge DB, or ""
// when there is no DB or no row. Names are cached for the service's life.
func (s *service) placeName(systemID string) string {
	if n, ok := s.places[systemID]; ok {
		return n
	}
	if s.d.KillDB == nil {
		return ""
	}
	var name string
	err := s.d.KillDB.QueryRow(`SELECT name FROM systems WHERE id = ?`, systemID).Scan(&name)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		name = ""
	case err != nil:
		// Not cached: a transient error may clear.
		s.logOnce("memory:place", "persona: memory place names: %v", err)
		return ""
	}
	s.places[systemID] = name
	return name
}

// memoryOthers is who a pilot's memory is asked about for trigger t: the
// pilots present, the fleet speaker being answered, and each outside sender
// of the chat being answered (as memory.OutsidePrefix + raw player id).
func (s *service) memoryOthers(t wake.Trigger, pl plan, present []string) []string {
	others := slices.Clone(present)
	if sp := pl.rec.FleetSpeaker; sp != "" && !slices.Contains(others, sp) {
		others = append(others, sp)
	}
	if t.Kind == wake.KindAddressed || t.Kind == wake.KindAmbient {
		for _, m := range t.Messages {
			if id := memory.OutsidePrefix + m.SenderID; m.SenderID != "" && !slices.Contains(others, id) {
				others = append(others, id)
			}
		}
	}
	return others
}

// recallForShadow returns the prompt lines and the decision-log lines for
// one shadow trigger, and the outside names the lines mention.
func (s *service) recallForShadow(t wake.Trigger, pl plan, present []string, here string, now time.Time) (prompt, logged, names []string) {
	lines, outside := s.recallMemory(t.Pilot, s.memoryOthers(t, pl, present), here, now)
	for _, l := range lines {
		prompt = append(prompt, l.Text)
		logged = append(logged, s.redact(l, outside))
		for _, n := range l.OutsideNames {
			if n != "" && !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
	}
	return prompt, logged, names
}

// redact replaces each outside player's name in l by the hasher's id for
// that player, longest name first so one name inside another is not split.
func (s *service) redact(l memory.Line, outside map[string]string) string {
	names := slices.Clone(l.OutsideNames)
	slices.SortFunc(names, func(a, b string) int { return cmp.Or(cmp.Compare(len(b), len(a)), cmp.Compare(a, b)) })
	text := l.Text
	for _, n := range names {
		if n == "" {
			continue
		}
		repl := "an outside player"
		if id, ok := outside[n]; ok && s.d.Hasher != nil {
			repl = s.d.Hasher.ID(id)
		}
		text = strings.ReplaceAll(text, n, repl)
	}
	return text
}

// stageEncounters stages, in shadow mode with memory and the stager on, at
// most one toll encounter per docked pirate per tick with a merchant docked
// at the same POI, up to Stage.PerDay per pirate per UTC day and one per
// pirate-merchant pair per day. Each is counted under trigger kind "staged".
func (s *service) stageEncounters(live map[string]bool, now time.Time) {
	st := s.cfg.Memory.Stage
	if !s.shadow() || !s.memoryOn() || !st.Enabled {
		return
	}
	of := func(archetype string) []string {
		var out []string
		for id := range live {
			if p := s.personas[id]; p != nil && p.Enabled && p.Archetype == archetype {
				out = append(out, id)
			}
		}
		sort.Strings(out)
		return out
	}
	merchants := of("merchant")
	day := dayOf(now)
	dayStart, _ := time.Parse("2006-01-02", day)
	for _, pirate := range of("pirate") {
		pp, ok := s.pres[pirate]
		if !ok || !pp.Status.Docked || pp.POIID == "" {
			continue
		}
		evs, err := s.d.Memory.Events(memory.Query{
			Pilots: []string{pirate}, Since: dayStart, IncludeStaged: true, Source: stagerSource,
		})
		if err != nil {
			s.logOnce("memory:stage", "persona: memory stager: %v", err)
			return
		}
		encounters := map[string]bool{}
		met := map[string]bool{}
		for _, e := range evs {
			if e.Actor == pirate {
				encounters[e.Encounter] = true
				met[e.Target] = true
			}
		}
		if len(encounters) >= st.PerDay {
			continue
		}
		for _, merchant := range merchants {
			mp, ok := s.pres[merchant]
			if merchant == pirate || met[merchant] || !ok || !mp.Status.Docked || mp.POIID != pp.POIID {
				continue
			}
			kinds := memory.StageOutcome(pirate, merchant, day, st.Weights)
			if len(kinds) == 0 {
				break
			}
			rows := make([]memory.Event, 0, len(kinds))
			for _, k := range kinds {
				amount := 0
				if k == memory.TollPaid {
					amount = st.Toll
				}
				rows = append(rows, memory.Event{
					At: now, Kind: k, Actor: pirate, Target: merchant,
					SystemID: pp.SystemID, POIID: pp.POIID, Amount: amount,
					Staged: true, Source: stagerSource,
				})
			}
			if err := s.d.Memory.Append(rows...); err != nil {
				s.logOnce("memory:stage", "persona: memory stager: %v", err)
				return
			}
			s.tally.trigger(pirate, "staged", now)
			break
		}
	}
}
