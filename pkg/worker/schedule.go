package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ScheduledTask is a recurring command the user has registered. The command is
// a full play_as command line (e.g. "view_storage --station_id frontier") run
// through executeLogicalCommand at the task's frequency.
type ScheduledTask struct {
	ID        int       `json:"id"`
	Frequency string    `json:"frequency"` // ten_minutely | quarter_hourly | half_hourly | hourly | daily | weekly
	Command   string    `json:"command"`
	CreatedAt time.Time `json:"created_at"`
	LastRun   time.Time `json:"last_run,omitzero"` // UTC; zero = never run
}

// ValidFrequencies is the closed set of supported frequencies.
// frequencyAliases maps the short forms operators actually type to the
// canonical frequency names. Canonical names pass through NormalizeFrequency
// unchanged, so callers can accept either without knowing which they got.
var frequencyAliases = map[string]string{
	"10m": "ten_minutely", "10min": "ten_minutely",
	"15m": "quarter_hourly", "15min": "quarter_hourly",
	"30m": "half_hourly", "30min": "half_hourly", "halfhour": "half_hourly",
	"1h": "hourly", "hour": "hourly",
	"12h": "twice_daily",
	"1d":  "daily", "24h": "daily", "day": "daily",
	"1w": "weekly", "week": "weekly",
}

// NormalizeFrequency lower-cases and trims a frequency and resolves the short
// aliases ("10m", "30m", "1d", ...) to canonical names. Unknown input is
// returned trimmed and lower-cased so the caller's validation names it.
func NormalizeFrequency(freq string) string {
	freq = strings.ToLower(strings.TrimSpace(freq))
	if canon, ok := frequencyAliases[freq]; ok {
		return canon
	}
	return freq
}

var ValidFrequencies = map[string]bool{"ten_minutely": true, "quarter_hourly": true, "half_hourly": true, "hourly": true, "twice_daily": true, "daily": true, "weekly": true}

// frequencyPeriod is each frequency's boundary spacing. Every frequency is
// anchored to an instant that is itself a multiple of every shorter period
// (the sub-hour marks to the top of the hour, daily to midnight, weekly to
// Sunday midnight), so "does A fire at every boundary B fires at" reduces to
// "does A's period divide B's". See CurrentBoundary for the anchors.
var frequencyPeriod = map[string]time.Duration{
	"ten_minutely":   10 * time.Minute,
	"quarter_hourly": 15 * time.Minute,
	"half_hourly":    30 * time.Minute,
	"hourly":         time.Hour,
	"twice_daily":    12 * time.Hour,
	"daily":          24 * time.Hour,
	"weekly":         7 * 24 * time.Hour,
}

// Covers reports whether a task at frequency have already fires at every
// boundary want fires at — so scheduling want alongside have would buy nothing
// but a second identical run in the same scheduler pass.
//
// This is NOT a coarse-to-fine ordering. ten_minutely and quarter_hourly are
// incomparable: :10 is not a quarter mark and :15 is not a ten mark, so neither
// covers the other and both earn their place. An unknown frequency covers
// nothing and is covered by nothing.
func Covers(have, want string) bool {
	h, okHave := frequencyPeriod[have]
	w, okWant := frequencyPeriod[want]
	if !okHave || !okWant {
		return false
	}
	return w%h == 0
}

// maxBoundaryPhase caps how far an agent's boundary grid is shifted from the
// shared one. Five minutes spreads a 160-worker fleet to well under one firing
// per second, which is the whole point: on 2026-08-23 the unphased grid put
// 110-160 commands into a single second and tripped the shared IP rate limiter.
// It is deliberately below every frequency's period so a phase never reorders
// boundaries, and small enough that "daily" still means the expected time of day.
const maxBoundaryPhase = 5 * time.Minute

// maxWidePhase caps the spread for commands that do not care when in the period
// they run. It is an hour so an "hourly" capture can land anywhere in its hour
// and a "daily" one still lands within an hour of its expected time of day --
// wide enough to flatten the fleet's baseline, narrow enough that a daily job
// does not wander across the day.
const maxWidePhase = time.Hour

// widePhaseCommands are the bookkeeping captures: append-only syncs whose exact
// firing instant carries no information. Spreading them across the period costs
// nothing and takes them out of the window reserved for time-sensitive work.
//
// update_market is deliberately ABSENT. A market read is a measurement, and
// keeping an agent's reads on its own tight phase is what makes successive
// snapshots comparable -- that burst is wanted.
var widePhaseCommands = map[string]bool{
	"capture_action_log":         true,
	"capture_faction_log":        true,
	"customs_map":                true,
	"capture_base":               true,
	"capture_cargo":              true,
	"capture_citizenship":        true,
	"capture_facilities":         true,
	"capture_faction":            true,
	"capture_fuel":               true,
	"capture_intel":              true,
	"capture_profile":            true,
	"capture_station_passengers": true,
	"capture_storage":            true,
	"capture_tax":                true,
	"capture_wildlife_attacks":   true,
}

// FrequencyPeriod is how long one full period of freq lasts, or 0 when freq is
// unknown. It reads the same table Covers uses, so the two can never disagree.
func FrequencyPeriod(freq string) time.Duration {
	return frequencyPeriod[freq]
}

// phaseCapFor is how far command may be shifted on freq's grid. Time-sensitive
// commands keep the original tight window; bookkeeping captures get half the
// period (bounded by maxWidePhase), which stays strictly under the period and
// so preserves the no-reordering invariant.
func phaseCapFor(freq, command string) time.Duration {
	if !widePhaseCommands[command] {
		return maxBoundaryPhase
	}
	period := FrequencyPeriod(freq)
	if period == 0 {
		return maxBoundaryPhase
	}
	return max(min(period/2, maxWidePhase), maxBoundaryPhase)
}

// BoundaryPhaseFor is BoundaryPhase with a per-command spread.
//
// For a time-sensitive command it returns exactly BoundaryPhase(seed, freq), so
// an agent's market reads all share one phase and stay together. For a
// bookkeeping capture it hashes the command in as well and spreads over a wider
// cap, so those neither collide with the tight window nor with each other.
func BoundaryPhaseFor(seed, freq, command string) time.Duration {
	if seed == "" {
		return 0
	}
	limit := phaseCapFor(freq, command)
	if limit == maxBoundaryPhase {
		return BoundaryPhase(seed, freq)
	}
	return time.Duration(fnv1a(seed+"\x00"+freq+"\x00"+command) % uint64(limit))
}

// BoundaryPhase returns the fixed offset this seed applies to freq's boundary
// grid, in [0, maxBoundaryPhase). It is a pure function of the seed and the
// frequency, so an agent keeps the same phase across restarts (no drift, no
// re-herding) while two agents almost never share one. Including freq keeps an
// agent's own hourly and ten_minutely tasks off the same instant.
func BoundaryPhase(seed, freq string) time.Duration {
	if seed == "" {
		return 0
	}
	return time.Duration(fnv1a(seed+"\x00"+freq) % uint64(maxBoundaryPhase))
}

// fnv1a is stable across processes and architectures, unlike maphash, which is
// randomly seeded per process and would re-herd the fleet on every restart.
func fnv1a(s string) uint64 {
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	h := uint64(offset64)
	for _, b := range []byte(s) {
		h ^= uint64(b)
		h *= prime64
	}
	return h
}

// SetPhaseSeed puts this scheduler on its own phase of the boundary grid,
// keyed by the seed (the agent id). Callers that want lock-step boundaries --
// the play_as REPL, and tests asserting the raw grid -- simply never call it.
// Deliberately explicit: deriving the seed from the schedule file's path would
// hand every t.TempDir() test a different random phase.
func (s *Scheduler) SetPhaseSeed(seed string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.phaseSeed = seed
}

// phasedBoundary is CurrentBoundary shifted onto this scheduler's own grid.
// Shifting the clock back by the phase, snapping, then shifting forward keeps
// the period exactly intact -- it only moves where the period starts.
func (s *Scheduler) phasedBoundary(freq, command string, now time.Time) time.Time {
	phase := BoundaryPhaseFor(s.phaseSeed, freq, command)
	if phase == 0 {
		return CurrentBoundary(freq, now)
	}
	return CurrentBoundary(freq, now.Add(-phase)).Add(phase)
}

// CurrentBoundary returns the most recent wall-clock boundary (UTC) for freq at
// or before now: the most recent ten-minute mark (:00, :10, …), quarter hour,
// half hour (:00 or :30), the top of the hour, midnight, or the most recent
// Sunday midnight. Returns the zero time for an unknown frequency.
func CurrentBoundary(freq string, now time.Time) time.Time {
	now = now.UTC()
	switch freq {
	case "ten_minutely":
		return time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), (now.Minute()/10)*10, 0, 0, time.UTC)
	case "quarter_hourly":
		return time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), (now.Minute()/15)*15, 0, 0, time.UTC)
	case "half_hourly":
		return time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), (now.Minute()/30)*30, 0, 0, time.UTC)
	case "hourly":
		return time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), 0, 0, 0, time.UTC)
	case "twice_daily":
		return time.Date(now.Year(), now.Month(), now.Day(), (now.Hour()/12)*12, 0, 0, 0, time.UTC)
	case "daily":
		return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	case "weekly":
		day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		return day.AddDate(0, 0, -int(day.Weekday())) // Weekday: Sunday == 0
	default:
		return time.Time{}
	}
}

// NextBoundary returns the next time freq will fire strictly after now, used
// for the "next due" column in view_scheduled.
func NextBoundary(freq string, now time.Time) time.Time {
	cur := CurrentBoundary(freq, now)
	switch freq {
	case "ten_minutely":
		return cur.Add(10 * time.Minute)
	case "quarter_hourly":
		return cur.Add(15 * time.Minute)
	case "half_hourly":
		return cur.Add(30 * time.Minute)
	case "hourly":
		return cur.Add(time.Hour)
	case "twice_daily":
		return cur.Add(12 * time.Hour)
	case "daily":
		return cur.AddDate(0, 0, 1)
	case "weekly":
		return cur.AddDate(0, 0, 7)
	default:
		return time.Time{}
	}
}

// Scheduler owns the persisted set of scheduled tasks for one agent.
type Scheduler struct {
	path string
	mu   sync.Mutex
	// phaseSeed staggers this agent's boundaries against the shared UTC grid.
	// Empty means no phase (the old lock-step behaviour), which is what the
	// REPL and tests want; LoadScheduler derives it from the agent directory.
	phaseSeed string
	tasks     []ScheduledTask
	// fileMod is the task file's mtime as of the last load or save. A running
	// worker re-reads the file when it moves, so a hand edit takes effect
	// without a relaunch; zero means no file has been seen.
	fileMod time.Time
}

// LoadScheduler reads the scheduler state at path. A missing file yields an
// empty scheduler with no error.
func LoadScheduler(path string) (*Scheduler, error) {
	s := &Scheduler{path: path}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scheduler: read %s: %w", path, err)
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &s.tasks); err != nil {
			return nil, fmt.Errorf("scheduler: parse %s: %w", path, err)
		}
	}
	// The state file wins where it has an entry; a task file still carrying an
	// embedded last_run (every agent, before this split) keeps it. Without
	// that fallback the first load after deploy would read every task as never
	// run and stampede the whole schedule at once across the fleet.
	if state := loadState(path); len(state) > 0 {
		for i := range s.tasks {
			if ts, ok := state[s.tasks[i].ID]; ok {
				s.tasks[i].LastRun = ts
			}
		}
	}
	s.fileMod = fileModTime(path)

	return s, nil
}

// fileModTime is path's mtime, or zero when it cannot be read.
func fileModTime(path string) time.Time {
	fi, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}

	return fi.ModTime()
}

// reloadIfChangedLocked re-reads the task file when its mtime has moved since
// the last load or save, so tasks an operator adds by hand reach a running
// worker. Without it the file was read once at startup: on 2026-10-29/30 five
// crafts and four delivers sat unrun for two days on workers that had not
// restarted. Run times are kept by task id from memory, then the state file;
// a task new to the file has none and is due at once. A file that cannot be
// read or parsed leaves the current schedule untouched -- a half-saved edit
// must never wipe it. Caller holds s.mu.
func (s *Scheduler) reloadIfChangedLocked() {
	if s.path == "" {
		return
	}
	mod := fileModTime(s.path)
	if mod.IsZero() || mod.Equal(s.fileMod) {
		return
	}
	raw, err := os.ReadFile(s.path) // #nosec G304 -- derived from the agent id we were launched with
	if err != nil {
		return
	}
	var tasks []ScheduledTask
	if err := json.Unmarshal(raw, &tasks); err != nil {
		return
	}
	known := make(map[int]time.Time, len(s.tasks))
	for _, t := range s.tasks {
		known[t.ID] = t.LastRun
	}
	state := loadState(s.path)
	for i := range tasks {
		if ts, ok := known[tasks[i].ID]; ok {
			tasks[i].LastRun = ts
		} else if ts, ok := state[tasks[i].ID]; ok {
			tasks[i].LastRun = ts
		}
	}
	s.tasks = tasks
	s.fileMod = mod
}

// Add validates and appends a new task. With run-immediately semantics the
// caller runs the command at add time, so LastRun is stamped to now: the task
// will not fire again until the next boundary. Persists before returning.
func (s *Scheduler) Add(freq, command string, now time.Time) (ScheduledTask, error) {
	freq = NormalizeFrequency(freq)
	command = strings.TrimSpace(command)
	if !ValidFrequencies[freq] {
		return ScheduledTask{}, fmt.Errorf("unknown frequency %q (want ten_minutely, quarter_hourly, half_hourly, hourly, twice_daily, daily, or weekly; short forms 10m 15m 30m 1h 12h 1d 1w)", freq)
	}
	if command == "" {
		return ScheduledTask{}, fmt.Errorf("empty command")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.reloadIfChangedLocked()
	for _, t := range s.tasks {
		if t.Frequency == freq && t.Command == command {
			return ScheduledTask{}, fmt.Errorf("duplicate of scheduled task #%d (%s): %s", t.ID, freq, command)
		}
	}
	task := ScheduledTask{
		ID:        s.nextIDLocked(),
		Frequency: freq,
		Command:   command,
		CreatedAt: now.UTC(),
		LastRun:   now.UTC(),
	}
	s.tasks = append(s.tasks, task)
	if err := s.saveLocked(); err != nil {
		s.tasks = s.tasks[:len(s.tasks)-1]
		return ScheduledTask{}, err
	}
	return task, nil
}

// RetireCovered removes every task that another task of the SAME command
// already covers, and returns what it removed. Keeping the covered one buys
// nothing: its every firing coincides with the finer task's, in the same
// scheduler pass, so it is a duplicate run of an identical command.
//
// This is the other half of the seeding guard. That one refuses to ADD a task
// something already covers; this one retires a task that a NEWLY ADDED finer
// task has just made redundant. Without it, changing a role's cadence silently
// accumulates residue: raising `resident` to ten_minutely leaves every agent's
// old hourly update_market in place, and moving an agent between roles leaves
// the old role's coarser entries behind (miner-2 carried both a daily and an
// hourly kb_update after graduating out of the unlock pool).
//
// Retiring is safe for hand-added tasks too, because coverage is defined per
// command: a coarser entry for the same command has no firing of its own to
// lose. Frequencies that merely look coarser are NOT retired — ten_minutely and
// quarter_hourly do not cover each other, so both survive.
func (s *Scheduler) RetireCovered() []ScheduledTask {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reloadIfChangedLocked()

	covered := func(t ScheduledTask) bool {
		for _, o := range s.tasks {
			if o.ID == t.ID || o.Command != t.Command || o.Frequency == t.Frequency {
				continue
			}
			if Covers(o.Frequency, t.Frequency) {
				return true
			}
		}
		return false
	}
	var dropped []ScheduledTask
	kept := s.tasks[:0:0]
	for _, t := range s.tasks {
		if covered(t) {
			dropped = append(dropped, t)

			continue
		}
		kept = append(kept, t)
	}
	if len(dropped) == 0 {
		return nil
	}
	s.tasks = kept
	_ = s.saveLocked()

	return dropped
}

// Remove deletes the task with the given id, persisting the change. Returns
// false if no such task exists.
func (s *Scheduler) Remove(id int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reloadIfChangedLocked()
	for i, t := range s.tasks {
		if t.ID == id {
			s.tasks = append(s.tasks[:i], s.tasks[i+1:]...)
			_ = s.saveLocked()
			return true
		}
	}
	return false
}

// List returns a copy of the scheduled tasks, ordered by id.
func (s *Scheduler) List() []ScheduledTask {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reloadIfChangedLocked()
	out := make([]ScheduledTask, len(s.tasks))
	copy(out, s.tasks)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Due returns the tasks whose current period boundary is newer than their last
// run — i.e. they are owed a run as of now. It does not mutate state.
func (s *Scheduler) Due(now time.Time) []ScheduledTask {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reloadIfChangedLocked()
	return s.dueLocked(now)
}

func (s *Scheduler) dueLocked(now time.Time) []ScheduledTask {
	var due []ScheduledTask
	for _, t := range s.tasks {
		if s.phasedBoundary(t.Frequency, t.Command, now).After(t.LastRun) {
			due = append(due, t)
		}
	}
	return due
}

// checkDue returns the tasks owed a run as of now and stamps their LastRun to
// now (collapsing any number of missed boundaries into a single run), then
// persists. The caller is responsible for actually running the returned
// commands.
func (s *Scheduler) checkDue(now time.Time) []ScheduledTask {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reloadIfChangedLocked()
	due := s.dueLocked(now)
	if len(due) == 0 {
		return nil
	}
	dueIDs := make(map[int]bool, len(due))
	for _, t := range due {
		dueIDs[t.ID] = true
	}
	for i := range s.tasks {
		if dueIDs[s.tasks[i].ID] {
			s.tasks[i].LastRun = now.UTC()
		}
	}
	// State only: the task list did not change, and rewriting it here is what
	// kept every agent's schedule.json permanently dirty.
	_ = s.saveStateLocked()

	return due
}

// StartLoop runs the scheduler in a background goroutine until ctx is
// cancelled. It performs an immediate catch-up pass (logging any backfill),
// then fires due tasks at each tick. run executes one task; it is invoked under
// execMu so scheduled commands never interleave with foreground REPL commands.
// nowFn supplies the current time (injectable for tests).
func (s *Scheduler) StartLoop(ctx context.Context, interval time.Duration, execMu *sync.Mutex, run func(ScheduledTask), nowFn func() time.Time) {
	go func() {
		s.fire(execMu, run, nowFn(), true) // startup catch-up
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.fire(execMu, run, nowFn(), false)
			}
		}
	}()
}

// fire runs every task due as of now, collapsing missed boundaries to one run
// each. On the startup pass it announces how many missed tasks it's backfilling.
func (s *Scheduler) fire(execMu *sync.Mutex, run func(ScheduledTask), now time.Time, startup bool) {
	due := s.checkDue(now)
	if len(due) == 0 {
		return
	}
	if startup {
		fmt.Printf("\r⏰ backfilling %d missed scheduled task(s)\n", len(due))
	}
	for _, t := range due {
		execMu.Lock()
		run(t)
		execMu.Unlock()
	}
}

// nextIDLocked returns one past the current maximum id. Caller holds s.mu.
func (s *Scheduler) nextIDLocked() int {
	maxID := 0
	for _, t := range s.tasks {
		if t.ID > maxID {
			maxID = t.ID
		}
	}
	return maxID + 1
}

// SchedulerStatePath is where a schedule's run timestamps live: a sibling of
// the task file, named <base>-state.json.
//
// last_run is runtime state and the task list is configuration, and keeping
// them in one file meant checkDue rewrote the whole task list several times a
// minute just to move a timestamp. Across 169 workers that left 161 tracked
// schedule.json files permanently dirty, which buries real changes and makes
// `git add -A` a hazard. Splitting them lets the task file be committed and
// the timestamps be ignored.
func SchedulerStatePath(taskPath string) string {
	ext := filepath.Ext(taskPath)

	return strings.TrimSuffix(taskPath, ext) + "-state" + ext
}

// loadState reads the run timestamps, keyed by task id. A missing or corrupt
// file yields an empty map: the timestamps are a cache of when things ran, and
// losing them must never lose the task list. The cost of a lost state file is
// one extra run per task, which is why it fails open.
func loadState(taskPath string) map[int]time.Time {
	out := map[int]time.Time{}
	raw, err := os.ReadFile(SchedulerStatePath(taskPath)) // #nosec G304 -- derived from the agent id we were launched with
	if err != nil || len(raw) == 0 {
		return out
	}
	var byID map[string]time.Time
	if err := json.Unmarshal(raw, &byID); err != nil {
		return out
	}
	for k, v := range byID {
		if id, err := strconv.Atoi(k); err == nil {
			out[id] = v
		}
	}

	return out
}

// saveStateLocked writes only the run timestamps. Caller holds s.mu.
func (s *Scheduler) saveStateLocked() error {
	byID := make(map[string]time.Time, len(s.tasks))
	for _, t := range s.tasks {
		if !t.LastRun.IsZero() {
			byID[strconv.Itoa(t.ID)] = t.LastRun.UTC()
		}
	}
	data, err := json.MarshalIndent(byID, "", "  ")
	if err != nil {
		return fmt.Errorf("scheduler: marshal state: %w", err)
	}

	return writeAtomic(SchedulerStatePath(s.path), data)
}

// writeAtomic replaces path with data via a temp file and rename.
func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("scheduler: create dir: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil { // #nosec G306 -- operator-readable by design
		return fmt.Errorf("scheduler: write: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("scheduler: replace: %w", err)
	}

	return nil
}

// saveLocked writes the task list to disk atomically. Caller holds s.mu.
func (s *Scheduler) saveLocked() error {
	// LastRun is deliberately dropped here: it lives in the state file, and
	// writing it back would restore the per-tick churn this split removes.
	cfg := make([]ScheduledTask, len(s.tasks))
	copy(cfg, s.tasks)
	for i := range cfg {
		cfg[i].LastRun = time.Time{}
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("scheduler: marshal: %w", err)
	}
	if err := writeAtomic(s.path, data); err != nil {
		return err
	}
	s.fileMod = fileModTime(s.path)

	return s.saveStateLocked()
}
