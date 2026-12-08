package service

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/rsned/spacemolt/pkg/mbox"
	"github.com/rsned/spacemolt/pkg/persona/budget"
	"github.com/rsned/spacemolt/pkg/persona/declog"
	"github.com/rsned/spacemolt/pkg/persona/enroll"
	"github.com/rsned/spacemolt/pkg/persona/fleetid"
	"github.com/rsned/spacemolt/pkg/persona/guard"
	"github.com/rsned/spacemolt/pkg/persona/memory"
	"github.com/rsned/spacemolt/pkg/persona/presence"
	"github.com/rsned/spacemolt/pkg/persona/spec"
	"github.com/rsned/spacemolt/pkg/persona/wake"
)

const (
	// mboxBatch bounds how many messages one pilot's mbox yields per tick.
	mboxBatch = 500
	// staleMessageAge drops chat whose own server timestamp is older than
	// this when processed: replayed history (a backfill on login or arrival
	// stores hours-old rows with a fresh ingest time) and anything read
	// late, so nobody is answered long after they spoke.
	staleMessageAge = 10 * time.Minute
	// staleIngestAge also drops chat ingested long before we read it (e.g.
	// after the service was down), whatever its server timestamp says.
	staleIngestAge = 15 * time.Minute
)

// Resolver answers pilot liveness; *live.Resolver implements it.
type Resolver interface {
	Live(agentID string, now time.Time) (bool, string)
	FleetFrozen(agents []string, now time.Time) bool
}

// MboxReader is the read side of a pilot's mbox; *mbox.Store implements it.
type MboxReader interface {
	Since(after time.Time, limit int) ([]mbox.Message, error)
	Close() error
}

// Deps are the service's collaborators. Open builds the production set; tests
// inject fakes.
type Deps struct {
	// Root is the data directory: agents under Root/agents, persona files,
	// cursors and the shadow ledgers under Root/personas.
	Root     string
	Resolver Resolver
	Identity *fleetid.Identity
	// Router routes shadow model calls; its Ledger is the spend ledger.
	// Unused in count mode.
	Router budget.Router
	// Ledger is the shadow-only engagement ledger (engage-shadow.db).
	// Required in shadow mode.
	Ledger *guard.Ledger
	// Hasher hashes outside player ids. Required in shadow mode.
	Hasher *declog.Hasher
	Clock  func() time.Time
	// Ticks drives the loop: one tick per value received.
	Ticks <-chan time.Time
	// OpenMbox opens a pilot's mbox read-only.
	OpenMbox func(agentID string) (MboxReader, error)
	// KillDB is the knowledge DB, opened read-only; nil disables kill triggers.
	KillDB *sql.DB
	// MarketDB is the market database, opened read-only; nil disables
	// trade leads.
	MarketDB *sql.DB
	// Memory is the event memory store; nil disables memory.
	Memory *memory.Store
	// Logf receives operational log lines; nil discards them.
	Logf func(format string, args ...any)
}

func (d Deps) agentsDir() string   { return filepath.Join(d.Root, "agents") }
func (d Deps) personasDir() string { return filepath.Join(d.Root, "personas") }

// Run processes one tick per value on deps.Ticks until ctx is cancelled. A
// tick in progress when ctx is cancelled is finished first (its model calls
// run on a context that ignores the cancellation); Run then returns nil.
func Run(ctx context.Context, cfg Config, deps Deps) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	if cfg.StatusPath == "" {
		return errors.New("persona service: StatusPath is empty (use Config.ResolvePaths)")
	}
	if deps.Ticks == nil || deps.Clock == nil || deps.Resolver == nil || deps.OpenMbox == nil {
		return errors.New("persona service: Deps needs Ticks, Clock, Resolver and OpenMbox")
	}
	if cfg.Mode == ModeShadow && (deps.Ledger == nil || deps.Hasher == nil || deps.Router.Ledger == nil) {
		return errors.New("persona service: shadow mode needs Deps.Ledger, Deps.Hasher and a spend ledger on Deps.Router")
	}
	s, err := newService(cfg, deps)
	if err != nil {
		return err
	}
	tickCtx := context.WithoutCancel(ctx)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-deps.Ticks:
			s.tick(tickCtx)
			if ctx.Err() != nil {
				return nil //nolint:nilerr // cancellation is the normal stop, after finishing the tick
			}
		}
	}
}

type service struct {
	cfg Config
	d   Deps

	coal     *wake.Coalescer
	cur      *cursors
	tally    *tally
	personas map[string]*spec.Persona
	pres     map[string]presence.Presence // live pilots' presence this tick
	prevPres map[string]presence.Presence
	lastHB   map[string]time.Time
	logs     map[string]*declog.Log
	logged   map[string]bool // keys already logged once
	purged   string          // UTC day of the last retention purge
	// Shadow echo state (echo.go): lines waiting to be offered to the
	// pilots who could hear them, and each pilot's next opener attempt.
	echoes     []echo
	nextOpener map[string]time.Time
	// places caches system id -> display name from the knowledge DB.
	places map[string]string
	// memoryRetry: memory is skipped until this time after a store error.
	memoryRetry time.Time
}

func newService(cfg Config, d Deps) (*service, error) {
	cur, err := loadCursors(filepath.Join(d.personasDir(), "cursors.json"))
	if err != nil {
		return nil, err
	}
	s := &service{
		cfg: cfg, d: d,
		coal:       wake.NewCoalescer(cfg.Coalesce),
		cur:        cur,
		tally:      seedTally(cfg.StatusPath, d.Clock()),
		personas:   map[string]*spec.Persona{},
		prevPres:   map[string]presence.Presence{},
		lastHB:     map[string]time.Time{},
		logs:       map[string]*declog.Log{},
		logged:     map[string]bool{},
		nextOpener: map[string]time.Time{},
		places:     map[string]string{},
	}
	s.coal.Names = s.names
	return s, nil
}

func (s *service) logf(format string, args ...any) {
	if s.d.Logf != nil {
		s.d.Logf(format, args...)
	}
}

// logOnce logs a line the first time key is seen.
func (s *service) logOnce(key, format string, args ...any) {
	if s.logged[key] {
		return
	}
	s.logged[key] = true
	s.logf(format, args...)
}

func (s *service) shadow() bool { return s.cfg.Mode == ModeShadow }

// names returns the pilot's in-character name and aliases, falling back to the
// account username when the pilot has no persona file.
func (s *service) names(pilot string) (string, []string) {
	if p := s.personas[pilot]; p != nil && p.Prompt.Name != "" {
		return p.Prompt.Name, p.Prompt.AKA
	}
	if s.d.Identity != nil {
		return s.d.Identity.NameFor(pilot), nil
	}
	return "", nil
}

// enrolled returns the enrolled, non-denylisted pilots, sorted.
func (s *service) enrolled() []string {
	e, err := enroll.Load(filepath.Join(s.d.personasDir(), "enrolled.yaml"))
	if err != nil {
		s.logOnce("enroll:"+err.Error(), "persona: %v (no pilots this tick)", err)
		return nil
	}
	var out []string
	for _, id := range e.Pilots {
		if e.Has(id) && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// loadPersonas reloads each pilot's persona file. A missing or invalid file
// leaves the pilot without a persona (shadow mode then drops its triggers).
func (s *service) loadPersonas(pilots []string) {
	s.personas = map[string]*spec.Persona{}
	for _, id := range pilots {
		p, err := spec.LoadPersona(s.d.agentsDir(), id)
		if err != nil {
			if s.shadow() {
				s.logOnce("persona:"+err.Error(), "persona: %s: %v", id, err)
			}
			continue
		}
		s.personas[id] = &p
	}
}

func (s *service) tick(ctx context.Context) {
	now := s.d.Clock()
	s.tally.rollover(now)
	pilots := s.enrolled()
	s.loadPersonas(pilots)

	if s.d.Resolver.FleetFrozen(pilots, now) {
		for _, id := range pilots {
			ps := s.tally.pilot(id)
			ps.Live, ps.Reason = false, "frozen"
		}
		// Retention does not wait for the fleet to thaw.
		s.purge(now)
		s.writeStatus(now, true, pilots)
		return
	}

	live := map[string]bool{}
	s.pres = map[string]presence.Presence{}
	for _, id := range pilots {
		ok, reason := s.d.Resolver.Live(id, now)
		ps := s.tally.pilot(id)
		ps.Live, ps.Reason = ok, reason
		if !ok {
			// Skip (and count) whatever arrives while the pilot is not live.
			s.readChat(id, now, false)
			continue
		}
		live[id] = true
		if p, err := presence.Read(filepath.Join(s.d.agentsDir(), id)); err == nil {
			s.pres[id] = p
		}
		s.readChat(id, now, true)
	}
	s.stageEncounters(live, now)

	var triggers []wake.Trigger
	for _, t := range s.coal.Due(now) {
		if !live[t.Pilot] {
			s.tally.drop(t.Pilot, "not_live")
			continue
		}
		triggers = append(triggers, t)
	}
	triggers = append(triggers, wake.ArrivalTriggers(s.prevPres, s.pres)...)
	s.prevPres = s.pres
	triggers = append(triggers, s.killTriggers(live, now)...)
	triggers = append(triggers, s.heartbeats(live, now)...)
	if s.echoOn() {
		triggers = append(triggers, s.fleetTriggers(live, now)...)
		triggers = append(triggers, s.openers(live, now)...)
	}

	for _, t := range triggers {
		s.tally.trigger(t.Pilot, string(t.Kind), now)
		if s.shadow() {
			s.runShadow(ctx, t, now)
		}
	}

	if err := s.cur.save(filepath.Join(s.d.personasDir(), "cursors.json")); err != nil {
		s.logOnce("cursors:"+err.Error(), "persona: save cursors: %v", err)
	}
	s.purge(now)
	s.writeStatus(now, false, pilots)
}

// readChat reads the pilot's new mbox rows, filters them and feeds the
// coalescer. A pilot with no saved cursor starts at now. Rows read while the
// pilot is not live, or while its own player id is unknown, are skipped and
// counted as not_live or no_player_id.
func (s *service) readChat(pilot string, now time.Time, isLive bool) {
	after, ok := s.cur.Mbox[pilot]
	if !ok {
		s.cur.Mbox[pilot] = now
		return
	}
	var playerID string
	if s.d.Identity != nil {
		playerID, _ = s.d.Identity.PlayerFor(pilot)
	}
	skip := ""
	switch {
	case !isLive:
		skip = "not_live"
	case playerID == "":
		// Without our own player id we cannot tell our chat from theirs:
		// fail closed and skip.
		s.logOnce("noid:"+pilot, "persona: %s has no player_id in credentials.json; chat skipped", pilot)
		skip = "no_player_id"
	}
	r, err := s.d.OpenMbox(pilot)
	if err != nil {
		s.logOnce("mbox:"+pilot+err.Error(), "persona: %s: open mbox: %v", pilot, err)
		if skip != "" {
			s.cur.Mbox[pilot] = now
		}
		return
	}
	defer func() { _ = r.Close() }()
	msgs, err := r.Since(after, mboxBatch)
	if err != nil {
		s.logOnce("since:"+pilot+err.Error(), "persona: %s: read mbox: %v", pilot, err)
		if skip != "" {
			s.cur.Mbox[pilot] = now
		}
		return
	}
	if skip != "" {
		for range msgs {
			s.tally.drop(pilot, skip)
		}
		if len(msgs) < mboxBatch {
			s.cur.Mbox[pilot] = now
		} else {
			s.cur.Mbox[pilot] = msgs[len(msgs)-1].IngestedAt
		}
		return
	}
	name, aka := s.names(pilot)
	on := s.speechOn(pilot)
	for _, m := range msgs {
		if m.IngestedAt.After(s.cur.Mbox[pilot]) {
			s.cur.Mbox[pilot] = m.IngestedAt
		}
		if now.Sub(m.TimestampUTC) > staleMessageAge || now.Sub(m.IngestedAt) > staleIngestAge {
			s.tally.drop(pilot, "stale")
			continue
		}
		keep, reason := wake.Keep(m, playerID, on, s.d.Identity, s.cfg.Filter)
		if !keep {
			if reason == "alert" {
				// Counted, never answered.
				s.tally.trigger(pilot, string(wake.KindAlert), now)
			} else {
				s.tally.drop(pilot, reason)
			}
			continue
		}
		// Only a message aimed at the pilot can ask us to go away; an
		// ambient "stop by my shop" or "report the pirates" does not.
		if wake.Addresses(m.Content, name, aka) && guard.DoNotEngagePattern.MatchString(m.Content) {
			s.tally.drop(pilot, "do_not_engage")
			if s.shadow() {
				if err := s.d.Ledger.MarkDoNotEngage(s.d.Hasher.ID(m.SenderID), "asked to stop"); err != nil {
					s.logf("persona: mark do-not-engage: %v", err)
				}
			}
			continue
		}
		s.coal.Add(pilot, m, now)
	}
}

// killTriggers polls the knowledge DB for live pilots' kills. The first poll
// only sets the cursor to now. Bad rows are logged once each.
func (s *service) killTriggers(live map[string]bool, now time.Time) []wake.Trigger {
	if s.d.KillDB == nil {
		return nil
	}
	if s.cur.Kills.IsZero() {
		s.cur.Kills = now
		return nil
	}
	agents := make([]string, 0, len(live))
	for id := range live {
		agents = append(agents, id)
	}
	sort.Strings(agents)
	out, cursor, err := wake.KillTriggers(s.d.KillDB, agents, s.cur.Kills)
	if err != nil {
		errs := []error{err}
		if j, ok := err.(interface{ Unwrap() []error }); ok {
			errs = j.Unwrap()
		}
		for _, e := range errs {
			s.logOnce("kill:"+e.Error(), "persona: kills: %v", e)
		}
	}
	s.cur.Kills = cursor
	return out
}

// heartbeats emits a heartbeat trigger per live pilot every cfg.Heartbeat,
// counted from when the pilot was first seen live.
func (s *service) heartbeats(live map[string]bool, now time.Time) []wake.Trigger {
	var out []wake.Trigger
	ids := make([]string, 0, len(live))
	for id := range live {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		last, ok := s.lastHB[id]
		if !ok {
			s.lastHB[id] = now
			continue
		}
		if now.Sub(last) < s.cfg.Heartbeat {
			continue
		}
		s.lastHB[id] = now
		p := s.pres[id]
		out = append(out, wake.Trigger{
			Kind: wake.KindHeartbeat, Pilot: id, At: now,
			System: p.SystemID, POI: p.POIID,
		})
	}
	return out
}

// speechOn is the set of channels the pilot's persona file switches speech
// on (policy.speech). A pilot without a loadable persona speaks nowhere.
func (s *service) speechOn(pilot string) map[string]bool {
	on := map[string]bool{}
	if p := s.personas[pilot]; p != nil {
		for ch, cp := range p.Policy.Speech {
			if cp.On {
				on[ch] = true
			}
		}
	}
	return on
}

// purge empties outside chat text older than LogRetainDays, once per UTC day,
// in every agent directory that holds a decision log: pilots removed from
// enrollment keep their logs, and their outside text must still expire.
func (s *service) purge(now time.Time) {
	day := dayOf(now)
	if s.purged == day {
		return
	}
	s.purged = day
	cutoff := now.AddDate(0, 0, -s.cfg.LogRetainDays)
	entries, err := os.ReadDir(s.d.agentsDir())
	if err != nil {
		s.logf("persona: purge: %v", err)
		return
	}
	for _, e := range entries {
		id := e.Name()
		if !e.IsDir() {
			continue
		}
		if fi, err := os.Stat(filepath.Join(s.d.agentsDir(), id, declog.DecisionsDir)); err != nil || !fi.IsDir() {
			continue
		}
		if n, err := declog.Purge(filepath.Join(s.d.agentsDir(), id), cutoff); err != nil {
			s.logf("persona: purge %s: %v", id, err)
		} else if n > 0 {
			s.logf("persona: purged outside text from %d %s records", n, id)
		}
	}
}

func (s *service) writeStatus(now time.Time, frozen bool, pilots []string) {
	var byTier map[string]float64
	if s.shadow() && s.d.Router.Ledger != nil {
		byTier = map[string]float64{}
		for tier := range s.cfg.Ledger.DailyUSD {
			if spent, _, err := s.d.Router.Ledger.Today(tier, now); err == nil {
				byTier[tier] = spent
			}
		}
	}
	st := s.tally.snapshot(now, s.cfg.Mode, frozen, pilots, byTier)
	if err := writeJSONAtomic(s.cfg.StatusPath, st); err != nil {
		s.logOnce("status:"+err.Error(), "persona: write status: %v", err)
	}
}
