# Market Spike Watch Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Detect Station Manager bid spikes each arbitrage-scanner cycle. Alert the operator for craftsman-1 stock. Let opted-in fleet workers consign other stock to haulers.

**Architecture:**
- Detection, classification and holdings join run in pkg/market.
- State lives in a new `market_spikes` table in market.db.
- The live `arbitrage-scanner watch` runs a spike pass before each scan. It writes a one-line alert log for spikes that craftsman-1 holds stock for.
- Fleet workers with `spike_consign: true` treat active consignable spike items as extra `consign_offer` entries. The faction puller also treats them as `faction_pull` entries. Routes reuse the existing `withdraw_then_sell` pipeline.
- linedash (:8093) shows an active-spikes section.

**Tech Stack:** Go 1.24, database/sql + modernc sqlite, html/template.

**Spec:** docs/superpowers/specs/2026-12-01-market-spike-watch-design.md

## Global Constraints

- Go 1.24+ idioms (range over int, `b.Loop()`); new code passes `golangci-lint` with no new findings.
- Run `go build ./...` and `go test ./...` before every commit. Binaries go in `bin/` only.
- Never `time.Sleep` in pkg/worker; never `git add -A` (dirty data files) — commit explicit paths.
- New market.db tables go in `pkg/market/schema.sql` as `CREATE TABLE IF NOT EXISTS` (that file is the migration path).
- Station Manager bid = `market_orders.source = 'station'`, `side = 'buy'`.
- Defaults: `--spike-ratio 5`, `--spike-min-price 1000`, `--spike-min-value 500000`; no-baseline items qualify at bid ≥ 10 × min-price.
- Kinds: `ramp` (daily max rose on ≥3 of last 4 day-steps AND ≥2 stations qualify), `blocker` (exactly 1 station qualifies, depth ≤ 2, ratio ≥ 50), else `shortage`.
- Re-alert only when bid ≥ 1.5 × `alerted_bid`.
- craftsman-1 (`market.OperatorAgent = "craftsman-1"`) stock is never consigned, pulled or sold; it only alerts.
- No notify-send / desktop popups.
- Alert log path: `data/spike-alerts.log`. Line format (exact):
  `<RFC3339 UTC minute>Z SPIKE <kind> <item> <bid with commas> x<depth> @ <station> (<ratio>x) — craftsman-1 holds <n> @ <loc>[, <n> @ <loc>…]`
  Ratio is written as `new` when there is no baseline.

## Review Focus

1. **A filled or withdrawn bid comes back as current.** The current-bid read must use the station-latest liveness gate (`datetime()` on both sides). Owner: Task 2, `TestCurrentStationBidsDropsVanishedOrder`.
2. **A spike item is also on that worker's `--shopkeep` list.** Shopkeep and consign sharing an item is a known silent crash loop, so the merge skips it. Owner: Task 5, `TestMergeSpikeOffersSkipsShopkeepItems`.
3. **Pulled spike stock gets swept back to faction storage before it is reported.** The deposit sweep must exempt active spike items. Owner: Task 5, `TestDepositHeldIncludesActiveSpikeItems`.
4. **The spike ends while stock is pulled.** The exemption lapses so the next sweep returns it. Owner: Task 5, `TestDepositHeldDropsEndedSpikeItems`.
5. **assets.db is missing or locked.** The pass must not alert "holds 0", and must not mark items consignable on zero holdings. It logs and skips alerts for that cycle. Owner: Task 4, `TestSpikePassSkipsAlertsWhenHoldingsFail`.

---

### Task 1: Spike detection core (pure)

**Files:**
- Create: `pkg/market/spike.go`
- Test: `pkg/market/spike_test.go`

**Interfaces:**
- Produces:
  ```go
  const OperatorAgent = "craftsman-1"
  type StationBid struct { ItemID, StationID string; Price, Depth float64 } // top station-manager level
  type DailyMax struct { Day string; Price float64 }                         // Day = "2006-01-02", ascending
  type SpikeOptions struct { Ratio, MinPrice, MinValue float64 }
  func DefaultSpikeOptions() SpikeOptions // {5, 1000, 500000}
  type Spike struct {
      ItemID, StationID, Kind string // Kind: "blocker" | "ramp" | "shortage"
      Bid, Depth, Baseline, Ratio float64 // Ratio 0 when Baseline == 0
  }
  func Baseline(history []DailyMax, today string) float64 // median of the 7 days before today; 0 if none
  func DetectSpikes(bids []StationBid, history map[string][]DailyMax, today string, o SpikeOptions) []Spike
  ```

- [ ] **Step 1: Write the failing tests** — the vintage series is real data from 12-01:

```go
var vintageHist = []DailyMax{{"2026-11-24", 1349}, {"2026-11-25", 1709}, {"2026-11-26", 3280},
    {"2026-11-27", 3281}, {"2026-11-28", 19332}, {"2026-11-29", 33175}, {"2026-11-30", 73873}}

func TestBaselineIsMedianOfPriorSevenDays(t *testing.T) {
    if got := Baseline(vintageHist, "2026-12-01"); got != 3281 { t.Fatalf("got %v want 3281", got) }
}
func TestBaselineIgnoresToday(t *testing.T) {
    h := append(slices.Clone(vintageHist), DailyMax{"2026-12-01", 316254})
    if got := Baseline(h, "2026-12-01"); got != 3281 { t.Fatalf("got %v", got) }
}
func TestDetectRampAcrossStations(t *testing.T) {
    bids := []StationBid{{"nebula_stellar_vintage", "market_prime_exchange", 316254, 1},
        {"nebula_stellar_vintage", "gold_run_extraction_hub", 316254, 1},
        {"nebula_stellar_vintage", "sol_central", 22, 1}}
    got := DetectSpikes(bids, map[string][]DailyMax{"nebula_stellar_vintage": vintageHist}, "2026-12-01", DefaultSpikeOptions())
    // 2 spikes (sol_central below ratio), both "ramp", Ratio ≈ 96.39
}
func TestDetectBlocker(t *testing.T) {
    h := []DailyMax{{"2026-11-28", 23}, {"2026-11-29", 23}, {"2026-11-30", 23}}
    bids := []StationBid{{"heavy_mass_driver", "blood_forge_smelting_works", 637079, 1}}
    // 1 spike, Kind "blocker", Baseline 23
}
func TestDetectShortageWhenSingleStationButDeep(t *testing.T) {
    // same as blocker but Depth 30 → Kind "shortage"
}
func TestNoBaselineQualifiesOnlyAtTenTimesMinPrice(t *testing.T) {
    // no history; bid 9999 → no spike; bid 10000 depth 1 → 1 spike, Ratio 0, Kind "blocker"
}
func TestBelowMinPriceNeverSpikes(t *testing.T) {
    // history baseline 10, bid 900 (90x) → no spike
}
```

- [ ] **Step 2:** Run `go test ./pkg/market -run 'Baseline|Detect' -v`. Expected: FAIL (undefined: Baseline).
- [ ] **Step 3:** Implement in `pkg/market/spike.go`.
  - **Ramp test:**
    - Build the series from the 4 days before today.
    - Append today's max of the qualifying bids.
    - Count rises across the 4 steps; ramp needs ≥ 3 rises.
  - **Blocker:** ratio ≥ 50, or no baseline.
  - **Output order:** item, then station.
- [ ] **Step 4:** Run the same command. Expected: PASS.
- [ ] **Step 5:** Commit: `git add pkg/market/spike.go pkg/market/spike_test.go && git commit -m "market: spike detection core (baseline, kinds)"`

### Task 2: Spike data access and state table

**Files:**
- Modify: `pkg/market/schema.sql` (append table)
- Create: `pkg/market/spike_store.go`
- Test: `pkg/market/spike_store_test.go`

**Interfaces:**
- Consumes: Task 1 types.
- Produces:
  ```go
  func (c *Collector) CurrentStationBids(ctx context.Context, minPrice float64) ([]StationBid, error)
  func (c *Collector) DailyMaxBids(ctx context.Context, items []string, from, to string) (map[string][]DailyMax, error) // market_ohlcv side='buy', days [from,to)
  type SpikeHoldings struct { Operator, Fleet float64; OperatorLocs, FleetLocs string } // "11 @ frontier_station, ..."
  type SpikeAlert struct { Spike; Holdings SpikeHoldings; Line string }
  func (c *Collector) RecordSpikes(ctx context.Context, spikes []Spike, hold map[string]SpikeHoldings, o SpikeOptions, now time.Time) ([]SpikeAlert, error)
  func (c *Collector) ActiveSpikeItems(ctx context.Context, now time.Time) (map[string]float64, error) // consignable item → min route value
  type SpikeRow struct { ItemID, StationID, Kind string; Bid, Depth, Baseline, Ratio, PeakBid, OperatorUnits, FleetUnits float64; OperatorLocs, FleetLocs string; Consignable bool; FirstSeen, LastSeen time.Time }
  func (c *Collector) ActiveSpikes(ctx context.Context) ([]SpikeRow, error) // newest first_seen first
  ```
- Table `market_spikes`:
  - Primary key: `(item_id, station_id)`.
  - Columns: `kind, bid, depth, baseline, ratio, peak_bid, alerted_bid, operator_units, fleet_units, operator_locs, fleet_locs, consignable INTEGER, status TEXT ('active'|'gone'), first_seen, last_seen`.

- [ ] **Step 1: Write failing tests:**
  - `TestCurrentStationBidsTopLevelStationOnly`: a player bid above the station bid is ignored. Returns the top station level and its depth.
  - `TestCurrentStationBidsDropsVanishedOrder`:
    1. Station X is captured at T0 with item A and item B.
    2. It is captured at T1 = T0+10m with item B only.
    3. Expected: A is absent.
  - `TestDailyMaxBidsGroupsByUTCDay`: 3 hourly buckets on one day give one DailyMax holding the highest.
  - `TestRecordSpikesAlertsOnlyWhenOperatorHolds`:
    1. Two spikes; operator holds item 1 only.
    2. Expected: one alert. Its `Line` equals exactly `2026-12-01T23:03Z SPIKE blocker heavy_mass_driver 637,079 x1 @ blood_forge_smelting_works (27,699x) — craftsman-1 holds 11 @ frontier_station`.
  - `TestRecordSpikesReAlertsAtFiftyPercentRise`:
    1. Same spike, bid 100k, then 140k: no second alert.
    2. Then 150k: an alert.
  - `TestRecordSpikesMarksGone`: a spike absent from the next call leaves status `gone`, and `ActiveSpikes` omits it.
  - `TestConsignableUsesFleetUnitsAndDepth`:
    - bid 227027, depth 30, fleet 86: consignable, since 227027×30 ≥ 500k.
    - bid 17577, depth 1, fleet 243: not consignable.
  - `TestActiveSpikeItemsIgnoresStaleRows`: rows with `last_seen` older than 30m are not returned.
- [ ] **Step 2:** Run `go test ./pkg/market -run 'Spike|StationBids|DailyMax' -v`. Expected: FAIL.
- [ ] **Step 3:** Implement.
  - **CurrentStationBids:** reuse the demand-ledger `station_latest` gate pattern (pkg/market/demand.go `LoadCurrentBuyOrders`), filtered to `source='station' AND side='buy' AND price_each >= minPrice`.
  - **Gate rule:** consignable means `max over the item's spikes of Bid × min(Depth, Fleet) ≥ o.MinValue`.
  - **Integer formatting in Line:** thousands commas.
- [ ] **Step 4:** Same command. Expected: PASS. Also run `go test ./pkg/market`. Expected: PASS.
- [ ] **Step 5:** Commit schema.sql, spike_store.go and its test.

### Task 3: Holdings from assets.db

**Files:**
- Create: `pkg/market/spike_holdings.go`
- Test: `pkg/market/spike_holdings_test.go`

**Interfaces:**
- Produces: `func LoadSpikeHoldings(ctx context.Context, assetsPath string, items []string) (map[string]SpikeHoldings, error)`.
  - Opens assets.db read-only (`?mode=ro`).
  - Sums `agent_storage_items`, `faction_storage_items` and `agent_cargo` for the items.
  - Operator = rows whose `agents.agent_id == OperatorAgent`. Fleet = everything else; faction rows are labelled `CRFT@<base_id>`.
  - Locs are listed largest first, at most 5, each formatted `<n> @ <base_or_label>`.
- [ ] **Step 1: Write failing tests:**
  - `TestLoadSpikeHoldingsSplitsOperator` uses a temp assets.db built with the real column names: `agents(player_id, agent_id, username, first_seen, last_seen)`, `agent_storage_items(player_id, base_id, item_id, name, quantity, size, captured_at)`, `faction_storage_items(faction_id, base_id, …)` and `agent_cargo(player_id, ship_id, item_id, …)`.
    - craftsman-1 holds 832 @ treasure_cache_trading_post and 101 @ gold_run_extraction_hub.
    - Faction holds 86.
    - explorer-3 holds 101.
    - Expected: Operator = 933 with OperatorLocs `832 @ treasure_cache_trading_post, 101 @ gold_run_extraction_hub`, and Fleet = 187.
  - `TestLoadSpikeHoldingsMissingFileErrors`: a nonexistent path returns an error, never an empty map.
- [ ] **Step 2:** Run `go test ./pkg/market -run SpikeHoldings -v`. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run the same command. Expected: PASS.
- [ ] **Step 5:** Commit.

### Task 4: Scanner — spike pass, subcommand, spike route gate

**Files:**
- Modify: `pkg/market/types.go` (`ScanOptions`), `pkg/market/consign.go:149`
- Create: `pkg/market/spike_pass.go`, `cmd/arbitrage-scanner/spikes.go`
- Modify: `cmd/arbitrage-scanner/main.go` (usage + `spikes` dispatch), `cmd/arbitrage-scanner/watch.go` (run the pass before `ScanArbitrage`)
- Test: `pkg/market/spike_pass_test.go`, `pkg/market/consign_test.go`, `cmd/arbitrage-scanner/main_test.go`

**Interfaces:**
- Consumes: Tasks 1–3.
- Produces:
  ```go
  // ScanOptions gains:
  SpikeMinValue map[string]float64 `json:"spike_min_value"` // item → gross floor for consigned routes of that item
  type SpikePass struct { AssetsPath string; Opts SpikeOptions; AlertLog io.Writer; Now func() time.Time; hist map[string][]DailyMax; histDay string }
  func (p *SpikePass) Run(ctx context.Context, c *Collector) ([]SpikeAlert, error)
  ```
- **Run** does the following, in order:
  1. `CurrentStationBids`.
  2. Refresh `hist` via `DailyMaxBids(items, today-7d, today)`, only when `histDay != today`, so the 35 s OHLCV read happens once per UTC day.
  3. `DetectSpikes`.
  4. `LoadSpikeHoldings`. On error: return the error **without** calling RecordSpikes.
  5. `RecordSpikes`, then write each alert `Line + "\n"` to AlertLog.
- **Watch loop:** each cycle runs the pass, then sets `opts.SpikeMinValue` from `ActiveSpikeItems`, then calls ScanArbitrage. A pass error is printed and the scan still runs.
- **New flags on scan and watch:**
  - `--assets-db-path` (default `data/assets.db`)
  - `--spike-ratio`, `--spike-min-price`, `--spike-min-value`
  - `--spike-alert-log` (default `data/spike-alerts.log`, opened O_APPEND|O_CREATE)
  - `--no-spikes`
- **`arbitrage-scanner spikes [--json]`** runs one pass with alert output to stdout, then prints `ActiveSpikes` as a table.
- [ ] **Step 1: Write failing tests:**
  - `TestSpikePassSkipsAlertsWhenHoldingsFail`: a bad AssetsPath returns an error, and `market_spikes` stays empty.
  - `TestSpikePassWritesOperatorAlertLine`: seeded orders + ohlcv + assets produce exactly one line in the buffer.
  - `TestSpikePassReadsHistoryOncePerDay`: two runs on the same Now must not re-read history; use a counter seam on `hist`.
  - `TestConsignedSpikeRouteUsesSpikeFloor`:
    - consign stock of 30 units of X; a bid of 10,000 × 30 gives gross 300k.
    - With `SpikeMinValue{"X": 500000}`: no route.
    - Without it (MinProfit 5000): a route.
  - `TestParseScanArgsSpikeFlags`: flags parse into the config.
- [ ] **Step 2:** Run `go test ./pkg/market ./cmd/arbitrage-scanner -run 'SpikePass|SpikeRoute|SpikeFlags' -v`. Expected: FAIL.
- [ ] **Step 3:** Implement. In `consignCandidates`, the floor is `opts.SpikeMinValue[item]` when present, else `opts.MinProfit`.
- [ ] **Step 4:** Run the same command. Expected: PASS. Then `go test ./pkg/market ./cmd/arbitrage-scanner`. Expected: PASS.
- [ ] **Step 5:** `go build -o bin/arbitrage-scanner ./cmd/arbitrage-scanner`. Run `bin/arbitrage-scanner spikes --spike-alert-log /dev/null` against live data. Expected: the table lists nebula_stellar_vintage, or reports none if the bids are gone. Paste the output into the ledger.
- [ ] **Step 6:** Commit (explicit paths).

### Task 5: Worker `--spike-consign`

**Files:**
- Create: `pkg/worker/spike_consign.go`
- Test: `pkg/worker/spike_consign_test.go`
- Modify:
  - `cmd/worker/main.go`: flags `--spike-consign`, `--spike-keep`; the idle-pass closures at ~668–695; ConsignOffered at ~526.
  - `pkg/worker/dispatch.go`: ConsignOffered becomes a union with a live spike set.
  - `pkg/overmind/supervisor/config.go`: `SpikeConsign bool yaml:"spike_consign,omitempty"`, `SpikeKeep []string yaml:"spike_keep,omitempty"`.
  - `pkg/overmind/supervisor/supervisor.go`: forward both.

**Interfaces:**
- Consumes: `(*market.Collector).ActiveSpikeItems` (Task 2).
- Produces:
  ```go
  type SpikeSource interface { ActiveSpikeItems(ctx context.Context, now time.Time) (map[string]float64, error) }
  func ParseSpikeKeep(spec string) (map[string]int, error)                      // "item:n,..."
  func MergeSpikeOffers(explicit []ConsignOffer, spike map[string]float64, keep map[string]int, shop []ShopRule) []ConsignOffer
  func MergeSpikePulls(explicit []FactionPullRule, spike map[string]float64, keep map[string]int, shop []ShopRule) []FactionPullRule
  // Dispatch gains:
  SpikeItems func(ctx context.Context) map[string]bool // nil = none
  func (d *WorkerDispatch) depositHeld(ctx context.Context) map[string]bool    // ConsignOffered ∪ SpikeItems(ctx)
  ```
- **Merge rules:**
  - Explicit entries win; a spike item already listed is not duplicated.
  - Skip `energy_crystal`, and skip any item in `shop`.
  - Keep comes from `keep`, default 0.
- **Wiring in main.go:**
  - With `--spike-consign` (which needs `--handoff-queue` and a market DB), the ConsignOffer closure is installed even when `consignOffers` is empty. Each pass it merges `ActiveSpikeItems(now)` into the offers.
  - If `--faction-pull` is also set, the FactionPull closure merges spike pulls.
  - `dispatch.SpikeItems` reads the same source.
  - `faction_deposit` and `FactionDepositAll` use `depositHeld(ctx)`.
  - A read error leaves spike items empty for that pass, logged, never fatal.
- [ ] **Step 1: Write failing tests:**
  - `TestMergeSpikeOffersAddsActiveItems`: explicit `lead_shielding`, spike `{nebula_stellar_vintage: 5e5}` → both.
  - `TestMergeSpikeOffersSkipsShopkeepItems`: spike item in shop → not offered.
  - `TestMergeSpikeOffersRefusesEnergyCrystal`.
  - `TestMergeSpikeOffersExplicitKeepWins`: explicit `{X, Keep 5}` with spike keep `X:9` → Keep 5.
  - `TestMergeSpikePullsAppliesSpikeKeep`: keep `{ghost_rounds: 500}` → rule Keep 500.
  - `TestDepositHeldIncludesActiveSpikeItems`: `faction_deposit nebula_stellar_vintage` while it is a spike item → no deposit call on the mock.
  - `TestDepositHeldDropsEndedSpikeItems`: the SpikeItems func returns empty → the deposit happens.
  - `TestSupervisorForwardsSpikeConsign`: a spec with `SpikeConsign: true, SpikeKeep: ["ghost_rounds:500"]` → args contain `--spike-consign` and `--spike-keep ghost_rounds:500`.
- [ ] **Step 2:** Run `go test ./pkg/worker ./pkg/overmind/supervisor -run 'Spike|DepositHeld' -v`. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run the same command, then `go test ./...`. Expected: PASS. Then `golangci-lint run ./pkg/worker/... ./pkg/overmind/... ./cmd/worker/...`. Expected: no new findings.
- [ ] **Step 5:** Commit (explicit paths).

### Task 6: Dashboard section

**Files:**
- Modify: `pkg/linedash/market.go` (add `Spikes`), `pkg/linedash/render.go` (`boardData.Spikes`, `RenderBoard` gains a `spikes []SpikeView` param), `pkg/linedash/page.gohtml` (a section in `board` above the lines), `cmd/tools/line-dashboard/main.go:478` (pass spikes; a read error becomes a warning)
- Test: `pkg/linedash/market_test.go`, `pkg/linedash/render_test.go` (update the 4 existing `RenderBoard` calls to pass `nil`)

**Interfaces:**
- Produces:
  - `func (m *Market) Spikes(ctx context.Context) ([]SpikeView, error)`, which reads `market_spikes WHERE status='active'` directly in SQL (linedash does not import pkg/market).
  - `type SpikeView struct { Item, Station, Kind string; Bid, Ratio, Depth float64; Operator, Fleet string; Consignable bool; FirstSeen time.Time }`.
- **Section format:**
  - Heading: "Spikes (Station Manager)".
  - Columns: Kind · Item · Bid · ×normal · Depth · craftsman-1 holds · Fleet holds · Auto-consign · Since.
  - The section is hidden when the list is empty.
- [ ] **Step 1: Write failing tests:**
  - `TestMarketSpikesActiveOnly`: active and gone rows → only active.
  - `TestRenderBoardShowsSpikes`: the HTML contains `Spikes (Station Manager)`, `heavy_mass_driver` and `637,079`.
  - `TestRenderBoardHidesEmptySpikes`.
- [ ] **Step 2:** Run `go test ./pkg/linedash -run 'Spikes' -v`. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `go test ./pkg/linedash ./cmd/tools/line-dashboard`. Expected: PASS.
- [ ] **Step 5:** Commit.

### Task 7: Rollout (operator-gated steps marked ⚠)

- [ ] **Step 1:** `go build -o bin/ ./cmd/arbitrage-scanner ./cmd/worker ./cmd/tools/line-dashboard`.
- [ ] **Step 2:** Restart the scanner with the same args it runs with today (`watch --interval 10m --offset 3m --market-db-path data/market.db`). Find the pid with `pgrep -af '[b]in/arbitrage-scanner'`. Confirm the first cycle prints a spike pass and `data/spike-alerts.log` exists.
- [ ] **Step 3:** Restart line-dashboard the same way. Confirm the board at http://localhost:8093/ renders.
- [ ] **Step 4: ⚠** Add `spike_consign: true` to miningbot_0000 in `data/overmind/crft-mining-fleet.yaml`, then SIGHUP the overmind that owns that yaml. Do this only after the operator OKs it. Confirm a `consign_stock` row appears for a spike item on its next idle pass.
- [ ] **Step 5:** Start a session Monitor on `tail -F data/spike-alerts.log`. It posts each line as the one-line ping.
- [ ] **Step 6:** Update memory: a new reference memory for spike watch, plus an index_market_economy hub line. Then `make memory-sync` and commit docs/memory.
