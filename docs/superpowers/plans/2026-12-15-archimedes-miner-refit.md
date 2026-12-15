# Archimedes Miner Refit Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Two new worker verbs, `buy_listed_ship` and `refit_mining`, let each miningbot buy a listed Archimedes and fit it for mining through fleet-do. Then a 2-bot pilot.

**Architecture:** Both verbs live in `pkg/worker` beside `switch_hull` and `fit_drones` and reuse their reply decoders (`ownedShipsReply`, `shipModules`). Each one is a no-op when its work is already done, so a re-run after a crash is safe. A scratchpad script chains the verbs per bot through fleet-do.

**Tech Stack:** Go 1.24, existing `game.GameClient` (`BrowseShips`, `BuyListedShip`, `ListShips`, `GetShip`, `UninstallMod`, `InstallMod`, `WithdrawItems`, `DepositItems`), `fakeClient` test double in `pkg/worker/dispatch_test.go`.

**Spec:** `docs/superpowers/specs/2026-12-15-archimedes-miner-refit-design.md`

## Global Constraints

- Pauses use `settle(ctx, game.Sleep*)` only, never `time.Sleep` (pkg/worker rule).
- New code passes `golangci-lint run ./pkg/worker/` with 0 issues. `go build ./...` and `go test ./...` must pass. Binaries go in `bin/`.
- Read reply field names from live payloads: browse_ships raw key `ship_listings`, fields `listings[].listing_id`, `class_id`, `price`. list_ships raw key `owned_ships`, see `ownedShipsReply`. get_ship raw key `ship`, see `shipModules`.
- Target fit, exactly: `modulated_mining_laser` ×2, `cargo_expander_iii` ×1, `cargo_expander_i` ×1 (CPU 18/18).
- Price ceiling for the rollout: 25000. Listing price today: 20000.
- Never `send_gift` from cargo. Parts reach the bot by officer `deliver` into the bot's storage.
- Commit only when the operator asks. Stage named files only. Trailer: `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

1. A listing is sold between browse and buy (another buyer). Expected: try the next cheapest qualifying listing, and fail only when none is left.
2. A re-run after the bot already bought (crash, timeout, retry). Expected: no second purchase when a stored or active hull of CLASS is here.
3. The hold overflows during refit. Archimedes cargo is 80, and 5 stripped modules plus 4 new ones at size 10 each would hit 90. Expected: deposit stripped modules to station storage before withdrawing the new ones.
4. A part is missing from storage. Expected: an error that names the item, with nothing half-installed beyond what already succeeded, so a re-run finishes the job.
5. A partly fitted ship, for example 1 modulated laser already on it. Expected: keep the matching modules and install only the shortfall.

---

### Task 1: `buy_listed_ship CLASS MAX_PRICE`

**Files:**
- Create: `pkg/worker/buy_listed_ship.go`
- Create: `pkg/worker/buy_listed_ship_test.go`
- Modify: `pkg/worker/dispatch.go` (add `"buy_listed_ship": true` to `supported`, add the case)
- Modify: `pkg/worker/dispatch_test.go` (fakeClient: record `BuyListedShip` ids; optional `buyListedErrs map[string]error`)

**Interfaces:**
- Consumes: `ownedShipsReply` (switch_hull.go), `d.Client.ListShips`, `d.Client.BrowseShips(ctx, nil)`, `d.Client.BuyListedShip(ctx, listingID)`, `GetRawJSON("owned_ships")`, `GetRawJSON("ship_listings")`.
- Produces: `func (d *WorkerDispatch) BuyListedShip(ctx context.Context, class string, maxPrice float64) error`, plus `func cheapestListings(raw []byte, class string, maxPrice float64) ([]shipListing, error)` returning qualifying listings sorted by price ascending. `type shipListing struct{ ListingID string \`json:"listing_id"\`; ClassID string \`json:"class_id"\`; Price float64 \`json:"price"\` }`.

- [ ] **Step 1: Write failing tests** in `buy_listed_ship_test.go`:
  - `TestCheapestListingsFiltersAndSorts`: raw with archimedes at 22000 (id b), 20000 (id a), 30000 (id c), plus cobble at 100 → `cheapestListings(raw,"archimedes",25000)` ids == `["a","b"]`.
  - `TestBuyListedShipBuysCheapest`: docked, owned_ships has only an active cobble → BuyListedShip called once with `"a"`, and the output contains `"a"` and `20000`.
  - `TestBuyListedShipSkipsWhenHullAlreadyHere`: owned_ships `ships` contains `{"class_id":"archimedes","is_active":false}` → zero BuyListedShip calls, nil error. The same holds when `active_ship_class` is `"archimedes"`.
  - `TestBuyListedShipTriesNextWhenSold`: buying `"a"` returns `errors.New("listing_not_found")` → then buys `"b"`, nil error.
  - `TestBuyListedShipNoneUnderCeiling`: only a 30000 listing → error containing `"no archimedes listing at or below 25000"`.
  - `TestBuyListedShipUndocked`: `Doc:false` → error containing `"not docked"`.
- [ ] **Step 2: Run** `go test ./pkg/worker/ -run 'BuyListedShip|CheapestListings' -v` → FAIL (undefined).
- [ ] **Step 3: Implement** the two functions in `buy_listed_ship.go`. Dispatch case: `buy_listed_ship CLASS MAX_PRICE`, where MAX_PRICE goes through `strconv.ParseFloat` and must be > 0. Usage error: `buy_listed_ship: want CLASS MAX_PRICE, got %v`. After a successful buy, `settle(ctx, game.SleepTick)`.
- [ ] **Step 4: Run** the same command → PASS. Then `golangci-lint run ./pkg/worker/` → 0 issues.

### Task 2: `refit_mining`

**Files:**
- Create: `pkg/worker/refit_mining.go`
- Create: `pkg/worker/refit_mining_test.go`
- Modify: `pkg/worker/dispatch.go` (`"refit_mining": true`, case with no args)
- Modify: `pkg/worker/dispatch_test.go` only if fakeClient lacks `DepositItems` recording (record item+qty).

**Interfaces:**
- Consumes: `shipModules(raw)` / `installedModule` (fit_drones.go), `d.isDocked()`, `d.Client.GetShip`, `UninstallMod(instanceID)`, `DepositItems(itemID, qty)`, `WithdrawItems(itemID, qty)`, `InstallMod(itemID)`.
- Produces: `var miningFit = []string{"modulated_mining_laser", "modulated_mining_laser", "cargo_expander_iii", "cargo_expander_i"}`, `func (d *WorkerDispatch) RefitMining(ctx context.Context) error`, and the pure planner `func planMiningRefit(installed []installedModule, want []string) (strip []installedModule, add []string)`.

- [ ] **Step 1: Write failing tests**:
  - `TestPlanMiningRefitArchimedesDefaults`: installed = 2× mining_laser_i, cargo_expander_i, ship_scanner_i, pulse_laser_i → strip has the 2 lasers + scanner + pulse (4, by instance id). cargo_expander_i is kept. add = `["modulated_mining_laser","modulated_mining_laser","cargo_expander_iii"]`.
  - `TestPlanMiningRefitPartial`: installed = 1 modulated + cargo_expander_iii → strip empty, add = `["modulated_mining_laser","cargo_expander_i"]`.
  - `TestPlanMiningRefitComplete`: installed = the full fit → both empty.
  - `TestRefitMiningOrder`: with defaults installed, the fake records calls in this order: all UninstallMod, then DepositItems for each stripped type id, then for each add item WithdrawItems(item,1) followed by InstallMod(item). That covers Review Focus 3.
  - `TestRefitMiningMissingPart`: WithdrawItems errors for `cargo_expander_iii` → error contains `"cargo_expander_iii"`, and both modulated lasers were installed.
  - `TestRefitMiningCompleteIsNoop`: full fit → no Uninstall, Withdraw or Install calls. Output contains `"already fitted"`.
  - `TestRefitMiningUndocked` → error containing `"not docked"`.
- [ ] **Step 2: Run** `go test ./pkg/worker/ -run 'MiningRefit|RefitMining' -v` → FAIL.
- [ ] **Step 3: Implement.** The planner matches by `TypeID` against a multiset of `want`. RefitMining does GetShip, plans, then uninstalls each strip item (`settle(ctx, game.SleepQuick)` between calls), deposits each stripped TypeID (qty 1 per module), and runs withdraw+install for each add item. It ends with GetShip and a log line listing the final TypeIDs.
- [ ] **Step 4: Run** → PASS. Then lint → 0 issues. Then `go build ./... && go build -o bin/worker ./cmd/worker && go test ./...` → all ok.

### Task 3: Pilot (ops, no repo code)

**Files:** `$SCRATCHPAD/archimedes.sh` (scratchpad, not committed).

- [ ] **Step 1:** Pick 2 running `pipeline_miner` miningbots nearest Haven (BFS on KB `connections` from each bot's status system to `haven`). Record their last 24h ore deposits as the baseline. The source is `agent_storage_items` deltas or the action log, whichever the bot has.
- [ ] **Step 2:** Restart those 2 workers onto the new `bin/worker`: kill the pid, and the overmind relaunches it.
- [ ] **Step 3:** File a banker override for 25000 per bot (same record shape as the trucker-106 override, `override: true`).
- [ ] **Step 4:** An officer delivers the parts into each bot's storage at `grand_exchange_station`: `deliver modulated_mining_laser 2 faction:b7ecd9b1ce7c2689d73d4f15f30dd134 grand_exchange_station <bot>`, `deliver cargo_expander_iii 1 faction:c976fa7df53c87f9616165d7d411b41a grand_exchange_station <bot>`. Locate a `cargo_expander_i` source first, or craft one by hand at CJ.
- [ ] **Step 5:** Per bot, through fleet-do: `autopilot haven <grand_exchange POI>`, `dock`, `buy_listed_ship archimedes 25000`, `switch_hull archimedes`, `refit_mining archimedes`. Expected: each prints ok. A `get_ship` read shows the 4-module fit.
- [ ] **Step 6:** After 24h, compare ore per hour against the baseline and report it to the operator. The operator decides whether to roll out to the remaining listings (18 seen on 12-15).
