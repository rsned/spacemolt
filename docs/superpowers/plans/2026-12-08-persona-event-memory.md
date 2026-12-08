# Persona Event Memory Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Give persona pilots a fading memory of what other fleet pilots did to them, fed by staged events in shadow mode, shown as up to three true lines in the prompt.

**Architecture:** A new package `pkg/persona/memory` owns an append-only sqlite event store, a pure recall function that turns events into template lines at call time, a standing count, and a deterministic stager outcome. The persona service opens the store, stages encounters in shadow mode, and passes recalled lines to `render.Situation.Memory`. Two `cmd/persona` subcommands add and inspect events.

**Tech Stack:** Go 1.24+, `modernc.org/sqlite` (already a dependency), existing `pkg/persona` packages.

**Spec:** `docs/superpowers/specs/2026-12-08-persona-event-memory-design.md`

## Global Constraints

- Work in a git worktree created from `main`. The main checkout holds trial values in `data/personas/` and `data/agents/*/persona.yaml` that fail the pre-commit hook; the worktree has the shipped values and passes it.
- Commit explicit paths only. Never `git add -A`. Do not push or merge; the operator decides.
- `go build ./...`, `go test ./pkg/persona/... ./cmd/persona/...` and `golangci-lint run ./pkg/persona/... ./cmd/persona/...` pass before each commit, with no new lint findings.
- Binaries go in `bin/`. No new module dependencies.
- No memory line may contain a calendar date; time is relative only.
- Grade is fixed by event kind in code. No model call anywhere in this plan.
- Nothing in this plan sends anything to the game or changes a move, toll or fight.
- Staged rows (`staged = 1`) are read only when the service mode is `shadow`.
- Rendered prompt stays within `render.MaxTokens` (1300).
- Shipped config has `memory.enabled: false` and `memory.stage.enabled: false`.
- A fleet pilot id in an event must have a persona file and must not be in `enroll.Denylist`. A party may instead be an outside player, written `player:<game player id>` with a stored name; every row has at least one fleet party.
- A staged row never has an outside party. No threat, taunt or insult toward an outside player may result from memory; the existing outside-player guard is not weakened.
- An outside player's name never appears in the decision log; it is replaced by `Hasher.ID` output.
- Commit messages end with `Co-Authored-By: Claude Fable 5.2 <noreply@anthropic.com>`.

## Review Focus

- An event dated in the future (operator `--at` typo, clock skew): recall and standing ignore it. Test in Task 2.
- A group encounter (3 against 2, 5 against 1): every pilot involved gets one merged line, and counts are per encounter, not per row. Tests in Tasks 2 and 6.
- An outside player as a party: the line names them, the decision log does not, staged rows with them are refused, and hostile replies toward them are still dropped. Tests in Tasks 1, 2, 5 and 6.
- A pair with events in both directions on the same day (pirate tolled merchant, merchant shot back): each line is phrased for the right side. Test in Task 2.
- Hundreds of events between one pair: recall still returns at most `max` lines and the store query is bounded by the 180-day window. Tests in Tasks 1 and 2.
- `memory.db` missing, locked or unreadable while the service runs: the service logs once and the pilot speaks without memory; speech is never blocked. Test in Task 5.
- A present pilot with no persona name, or an event in a system the knowledge DB does not know: the line uses the pilot id and omits the place. Test in Task 2.

## File Structure

- Create `pkg/persona/memory/event.go`: kinds, grades, `Event`.
- Create `pkg/persona/memory/store.go`: sqlite store.
- Create `pkg/persona/memory/recall.go`: windows, templates, `Recall`, `StandingOf`.
- Create `pkg/persona/memory/stage.go`: `StageOutcome`.
- Create `pkg/persona/service/memory.go`: service glue (lines for a pilot, place names, stager loop).
- Create `cmd/persona/memory.go`: `remember` and `memory` subcommands.
- Modify `pkg/persona/render/render.go`, `pkg/persona/service/{config,open,service,shadow}.go`, `pkg/persona/declog/{log.go,record.schema.json}`, `pkg/persona/review/templates/list.html`, `cmd/persona/main.go`, `data/personas/config.yaml`.

---

### Task 1: Event kinds and store

**Files:**
- Create: `pkg/persona/memory/event.go`, `pkg/persona/memory/store.go`
- Test: `pkg/persona/memory/store_test.go`

**Interfaces:**
- Produces:

```go
type Kind string
const (
    TollPaid    Kind = "toll_paid"
    TollRefused Kind = "toll_refused"
    FiredOn     Kind = "fired_on"
    StoodGround Kind = "stood_ground"
    GangedUp    Kind = "ganged_up"
    Warned      Kind = "warned"
    Rescued     Kind = "rescued"
    ShipLost    Kind = "ship_lost"
)
type Grade int
const ( Regular Grade = iota; Core )
const OutsidePrefix = "player:"
func IsOutside(id string) bool // has OutsidePrefix
const CreaturePrefix, HazardPrefix = "creature:", "hazard:"
func IsThing(id string) bool   // has CreaturePrefix or HazardPrefix; a danger of the world, not a person
func GradeOf(k Kind) (Grade, bool) // TollPaid, TollRefused: Regular; the rest: Core; unknown: false
func Kinds() []Kind                // the eight, in the order above

type Event struct {
    ID, Encounter string
    At            time.Time
    Kind          Kind
    Actor, Target string // fleet pilot id, or OutsidePrefix + game player id
    ActorName, TargetName string // name at the time; set for outside parties
    SystemID, POIID string
    Amount        int
    Staged        bool
    Source        string // "operator" | "stager" | "worker"
}

type Store struct{ /* db *sql.DB */ }
func Open(path string) (*Store, error) // creates the file and table if absent
func (s *Store) Close() error
// Append writes evs in one transaction. An empty ID is filled with a new
// time-sortable id; an empty Encounter is set to the first event's ID.
// Rejects an unknown Kind, empty Actor/Target, Actor == Target, zero At,
// both parties outside, an outside party with no name, Staged with an
// outside party, a thing (creature/hazard) as Target, a thing Actor with
// no ActorName, and a row with no fleet pilot in it.
func (s *Store) Append(evs ...Event) error

type Query struct {
    Pilots        []string  // either party is one of these (required)
    Others        []string  // the other party is one of these; nil = anyone
    Since         time.Time // At >= Since
    Until         time.Time // At <= Until; zero = no bound
    IncludeStaged bool
    Source        string    // "" = any
}
func (s *Store) Events(q Query) ([]Event, error) // oldest first
```

- Table: `events(id TEXT PRIMARY KEY, encounter TEXT NOT NULL, at INTEGER NOT NULL, kind TEXT NOT NULL, actor TEXT NOT NULL, target TEXT NOT NULL, actor_name TEXT NOT NULL DEFAULT '', target_name TEXT NOT NULL DEFAULT '', system_id TEXT NOT NULL DEFAULT '', poi_id TEXT NOT NULL DEFAULT '', amount INTEGER NOT NULL DEFAULT 0, staged INTEGER NOT NULL DEFAULT 0, source TEXT NOT NULL DEFAULT '')`, `at` in Unix nanoseconds, indexes on `(actor, at)` and `(target, at)`.

- [ ] **Step 1: Write the failing tests** in `store_test.go` using `Open(filepath.Join(t.TempDir(), "memory.db"))`:
  - `TestGradeOf`: `toll_paid` and `toll_refused` are `Regular`; `fired_on`, `stood_ground`, `ganged_up`, `warned`, `rescued` are `Core`; `GradeOf("nope")` returns `false`; `ship_lost` is `Core`; `len(Kinds()) == 8`.
  - `TestAppendAndEvents`: append `toll_paid` pirate-2→trader-1 and `fired_on` pirate-4→trader-5; `Events(Query{Pilots: []string{"trader-1"}})` returns one event with a non-empty ID and `Encounter == ID`; with `Others: []string{"pirate-4"}` returns none.
  - `TestAppendEncounterShared`: one `Append` of `toll_refused` and `fired_on` gives both rows the first row's ID as `Encounter`.
  - `TestAppendRejects`: unknown kind, actor == target, empty target, zero `At` each return an error and write nothing.
  - `TestAppendOutside`: `fired_on` from `player:abc123` (ActorName "Vexx") on trader-1 is stored and read back with its name; the same row with `Staged: true`, with an empty `ActorName`, or with a `player:` target as well, is rejected.
  - `TestAppendThing`: `ship_lost` from `creature:molt_leviathan` (ActorName "a Molt Leviathan") on explorer-8 and from `hazard:radiation` ("radiation") are stored, also with `Staged: true`; a thing as `Target`, or a thing actor with no name, is rejected.
  - `TestEventsStagedAndWindow`: a staged row is returned only with `IncludeStaged: true`; `Since` and `Until` bound the result; `Source: "stager"` filters.
  - `TestEventsManyRowsBounded`: append 500 `toll_paid` rows over 400 days; `Events` with `Since: now-180d` returns only rows inside the window, oldest first.
- [ ] **Step 2: Run** `go test ./pkg/persona/memory/` and see the build fail on the missing package.
- [ ] **Step 3: Implement** `event.go` and `store.go` to the interfaces above. IDs follow `declog.NewID` (reuse it).
- [ ] **Step 4: Run** `go test ./pkg/persona/memory/` and see PASS; run `golangci-lint run ./pkg/persona/memory/`.
- [ ] **Step 5: Commit** `pkg/persona/memory/` with message `persona/memory: event kinds and sqlite store`.

---

### Task 2: Recall and standing

**Files:**
- Create: `pkg/persona/memory/recall.go`
- Test: `pkg/persona/memory/recall_test.go`

**Interfaces:**
- Consumes: `Event`, `Kind`, `GradeOf` from Task 1.
- Produces:

```go
type Windows struct {
    Specific        time.Duration // regular event shown specifically: 72h
    SpecificRefused time.Duration // same, for toll_refused: 168h
    Pattern         time.Duration // regular event still counted: 336h
    CoreDetail      time.Duration // core event with place and when: 720h
    CoreKeep        time.Duration // core event kept at all: 4320h
}
func DefaultWindows() Windows

type Names struct {
    Pilot func(id string) string       // "" falls back to the id
    Place func(systemID string) string // "" omits the place
}
// Recall returns at most max lines about what pilot remembers, from evs
// (any order; events not involving pilot, or dated after now, are ignored).
func Recall(evs []Event, pilot string, now time.Time, w Windows, n Names, max int) []Line

// Line is one remembered line. OutsideNames are the outside players' names
// that appear in Text, so a caller can redact them.
type Line struct {
    Text         string
    OutsideNames []string
}

type Counts struct{ TollsPaid, TollsRefused, Core int }
type Standing struct{ Done, Received Counts } // Done: a "mine" pilot was the actor
// StandingOf counts events between the mine set and everyone else in evs:
// regular kinds within w.Pattern, core kinds within w.CoreKeep, none after now.
func StandingOf(evs []Event, mine func(id string) bool, now time.Time, w Windows) Standing
```

**Recall rules** (these fix the output; the tests pin them):

- Group encounters: rows sharing `Encounter` and `Kind` are one event with several actors and/or targets. Merge them before anything else. In a line for a target, `{A}` is the first actor in id order, followed by ` and one other` or ` and N others` (N spelled) when there are more. In a line for an actor, `You` becomes `You and one other` / `You and N others` when there were fellow actors, and `{T}` is the first target in id order plus the same suffix for further targets. A pilot is on one side of a merged event only.
- A merged event belongs to the group of its first other-side pilot in id order. All counts (`c7`, `c14`, standing) count merged events, never rows. The amount is taken from any one row, never summed.
- Group by the other pilot. `{A}` is the actor's name, `{T}` the target's: the row's stored `ActorName`/`TargetName` when set (outside players), otherwise `Names.Pilot`. The tests below compare `Line.Text`.
- When words by age: under 24h "today"; under 48h "yesterday"; under 7 days "N days ago" (N = whole days); under 14 days "last week"; otherwise "N weeks ago" (N = whole weeks). Numbers up to twelve are spelled ("three days ago"); above that, digits.
- Core event, age ≤ `CoreDetail`: specific template with ` at {place}` (dropped when `Names.Place` returns "") and the when words. Age ≤ `CoreKeep`: faded template ending "a while back". At most two core lines per other pilot, newest first.
- Regular events, per other pilot, one line at most, for the kind and direction with the newest event:
  - If the newest is within its specific window (`Specific`, or `SpecificRefused` for `toll_refused`): the fresh template.
  - Count `c7` = events of that kind and direction in the last 7 days and `c14` = in the last `Pattern`. If `c7 >= 2` append `; {c7} times this week`; else if `c14 >= 3` append `; {c14} times in the last two weeks`.
  - If the newest is outside its specific window but a count qualifies, use the pattern-only template with `this week` or `in the last two weeks`.
  - Otherwise no line.
  - A regular event whose `Encounter` matches a core line being shown for that pilot is not used as the fresh event (it still counts).
- `toll_refused` uses the "let it go"/"got away with it" wording only when no `fired_on` row shares its `Encounter`.
- Amounts print with a thousands comma: `1,000 cr`. An amount of 0 drops ` of {amount} cr`.
- Order: all core lines newest first, then regular lines newest first; truncate to `max`. Every line ends with a full stop.

**Templates** (operator-read content; `[place]` = ` at {place}` when known):

| Kind | Side | Fresh / specific | Faded or pattern-only |
|---|---|---|---|
| toll_paid | target | `{A} took a toll of {amount} cr off you {when}` | `{A} has taken a toll off you {n} times {window}` |
| toll_paid | actor | `You took a toll of {amount} cr off {T} {when}` | `You have taken a toll off {T} {n} times {window}` |
| toll_refused | target | `You refused {A}'s toll {when} and got away with it` (with fire: `You refused {A}'s toll {when}`) | `You have refused {A}'s toll {n} times {window}` |
| toll_refused | actor | `{T} refused your toll {when} and you let it go` (with fire: `{T} refused your toll {when}`) | `{T} has refused your toll {n} times {window}` |
| fired_on | target | `{A} shot you up[place] {when}` | `{A} shot you up a while back` |
| fired_on | actor | `You shot up {T}[place] {when}` | `You shot up {T} a while back` |
| stood_ground | actor | `You stood your ground against {T}[place] {when}` | `You stood your ground against {T} a while back` |
| stood_ground | target | `{A} stood up to you[place] {when}` | `{A} stood up to you a while back` |
| ganged_up | target | `{A} and others cornered you[place] {when}` | `{A} and others cornered you a while back` |
| ganged_up | actor | `You and others cornered {T}[place] {when}` | `You and others cornered {T} a while back` |
| warned | target | `{A} warned you off trouble[place] {when}` | `{A} warned you off trouble a while back` |
| warned | actor | `You warned {T} off trouble[place] {when}` | `You warned {T} off trouble a while back` |
| rescued | target | `{A} got you out of trouble[place] {when}` | `{A} got you out of trouble a while back` |
| rescued | actor | `You got {T} out of trouble[place] {when}` | `You got {T} out of trouble a while back` |
| ship_lost | target | `You lost your ship to {A}[place] {when}` | `You lost your ship to {A} a while back` |
| ship_lost | actor | `You destroyed {T}'s ship[place] {when}` | `You destroyed {T}'s ship a while back` |

- [ ] **Step 1: Write the failing tests** in `recall_test.go`. Use `now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)`, names `pirate-2`→"Roland Redbeard", `pirate-4`→"Gillian Greybeard", `trader-1`→"Marcus", place `treasure_cache`→"Treasure Cache", `DefaultWindows()`, max 3 unless stated.
  - `TestRecallFreshToll`: one `toll_paid` pirate-2→trader-1, amount 1000, 30h old. For trader-1: `["Roland Redbeard took a toll of 1,000 cr off you yesterday."]`. For pirate-2: `["You took a toll of 1,000 cr off Marcus yesterday."]`.
  - `TestRecallPatternWeek`: four `toll_paid` at 30h, 54h, 78h, 102h. trader-1 sees `"Roland Redbeard took a toll of 1,000 cr off you yesterday; four times this week."`.
  - `TestRecallPatternTwoWeeks`: three `toll_paid` at 30h, 9 days, 12 days. Suffix is `; three times in the last two weeks`.
  - `TestRecallPatternOnly`: three `toll_paid` at 5, 8 and 11 days. trader-1 sees `"Roland Redbeard has taken a toll off you three times in the last two weeks."`.
  - `TestRecallSingleOldRegularGone`: one `toll_paid` 5 days old returns no lines; one 15 days old returns no lines.
  - `TestRecallRefusedWindows`: `toll_refused` pirate-2→trader-1, 5 days old, lone encounter. trader-1: `"You refused Roland Redbeard's toll five days ago and got away with it."`; pirate-2: `"Marcus refused your toll five days ago and you let it go."`.
  - `TestRecallRefusalWithFire`: `toll_refused` and `fired_on` in one encounter, 30h old, system `treasure_cache`. trader-1 sees exactly `["Roland Redbeard shot you up at Treasure Cache yesterday."]`.
  - `TestRecallCoreStages`: `fired_on` 10 days old → `"... shot you up at Treasure Cache last week."`; 20 days → `"... two weeks ago."`; 60 days → `"Roland Redbeard shot you up a while back."`; 181 days → no line.
  - `TestRecallOrderAndCap`: core from pirate-4 (40 days), fresh toll from pirate-2 (30h), core from pirate-2 (3 days), max 2 → the two core lines, newest first. With three core events from pirate-2 only two appear.
  - `TestRecallBothDirections`: `toll_paid` pirate-2→trader-1 at 30h and `stood_ground` trader-1→pirate-2 at 20h, place known. trader-1 sees `"You stood your ground against Roland Redbeard at Treasure Cache today."` then the toll line; pirate-2 sees `"Marcus stood up to you at Treasure Cache today."` then `"You took a toll of 1,000 cr off Marcus yesterday."`.
  - `TestRecallGroupEncounter`: one encounter, `fired_on`, actors pirate-2, pirate-3 ("Bartleby Bluebeard"), pirate-4, target trader-1, 30h old, known place (three rows). trader-1 sees exactly `["Roland Redbeard and two others shot you up at Treasure Cache yesterday."]`. pirate-3 sees `["You and two others shot up Marcus at Treasure Cache yesterday."]`. With targets trader-1 and trader-5 ("Preston Price") and one actor pirate-2, pirate-2 sees `"You shot up Marcus and one other at Treasure Cache yesterday."`.
  - `TestRecallGroupCountsEncounters`: two `toll_paid` encounters this week, each with three pirates on trader-1 at 1,000 cr: the line reads `took a toll of 1,000 cr off you ...; two times this week` (not six, not 3,000), and `StandingOf` for trader-1 gives `Received.TollsPaid == 2`.
  - `TestRecallOutsidePlayer`: `fired_on` from `player:abc123` named "Vexx" on trader-1, 30h old, known place. trader-1 sees `Text == "Vexx shot you up at Treasure Cache yesterday."` with `OutsideNames == ["Vexx"]`; a line about a fleet pilot has empty `OutsideNames`. `StandingOf` with `mine = trader-1` counts it in `Received.Core`.
  - `TestRecallShipLostToThing`: `ship_lost` from `creature:molt_leviathan` named "a Molt Leviathan" on trader-1 in a system named "Kitalpha", 8 days old: `Text == "You lost your ship to a Molt Leviathan at Kitalpha last week."` with empty `OutsideNames`; at 60 days: `"You lost your ship to a Molt Leviathan a while back."`. From `hazard:radiation` named "radiation", 30h old: `"You lost your ship to radiation at Kitalpha yesterday."`.
  - `TestRecallFutureIgnored`: an event one hour after `now` yields no line and no count.
  - `TestRecallFallbacks`: `Names.Pilot` returning "" yields the id in the line; unknown system omits ` at ...`; amount 0 yields `"... took a toll off you yesterday."`.
  - `TestRecallManyEvents`: 300 `toll_paid` over 14 days returns one line, and the count in it is digits (e.g. `150 times this week`).
  - `TestRecallNoDates`: across all cases above, no line matches `\b20\d\d\b` or a month name.
  - `TestStandingOf`: tolls paid at 1, 5, 13 and 20 days, one refusal at 2 days, `fired_on` at 100 and 200 days, pirate-2→trader-1. `mine = trader-1` gives `Received{TollsPaid: 3, TollsRefused: 1, Core: 1}` and zero `Done`; `mine = pirate-2` gives the same numbers in `Done`. With `mine` matching both trader-1 and trader-5 the counts sum.
- [ ] **Step 2: Run** `go test ./pkg/persona/memory/` and see the new tests fail to compile.
- [ ] **Step 3: Implement** `recall.go`. Keep templates in one table keyed by kind and side.
- [ ] **Step 4: Run** `go test ./pkg/persona/memory/` and see PASS; lint the package.
- [ ] **Step 5: Commit** `pkg/persona/memory/recall.go pkg/persona/memory/recall_test.go` with message `persona/memory: recall lines and standing counts`.

---

### Task 3: Stager outcome

**Files:**
- Create: `pkg/persona/memory/stage.go`
- Test: `pkg/persona/memory/stage_test.go`

**Interfaces:**
- Produces:

```go
type StageWeights struct{ Paid, Refused, RefusedFired float64 }
func DefaultStageWeights() StageWeights // 0.7, 0.2, 0.1
// StageOutcome returns the kinds of one staged encounter, chosen by a
// SHA-256 hash of "pirate|merchant|day" mapped onto the weights
// (normalised by their sum): {TollPaid}, {TollRefused}, or
// {TollRefused, FiredOn}. All-zero weights return nil.
func StageOutcome(pirate, merchant, day string, w StageWeights) []Kind
```

- [ ] **Step 1: Write the failing tests**:
  - `TestStageOutcomeDeterministic`: the same three inputs return the same result on repeated calls.
  - `TestStageOutcomeSingleWeight`: weights `{1,0,0}` always give `[toll_paid]`; `{0,1,0}` give `[toll_refused]`; `{0,0,1}` give `[toll_refused fired_on]`; `{0,0,0}` give nil.
  - `TestStageOutcomeSpread`: over days `2026-01-01`..`2026-12-31` for one pair with default weights, each of the three outcomes occurs, and `toll_paid` is the most frequent.
- [ ] **Step 2: Run** and see them fail to compile.
- [ ] **Step 3: Implement** `StageOutcome`: first 8 bytes of the hash as a `uint64`, divided by `math.MaxUint64`, against cumulative normalised weights.
- [ ] **Step 4: Run** `go test ./pkg/persona/memory/` and see PASS; lint.
- [ ] **Step 5: Commit** `pkg/persona/memory/stage.go pkg/persona/memory/stage_test.go` with message `persona/memory: deterministic staged-encounter outcome`.

---

### Task 4: Memory block in the prompt

**Files:**
- Modify: `pkg/persona/render/render.go` (`Situation`, `renderUser`)
- Test: `pkg/persona/render/render_test.go`, `pkg/persona/render/cohort_test.go`

**Interfaces:**
- Produces: `Situation.Memory []string`, rendered immediately after the present-pilot relationships and before the trigger, as:

```
What you remember of those here (true; add nothing to it):
- <line>
```

  Each line passes through `Sanitize`. An empty `Memory` renders nothing.

- [ ] **Step 1: Write the failing tests**:
  - `TestRenderMemory`: `baseInput(t)` with `Situation.Memory = []string{"Roland Redbeard took a toll of 1,000 cr off you yesterday; four times this week.", "Yancy Yellowbeard shot you up a while back."}` contains the header line once and both `- ` lines in order, after the last relationship line and before the trigger text.
  - `TestRenderNoMemory`: with `Memory` nil the prompt does not contain "What you remember".
  - In `cohort_test.go`, extend the worst-case render to add three memory lines of 110 characters each to every pilot and assert every prompt stays `<= MaxTokens`.
- [ ] **Step 2: Run** `go test ./pkg/persona/render/` and see the failures.
- [ ] **Step 3: Implement** the field and the block in `renderUser`.
- [ ] **Step 4: Run** `go test ./pkg/persona/render/` and see PASS; lint. If the cohort test exceeds `MaxTokens`, stop and report the figure; do not raise the limit.
- [ ] **Step 5: Commit** the three files with message `persona/render: remembered-events block`.

---

### Task 5: Service wiring, stager loop, decision log, review page

**Files:**
- Create: `pkg/persona/service/memory.go`
- Modify: `pkg/persona/service/config.go`, `open.go`, `service.go`, `shadow.go`; `pkg/persona/declog/log.go`, `pkg/persona/declog/record.schema.json`; `pkg/persona/review/templates/list.html`
- Test: `pkg/persona/service/memory_test.go`, `pkg/persona/service/service_test.go`, `pkg/persona/declog/declog_test.go`, `pkg/persona/review/review_test.go`

**Interfaces:**
- Consumes: Tasks 1 to 4.
- Produces:

```go
// config.go
type MemoryConfig struct {
    Enabled  bool
    MaxLines int            // default 3; valid 1..5
    Since    time.Time      // zero = no cutoff
    Windows  memory.Windows // default memory.DefaultWindows()
    Stage    StageConfig
}
type StageConfig struct {
    Enabled bool
    PerDay  int                 // default 1
    Toll    int                 // default 1000
    Weights memory.StageWeights // default memory.DefaultStageWeights()
}
// Config gains: Memory MemoryConfig
// YAML:
// memory:
//   enabled: false
//   max_lines: 3
//   since: ""                # RFC 3339
//   windows: {specific: 72h, specific_refused: 168h, pattern: 336h, core_detail: 720h, core_keep: 4320h}
//   stage: {enabled: false, per_day: 1, toll: 1000, weights: {paid: 0.7, refused: 0.2, refused_fired: 0.1}}

// service.go
// Deps gains: Memory *memory.Store // nil disables memory

// declog/log.go
// Decision gains: Memory []string `json:"memory,omitempty"`
```

- Validation in `Config.validate`: `MaxLines` outside 1..5 is an error when enabled; `since` that does not parse as RFC 3339 is an error; every window must be positive and `Specific <= Pattern`, `CoreDetail <= CoreKeep`; `Stage.Enabled` without `Enabled` is an error; `PerDay < 0` or `Toll < 0` is an error.
- `open.go`: when `cfg.Memory.Enabled`, open `<root>/personas/memory.db` with `memory.Open`; on error log `persona: memory disabled: %v` and leave `Deps.Memory` nil.
- `memory.go`:
  - `func (s *service) memoryLines(pilot string, others []string, here string, now time.Time) []memory.Line`: takes the pilot's current system id as a further argument `here`; nil when memory is off or the store is nil. Queries `Events{Pilots: {pilot}, Since: max(cfg.Memory.Since, now - CoreKeep), Until: now, IncludeStaged: s.shadow()}`, keeps the events whose other party is in `others` or is a thing (`memory.IsThing`) with `SystemID == here`, and calls `memory.Recall` with `MaxLines`. A query error is logged once (`logOnce("memory", ...)`) and returns nil.
  - `Names.Pilot` uses `s.names(id)`; `Names.Place` looks up `SELECT name FROM systems WHERE id = ?` on `s.d.KillDB`, cached in a map on the service; nil DB or no row returns "".
  - `func (s *service) stageEncounters(live map[string]bool, now time.Time)`: runs only when `s.shadow()`, memory and stage are enabled and the store is open. For each live, enabled pilot with `Archetype == "pirate"`, in id order, that is docked: collect live, enabled `Archetype == "merchant"` pilots docked at the same `POIID`. Skip the pirate if it already has `PerDay` staged encounters (distinct `Encounter`, `Source == "stager"`, actor = pirate) on the current UTC day. Take the first merchant in id order that has no stager encounter with this pirate today. Call `memory.StageOutcome(pirate, merchant, day, weights)` and append its kinds as one encounter: `Actor` pirate, `Target` merchant, `SystemID`/`POIID` from the pirate's presence, `Amount` = `Toll` for `toll_paid` else 0, `Staged: true`, `Source: "stager"`, `At: now`. Count each staged encounter in the tally under trigger kind `staged`.
- `service.go` `tick`: call `s.stageEncounters(live, now)` after presence is read and before triggers are run.
- `shadow.go` `runShadow`: after `sit := s.situation(...)`, set `sit.Memory = s.memoryLines(t.Pilot, others, pres.SystemID, now)` from the lines' `Text`, where `others` is `sit.Present`, plus `pl.rec.FleetSpeaker` when set and not already present, plus `memory.OutsidePrefix + <player id>` for each outside sender of the chat being answered (the raw ids the trigger carries before hashing). Copy the lines into every `declog.Decision` written for the trigger, with each `OutsideNames` entry replaced in the text by `s.d.Hasher.ID` of that player's id.
- `record.schema.json`: add optional `memory` (array of strings) to the decision record.
- `list.html`: under the output cell, when `.Memory` is non-empty, list the lines in a small muted block headed "remembered".

- [ ] **Step 1: Write the failing tests**:
  - `TestMemoryConfigDefaultsAndYAML` (service_test.go): `DefaultConfig().Memory` has `MaxLines 3`, default windows, `Stage{PerDay: 1, Toll: 1000}` with default weights, all disabled. A YAML with `memory: {enabled: true, max_lines: 2, since: "2026-12-10T00:00:00Z", stage: {enabled: true, per_day: 2, toll: 500}}` loads those values. `max_lines: 9`, `since: "tuesday"`, and `stage.enabled: true` with `enabled: false` each fail to load.
  - Extend `TestShippedConfigLoads`: `cfg.Memory.Enabled` and `cfg.Memory.Stage.Enabled` are false.
  - `TestShadowPromptCarriesMemory` (memory_test.go, using the existing shadow test harness in `service_test.go`): with a store holding a non-staged `toll_paid` pirate-2→trader-1 30h before the test clock, both pilots present in one system and memory enabled, a trigger for trader-1 produces a model request whose prompt contains `took a toll of 1,000 cr off you yesterday`, and the written decision has that line in `Memory`.
  - `TestShadowMemoryOutsideSender`: a non-staged `fired_on` from `player:abc123` ("Vexx") on trader-1, and an addressed chat trigger for trader-1 whose sender is player `abc123`: the prompt contains `Vexx shot you up`, the decision's `Memory` line does not contain `Vexx` and does contain the hashed id, and the existing outside-target guard rules still run on the reply (a reply containing an insult toward Vexx is dropped as before).
  - `TestShadowMemoryThingByPlace`: a `ship_lost` from `creature:molt_leviathan` on trader-1 in system `kitalpha`: a trigger for trader-1 while its presence is in `kitalpha` (nobody else present) has `You lost your ship to a Molt Leviathan` in the prompt; the same trigger with trader-1 in `treasure_cache` does not.
  - `TestShadowMemoryCutoff`: the same event with `Memory.Since` one hour after it gives a prompt without "What you remember".
  - `TestStagedIgnoredOutsideShadow`: a staged event is returned by `memoryLines` in shadow mode and not in count mode.
  - `TestMemoryStoreFailureDoesNotBlock`: with `Deps.Memory` set to a store that has been closed, a trigger still produces a decision with output, no memory lines, and exactly one logged `persona: memory` line across two triggers.
  - `TestStageEncounters`: pirate-2 and trader-1 and trader-5 docked at one POI, stage on, `PerDay 1`: one tick appends one encounter pirate-2→trader-1 with `Staged` true and `Source` "stager"; a second tick the same UTC day appends nothing; a tick on the next UTC day appends one more. With `PerDay 2` the second tick stages pirate-2→trader-5. An undocked pirate, a merchant at another POI, count mode, or stage disabled each append nothing.
  - `declog_test.go`: a decision with `Memory` set round-trips and validates against `record.schema.json`.
  - `review_test.go`: a decision with `Memory` set renders "remembered" and the line in the list page; one without does not render "remembered".
- [ ] **Step 2: Run** `go test ./pkg/persona/...` and see the new tests fail.
- [ ] **Step 3: Implement** config, open, `memory.go`, the two call sites, the decision field, the schema and the template.
- [ ] **Step 4: Run** `go build ./... && go test ./pkg/persona/...` and see PASS; run `golangci-lint run ./pkg/persona/...`.
- [ ] **Step 5: Commit** the files listed above with message `persona: event memory in shadow prompts, staged encounters, review display`.

---

### Task 6: Operator commands

**Files:**
- Create: `cmd/persona/memory.go`
- Modify: `cmd/persona/main.go` (register `remember` and `memory`)
- Test: `cmd/persona/memory_test.go`

**Interfaces:**
- Consumes: `memory.Open`, `Append`, `Events`, `Recall`, `StandingOf`, `GradeOf`; `spec.LoadPersona`; `enroll.Denylist`; `service.LoadConfig`.
- Produces:
  - `persona remember --root data --kind K --actor A --target T --system S [--poi P] [--amount N] [--at RFC3339] [--staged]`: `A` and `T` are one id or a comma-separated list; appends one row per actor and target pair in a single `Append` (one shared encounter) with `Source: "operator"`. A pilot named on both sides is rejected. A creature or hazard is given as `--actor creature:<type>` or `--actor hazard:<type>` with `--actor-name`, and is never a target. An outside player is given as `player:<id>` and needs `--actor-name` or `--target-name`; it is rejected with `--staged`, or when no fleet pilot is on the other side. to `<root>/personas/memory.db`; `--at` defaults to now. Exit 2 with a one-line reason on: unknown kind (list the valid ones), actor or target with no `persona.yaml` under `<root>/agents/<id>/`, actor or target in `enroll.Denylist`, actor == target, missing `--system`, `--at` in the future. Prints the stored event on success.
  - `persona memory --root data [--config path] --pilot P [--present a,b] [--staged=true]`: prints the lines `P` would see toward `--present` (default: everyone `P` has events with), then one standing row per other pilot and one per other crew (`Done` and `Received` counts). Uses the config's `since`, windows and `max_lines`; pilot names come from persona files; places are printed as system ids.
  - `persona memory --root data --list [--pilot P]`: prints raw events oldest first, one per line: time (RFC 3339), kind, actor, target, system, amount, `staged` marker, source.

- [ ] **Step 1: Write the failing tests** against `run([]string{...})` with a temp root holding minimal `persona.yaml` files for pirate-2 (crew blackbeard), trader-1 (crew compact) and craftsman-1:
  - `TestRememberAndList`: `remember --kind toll_paid --actor pirate-2 --target trader-1 --system treasure_cache --amount 1000` exits 0; `memory --list` output contains `toll_paid pirate-2 trader-1 treasure_cache 1000`.
  - `TestRememberRejects`: unknown kind, unknown pilot `nobody-1`, `craftsman-1` as target, actor == target, no `--system`, and `--at` one day ahead each exit 2 and leave the list empty.
  - `TestRememberGroup`: `--kind fired_on --actor pirate-2,pirate-4 --target trader-1` (add a pirate-4 persona file) writes two rows with one encounter id; `--actor pirate-2,trader-1 --target trader-1` exits 2.
  - `TestRememberOutside`: `--kind fired_on --actor player:abc123 --actor-name Vexx --target trader-1 --system treasure_cache` exits 0 and `memory --pilot trader-1` prints `Vexx shot you up`; the same with `--staged`, without `--actor-name`, or with `--target player:zzz` exits 2.
  - `TestRememberThing`: `--kind ship_lost --actor hazard:radiation --actor-name radiation --target trader-1 --system treasure_cache` exits 0 and `memory --pilot trader-1` prints `You lost your ship to radiation`; `--target creature:molt_leviathan` exits 2.
  - `TestMemoryShowsLinesAndStanding`: after a `remember --at` 30 hours ago, `memory --pilot trader-1` prints a line containing `took a toll of 1,000 cr off you yesterday` and a standing row for pirate-2 with one toll received; `--staged=false` hides an event added with `--staged`.
- [ ] **Step 2: Run** `go test ./cmd/persona/` and see the failures.
- [ ] **Step 3: Implement** the two subcommands and register them in the `commands` map.
- [ ] **Step 4: Run** `go build -o bin/persona ./cmd/persona && go test ./cmd/persona/` and see PASS; lint `./cmd/persona/...`.
- [ ] **Step 5: Commit** `cmd/persona/memory.go cmd/persona/memory_test.go cmd/persona/main.go` with message `persona: remember and memory operator commands`.

---

### Task 7: Shipped config and documentation

**Files:**
- Modify: `data/personas/config.yaml`, `docs/superpowers/specs/2026-12-03-agent-persona-layer-design.md`

- [ ] **Step 1: Add** to `data/personas/config.yaml`, after the `trade_leads` block, with a comment naming the spec, the shadow-only rule for staged events and the `since` cutoff:

```yaml
memory:
  enabled: false
  max_lines: 3
  since: ""
  stage: {enabled: false, per_day: 1, toll: 1000}
```

- [ ] **Step 2: Add** one paragraph to the persona layer design pointing at `2026-12-08-persona-event-memory-design.md` and listing `memory.db`, the `remember` and `memory` subcommands and the new decision field.
- [ ] **Step 3: Run** `go build ./... && go test ./pkg/persona/... ./cmd/persona/...` and `./bin/persona lint --root data`; all pass.
- [ ] **Step 4: Commit** the two files with message `persona: ship event memory config (off) and document it`.

## After the plan

Turning memory on for the trial (`memory.enabled`, `memory.stage.enabled` on disk, service restart) is an operator step outside this plan, done after the operator has read the Task 2 template table.
