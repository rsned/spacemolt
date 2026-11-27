# Looter Wreck Tow Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Hunters record every wreck they see into the KB; a new `tow` worker role flies looter to those wrecks, sweeps each POI, tows a ship wreck to a salvage yard and scraps it (or sells it).

**Architecture:** A new KB table `wreck_sightings` (migration 79) behind a `knowledge.WreckSightingStore` interface implemented by `*SQLiteKB` (the `FactionIntelStore` pattern). `huntLootCarcass` upserts the whole `get_wrecks` read. A new `pkg/worker/tow.go` splits pure planning (`pickTowTarget`, `pickSalvageYard`) from one-trip I/O (`TowTrip`), dispatched as `role: tow` with yaml fields `tow_mode` and `tow_home_station`.

**Tech Stack:** Go 1.24, SQLite KB (pkg/knowledge), worker/supervisor packages.

**Spec:** docs/superpowers/specs/2026-11-27-looter-wreck-tow-design.md

## Global Constraints

- Scrap by default; `tow_mode: sell` only for the unlock missions (operator).
- Tow anything that can be towed: no owner/killer/insurance filter; filters are tier (wreck hull tier <= own hull tier, KB `ships.tier`), untowed, not about to expire.
- Before leaving any POI, sweep it: loot creature carcasses with cargo while hold space lasts; upsert other ship wrecks as `open`.
- Never take one of our hunters' carcasses seen in the last 5 minutes (wall clock, `seen_at`).
- Never release a tow except at the yard POI, or to flee a fight (ship before wreck).
- Default scrap yard: CJ (`c976fa7df53c87f9616165d7d411b41a`) unless the nearest yard is more than `towHomeDetourJumps` (= 4) jumps closer; yards come from KB `base_services` `salvage_yard`, never hard-coded.
- Insurance recovery missions are phase 2: record `insurance_policy_id`, do nothing else with it.
- Never edit an applied migration; golangci-lint clean; no `time.Sleep` in pkg/worker; binaries in bin/; `go build ./... && go test ./...` before each commit; commit explicit paths only.

## Review Focus

- A hunter's own carcass row must show what was LEFT after looting, not what was there (else looter flies to empty carcasses).
- `get_wrecks` at the target POI shows the wreck gone or `towed_by_player_id` set: mark `gone`, still sweep, never error out of the loop.
- Ship class missing from the KB catalog (tier unknown): skip the wreck, don't assume tier 0.
- Tow fails or delivery autopilot fails mid-route: the tow is kept (no `release_tow`), the trip returns an error, and the next trip resumes delivery because the ship is still towing.
- Flee while towing: the server's refusal text is unmeasured; a mismatch means the ship stays in the fight. Check the flee path against the first real tow.
- No salvage yard reachable (all routes avoided): the trip reports and returns without releasing; it must not spin.

---

### Task 1: KB `wreck_sightings` store

**Files:**
- Modify: `pkg/knowledge/sqlite_migrations.go` (append migration 79 `wreck_sightings`)
- Create: `pkg/knowledge/wreck_sightings.go`
- Test: `pkg/knowledge/wreck_sightings_test.go`

**Interfaces:**
- Produces:
  ```go
  type WreckSighting struct {
      WreckID, Type, ShipClass, POIID, SystemID, VictimName, KillerName string
      ModulesJSON, CargoJSON, InsurancePolicyID, TowedBy string
      SalvageValue int
      ExpireTick, SeenTick int64
      SeenAt time.Time
      SeenBy, Status string // Status: "open" | "taken" | "gone"
  }
  type SalvageYard struct{ BaseID, BaseName, POIID, SystemID string }
  type WreckSightingStore interface {
      UpsertWreckSightings(ctx context.Context, rows []WreckSighting) error
      OpenWreckSightings(ctx context.Context) ([]WreckSighting, error)
      MarkWreckSighting(ctx context.Context, wreckID, status string) error
      SalvageYards(ctx context.Context) ([]SalvageYard, error)
  }
  func WreckSightingFromAPI(w serverapi.Wreck, seenBy string, seenTick int64, seenAt time.Time) WreckSighting
  var _ WreckSightingStore = (*SQLiteKB)(nil)
  ```
  Table: primary key `wreck_id`; columns as the struct (snake_case), `seen_at` TEXT RFC3339. Upsert overwrites every column except it never moves `status` from `taken`/`gone` back to `open` unless the new row's TowedBy is empty and it was `gone` (a wreck seen again is open again). `SalvageYards` joins `base_services` (`service_name='salvage_yard'`) to `bases` (poi_id) and `pois` (system_id), skipping bases with no POI.

- [ ] **Step 1: Write failing tests** — `TestWreckSightingUpsertAndOpen` (insert two, `OpenWreckSightings` returns both with every field round-tripped; re-upsert with new cargo replaces it), `TestWreckSightingMarkTakenStaysTaken` (mark `taken`, upsert again → not in open list), `TestWreckSightingGoneReopensWhenSeenUntowed`, `TestSalvageYardsFromBaseServices` (two bases, one with salvage_yard → one yard with POI and system), `TestWreckSightingFromAPI` (modules/cargo marshalled to JSON, `Type` "" kept as "").
- [ ] **Step 2: Run, expect FAIL** — `go test ./pkg/knowledge/ -run 'WreckSighting|SalvageYards'` → compile errors.
- [ ] **Step 3: Implement** migration 79 and `wreck_sightings.go`.
- [ ] **Step 4: Run, expect PASS**; then `go test ./pkg/knowledge/` and `golangci-lint run ./pkg/knowledge/...`.
- [ ] **Step 5: Commit** — `kb: wreck_sightings table and salvage yard lookup`.

### Task 2: Hunters record every wreck

**Files:**
- Modify: `pkg/worker/hunt.go` (`huntLootCarcass`)
- Test: `pkg/worker/hunt_wreck_sightings_test.go` (reuse `newHuntNeedFake`, `huntNeedKBFixture`, `huntNeedDeps` from hunt_delivery_test.go)

**Interfaces:**
- Consumes: Task 1 `WreckSightingStore`, `WreckSightingFromAPI`.
- Produces: `func huntRecordWrecks(ctx context.Context, deps HuntDeps, out io.Writer, wrecks []serverapi.Wreck, own string, looted map[string]float64)`; store obtained by `deps.KB.(knowledge.WreckSightingStore)` (absent → no-op).

Call it once per `get_wrecks` read, on every return path after a successful parse (carcass found or not), AFTER the loot loop. For the wreck whose id is `own`, subtract `looted[itemID]` from its cargo (drop items at 0); if salvaged, record it as `taken`. Tick from `deps.Client.GetState().CurrentTick` style field already used in hunt.go; `seen_at` = `time.Now()`. A store error is logged, never returned.

- [ ] **Step 1: Write failing tests** — `TestHuntRecordsOtherWrecksAtPOI` (get_wrecks returns own carcass + a ship wreck `gauntlet` + another carcass → 3 rows, the ship row has modules/salvage_value/insurance id), `TestHuntRecordsOwnCarcassRemainder` (carcass 6 hide_scrap, hold room 4 → row cargo shows 2 hide_scrap), `TestHuntRecordsWhenOwnCarcassMissing` (no victim match → other wrecks still recorded).
- [ ] **Step 2: Run, expect FAIL** — `go test ./pkg/worker/ -run HuntRecords`.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run, expect PASS**; `go test ./pkg/worker/ -run Hunt`; lint `./pkg/worker/...`.
- [ ] **Step 5: Commit** — `hunt: record every wreck the post-kill scan sees`.

### Task 3: Tow planning (pure)

**Files:**
- Create: `pkg/worker/tow_plan.go`
- Test: `pkg/worker/tow_plan_test.go`

**Interfaces:**
- Consumes: Task 1 types.
- Produces:
  ```go
  const towHomeDetourJumps = 4
  const towFreshCarcassAge = 5 * time.Minute
  type towTarget struct{ Sighting knowledge.WreckSighting; Jumps int }
  func pickTowTarget(sightings []knowledge.WreckSighting, ownTier int, tierOf map[string]int, jumps map[string]int, nowTick, ticksPerJump int64) (towTarget, bool)
  func pickSalvageYard(yards []knowledge.SalvageYard, jumps map[string]int, homeBaseID string) (knowledge.SalvageYard, bool)
  func towCarcassFree(s knowledge.WreckSighting, ourAgents map[string]bool, now time.Time) bool
  ```
  `pickTowTarget`: only `Type != "creature"`, `Status == "open"`, `TowedBy == ""`, `tierOf[ShipClass]` known and `<= ownTier`, `jumps[SystemID]` known (not `navigation.RouteInf`), and `ExpireTick == 0 || ExpireTick > nowTick + int64(jumps+2)*ticksPerJump`. Score `SalvageValue / (jumps+1)`; ties → fewer jumps, then wreck id. `pickSalvageYard`: nearest reachable yard; the home yard wins unless nearest is more than `towHomeDetourJumps` jumps closer. `towCarcassFree`: false when `KillerName` is one of ours and `now - SeenAt < towFreshCarcassAge`.

- [ ] **Step 1: Write failing tests** — table tests `TestPickTowTarget` (cases: carcass skipped; tier 2 skipped at own tier 1; unknown class skipped; towed skipped; expiring skipped; unreachable skipped; best value-per-jump wins; tie on jumps then id), `TestPickSalvageYard` (home within 4 extra jumps wins; home 5 farther loses; none reachable → false), `TestTowCarcassFree` (ours 2 min old → false; ours 10 min → true; stranger's → true).
- [ ] **Step 2: Run, expect FAIL** — `go test ./pkg/worker/ -run 'PickTow|PickSalvage|TowCarcass'`.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run, expect PASS**; lint.
- [ ] **Step 5: Commit** — `tow: target and yard selection`.

### Task 4: Tow trip (I/O)

**Files:**
- Create: `pkg/worker/tow.go`
- Test: `pkg/worker/tow_test.go` (a `towFakeClient` embedding the existing worker fake pattern; scripted `get_wrecks` per POI, records calls)

**Interfaces:**
- Consumes: Tasks 1 and 3; `Autopilot(ctx, AutopilotDeps, system, poi)` (pkg/worker/autopilot.go) with `AvoidSystemsPath`; `dockIdempotent`; client `GetWrecks`, `LootWreck`, `TowWreck`, `ReleaseTow`, `ScrapWreck`, `SellWreck`; `finditem.JumpsTo` for jump maps.
- Produces:
  ```go
  type TowDeps struct {
      Client game.GameClient; KB knowledge.Base; Out io.Writer
      AgentID, Mode, HomeBaseID, AvoidSystemsPath string // Mode "scrap"|"sell"
      OurAgents map[string]bool // hunter usernames, for the fresh-carcass guard
      Now func() time.Time
  }
  func TowTrip(ctx context.Context, deps TowDeps) error
  func towSweepPOI(ctx context.Context, deps TowDeps, wrecks []serverapi.Wreck, keep string) // loot carcasses, upsert others
  ```
  Order: (a) if already towing (state shows a tow; else first `get_wrecks` shows `towed_by_player_id` = self), skip to delivery; (b) pick target, autopilot to its POI, `get_wrecks`, sweep, `tow_wreck` (gone/towed → mark `gone`, return nil); (c) pick yard, autopilot to its POI, dock, `scrap_wreck` or `sell_wreck`, mark `taken`; on failure keep the tow and return the error; (d) when the yard is the home station, deposit the hold's loot and the scrap output to faction storage with the existing faction-deposit helper used by the haul-leftovers path (find it by `faction_deposit` in pkg/worker; ledger which one). Flee: if the battle flee gate fires while towing and the flee is refused because of the tow, `release_tow`, flee, and upsert the wreck `open` at that POI (the error text is unknown until measured; match on "tow"). Nothing to do → log `tow: no towable wreck` and return nil (the dispatch loop paces).

- [ ] **Step 1: Write failing tests** — `TestTowTripTowsAndScraps` (one sighting, yard = CJ → calls in order: get_wrecks, tow_wreck, dock, scrap_wreck; row `taken`), `TestTowTripSellMode`, `TestTowTripSweepsPOI` (target POI has 2 carcasses with cargo + another ship wreck → loot_wreck ×2 within hold, other ship upserted `open`), `TestTowTripSkipsFreshHunterCarcass`, `TestTowTripTargetGone` (marked `gone`, no tow_wreck, sweep still runs), `TestTowTripDeliveryFailureKeepsTow` (scrap returns error → no release_tow, error returned), `TestTowTripNoTarget`, `TestTowTripHomeYardDeposits`, `TestTowTripFleeRefusedReleasesTow` (flee returns an error mentioning the tow → release_tow, then flee retried, sighting reopened).
- [ ] **Step 2: Run, expect FAIL** — `go test ./pkg/worker/ -run TowTrip`.
- [ ] **Step 3: Implement.** How the client exposes "currently towing" is unverified: check `get_ship`/state JSON for a tow field before coding (CLAUDE.md: never assume field names); if none exists, use the `get_wrecks` `towed_by_player_id` check and ledger the ruling.
- [ ] **Step 4: Run, expect PASS**; `go test ./pkg/worker/`; lint.
- [ ] **Step 5: Commit** — `tow: one-trip tow, sweep, scrap/sell worker`.

### Task 5: `role: tow` end to end

**Files:**
- Modify: `pkg/overmind/supervisor/config.go` (WorkerSpec `TowMode string yaml:"tow_mode,omitempty"`, `TowHomeStation string yaml:"tow_home_station,omitempty"`)
- Modify: `pkg/overmind/supervisor/supervisor.go` (forward `--tow-mode`, `--tow-home-station` only when set)
- Modify: `cmd/worker/main.go` (flags; set dispatch fields)
- Modify: `pkg/worker/dispatch.go` (fields `TowMode`, `TowHomeStation`; `case "tow"` builds TowDeps, `OurAgents` = the hunt fleet members read from the fleet yaml path already known to the worker, else empty; default mode scrap, default home CJ base id)
- Test: `pkg/overmind/supervisor/sweep_args_test.go`, `pkg/worker/dispatch_test.go`

- [ ] **Step 1: Write failing tests** — `TestTowArgsPassedThrough` (spec with both fields → both flags; without → neither), `TestDispatchTowRole` (role `tow` with no sightings → runs, logs `tow: no towable wreck`, no error); `TestDispatchTowRejectsBadMode` (`tow_mode: melt` → error naming the mode).
- [ ] **Step 2: Run, expect FAIL.**
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run, expect PASS**; `go build ./... && go test ./pkg/worker/ ./pkg/overmind/... ./cmd/worker/`; `golangci-lint run ./pkg/worker/... ./pkg/overmind/... ./cmd/worker/... ./pkg/knowledge/...`.
- [ ] **Step 5: Commit** — `worker: tow role (tow_mode, tow_home_station)`.

### Task 6: Rollout (ops, operator-paced)

- [ ] Rebuild `bin/worker`; SIGHUP/restart the hunt overmind so hunters record sightings; after an hour, `sqlite3 data/spacemolt-knowledge.db "select type,status,count(*) from wreck_sightings group by 1,2"` shows rows.
- [ ] After looter's pirate unlock and the operator's Finders Keepers gift at First Step Memorial: First Haul by hand in play_as. Record in the spec and memory: can a towing ship jump and dock, does docking keep the tow, do `scrap_wreck`/`sell_wreck` need a dock, measured speed while towing. If any answer contradicts Task 4's order, fix Task 4 first.
- [ ] Move looter from unlock-fleet.yaml to hunt-fleet.yaml as `role: tow, tow_mode: sell` (removed-set rule), run A Lucrative Sideline's 3 sales, then switch to `tow_mode: scrap` and an Advanced Tow Rig. Commit the yaml (explicit paths).
