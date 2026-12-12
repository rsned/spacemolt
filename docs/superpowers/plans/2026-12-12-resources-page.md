# Resources Page Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A `resources` module in `bin/dashboard` showing every item we hold with its total, broken down by faction / tier / station / agent with snapshot ages, plus hourly ship-cargo capture so cargo is counted.

**Architecture:** Go loads the latest holdings from `data/assets.db` and item metadata from `data/spacemolt-knowledge.db` (both read-only) into flat rows, caches them 60 s, and serves them as JSON. The page groups, totals and searches in the browser (pure functions in `resources.js`, tested with `node --test`). Cargo capture is the existing worker verb `capture_cargo`, added to every role and rolled out live with a new `fleet-do --every` mode.

**Tech Stack:** Go 1.24+, `database/sql` + `modernc.org/sqlite` (driver name `sqlite`), `embed`, plain JS/CSS (no build step), Node's built-in test runner.

**Spec:** `docs/superpowers/specs/2026-12-12-resources-page-design.md`

## Global Constraints

- Go 1.24+ idioms (range over ints; `b.Loop()` in benchmarks). golangci-lint adds no findings; `go build ./...` and `go test ./...` pass (except the pre-existing `pkg/persona/guard` failure, which reads live personality files — do not "fix" it).
- Both DBs opened read-only: `file:<path>?mode=ro`. The module never writes or migrates.
- Module ID `resources`, Title `Resources`, not full-bleed, enabled by default. Settings: `assets_db: data/assets.db`, `kb: data/spacemolt-knowledge.db`, `cache: 60` (seconds), `stale_faction: 2h`, `stale_agent: 24h`, `stale_cargo: 2h`.
- Page includes `<script src="/_shell/nav.js"></script>`; every other URL relative.
- Mount returns quickly, no background goroutines; a missing DB file → Mount error (os.Stat first). Close idempotent (`sync.Once`), closes both DBs.
- Section rule, in order: KB `items.category` non-empty → title-cased category; else `item_modules.type` → `Module - <Type>` (title-cased); else id has prefix `package:` → `Packages`; else `Uncategorized`.
- Faction label: `faction_profile.tag` if non-empty, else `name`, else the first 8 chars of the id. No faction → `Independent`.
- Tier labels exactly: `Faction Storage`, `Faction Agents Storage`; for Independent: `Agents Storage`.
- Any sleep/pause in Go uses a Sleep constant from `pkg/game/constants.go`.
- Never `git add -A`/`.`; stage named files only. Commit trailer `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. No push.

## Review Focus

1. A store whose base id is absent from KB `bases` → station label falls back to the raw base id, row still counted. (Task 1 test `TestLoadRows_UnknownBaseUsesID`.)
2. An agent player id missing from `agents` → agent label falls back to the player's username from `agent_profile`, else the first 8 chars of the player id. (Task 1 test `TestLoadRows_UnknownAgentLabel`.)
3. KB DB present but missing an item → that item lands in `Uncategorized`, never dropped. (Task 1 test `TestSectionFor`.)
4. Many browser requests while the cache is cold → one DB load. (Task 2 test `TestHoldings_ConcurrentRequestsLoadOnce`.)
5. Search for a term that matches nothing, and an empty dataset → the page shows an explicit "nothing matches"/"no holdings" line, not a blank page. (Task 3 node test `emptyAndNoMatch`.)

---

### Task 1: Holdings loader

**Files:**
- Create: `pkg/dashboard/resources/holdings.go`
- Test: `pkg/dashboard/resources/holdings_test.go`

**Interfaces:**
- Produces:
  ```go
  type Row struct {
      Item       string    `json:"item"`        // item id
      Name       string    `json:"name"`        // display name (KB name, else stored name, else id)
      Section    string    `json:"section"`
      Faction    string    `json:"faction"`     // label per Global Constraints
      Tier       string    `json:"tier"`        // one of the three tier labels
      Agent      string    `json:"agent"`       // "" for faction storage
      Station    string    `json:"station"`     // station display name; "" for cargo
      Source     string    `json:"source"`      // "faction" | "agent" | "cargo"
      Qty        float64   `json:"qty"`
      CapturedAt time.Time `json:"captured_at"`
  }
  func LoadRows(ctx context.Context, assets, kb *sql.DB) ([]Row, error)
  func sectionFor(category, moduleType, itemID string) string
  ```

Data rules (verified against the live DBs on 12-12 — the writers replace rows per store, so all current rows are the latest snapshot):
- Faction storage: `faction_storage_items` joined to `faction_profile` for the label. Tier `Faction Storage`, Source `faction`.
- Agent storage: `agent_storage_items`; faction from `agent_profile.faction_id` (empty → Independent); agent label from `agents.agent_id`. Tier `Faction Agents Storage` (or `Agents Storage` for Independent), Source `agent`.
- Cargo: `agent_cargo`, same faction/agent rules, Station `""`, Source `cargo`.
- Station names: KB `bases.name` by `bases.id`.
- KB metadata (items id/name/category, item_modules item_id/type, bases id/name) loads into maps once per call, then rows join in Go (no ATTACH).
- Rows with quantity ≤ 0 are dropped.

- [ ] **Step 1: Write failing tests** with two temp SQLite files created in the test (minimal `CREATE TABLE`s with the column names above):
  - `TestSectionFor`: `("refined","","steel_plate")→"Refined"`, `("","mining","mining_laser_i")→"Module - Mining"`, `("","","package:81e7")→"Packages"`, `("","","echo_cell")→"Uncategorized"`.
  - `TestLoadRows_FactionAndAgentTiers`: CRFT faction store row → `{Faction:"CRFT", Tier:"Faction Storage", Source:"faction", Agent:""}`; CRFT member storage → `Tier:"Faction Agents Storage", Agent:"trucker-117"`; agent with empty faction_id → `Faction:"Independent", Tier:"Agents Storage"`; agent in faction "DB" → `Faction:"DB"`.
  - `TestLoadRows_CargoRow`: an `agent_cargo` row → `Source:"cargo", Station:""`, agent label set.
  - `TestLoadRows_UnknownBaseUsesID`, `TestLoadRows_UnknownAgentLabel` (Review Focus 1–2).
  - `TestLoadRows_ZeroQtyDropped`; `TestLoadRows_EmptyCargoTableOK` (no cargo rows → no error).
- [ ] **Step 2:** `go test ./pkg/dashboard/resources/ -run 'TestSectionFor|TestLoadRows'` → FAIL (undefined).
- [ ] **Step 3:** Implement `holdings.go`.
- [ ] **Step 4:** Same command → PASS; then `golangci-lint run ./pkg/dashboard/resources/...`.
- [ ] **Step 5:** Commit `pkg/dashboard/resources/holdings.go holdings_test.go` — "resources: holdings loader (faction, agent, cargo rows)".

### Task 2: Module, API, cache, registration, docs

**Files:**
- Create: `pkg/dashboard/resources/module.go`, `pkg/dashboard/resources/module_test.go`, `pkg/dashboard/resources/web/index.html` (minimal placeholder that Task 3 fills: title, nav.js include, `<script src="resources.js">`, `<link href="resources.css">`), empty `web/resources.js`, `web/resources.css`
- Modify: `cmd/dashboard/main.go` (append `resources.New()` to `registry()`), `docs/USAGE.md` module table (`Resources /resources/`, enabled by default), `docs/COLD_START.md` module-path note (add `Resources /resources/`)

**Interfaces:**
- Consumes: `LoadRows` (Task 1); `dashboard.Module`, `dashboard.ModuleConfig`, `dashboard.DefaultSettingser`.
- Produces: `func New() dashboard.Module`; routes under the module root: `GET /` (index), `GET /api/holdings` → `{"generated_at": RFC3339, "stale": {"faction":"2h0m0s","agent":"24h0m0s","cargo":"2h0m0s"}, "rows": [Row...]}` (stale as Go duration strings, parsed in JS), static `GET /resources.js`, `GET /resources.css`.

Cache: rows held for `cache` seconds; a request after expiry rebuilds; concurrent requests during a rebuild wait for that one build (mutex + in-flight, or `golang.org/x/sync/singleflight` if already a dependency — check go.mod, don't add a new dependency). A load error returns HTTP 503 with the error text and keeps the previous rows if any.

- [ ] **Step 1: Write failing tests:**
  - `TestModule_Identity`: ID `resources`, Title `Resources`, FullBleed false, DefaultSettings has the six keys with the Global Constraints values.
  - `TestMount_MissingDBFails`: assets_db path absent → Mount error, and the file is not created.
  - `TestHoldings_ServesRows`: fixture DBs (reuse Task 1 helpers) → 200, JSON decodes, `rows` length matches, `stale.agent == "24h0m0s"`.
  - `TestHoldings_ConcurrentRequestsLoadOnce` (Review Focus 4): inject a counting loader (unexported field `load func(ctx) ([]Row, error)`), fire 20 concurrent requests on a cold cache → loader called once.
  - `TestIndex_RelativeURLsAndNav`: index body contains `/_shell/nav.js` and no other `src="/` or `href="/`.
  - In `cmd/dashboard/main_test.go` (extend, don't overwrite): `resources` appears in `dashboardDefaults()` enabled.
- [ ] **Step 2:** `go test ./pkg/dashboard/resources/ ./cmd/dashboard/` → FAIL.
- [ ] **Step 3:** Implement `module.go` (embed `web`, open DBs `mode=ro` after `os.Stat`), register in `registry()` after `craft.New()`, update the two docs.
- [ ] **Step 4:** Tests PASS; `golangci-lint run ./pkg/dashboard/... ./cmd/dashboard/...`; `go build ./...`.
- [ ] **Step 5:** Commit the files listed — "resources: dashboard module with cached holdings API".

### Task 3: Front end (grouping, totals, freshness, search)

**Files:**
- Modify: `pkg/dashboard/resources/web/index.html`, `web/resources.js`, `web/resources.css`
- Create: `pkg/dashboard/resources/web/resources.test.mjs` (excluded from nothing — it is embedded harmlessly; or place under `pkg/dashboard/resources/jstest/` and import `../web/resources.js` — builder's call, keep it out of the served page)
- Modify: `pkg/dashboard/resources/module_test.go` (one Go test that runs `node --test` on the JS test file, skipped with `t.Skip` when `node` is not on PATH)

**Interfaces:**
- Consumes: `GET api/holdings` (Task 2).
- Produces (pure functions exported from `resources.js` via `if (typeof module !== 'undefined') module.exports = {...}`, also usable in the browser):
  - `buildTree(rows, mode)` → `[{section, items:[{item, name, total, oldest, children:[node…]}]}]`, sections and items sorted alphabetically (`Uncategorized` and `Packages` sorted like any other section). `mode` ∈ `"faction" | "station" | "faction-station"`:
    - `faction`: Faction → Tier → leaf (`Station` for faction rows; `"<agent> @ <station>"` or `"<agent> · cargo"` for agent/cargo rows).
    - `station`: Station (cargo rows under `"In transit (cargo)"`) → Faction → Tier → leaf (agent or "faction storage").
    - `faction-station`: Faction → Station (cargo → `"In transit (cargo)"`) → Tier → leaf.
    - Every node: `{label, total, oldest, children}`; `oldest` = earliest `captured_at` beneath it.
  - `isStale(source, capturedAt, now, stale)` → bool, thresholds from the API's `stale`.
  - `filterItems(tree, query)` → tree keeping items whose id or name contains `query` (case-insensitive); empty sections dropped.
  - `formatAge(ms)` → `"20m"`, `"2h"`, `"3d"`.
- Page: header with search box, group-mode select (Faction default; remember the choice in `localStorage` inside try/catch), "as of" = newest `captured_at`. Sections collapsible; item rows show total and expand to the tree; leaf lines show qty + age; stale ages highlighted; group lines show the oldest age. Explicit "No holdings" and "Nothing matches '<q>'" lines (Review Focus 5). Style consistent with the Lines module (look at `pkg/dashboard/lines` templates/CSS).

- [ ] **Step 1: Write failing node tests** (`node --test`):
  - `totalsEqualRowSums`: for a 6-row fixture spanning 2 items, every item `total` == sum of its rows; in every mode each node's total == sum of its children.
  - `factionTiers`: CRFT faction row + CRFT agent row + Independent agent row in `faction` mode → children labels `["CRFT","Independent"]`; CRFT → `["Faction Agents Storage","Faction Storage"]` (alphabetical); Independent → `["Agents Storage"]`.
  - `cargoLeaf`: cargo row in `faction` mode → leaf label `"trucker-117 · cargo"`; in `station` mode → under `"In transit (cargo)"`.
  - `sectionsAlphabetical`: sections `["Module - Mining","Refined","Uncategorized"]` come out in that order.
  - `staleThresholds`: agent row 25 h old with `stale.agent = 24h` → true; 23 h → false.
  - `emptyAndNoMatch`: `buildTree([], "faction")` → `[]`; `filterItems(tree, "zzz")` → `[]`.
- [ ] **Step 2:** `node --test pkg/dashboard/resources/` (or the chosen test path) → FAIL.
- [ ] **Step 3:** Implement `resources.js` (pure functions + DOM rendering), `index.html`, `resources.css`.
- [ ] **Step 4:** Node tests PASS; `go test ./pkg/dashboard/resources/` PASS (includes the node-runner test and `TestIndex_RelativeURLsAndNav`); lint clean.
- [ ] **Step 5: Live check:** `go build -o bin/dashboard ./cmd/dashboard`; from the MAIN checkout dir run it on `-addr 127.0.0.1:8098` with `-config <scratchpad>/dash-res.yaml` (never 8090–8094; never touch the running dashboard); `curl -s localhost:8098/resources/api/holdings | head -c 300` shows rows; `/resources/` returns 200 with nav.js. Report row count and section list. Stop it and delete the scratch config.
- [ ] **Step 6:** Commit the web files and tests — "resources: browser grouping, freshness and search".

### Task 4: Ship-cargo capture for every role

**Files:**
- Modify: `data/overmind/roles.yaml` — add `- { every: hourly, command: "capture_cargo" }` to every role's `schedule` (17 roles today: resident, resident_gas, resident_ice, explorer, pathfinder_sweep, frontier_explore, miner, pipeline_miner, hauler, shuttle, assist, craftsman, hunt, tow, missionrunner, idle, unlock), next to its `capture_storage` line.
- Modify: `pkg/worker/roles_test.go` — add `TestEveryRoleCapturesCargo`: load `data/overmind/roles.yaml` via `LoadRoles`, assert each role has a `capture_cargo` entry with frequency `hourly`.
- Modify: `cmd/tools/fleet-do/main.go` + `main_test.go` — add `--every FREQ`: append a RECURRING task (`Frequency: NormalizeFrequency(FREQ)`) unless one with the same command already covers it (use `worker.Covers`), print `added`/`already covered`, exit 0 without waiting or removing. Without `--every`, behavior is unchanged. It still refuses agents with no running worker and commands outside the supported set.

Why live append: workers seed role schedules only at start (`RunStanding`), and restarting ~300 workers costs logins; a running worker re-reads `schedule.json` when its mtime moves (fleet-do's mechanism), so appending the hourly task activates it at once. Seeding stays additive, so the roles.yaml entry keeps it on future restarts.

- [ ] **Step 1: Write failing tests:** `TestEveryRoleCapturesCargo`; in fleet-do: `TestEvery_AppendsRecurringTask` (temp root with a schedule.json and a fake running-worker check → task appended with `frequency: "hourly"`, process returns 0 without touching task-outcomes), `TestEvery_AlreadyCoveredIsNoop` (existing `ten_minutely capture_cargo` → no change, prints `already covered`).
- [ ] **Step 2:** `go test ./pkg/worker/ -run TestEveryRoleCapturesCargo ./cmd/tools/fleet-do/` → FAIL.
- [ ] **Step 3:** Implement the yaml edit and the `--every` mode.
- [ ] **Step 4:** Tests PASS (`go test -race ./pkg/worker/ ./cmd/tools/fleet-do/`), lint clean, `go build ./...`.
- [ ] **Step 5:** Commit `data/overmind/roles.yaml pkg/worker/roles_test.go cmd/tools/fleet-do/main.go cmd/tools/fleet-do/main_test.go` — "capture: hourly capture_cargo for every role; fleet-do --every".
- [ ] **Step 6 (controller, after merge — live ops, not the implementer):** for every agent with a running `bin/worker` (pgrep `[b]in/worker --agent <id> `), run `go run ./cmd/tools/fleet-do --every hourly <agent> capture_cargo` sequentially. Never touch agents without a running worker (disconnected/parked ones pick it up from roles.yaml at their next start). After the next top of the hour: `sqlite3 data/assets.db "select count(distinct player_id), max(captured_at) from agent_cargo"` ≈ number of running workers. Then open `/resources/` on :8090 and confirm cargo lines appear.

### Task 5: Cutover on :8090

- [ ] **Step 1 (controller, after merge):** `go build -o bin/dashboard ./cmd/dashboard`; restart the running `bin/dashboard` (it holds :8090): stop it, start it per COLD_START, check `[ "$(curl -s localhost:8090/healthz)" = ok ]` and `curl -s -o /dev/null -w '%{http_code}' localhost:8090/resources/` → 200. `data/dashboard.yaml` already exists; LoadConfig adds the `resources` section with defaults.
