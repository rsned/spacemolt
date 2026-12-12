# Dashboard Launcher Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace the separate dashboard binaries with one `bin/dashboard` on one port: a thin top nav bar, a fleet-summary Home page, and each old dashboard mounted as a module under its own path prefix.

**Architecture:**
- `pkg/dashboard` owns the module interface, the config file, the shell (nav script, ⚙ Modules page, shown toggles, health) and the HTTP server lifecycle.
- `pkg/dashboard/home` renders the Home page from read-only snapshot data through small alert providers.
- Each old dashboard moves out of its `package main` into a package that implements `dashboard.Module`, is made prefix-safe, and has its old `cmd/` dir deleted.

**Tech Stack:** Go 1.24 (net/http ServeMux patterns, html/template, embed), SQLite via the existing `pkg/assets` store, React + Vite (`frontend/`) for the overmind module, `gopkg.in/yaml.v3` (already a dependency) for the config.

**Spec:** `docs/superpowers/specs/2026-12-12-dashboard-launcher-design.md`

## Global Constraints

- Go 1.24+. Use modern features (range over ints, `b.Loop()` in benchmarks).
- `golangci-lint run ./...` must add no new findings. `go build ./...` and `go test ./...` must pass before each commit.
- Binaries go in `bin/` (`go build -o bin/dashboard ./cmd/dashboard`).
- Any sleep or pause in Go code uses a Sleep constant from `pkg/game/constants.go`. If none fits, stop and ask the operator.
- Never `git add -A`: the tree has many dirty data files. Stage only the files each task names.
- Commit messages end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Do not push.
- Default listen address is `:8090`. The config is `data/dashboard.yaml`, gitignored, written atomically (temp file + rename) under a mutex, and comments are not preserved. The `-config` flag defaults to `data/dashboard.yaml`; `-addr` overrides the file.
- Reserved paths: `/`, `/modules`, `/alerts`, `/_shell/`, `/healthz`. A module id may not be any of `modules`, `alerts`, `_shell`, `healthz`.
- `Mount` must return quickly: no synchronous heavy work. A module whose `Mount` errors is logged, shown as failed on ⚙, and does not stop the launcher or other modules.
- Disabled modules are never constructed: no routes, no DB handles, no tickers. Enable/disable needs a restart; show/hide is live.
- Clean break on old ports (:8090-:8094): no redirects or legacy handlers.
- The launcher never rewrites module responses. Each module page includes `<script src="/_shell/nav.js"></script>` itself.
- The nav reads `SPACEMOLT | Home | <shown modules in registry order> | ⚙`. Home is always first and cannot be hidden. A full-bleed module gets a floating menu button instead of the bar.
- Old observer API calls in the React app (`/api/agents`, `/api/model`, `/api/skills`, `/ws`) keep their absolute URLs and are not proxied.

## Review Focus

1. **Corrupt `data/dashboard.yaml`** (bad YAML, not a missing file): the launcher must start with defaults and log the parse error, but must NOT overwrite the operator's file. It writes only when the file is absent, or on an explicit shown toggle. Test in Task 1.
2. **Two shown toggles at once** (two browser tabs): the file ends up valid YAML holding both changes. Test in Task 1.
3. **Shutdown with an open SSE stream** (the overmind tab open during SIGTERM): the launcher exits within the shutdown timeout instead of hanging on the stream. Test in Task 5.
4. **Home on an empty or stale database** (fresh `assets.db`, or every snapshot days old): tiles show "—" or values with their age, alerts include the stale-data alert, and nothing panics or 500s. Test in Task 2.
5. **Module page reached without the trailing slash** (`/lines` instead of `/lines/`): it redirects to `/lines/` so relative URLs resolve. Without the redirect, `api/...` would resolve to `/api/...`. Test in Task 1.

---

### Task 1: Launcher core: module interface, config, shell, server

**Files:**
- Create: `pkg/dashboard/module.go`, `pkg/dashboard/config.go`, `pkg/dashboard/launcher.go`, `pkg/dashboard/shell.go`, `pkg/dashboard/shell/nav.js`, `pkg/dashboard/shell/nav.css`, `pkg/dashboard/shell/modules.html`
- Create: `cmd/dashboard/main.go`
- Modify: `.gitignore` (add `data/dashboard.yaml`)
- Test: `pkg/dashboard/config_test.go`, `pkg/dashboard/launcher_test.go`

**Interfaces:**
- Produces:
  ```go
  type Module interface {
      ID() string
      Title() string
      FullBleed() bool
      Mount(ctx context.Context, mux *http.ServeMux, cfg ModuleConfig) error
      Close() error
  }
  type ModuleConfig struct {
      Base     string    // "/lines/" — always leading and trailing slash
      Settings yaml.Node // the module's section minus enabled/shown; module decodes its own fields
  }
  type ModuleSettings struct{ Enabled, Shown bool }
  type Config struct {
      Addr    string
      Modules map[string]ModuleEntry // ModuleEntry: Enabled, Shown bool + raw yaml.Node of the rest
  }
  func LoadConfig(path string, defaults func() Config) (cfg Config, wroteDefaults bool, err error)
  func (c *Config) SetShown(path, id string, shown bool) error // mutex + atomic write
  type Launcher struct{ ... }
  func NewLauncher(cfg Config, cfgPath string, modules []Module, home http.Handler) *Launcher
  func (l *Launcher) Handler(ctx context.Context) http.Handler // mounts enabled modules, shell routes
  func (l *Launcher) Close() error                            // Close() every mounted module
  type Status struct{ ID, Title, Base string; Enabled, Shown, Mounted bool; Err string; MountTook time.Duration }
  func (l *Launcher) Statuses() []Status
  ```
- `home` is the Home page handler (Task 2). Task 1 passes a stub that writes "home".
- Each module gets defaults from `DefaultSettings() map[string]any`, an optional method a module may implement. `cmd/dashboard` builds the defaults `Config` from it.

- [ ] **Step 1: Write the failing config tests** in `config_test.go`:
  - `TestLoadConfig_MissingWritesDefaults`: missing file → `wroteDefaults == true`, the file exists, and reloading returns equal settings.
  - `TestLoadConfig_CorruptKeepsFile`: write `"modules: [\n"` → `err != nil`, the defaults are returned, and the file bytes are unchanged.
  - `TestSetShown_Concurrent`: 20 goroutines toggle two ids → the file parses and both ids hold their last written values.
  - `TestSetShown_UnknownID`: an unknown id returns an error.

- [ ] **Step 2: Write the failing launcher tests** in `launcher_test.go`. Use a fake module that records Mount/Close and serves `GET /{$}` → "fake" and `GET /api/x` → "x".
  - `TestLauncher_MountsEnabledOnly`: `/a/api/x` → 200 "x"; a disabled `/b/api/x` → 404; the fake for b was never mounted.
  - `TestLauncher_MountErrorIsolated`: module a's Mount errors → `/b/` still serves, and `Statuses()` shows a with `Mounted=false` and `Err` set.
  - `TestLauncher_TrailingSlashRedirect`: `/a` → 301 to `/a/`.
  - `TestLauncher_ReservedIDRejected`: a module with ID `modules` → `NewLauncher` panics, or `Statuses` reports an error. Pick one and assert it.
  - `TestLauncher_ShellRoutes`:
    - `/healthz` → 200 "ok".
    - `/_shell/nav.js` → 200 JavaScript.
    - `/modules` → 200 HTML listing each module id.
    - `POST /_shell/modules/a/shown` with form `shown=false` → 204, and the config file now has `shown: false`.
  - `TestLauncher_NavJSON`: `GET /_shell/nav.json` → `[{"id":"home",...},{"id":"a","title":...,"base":"/a/","full_bleed":false}]`. Only modules that are shown and mounted appear, with Home first.
  - `TestLauncher_CloseCallsModules`.

- [ ] **Step 3: Run the tests to verify they fail**
  Run: `go test ./pkg/dashboard/`
  Expected: FAIL (undefined identifiers).

- [ ] **Step 4: Implement `module.go`, `config.go`, `launcher.go`, `shell.go`.**
  - Mount each enabled module on its own `http.NewServeMux()`, and serve it via `http.StripPrefix(strings.TrimSuffix(base,"/"), sub)` on pattern `base` (e.g. `/lines/`).
  - `/{id}` redirects with 301 to `/{id}/`.
  - `nav.js` fetches `/_shell/nav.json` and builds a 34px top bar fixed to the top (`SPACEMOLT | Home | modules… | ⚙`).
    - It highlights the module whose base prefixes `location.pathname`, or Home for `/`.
    - It adds `padding-top: 34px` to `body`.
    - When the current module is full-bleed, it renders a 32px floating ☰ button at the top-left instead, which opens the same links as a dropdown, and adds no padding.
  - `modules.html` is a `html/template` table: module, path, enabled pill (read-only, with the note "edit data/dashboard.yaml and restart bin/dashboard"), shown toggle (a form POST), status (mounted with ms, not mounted, or the error in red). Include `nav.js`.
  - Embed `shell/` with `//go:embed shell`.

- [ ] **Step 5: Implement `cmd/dashboard/main.go`.**
  - Flags: `-config` (default `data/dashboard.yaml`), `-addr`.
  - Use `signal.NotifyContext` for SIGINT/SIGTERM.
  - The registry slice is empty in this task. Later tasks append modules.
  - `home` is a stub handler.
  - `http.Server{ReadHeaderTimeout: 10*time.Second}`.
  - On ctx done: `Shutdown` with a 5s timeout, then `launcher.Close()`.

- [ ] **Step 6: Run the tests and lint**
  Run: `go test ./pkg/dashboard/ ./cmd/dashboard/ && go build ./... && golangci-lint run ./pkg/dashboard/... ./cmd/dashboard/...`
  Expected: PASS, no lint findings.

- [ ] **Step 7: Commit**
  ```bash
  git add pkg/dashboard cmd/dashboard .gitignore
  git commit -m "dashboard: launcher core -- modules, config, nav shell, ⚙ page"
  ```

### Task 2: Home page: fleet summary and urgent alerts

**Files:**
- Create: `pkg/dashboard/home/home.go`, `pkg/dashboard/home/summary.go`, `pkg/dashboard/home/alerts.go`, `pkg/dashboard/home/home.html`
- Modify: `cmd/dashboard/main.go` (replace the stub home and add `GET /alerts`)
- Test: `pkg/dashboard/home/summary_test.go`, `pkg/dashboard/home/alerts_test.go`, `pkg/dashboard/home/home_test.go`

**Interfaces:**
- Consumes: the `Launcher` from Task 1. Home is passed as `home http.Handler`. The launcher routes `GET /{$}` → home and `GET /alerts` → the full alert list.
- Produces:
  ```go
  type Sources struct {
      AssetsDB  string // data/assets.db
      AgentsDir string // data/agents
      OvermindDir string // data/overmind (fleet yamls, rescue-queue.json)
      Catalog   string // data/game-api/latest/catalog_facilities.json (upkeep)
      FactionID string // e727c0e918d994c72db2978fe5b18edc (CRFT)
      Procs     func() ([]string, error) // process cmdlines; default reads /proc/*/cmdline
      Now       func() time.Time
  }
  type Summary struct {
      AgentsTotal, AgentsRunning int
      AgentCredits, Treasury     int64
      FleetsTotal, FleetsRunning int
      Bases map[string]int // kind -> count; kinds without data are absent and render "—"
      AsOf  map[string]time.Time // tile -> data age source
  }
  type Alert struct {
      Severity int    // 3 critical, 2 warning, 1 notice
      Subject, Problem, Link string
      DataAt time.Time
  }
  type Provider func(ctx context.Context, s Sources, store *assets.Store) ([]Alert, error)
  func Providers() []Provider
  func New(s Sources) (http.Handler /* "/" */, http.Handler /* "/alerts" */, error)
  ```
- Open the `assets.Store` once in `New`, read-only like station-console (`assets.DefaultConfig()` with `DBPath`). Do not run captures.

- [ ] **Step 1: Write the failing summary tests.** Use a temp `assets.db` via `assets.Open` plus inserted rows, and a temp agents dir and fake `Procs`.
  - `TestSummary_Counts`:
    - 3 agent dirs, with `Procs` returning one `bin/worker --agent a1 ...` line → Total 3, Running 1.
    - Latest `agent_profile` credits 100+200 → AgentCredits 300.
    - `faction_profile` treasury 5000 → Treasury 5000.
    - 2 `*-fleet.yaml` files, one with `bin/overmind ... --fleet data/overmind/x-fleet.yaml` in Procs → 2/1.
  - `TestSummary_EmptyDB`: a fresh db → zero counts, `Bases` empty, no error.

- [ ] **Step 2: Write the failing alert tests,** one per provider, each inserting the minimal rows:
  - `TestAlert_StationDanger`: `base_snapshots.condition != "normal"` or hull/max_hull < 0.5 → severity 3 "station damaged".
  - `TestAlert_Upkeep`: `StationUpkeepReport` with an item at `days_left < 1` → severity 3. Under 3 days → severity 2.
  - `TestAlert_PowerDeficit`: `power_draw > power_supply` → 3. `life_support_demand > life_support_supply` → 3.
  - `TestAlert_DamagedFacility`: `facility_snapshots.damaged = 1` on the latest capture → 2.
  - `TestAlert_Rescue`: rescue-queue.json with a `failed` record whose reason or error marks it unrescuable → 3. A `pending`/`claimed` record → 1.
  - `TestAlert_ShipDestroyed`: an `action_log_events` row with `event_type = 'combat.ship_destroyed'` in the last 24h where our player is the victim → 3. Inspect `data_json` in the live DB to find the victim field before writing the test.
  - `TestAlert_Stale`: the latest `base_snapshots.captured_at` for a base older than 2h, or the latest `faction_storage_items` older than 2h → 2 "stale data".
  - `TestAlerts_RankTop5`: 7 alerts → the top 5 come back by severity desc then `DataAt` desc, and `more == 2`.

- [ ] **Step 3: Run the tests to verify they fail**
  Run: `go test ./pkg/dashboard/home/`
  Expected: FAIL.

- [ ] **Step 4: Implement `summary.go` and `alerts.go`.**
  - Each provider is a separate function, and `Providers()` lists them.
  - A provider error is logged and skipped. It never fails the page.
  - Owned bases: the latest `faction_profile.owned_bases` for `FactionID`. Kind comes from `base_snapshots.category` when present; otherwise the base counts under "stations".

- [ ] **Step 5: Write `TestHome_Render`.**
  - `GET /` on a populated temp DB → 200, containing the agents, credits and fleets numbers, "Top alerts", an age label (e.g. "as of"), and the `nav.js` script tag.
  - On an empty DB → 200 with "—".

- [ ] **Step 6: Implement `home.go` and `home.html`.**
  - A row of tiles, each with its value and "as of <age>".
  - Then "Top alerts": up to 5 rows (severity color, subject, problem, age, link), plus "N more →" to `/alerts`.
  - `/alerts` renders the same rows unlimited.
  - Read on each request (cheap latest-row queries); no caching needed.

- [ ] **Step 7: Wire it into `cmd/dashboard/main.go`** with defaults matching the data paths above, then run:
  `go test ./pkg/dashboard/... && go build ./... && golangci-lint run ./pkg/dashboard/... ./cmd/dashboard/...`
  Expected: PASS.

- [ ] **Step 8: Smoke test**
  Run: `go build -o bin/dashboard ./cmd/dashboard && (bin/dashboard -addr :8099 -config /tmp/dash-smoke.yaml & sleep 3; curl -s localhost:8099/ | grep -c 'Top alerts'; curl -s localhost:8099/healthz; kill %1)`
  Expected: `1` and `ok`. Remove `/tmp/dash-smoke.yaml` afterwards.

- [ ] **Step 9: Commit** (`pkg/dashboard/home`, `cmd/dashboard`).

### Task 3: Lines module (from `cmd/tools/line-dashboard`)

**Files:**
- Create: `pkg/dashboard/lines/lines.go` (the server struct and handlers moved from `cmd/tools/line-dashboard/main.go`), `pkg/dashboard/lines/lines_test.go` (moved from `main_test.go`)
- Modify: `pkg/linedash` render templates and their tests (absolute `href="/line/..."` → base-relative), `cmd/dashboard/main.go` (register)
- Delete: `cmd/tools/line-dashboard/`
- Modify docs: `docs/COLD_START.md` (remove the :8093 launch line), `docs/memory/project_contraband_pipeline_resume.md` and any doc citing `:8093/api/line/...` → `:8090/lines/api/line/...`

**Interfaces:**
- Consumes: `dashboard.Module` and `ModuleConfig` (Task 1).
- Produces: `func New() dashboard.Module` with ID `lines`, Title `Lines`, `FullBleed() == false`, and no settings (the old binary's only flag was `-addr`).

- [ ] **Step 1: Move the tests and add new ones.**
  - Move `main_test.go` into `pkg/dashboard/lines` (package `lines`), adjusting identifiers.
  - Add `TestLines_WarmingThenReady`: with a build function stubbed to block on a channel, `GET /` → 200 containing "warming up", and `GET /api/lines.json` → 503 with a `Retry-After` header. After the channel is released and the build is done, `GET /` → the board.
  - Add `TestLines_RelativeLinks`: the rendered board contains `href="line/` and no `href="/line/`.

- [ ] **Step 2: Run** `go test ./pkg/dashboard/lines/ ./pkg/linedash/`. Expected: FAIL.

- [ ] **Step 3: Implement.**
  - `Mount` registers the same routes on the given mux: `GET /{$}`, `GET /line/{id}`, `GET /api/lines.json`, `GET /api/line/{file}`, `GET /healthz`.
  - `Mount` starts the first build in a goroutine and returns at once. Handlers serve warming responses until the first build lands.
  - `Close` stops the goroutine and calls `closeHandles`.
  - Make the `pkg/linedash` templates emit relative links. Add the `nav.js` script tag to the board and line templates.

- [ ] **Step 4: Register `lines.New()` in `cmd/dashboard`.** Delete `cmd/tools/line-dashboard/`. Update the docs listed above.

- [ ] **Step 5: Run** `go test ./... && go build ./... && golangci-lint run ./pkg/dashboard/... ./pkg/linedash/... ./cmd/dashboard/...`. Expected: PASS.

- [ ] **Step 6: Live check.**
  - Start `bin/dashboard -addr :8099` and confirm `/lines/` first shows warming, then the board, with the nav bar.
  - Confirm a line link opens `/lines/line/<id>`.
  - Stop it. The production :8093 process is not touched in this task; the operator switches over after Task 6.

- [ ] **Step 7: Commit.** Stage the new package, `pkg/linedash`, `cmd/dashboard`, the deleted dir (`git rm -r cmd/tools/line-dashboard`) and the edited docs.

### Task 4: Stations module (from `cmd/tools/station-console`)

**Files:**
- Create: `pkg/dashboard/stations/` (moved `server.go`, `models.go`, `stations.go`, `web/`, and tests)
- Modify: `web/index.html` and `web/console.js` (absolute `/static/`, `/api/`, `/models/`, `/zones/` → relative), `cmd/dashboard/main.go`
- Delete: `cmd/tools/station-console/`
- Modify docs: `docs/COLD_START.md` (:8094 line), `docs/memory/reference_station_vitals_capture.md` if it cites :8094

**Interfaces:**
- Produces: `func New() dashboard.Module` with ID `stations`, Title `Stations` and `FullBleed() == true`. Settings (yaml keys, with defaults copied from the old flags):
  - `db: data/assets.db`
  - `models: ~/spacemolt/kb/data/mesh_bakeoff/out-stations` (expanded with the moved `expandHome`)
  - `base: c976fa7df53c87f9616165d7d411b41a`
  - `catalog: data/game-api/latest/catalog_facilities.json`
- `Mount` errors when `base` is not a console station or `assets.Open` fails, so the module shows as failed on ⚙.

- [ ] **Step 1: Move the tests** into the package, then add:
  - `TestStations_RelativeAssetURLs`: the embedded `index.html` and `console.js` contain no `"/api/`, `'/api/`, `` `/api/ ``, `"/static/`, `/models/` or `/zones/` string literals at the start of a URL.
  - `TestStations_MountBadBase`: `base: nope` → `Mount` returns an error.

- [ ] **Step 2: Run, and expect FAIL.**

- [ ] **Step 3: Implement.**
  - `Mount` decodes the settings, opens the store, loads the upkeep catalog (a failure here only logs, as today), and registers the routes from `routes()` on the given mux.
  - Rewrite the front-end URLs to relative form (`api/state?…`, `static/console.css`).
  - Add the `nav.js` tag to `index.html`.

- [ ] **Step 4: Register, delete the old dir, and update the docs.** Run `go test ./... && go build ./... && golangci-lint run` on the touched packages. Live-check `/stations/` on :8099: the 3D view renders, the rail lights load, and the ☰ floating button is shown instead of the bar.

- [ ] **Step 5: Commit.**

### Task 5: Overmind module (from `cmd/overmind-dashboard`) and front-end base

**Files:**
- Create: `pkg/dashboard/overmind/overmind.go` (moved `server`, `newServer`, `refresh`, `fleetByAgent`, `mux`, `run`), `pkg/dashboard/overmind/overmind_test.go` (moved `main_test.go`)
- Create: `frontend/src/lib/apiBase.ts`, which exports `apiURL(path: string): string` returning `import.meta.env.BASE_URL + path.replace(/^\//,'')`
- Modify: `frontend/vite.config.ts` (`base: '/overmind/'`; proxy `/overmind/api` → `http://localhost:8090`; keep the `/ws` and `/api` proxies as they are), `frontend/index.html` (the nav.js tag), and every fetch site for `/api/overmind/*`, `/api/catalog/*` and the stream URL. Known sites: `lib/fleetAdmin.ts`, `lib/useCatalogItems.ts`, `lib/useFleetStream.ts`, `lib/useRoster.ts`, `components/overmind/AgentCard.tsx`. Grep for more: `grep -rn "api/overmind\|api/catalog" frontend/src`.
- Modify: `cmd/dashboard/main.go`
- Delete: `cmd/overmind-dashboard/`
- Modify docs: `docs/COLD_START.md` (:8091 line and the `frontend/dist` note), `cmd/overmind-dashboard/README.md` (deleted with the dir), `docs/USAGE.md`, `docs/runbooks/marketbot-unlock-rotation.md`

**Interfaces:**
- Produces: `func New() dashboard.Module` with ID `overmind`, Title `Overmind` and `FullBleed() == false`. Settings and defaults:
  - `kb: data/spacemolt-knowledge.db`
  - `market_db: data/market.db`
  - `status_dir: data/overmind`
  - `dist: frontend/dist`
  - `assets_db: data/assets.db` (a missing file is fine, as today)
- `Mount` runs the initial `refresh` in the background goroutine before the ticker loop, not synchronously, and starts `run(ctx)`.
- The static file server serves `dist` at the module root. The built `index.html` references `/overmind/assets/...`.

- [ ] **Step 1: Move the tests** and add:
  - `TestOvermind_ServesUnderPrefix`: through a `dashboard.Launcher` with this module, `/overmind/api/overmind/agents` → 200 JSON, and `/overmind/` → `index.html` from a temp dist dir.
  - `TestOvermind_ShutdownWithOpenStream`: open `GET /overmind/api/overmind/stream`, cancel the launcher ctx, and `http.Server.Shutdown(5s)` returns within 6s. This is Review Focus 3.

- [ ] **Step 2: Run, and expect FAIL.**

- [ ] **Step 3: Implement the Go module.** Register it and delete the old dir.

- [ ] **Step 4: Front end.** Add `apiBase.ts`, route the listed fetch sites through `apiURL(...)` (leave `/api/agents`, `/api/model`, `/api/skills` and `/ws` untouched), set the Vite `base`, and add the nav.js tag.
  Run: `cd frontend && npm run build && npm run lint`
  Expected: the build succeeds, and `dist/index.html` references `/overmind/assets/`.

- [ ] **Step 5: Run** `go test ./... && go build ./... && golangci-lint run` on the touched packages. Live-check `/overmind/` on :8099: the map loads, the SSE stream updates (watch the network tab or `curl -N`), fleet-admin remove/readd still works (dry: inspect the request URL only, don't press it), and the nav bar is visible.

- [ ] **Step 6: Commit.** Stage `pkg/dashboard/overmind`, `frontend/src`, `frontend/vite.config.ts`, `frontend/index.html`, `cmd/dashboard`, the deleted dir and the docs. Do not stage `frontend/dist`.

### Task 6: Market and craft modules (disabled by default), and cutover docs

**Files:**
- Create: `pkg/dashboard/market/` (moved from `cmd/market-dashboard`, including `web/` and tests), `pkg/dashboard/craft/` (moved from `cmd/tools/craft-dashboard`, including `assets/mermaid.min.js`)
- Modify: their embedded front ends to use relative URLs plus the nav.js tag; `cmd/dashboard/main.go`
- Delete: `cmd/market-dashboard/`, `cmd/tools/craft-dashboard/`
- Modify: `docs/COLD_START.md` (one `bin/dashboard` build and launch line replacing all the dashboard lines, with the log at `data/overmind/dashboard.log`, and its check: `curl -s localhost:8090/healthz` → `ok`), `docs/USAGE.md` (a module table with paths)

**Interfaces:**
- Produces:
  - `market.New()`: ID `market`, settings `market_db: data/market.db`, `kb: data/spacemolt-knowledge.db`, default `enabled: false`.
  - `craft.New()`: ID `craft`, Title `Craft plans`, settings `plans_dir` and `refresh` with its old flag defaults, default `enabled: false`.
  - Each opens its DB as its binary did. No mode changes.
- `DefaultSettings()` on each returns `enabled: false`. The launcher's defaults builder honors a module-provided `enabled` default; all others default to `true`.

- [ ] **Step 1: Move the tests.** Add `TestMarket_RelativeURLs` and `TestCraft_RelativeURLs` (same idea as Task 4). Add `TestDefaults_MarketCraftDisabled`: the defaults `Config` has `market.enabled == false` and `craft.enabled == false`, and every other module `true`.

- [ ] **Step 2: Run, and expect FAIL.**

- [ ] **Step 3: Implement, register, and delete the old dirs.**

- [ ] **Step 4: Run the full** `go test ./... && go build ./... && golangci-lint run ./...` and `cd frontend && npm run build`. Expected: PASS. Then a final live check on :8099 with every module enabled through a temp config: each of `/`, `/alerts`, `/modules`, `/lines/`, `/stations/`, `/overmind/`, `/market/`, `/craft/` returns 200, and each page shows the nav bar or ☰ button.

- [ ] **Step 5: Commit**, then report to the operator that the cutover is ready.
  The operator stops the old :8091/:8093/:8094 processes and starts `bin/dashboard` on :8090. The agent does not stop the running dashboards itself.
