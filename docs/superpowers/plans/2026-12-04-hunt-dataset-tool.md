# Hunt Dataset Tool Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `cmd/tools/hunt-dataset` turns the hunters' decision records into scored decisions, chat-format training examples with frozen train/validation/test splits, and a coverage report.

**Architecture:** A new package `pkg/huntdata` holds all logic as pure functions over records read from `data/agents/*/hunt-decisions/*.jsonl`: read and group by sortie, score each decision against its outcome, assign splits from a manifest, render examples, count coverage. `cmd/tools/hunt-dataset` is a thin flag-and-file wrapper. Nothing here touches the game, the fleet or a GPU.

**Tech Stack:** Go 1.24, standard library only. Record types come from `pkg/huntdecide`.

**Spec:** `docs/superpowers/specs/2026-12-04-hunt-model-training-design.md` (stages B and C), which extends the "Dataset tool (phase 6)" section of `docs/superpowers/specs/2026-11-21-hunt-decision-capture-design.md`.

## Global Constraints

- Training cutoff: records with `at` before `2026-11-24T16:27:00-08:00` are excluded. `at` is RFC 3339 with nanoseconds and a zone offset; compare as times, never as strings.
- Split by sortie, never by step. A sortie is in exactly one split.
- Test split is by time: sorties that start at or after the manifest's `test_from`. Validation is 1 in 10 of the remaining sorties by FNV-1a hash of `sortie_id`.
- Once a manifest exists, no sortie that started before its `frozen_at` ever changes split. Sorties that start after `frozen_at` get split `post_freeze`.
- The tool is deterministic: the same records and manifest give byte-identical output files. Sort by (sortie start time, sortie id, seq).
- Decision kinds handled: `provision`, `return`, `target`. An unknown kind is counted in the coverage report and skipped, not an error.
- A malformed JSON line is counted and skipped, not an error.
- Output goes under `data/hunt-dataset/` by default (`--out`); binaries go in `bin/`.
- `golangci-lint` clean; `go build ./...` and `go test ./...` pass.
- Freeze floor (operator, 2026-12-04): 500 explored decisions per kind. `--freeze` refuses below it unless `--force`.

## Review Focus

- A sortie with no `sortie_end` (still running, or the worker died): its decisions are scored where the step outcome exists, sortie-level scores are empty, and it is left out of every split until it ends.
- A `target` decision with no outcome record (246 of 2,424 in a two-day sample): no score, kept in coverage as `unscored`, never written as a training example.
- Records for one sortie spread over two day files (a sortie crossing midnight): grouped as one sortie.
- A decision whose chosen `option_id` is not among its options, or whose options list is empty: counted as `invalid`, skipped.
- Re-running after new records arrive with a frozen manifest: every pre-freeze sortie keeps its split.

---

### Task 1: Read records and group them by sortie

**Files:**
- Create: `pkg/huntdata/read.go`
- Test: `pkg/huntdata/read_test.go`

**Interfaces:**
- Produces:
  - `type Record struct { Type string; At time.Time; SortieID string; Seq int; Kind huntdecide.Kind; Phase string; State *huntdecide.State; Options []huntdecide.Option; OptionID, RuleOptionID, Source string; Epsilon float64; Result string; Data map[string]any }` with JSON tags matching the files (`type`, `at`, `sortie_id`, `seq`, `kind`, `phase`, `state`, `options`, `option_id`, `rule_option_id`, `source`, `epsilon`, `result`, `data`).
  - `type Sortie struct { ID, AgentID string; Start time.Time; End time.Time; Result string; Ended bool; EndState *huntdecide.State; Decisions []Record; Outcomes map[int]Record }` (`Outcomes` keyed by seq).
  - `type ReadStats struct { Files, Lines, Malformed, BeforeCutoff int }`
  - `var Cutoff = time.Date(2026, 11, 24, 16, 27, 0, 0, time.FixedZone("PST", -8*3600))`
  - `func ReadSorties(agentsDir string, cutoff time.Time) ([]Sortie, ReadStats, error)` reads `agentsDir/*/hunt-decisions/*.jsonl`, drops records before `cutoff`, groups by `sortie_id`, and returns sorties sorted by (Start, ID). `Start` is the `sortie_start` record's time, or the earliest record's time when there is none. `AgentID` is the agent directory name.

- [ ] **Step 1: Write the failing tests**

`TestReadSortiesGroupsAcrossDayFiles`: write two files under `t.TempDir()/pirate-5/hunt-decisions/` (`2026-12-01.jsonl`, `2026-12-02.jsonl`) holding one sortie `s1` (sortie_start, a provision decision seq 1 and its outcome in the first file; a target decision seq 2, its outcome and a sortie_end with `result":"no_quarry"` in the second) plus one malformed line and one record dated `2026-11-20T00:00:00-08:00`. Assert: one sortie; `ID=="s1"`, `AgentID=="pirate-5"`, `Ended`, `Result=="no_quarry"`, `len(Decisions)==2`, `Outcomes[1].Phase=="provision"`, `Outcomes[2].Phase=="target"`; stats `Malformed==1`, `BeforeCutoff==1`, `Files==2`.

`TestReadSortiesUnendedSortie`: a sortie with only sortie_start and one decision. Assert `Ended==false`, `Result==""`, `End.IsZero()`.

`TestReadSortiesOrder`: two agents, sorties starting 10:00 and 09:00. Assert the 09:00 one is first.

- [ ] **Step 2: Run them and see them fail**

Run: `go test ./pkg/huntdata -run TestReadSorties -v`
Expected: FAIL, package does not compile (`ReadSorties` undefined).

- [ ] **Step 3: Implement `ReadSorties`**

Read with `bufio.Scanner` and a 4 MiB buffer (state records are long). Files are visited in sorted path order.

- [ ] **Step 4: Run the tests**

Run: `go test ./pkg/huntdata -run TestReadSorties -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add pkg/huntdata/read.go pkg/huntdata/read_test.go
git commit -m "huntdata: read hunt decision records grouped by sortie"
```

### Task 2: Score each decision against its outcome

**Files:**
- Create: `pkg/huntdata/score.go`
- Test: `pkg/huntdata/score_test.go`

**Interfaces:**
- Consumes: `Sortie`, `Record` from Task 1.
- Produces:
  - `type Scored struct { SortieID, AgentID string; Seq int; Kind huntdecide.Kind; At time.Time; Decision Record; Explored bool; Propensity float64; HasScore bool; Score float64; Parts map[string]float64; Status string }` where `Status` is `scored`, `unscored` or `invalid`.
  - `func ScoreSortie(s Sortie) []Scored` returns one `Scored` per decision, in seq order.
  - `func Propensity(d Record) float64`

Scores (higher is better). `Parts` carries every input named below so filtering can be redone later without re-reading records.

| Kind | Needs | Parts | Score |
|---|---|---|---|
| `target` | its outcome record | `killed` (0/1), `ticks`, `hull_lost_frac` = max(0, hull_before − hull_after) / max_hull, `ship_lost` (0/1) | `killed − 2*hull_lost_frac − 0.01*ticks − 10*ship_lost` |
| `provision` | sortie ended, and its outcome record | `kills` = end state `sortie.kills`, `ran_dry` = 1 when result is `returned_dry`, `credits_paid`, `unused_reloads` = sum of `ammo[].aboard` in the end state | `kills − 5*ran_dry − credits_paid/100 − 0.1*unused_reloads` |
| `return` | sortie ended | `kills_after` = end `sortie.kills` − decision `state.sortie.kills`, `destroyed_after` = 1 when result is `destroyed`, `went_home` = 1 when the choice is not `continue` | `kills_after − 10*destroyed_after` |

`Propensity`: let `n` be the number of options without `no_explore`. If `epsilon` is 0, the rule's option is `no_explore`, or `n < 2`, it is 1. Otherwise `(1−epsilon)` if the chosen option is the rule's, plus `epsilon/n` if the chosen option is explorable (both terms when the rule's pick was drawn at random). `Explored` is `source == "explore"`.

`Status`: `invalid` when options are empty or `option_id` is not among them; `unscored` when what the kind needs is missing; else `scored`.

- [ ] **Step 1: Write the failing tests**

```go
func TestScoreTarget(t *testing.T) // outcome killed, ticks 3, hull 220->209 of 220: Score == 1 - 2*0.05 - 0.03 (within 1e-9); Parts["hull_lost_frac"] == 0.05
func TestScoreTargetShipLost(t *testing.T) // ship_lost true, killed false, ticks 8: Score == -10.08
func TestScoreTargetWithoutOutcomeIsUnscored(t *testing.T) // Status == "unscored", HasScore false
func TestScoreProvision(t *testing.T) // end kills 4, result returned_dry, credits_paid 30, end ammo aboard 2+1: Score == 4 - 5 - 0.3 - 0.3
func TestScoreProvisionUnendedSortieIsUnscored(t *testing.T)
func TestScoreReturn(t *testing.T) // decision at kills 2, end kills 5, result no_quarry, choice continue: Score == 3, Parts["went_home"] == 0
func TestScoreReturnDestroyed(t *testing.T) // decision at kills 2, end kills 2, result destroyed: Score == -10
func TestScoreInvalidChoice(t *testing.T) // option_id "zz" not in options: Status == "invalid"
func TestPropensity(t *testing.T) // table: eps 0 -> 1; eps .15, 3 explorable, chose rule -> 0.85+0.05; chose other -> 0.05; rule option no_explore -> 1; one explorable -> 1
```

- [ ] **Step 2: Run them and see them fail**

Run: `go test ./pkg/huntdata -run 'TestScore|TestPropensity' -v`
Expected: FAIL, `ScoreSortie` undefined.

- [ ] **Step 3: Implement `ScoreSortie` and `Propensity` in `pkg/huntdata/score.go`**

Numbers in `Data` decode as `float64`, booleans as `bool`; a missing key reads as zero.

- [ ] **Step 4: Run the tests**

Run: `go test ./pkg/huntdata -run 'TestScore|TestPropensity' -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add pkg/huntdata/score.go pkg/huntdata/score_test.go
git commit -m "huntdata: score provision, return and target decisions"
```

### Task 3: Split manifest

**Files:**
- Create: `pkg/huntdata/split.go`
- Test: `pkg/huntdata/split_test.go`

**Interfaces:**
- Consumes: `Sortie`.
- Produces:
  - `type Manifest struct { FrozenAt time.Time `json:"frozen_at"`; Cutoff time.Time `json:"cutoff"`; TestFrom time.Time `json:"test_from"`; ValidationMod int `json:"validation_mod"`; Provisional bool `json:"provisional,omitempty"` }`
  - `const ( SplitTrain = "train"; SplitValidation = "validation"; SplitTest = "test"; SplitPostFreeze = "post_freeze"; SplitNone = "" )`
  - `func NewManifest(sorties []Sortie, now time.Time) Manifest`: `TestFrom` is the start time of the sortie at index `len(ended)*8/10` among ended sorties in start order (the last 20% are test); `ValidationMod` 10; `FrozenAt` now; `Cutoff` the package cutoff.
  - `func (m Manifest) Split(s Sortie) string`: `""` when not ended; `post_freeze` when `Start` is after `FrozenAt` and the manifest is not provisional; `test` when `Start` is at or after `TestFrom`; `validation` when FNV-1a 32 of the id modulo `ValidationMod` is 0; else `train`.
  - `func LoadManifest(path string) (Manifest, bool, error)` (false when the file does not exist) and `func (m Manifest) Save(path string) error` (indented JSON, trailing newline).

- [ ] **Step 1: Write the failing tests**

```go
func TestNewManifestPutsTheLastFifthInTest(t *testing.T) // 10 ended sorties one hour apart: exactly sorties 8 and 9 split "test"
func TestSplitUnendedSortieHasNoSplit(t *testing.T)
func TestSplitValidationIsStableByID(t *testing.T) // 200 pre-test sorties: 5..40 are "validation", and Split gives the same answer on a second call and after the slice is shuffled
func TestSplitPostFreeze(t *testing.T) // a sortie starting after FrozenAt is "post_freeze"; with Provisional true it is "test"
func TestManifestRoundTrip(t *testing.T) // Save then LoadManifest gives an equal manifest (times compared with Equal); LoadManifest on a missing path returns false, nil
```

- [ ] **Step 2: Run them and see them fail**

Run: `go test ./pkg/huntdata -run 'Manifest|TestSplit' -v`
Expected: FAIL, `NewManifest` undefined.

- [ ] **Step 3: Implement `pkg/huntdata/split.go`**

- [ ] **Step 4: Run the tests**

Run: `go test ./pkg/huntdata -run 'Manifest|TestSplit' -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add pkg/huntdata/split.go pkg/huntdata/split_test.go
git commit -m "huntdata: frozen train/validation/test split by sortie"
```

### Task 4: Training examples

**Files:**
- Create: `pkg/huntdata/example.go`
- Test: `pkg/huntdata/example_test.go`

**Interfaces:**
- Consumes: `Scored`, split names.
- Produces:
  - `type Message struct { Role, Content string }` (JSON `role`, `content`)
  - `type Example struct { Messages []Message `json:"messages"`; Meta ExampleMeta `json:"meta"` }`
  - `type ExampleMeta struct { SortieID, AgentID string; Seq int; Kind string; Split string; Source string; Propensity float64; Score float64; Parts map[string]float64; Chosen, Rule int; OptionIDs []string; At time.Time }` with snake_case JSON tags.
  - `const SystemPrompt` (below).
  - `func BuildExample(sc Scored, split string) (Example, bool)`: false unless `sc.Status == "scored"`.

Prompt format. Options are shown to the model as numbers 1..n in record order, because target option ids are 36-character creature ids; `OptionIDs` maps numbers back, and `Chosen`/`Rule` are the 1-based numbers of the logged choice and the rule's pick.

- system: `SystemPrompt` = `You pick one option for a hunting ship in the game SpaceMolt. Reply with the option number only.`
- user: one JSON object, keys in this order, compact, no HTML escaping: `kind`, `state`, `options`. `state` is the decision's state with `agent_id`, `worker_commit`, `game_version`, `tick` and each weapon's `module_id` removed. `options` is an array of `{"n": 1, ...features}` with feature keys sorted; `no_explore` is left out.
- assistant: the chosen number as decimal text.

- [ ] **Step 1: Write the failing tests**

```go
func TestBuildExampleNumbersOptions(t *testing.T) // target decision, options crt_a, crt_b, lev_x; chose crt_b, rule crt_a: assistant content "2"; Meta.Chosen 2, Meta.Rule 1; Meta.OptionIDs == [crt_a crt_b lev_x]; user content contains `"n":2` and does not contain "crt_b"
func TestBuildExampleDropsIdentityFields(t *testing.T) // user content contains none of "agent_id", "worker_commit", "module_id", "game_version"
func TestBuildExampleIsDeterministic(t *testing.T) // features given as a map with 6 keys: 20 builds give identical user content
func TestBuildExampleSkipsUnscored(t *testing.T) // Status "unscored" and "invalid" both return false
func TestBuildExampleCarriesScoreAndSplit(t *testing.T) // Meta.Score, Meta.Parts, Meta.Split, Meta.Propensity, Meta.Source copied from the Scored
```

- [ ] **Step 2: Run them and see them fail**

Run: `go test ./pkg/huntdata -run TestBuildExample -v`
Expected: FAIL, `BuildExample` undefined.

- [ ] **Step 3: Implement `pkg/huntdata/example.go`**

Encode with `json.Encoder` and `SetEscapeHTML(false)`; build the state through a `map[string]any` round trip so the dropped keys are simply deleted.

- [ ] **Step 4: Run the tests**

Run: `go test ./pkg/huntdata -run TestBuildExample -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add pkg/huntdata/example.go pkg/huntdata/example_test.go
git commit -m "huntdata: chat-format training examples with numbered options"
```

### Task 5: Coverage report

**Files:**
- Create: `pkg/huntdata/coverage.go`
- Test: `pkg/huntdata/coverage_test.go`

**Interfaces:**
- Consumes: `Sortie`, `Scored`, `Manifest`, `ReadStats`.
- Produces:
  - `type KindCoverage struct { Decisions, Scored, Unscored, Invalid, Explored, ExploredScored int; BySplit map[string]int; Chosen map[string]int }`. `Chosen` counts by option id for `provision` and `return`, and by `rule` / `not_rule` for `target`.
  - `type Coverage struct { Read ReadStats; Sorties, EndedSorties int; Results map[string]int; SortiesBySplit map[string]int; Kinds map[string]*KindCoverage; UnknownKinds map[string]int; TargetSpecies map[string]int; FreezeFloor int; ReadyToFreeze bool; ShortOf map[string]int }`
  - `const FreezeFloor = 500`
  - `func BuildCoverage(sorties []Sortie, scored []Scored, m Manifest, rs ReadStats) Coverage`. `ShortOf[kind]` is how many explored, scored decisions that kind still needs to reach `FreezeFloor`, for each of the three kinds, present only when above zero; `ReadyToFreeze` is true when `ShortOf` is empty.
  - `func (c Coverage) Text() string`: a plain-text report, kinds and map keys in sorted order.

- [ ] **Step 1: Write the failing tests**

```go
func TestBuildCoverageCounts(t *testing.T) // 3 sorties (2 ended: no_quarry, returned_dry), 7 decisions mixing scored/unscored/invalid and one explored+scored provision: every KindCoverage field, Results, EndedSorties checked
func TestBuildCoverageFreezeReadiness(t *testing.T) // 500 explored scored of each kind -> ReadyToFreeze, ShortOf empty; 499 target -> ShortOf == {"target": 1}, not ready
func TestBuildCoverageUnknownKind(t *testing.T) // a "ground" decision lands in UnknownKinds["ground"], not in Kinds
func TestCoverageTextIsStable(t *testing.T) // Text() of the same Coverage twice is identical and names every kind and the freeze floor
```

- [ ] **Step 2: Run them and see them fail**

Run: `go test ./pkg/huntdata -run Coverage -v`
Expected: FAIL, `BuildCoverage` undefined.

- [ ] **Step 3: Implement `pkg/huntdata/coverage.go`**

`ScoreSortie` must pass unknown kinds through as `Status: "unscored"` with their `Kind` kept, so coverage can count them; adjust Task 2's function and add `TestScoreUnknownKindIsUnscored` to `score_test.go`.

- [ ] **Step 4: Run the tests**

Run: `go test ./pkg/huntdata -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add pkg/huntdata/coverage.go pkg/huntdata/coverage_test.go pkg/huntdata/score.go pkg/huntdata/score_test.go
git commit -m "huntdata: coverage report and freeze readiness"
```

### Task 6: The `hunt-dataset` command

**Files:**
- Create: `cmd/tools/hunt-dataset/main.go`
- Test: `cmd/tools/hunt-dataset/main_test.go`
- Modify: `Makefile` (add `bin/hunt-dataset` beside the other tool builds, following the existing pattern)

**Interfaces:**
- Consumes: everything in `pkg/huntdata`.
- Produces: `func run(args []string, stdout io.Writer, now time.Time) error`, called by `main`.

Flags: `--agents-dir` (default `data/agents`), `--out` (default `data/hunt-dataset`), `--freeze`, `--force`.

Behaviour:
1. `ReadSorties`, `ScoreSortie` for each.
2. Load `<out>/manifest.json`. If absent and `--freeze` is not given, use `NewManifest` with `Provisional: true` and do not save it. If `--freeze`: refuse when a manifest already exists; refuse when coverage is not `ReadyToFreeze` unless `--force`; otherwise save `NewManifest(sorties, now)`.
3. Write, replacing existing files: `scored.jsonl` (one `Scored` per line without the embedded decision's `state`), `train.jsonl`, `validation.jsonl`, `test.jsonl`, `post_freeze.jsonl` (examples by split; an empty split still gets an empty file), `coverage.txt`, `coverage.json`.
4. Print `coverage.txt` to stdout, preceded by one line saying whether the splits are `FROZEN <frozen_at>` or `PROVISIONAL (no manifest; run with --freeze when ready)`.

- [ ] **Step 1: Write the failing tests**

```go
func TestRunWritesProvisionalDataset(t *testing.T) // fixture dir with 10 ended sorties: all seven output files exist, manifest.json does not, stdout starts with "PROVISIONAL", line counts of train+validation+test equal the scored decision count
func TestRunFreezeRefusesBelowTheFloor(t *testing.T) // --freeze on the same fixture: error mentions "500", no manifest written
func TestRunFreezeForceThenStable(t *testing.T) // --freeze --force writes manifest.json; add one later sortie to the fixture, run again without flags: stdout starts with "FROZEN", every earlier example is in the same file as before, the new sortie's examples are in post_freeze.jsonl
func TestRunFreezeTwiceRefuses(t *testing.T)
func TestRunIsDeterministic(t *testing.T) // two runs into two out dirs: every file byte-identical
```

- [ ] **Step 2: Run them and see them fail**

Run: `go test ./cmd/tools/hunt-dataset -v`
Expected: FAIL, `run` undefined.

- [ ] **Step 3: Implement `cmd/tools/hunt-dataset/main.go`**

- [ ] **Step 4: Run the tests, the build and the linter**

Run: `go test ./cmd/tools/hunt-dataset ./pkg/huntdata -v && go build ./... && go test ./... && golangci-lint run ./pkg/huntdata/... ./cmd/tools/hunt-dataset/...`
Expected: PASS, `0 issues.`

- [ ] **Step 5: Run it on the real records**

Run: `go build -o bin/hunt-dataset ./cmd/tools/hunt-dataset && bin/hunt-dataset`
Expected: starts with `PROVISIONAL`; about 22,000 decisions after the cutoff across `provision`, `return`, `target`; `ShortOf` lists all three kinds (exploration began 2026-12-04); no manifest written.

- [ ] **Step 6: Commit**

```bash
git add cmd/tools/hunt-dataset Makefile
git commit -m "hunt-dataset: scored decisions, training examples and coverage from hunt records"
```

## Not in this plan

- Fact tables from battle logs (damage per tick by weapon and range band, drop odds). They feed the prompt later and need the battle export joined in; a separate plan.
- `job` and `ground` capture in the hunt worker (spec stage A).
- Baselines and the eval harness (spec stage D).
