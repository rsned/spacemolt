# Dashboard Launcher Design

**Date:** 2026-12-12
**Status:** draft, awaiting operator approval

## Intent

The fleet's dashboards have become separate programs. Each one is built, launched by hand from `docs/COLD_START.md`, logged and given a port on its own:

| Binary | Port | UI | Running today |
|---|---|---|---|
| `cmd/overmind-dashboard` | :8091 | React SPA (`frontend/dist`), SSE stream | yes |
| `cmd/tools/line-dashboard` | :8093 | Go-rendered HTML (`pkg/linedash`) | yes |
| `cmd/tools/station-console` | :8094 | Go + embedded `web/` (3D models, upkeep panel) | yes |
| `cmd/market-dashboard` | :8090 | Go + embedded `web/` | no |
| `cmd/tools/craft-dashboard` | :8091 (clashes with overmind) | Go + embedded mermaid | no |

The operator wants a single launcher instead: one binary on one port with one nav bar, where each dashboard is a **module** that can be shown or hidden and enabled or disabled. New pages are added as modules. The first new module is a **Resources** page, which is a separate follow-on design and out of scope here.

## Goals

- One binary, `bin/dashboard`, on one port (default `:8090`). It has one log and one start line in `COLD_START.md`.
- Each existing dashboard becomes a module mounted under its own path prefix:
  - `/overmind/`
  - `/lines/`
  - `/stations/`
  - `/market/`
  - `/craft/`
- A shared shell shows a top nav bar of the modules that are enabled and shown, plus a ⚙ Modules page.
- **Show/hide** controls whether a module appears in the nav. It can be changed live from the ⚙ page. A hidden module still serves its routes.
- **Enable/disable** controls whether a module is constructed and mounted at all. A disabled module has no routes, opens no database and runs no tickers. It is set in the config file and takes effect on launcher restart.
- Settings persist in a config file, `data/dashboard.yaml`, so they survive restarts.
- Adding a module is a small, documented step: implement the interface and register it in one list.

## Non-goals

- Live enable/disable of modules. The operator ruled this out: a restart is fine and must stay cheap.
- Redesigning any module's UI. Each keeps its current look and tech.
- The Resources page itself, which has its own design.
- Merging `pkg/unified` or `pkg/api` (the old agent/observer server and its `web/` UI), or `action-visualizer` or `persona`. These stay as they are.
- Auth or multi-user access. The dashboards stay localhost/LAN tools, as today.

## Anti-goals

- A restart of the launcher must not be expensive. No module may do heavy work at startup, such as a long scan, a game login or a large prewarm, before it starts serving. Anything slow is lazy, or runs on its existing ticker after startup.
- The launcher must not depend on the game server, workers or overminds being up. It reads the same files and databases the current dashboards read.
- No regression in what each dashboard shows or does today.

## Constraints

- Go 1.24+. Lint must pass (`golangci-lint`), and `go build ./...` and `go test ./...` must pass before commit. Binaries go in `bin/`.
- Sleeps or pauses in Go code use the `pkg/game/constants.go` Sleep constants.
- The overmind React app has hard-coded absolute paths, such as `fetch('/api/...')`, `EventSource` and the Vite base `/`. Station-console's embedded HTML uses `/static/...` and `/api/...`.
  - Every module must work under its prefix.
  - Front ends must build URLs relative to the module's base, either from a base the shell injects or from relative paths.
- Each module's existing flags (database paths and dirs) become fields in that module's section of `data/dashboard.yaml`, with the same defaults the binaries use today.

## Approaches considered

- **A. One binary with in-process modules (chosen).** Each dashboard's server code becomes a package that mounts its routes on a sub-mux under its prefix. The launcher owns the HTTP server, the nav shell and the config. This is the only option that actually reduces the number of programs. It needs a mechanical path-prefix refactor of each dashboard.
- **B. Launcher as process supervisor plus reverse proxy.** The current binaries keep running as children behind the launcher. Rejected: it hides the clutter instead of removing it, and still needs the same prefix work, because proxied pages request `/api/...`.
- **C. Landing page linking to the existing ports.** Rejected: nothing is consolidated.

## Design

### Module interface (package `pkg/dashboard`)

```go
type Module interface {
    ID() string          // "lines": path prefix and config key
    Title() string       // nav label
    // Mount registers the module's routes on mux. The launcher strips the
    // prefix, so the module sees "/" as its root. Must return quickly.
    Mount(ctx context.Context, mux *http.ServeMux, cfg ModuleConfig) error
    Close() error        // release DBs, stop tickers
}
```

- A single registry slice in `cmd/dashboard` lists every known module. The launcher reads `data/dashboard.yaml` and calls `Mount` only for enabled modules. It serves each one with `http.StripPrefix("/"+id, sub)`.
- `ModuleConfig` gives each module its decoded YAML section (its old flags) and its base path, e.g. `/lines/`, so that templates and front ends can build URLs.
- A module whose `Mount` fails is logged and shown in the ⚙ page as failed. It does not stop the other modules or the launcher.

### Shell

- **Layout (operator choice, 2026-12-12): A, a thin top tab bar**, about 34px.
  - It reads `SPACEMOLT | Home | <shown modules…> | ⚙`.
  - Home is always first and cannot be hidden.
  - Full-bleed modules get a floating menu button instead (see decision 8).
  - Safe corner: on a full-bleed page `nav.js` adds class `sm-fullbleed` to `<html>` and sets `--sm-safe-corner` (44px) on `:root`. The module must keep that top-left square free of content, offsetting any top-left block with `calc(... + var(--sm-safe-corner, 0px))` so it still renders if `nav.js` fails to load.
- `/` serves the **Home** page (below), not a redirect.
- The nav bar is served by the launcher as a small script (`/_shell/nav.js`) plus CSS. Each module page includes it with one line in its HTML head.
  - It is not an iframe. Each module stays a full page, so the SSE stream and the 3D canvas keep working as they do now.
- `/modules` is the ⚙ page. It lists every registered module with its enabled state (read-only, with a note that the change goes in the config file plus a restart), its shown toggle (live) and its mount status.
- `POST /_shell/modules/{id}/shown` flips the shown flag and rewrites `data/dashboard.yaml`.

### Home page (`/`)

Each module keeps its own detailed view. Home is a **simple full-fleet summary** that answers "is anything wrong, and what do we have" at a glance. It is part of the launcher, not a module. It reads the same databases and files read-only, and is cheap to render: it reads the latest snapshot rows and computes no history.

**Summary tiles:**

| Tile | Source |
|---|---|
| Agents | `data/agents/*` count. Shows how many are running (`bin/worker` processes) vs total |
| Credits | Sum of each agent's latest `agent_profile.credits` plus the CRFT faction treasury, shown separately |
| Fleets | Fleet yamls under `data/overmind/*-fleet.yaml` whose overmind is running |
| Stations / bases / gates / outposts | Our faction's owned bases from `base_snapshots` and faction captures, counted by kind. Kinds we don't capture yet, e.g. gates, show "—" until a capture exists |

**Top 5 urgent alerts:**
- Alerts are ranked by severity, then recency, with a "N more" link to a full alert list at `/alerts`.
- Each alert names the thing, the problem, the age of the data behind it, and links to the module with the detail.
- Alert sources are small, separate provider functions, so new ones are easy to add.
- Initial providers, all from data we already capture:
  1. **Station in danger:** a base's `condition` is not normal (wrecked or damaged), or `hull`/`shield` is below 50%, from `base_snapshots`.
  2. **Out of, or nearly out of, maintenance supplies:**
     - Upkeep runway under 1 day per item (the station console's `assets.ComputeUpkeep`).
     - Or a facility with `maintenance_satisfied = false`.
  3. **Power or life-support deficit:** `power_draw > power_supply`, or `life_support_demand > life_support_supply`.
  4. **Damaged facility:** `facility_snapshots.damaged`.
  5. **Ship lost or stranded:**
     - Agents quarantined or "unrescuable" in `data/overmind/rescue-queue.json`.
     - Ships destroyed in the last 24h, from the action log or death log.
  6. **Stale data:** a station's vitals or storage snapshot older than twice its capture interval. Stale data can hide every other alert.
- Each tile and alert shows its data's age, so a quiet Home page from stale data doesn't look like "all clear".

### Config (`data/dashboard.yaml`)

```yaml
addr: ":8090"
modules:
  overmind: { enabled: true,  shown: true, kb: data/spacemolt-knowledge.db, market_db: data/market.db, assets_db: data/assets.db, status_dir: ..., dist: frontend/dist }
  lines:    { enabled: true,  shown: true }
  stations: { enabled: true,  shown: true, db: data/assets.db, models: ..., base: ..., catalog: ... }
  market:   { enabled: false, shown: true, market_db: data/market.db, kb: data/spacemolt-knowledge.db }
  craft:    { enabled: false, shown: true, plans_dir: ..., refresh: ... }
```

- A missing file means every module is enabled with its current defaults, and the launcher writes the file once.
- A module listed in the file but not in the registry is ignored with a log line.

### Module migrations

Each migration moves the server construction out of `main.go` into a package, makes it prefix-safe and keeps its tests:

1. **overmind:**
   - Mount the `pkg/ovdash` handlers and the SSE hub. The snapshot and keyframe tickers start in `Mount` and stop in `Close`.
   - Serve `frontend/dist` with Vite `base: './'` or `/overmind/`.
   - Route every `fetch`/`EventSource`/`WebSocket` URL in `frontend/src` through one `apiBase()` helper.
   - The overmind routes are `/api/overmind/*`, `/api/catalog/*` and the fleet-admin POSTs.
   - Some components still call the old observer API (`/api/agents`, `/api/model`, `/api/skills`). Those calls are left pointing at whatever serves them today, so their behavior is unchanged.
2. **lines:** mount the `pkg/linedash` board. Templates emit links relative to the module base.
3. **stations:** mount the station-console server. The embedded `web/` uses relative `static/...` and `api/...` URLs.
4. **market:** port as a module, **disabled by default** because it isn't run today.
5. **craft:** port as a module, **disabled by default**. This also ends its port clash with overmind.

The old binaries are deleted once their module works in the launcher, and `COLD_START.md` replaces their launch lines with one `bin/dashboard` line. The old ports go away. This is a deliberate cutover.

## Decisions from the builder review (designer's calls, 2026-12-12)

1. **Old observer API calls** in the React app (`/api/agents`, `/api/model`, `/api/skills`, `/ws`):
   - Nothing serves these today. The old `pkg/unified` server on :8090 is not running, so they already fail on :8091.
   - They keep their current absolute URLs and keep failing the same way. That is no regression.
   - They do **not** go through `apiBase()`. Only `/api/overmind/*`, `/api/catalog/*`, the stream and the fleet-admin POSTs do.
   - The launcher does not proxy them.
2. **Startup must not block.**
   - The lines module starts its first board build in a background goroutine after `Mount` returns.
   - Until that build finishes, requests get a "warming up" page or a JSON 503 with `Retry-After`.
   - Every other module follows the same rule: no synchronous heavy work in `Mount`.
3. **Old ports and URLs:**
   - It's a clean break with no legacy aliases. A repo grep found only docs and `frontend/vite.config.ts` referring to :8090-:8094, and no scripts or tools.
   - Update `docs/COLD_START.md`, `docs/USAGE.md`, the runbooks and the two `cmd/*/README.md` files.
   - The launcher serves a global `/healthz`, and each module may expose `/<id>/healthz`.
4. **In-module links become base-relative**, built from `ModuleConfig.Base`. Tests that assert absolute `href="/line/..."` are updated. Old bookmarks are not preserved.
5. **The overmind SPA is built with a fixed Vite `base: '/overmind/'`.** There is no client-side router, so it is only ever served by the launcher. The `vite dev` proxy targets the launcher.
6. **Missing or unopenable database:**
   - `Mount` returns an error and the module shows as "failed" on ⚙.
   - Exception: the overmind module, where `assets.db` is optional, as it is today.
   - Each module opens its databases exactly as its binary does today. No mode changes.
7. **`data/dashboard.yaml`:**
   - The file is written atomically (temp file + rename) under a mutex. Comments are not preserved.
   - When missing, the full defaults are written, including every module's current flag defaults.
   - The file is gitignored; it's local operator state.
   - `-config` (default `data/dashboard.yaml`) and `-addr` flags exist, and `-addr` overrides the file.
8. **The nav bar:**
   - Each module includes `nav.js` itself with one `<script src="/_shell/nav.js">` line in its own HTML: the template, the embedded `index.html` or the React `index.html`. The launcher never rewrites responses.
   - `nav.js` highlights the active module from the URL prefix.
   - Modules flagged **full-bleed** get a small floating menu button instead of a bar, so their layout is untouched. The 3D station console is the only full-bleed module today.
9. **Staged cutover, one module per task.**
   - Each task moves the module's server and tests out of `package main` into a package (exporting what the tests need), mounts it in the launcher, updates the docs, and deletes that old binary and its `cmd/` dir.
   - Order: lines, then stations, then overmind, then market and craft.
10. **Lifecycle:**
    - On SIGINT or SIGTERM the launcher cancels the `Mount` context, which ends the SSE streams and tickers.
    - It then calls `http.Server.Shutdown` with a short timeout, then each module's `Close()`.
11. **Minor:**
    - `/modules`, `/alerts`, `/_shell/` and `/healthz` are reserved IDs and paths.
    - `/` is always the Home page. Home cannot be hidden.
    - There is no CSRF protection on the shown-toggle POST (LAN tool).

## Left to the builder

- Exact package names and layout under `pkg/` for each migrated module.
- The nav strip and floating-button markup and CSS (the nav layout itself is chosen by the operator; see Shell).
- The visual style of the nav strip, within "thin, readable, matches the existing dark dashboards".
- Test strategy per module. At minimum, an `httptest` check that each enabled module serves its index and one API route under its prefix, and that a disabled module returns 404.
