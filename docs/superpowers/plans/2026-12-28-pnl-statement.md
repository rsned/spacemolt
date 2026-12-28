# P&L Statement Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A weekly profit-and-loss page at `/pnl/` on the dashboard, global and per faction, fed by a daily ledger rolled from the action log.

**Architecture:** A new package `pkg/pnl` turns `action_log_events` rows into signed cash entries (one rules table), rolls them per UTC day into a new SQLite file `data/pnl.db`, and builds statements from that ledger. `cmd/tools/pnl-roll` is the only writer. `pkg/dashboard/pnl` is a read-only dashboard module that serves the statement as JSON and draws the page with its own JS and inline SVG.

**Tech Stack:** Go 1.24+, `database/sql` with `modernc.org/sqlite`, `go:embed`, plain HTML/CSS/JS, `node --test` for the page's pure JS (as `pkg/dashboard/resources/jstest` does).

**Spec:** `docs/superpowers/specs/2026-12-27-pnl-statement-design.md`

## Global Constraints

- No new writer on `data/assets.db` or `data/market.db`: open both read-only by absolute path (copy `openRO` from `pkg/dashboard/balances/module.go`; a relative path in a `file:` URL fails).
- No change to what the workers capture or to their schedules.
- Every statement total is exact cash. The purchases-avoided memo is never added into a total.
- Money no event explains is shown as "Unexplained, net"; never dropped.
- `data_json` values are strings: parse amounts with `strconv.ParseFloat`; a missing or unparseable amount is 0.
- Weeks are Monday 00:00 UTC to the next Monday; week id is the ISO form `2026-W52`.
- Faction and fleet membership are today's assignment applied to all history.
- Any sleep uses a constant from `pkg/game/constants.go`. Binaries build to `bin/`.
- After each task: `go build ./...`, `go test` on the touched packages, `golangci-lint run` on them, all clean. Commit by pathspec only (the tree has unrelated dirty and staged files); never `git add -A`.
- Do the work in a git worktree (superpowers:using-git-worktrees). Read live data from `/home/robert/spacemolt/spacemolt/data` read-only; write `pnl.db` only where a task says.

## Review Focus

1. An event arriving days late (parked agent): the trailing re-roll must pick it up and a frozen week must not change. Test in Task 3 and Task 6.
2. An agent with no `agents` row or no `agent_profile` row: its money still counts, under agent id = player id, "No faction", fleet `other`. Test in Task 3.
3. A faction with fewer than two treasury readings in the week: the statement shows "not yet captured" and leaves treasury out of cash, without a zero that looks like a real figure. Test in Task 4.
4. The same day rolled twice, and two rolls overlapping: totals unchanged (replace, never append). Test in Task 3.
5. `?week=` or `?faction=` values that match nothing: HTTP 400 with a plain message, not an empty statement. Test in Task 7.

---

## File structure

| File | Responsibility |
|---|---|
| `pkg/pnl/rules.go` | `Classify`: one event to ledger entries and production rows. Bucket constants, `RulesVersion`. |
| `pkg/pnl/store.go` | `data/pnl.db` schema, open, replace-a-day, readers. |
| `pkg/pnl/roll.go` | Read `assets.db`, build the `World`, roll days, cash, treasury readings. |
| `pkg/pnl/statement.go` | `Build`, `RunRate`, `Trend`, week helpers, scopes and eliminations. |
| `pkg/pnl/memo.go` | Purchases-avoided memo from `market.db`. |
| `pkg/pnl/freeze.go` | Frozen weekly JSON and printable HTML. |
| `cmd/tools/pnl-roll/main.go` | `--once` / `--watch` job. |
| `pkg/dashboard/pnl/module.go`, `web/` | Dashboard module, API, page. |
| `cmd/dashboard/main.go`, `docs/COLD_START.md` | Mount the module; document the job. |

---

### Task 1: Ledger store

**Files:**
- Create: `pkg/pnl/store.go`
- Test: `pkg/pnl/store_test.go`

**Interfaces:**
- Produces:

```go
type Row struct { // one ledger row
	Day, PlayerID, AgentID, FactionID, Fleet string // Day is "2006-01-02"
	Account, Bucket, Counterparty, CounterpartyFaction string
	Amount float64
	Events int
}
type ProdRow struct{ Day, PlayerID, AgentID, FactionID, Fleet, Kind, ItemID string; Units float64 }
type TreasuryEvent struct{ FactionID string; At time.Time; Amount float64 }
type Reading struct{ FactionID string; At time.Time; Balance float64 }
type DayData struct {
	Rows     []Row
	Prod     []ProdRow
	Treasury []TreasuryEvent
	Cash     map[string]float64 // player id -> closing balance of the day
}

func Open(path string) (*Store, error)        // creates the file and schema
func OpenReadOnly(path string) (*Store, error) // fails if the file is missing
func (s *Store) Close() error
func (s *Store) ReplaceDay(ctx context.Context, day string, d DayData) error // one transaction: delete the day's rows in all four tables, insert d
func (s *Store) AddReadings(ctx context.Context, rs []Reading) error         // INSERT OR IGNORE on (faction_id, captured_at)
func (s *Store) State(ctx context.Context) (State, error)
func (s *Store) SetState(ctx context.Context, st State) error
type State struct{ LastDay string; RulesVersion int; FirstRun time.Time } // FirstRun set once, on the first SetState
func (s *Store) DB() *sql.DB // for the readers in statement.go
```

- Tables: `ledger` (columns of `Row`, lower snake case, index on `day`), `production`, `treasury_events(faction_id, at, amount)`, `treasury(faction_id, captured_at, balance, PRIMARY KEY(faction_id, captured_at))`, `cash(day, player_id, balance, PRIMARY KEY(day, player_id))`, `roll_state(k PRIMARY KEY, v)`. WAL mode, `busy_timeout=5000`.
- `treasury_events` is an addition to the spec's schema: the ledger is per day, and the treasury residual needs timestamps between two readings.

- [ ] **Step 1: Write the failing tests** in `store_test.go`

```go
func TestReplaceDayIsIdempotent(t *testing.T) // ReplaceDay(day, d) twice: SELECT COUNT(*), SUM(amount) FROM ledger equal len(d.Rows) and the sum once; same for production, treasury_events, cash
func TestReplaceDayLeavesOtherDays(t *testing.T) // two days stored; replacing one with empty DayData leaves the other intact
func TestAddReadingsDedupes(t *testing.T) // the same (faction, at) twice stores one row
func TestStateRoundTripKeepsFirstRun(t *testing.T) // SetState twice with different FirstRun: State().FirstRun is the first
func TestOpenReadOnlyMissingFile(t *testing.T) // error, and no file created
```

- [ ] **Step 2: Run** `go test ./pkg/pnl -run 'ReplaceDay|AddReadings|State|OpenReadOnly'`. Expected: FAIL, package does not compile.
- [ ] **Step 3: Implement `store.go`** to the interface above.
- [ ] **Step 4: Run** the same command. Expected: PASS. Then `golangci-lint run ./pkg/pnl/...`: 0 issues.
- [ ] **Step 5: Commit** `git add pkg/pnl/store.go pkg/pnl/store_test.go && git commit -m "pnl: ledger store"`

---

### Task 2: Event rules

**Files:**
- Create: `pkg/pnl/rules.go`
- Test: `pkg/pnl/rules_test.go`

**Interfaces:**
- Produces:

```go
const RulesVersion = 1

type Event struct { PlayerID, Type string; At time.Time; Data map[string]string }
type Actor struct{ PlayerID, AgentID, FactionID, Fleet string }
type World struct {
	Actors      map[string]Actor  // by player id
	ByUsername  map[string]string // in-game username -> player id (gift counterparties)
	OwnStations map[string]string // base id -> owning faction id
}
type Entry struct {
	Account, Bucket, Counterparty, CounterpartyFaction string
	FactionID string // overrides the actor's faction when set
	Amount    float64
}
type Output struct{ Kind, ItemID string; Units float64 }

func Classify(ev Event, w World) (entries []Entry, out []Output, recognised bool)
```

- Constants. Accounts: `wallet`, `treasury`. Counterparty: `external`, `internal`, `unknown`. Buckets: `sales`, `missions`, `shipping`, `fares`, `other_income`, `station_income`, `purchases`, `fuel`, `tax_fuel`, `tax_sales`, `tax_property`, `tax_income`, `job_fees`, `service_fees`, `rent`, `repairs`, `other_cost`, `capex_facilities`, `capex_ships`, `transfer`, `unclassified`. Production kinds: `mined`, `drone_mined`, `crafted`, `deposited`, `build_material`.
- `purchases` is split into cost of goods and goods bought by fleet at statement time (Task 4), so the roll needs no fleet config.

**The rules table** (amounts are wallet, external, unless stated; sign shown):

| Event | Entries |
|---|---|
| `trading.exchange_fill`, `role=seller` | `sales` +`total` |
| `trading.exchange_fill`, `role=buyer` | `purchases` −`total`; `tax_sales` −`sales_tax` if present (see Step 1) |
| `trading.goods_reserve_bonus` | `sales` +`credits` |
| `trading.passenger_fare`, `trading.passenger_reserve_bonus` | `fares` +`credits` |
| `mission.completed` | `missions` +`credits` |
| `shipping.payout` | `shipping` +`credits` |
| `ship.refuel` | `tax_fuel` −`tax_amount` (external); `fuel` −(`total_cost` − `tax_amount`). If `base_id` is in `OwnStations`: the `fuel` entry is `internal` with `CounterpartyFaction` = owner, plus a mirror entry `station_income` +same, account `treasury`, `FactionID` = owner, `internal`, `CounterpartyFaction` = payer's faction |
| `credits.service_fee`, `reason=repair` | none (same money as `ship.repair`), recognised |
| `credits.service_fee`, other reasons | `service_fees` −`amount`; own-station handling as for refuel |
| `ship.repair` | `repairs` −`cost`; own-station handling as for refuel |
| `faction.station_revenue` | none, recognised (mirror of the payer's cost; see spec, Eliminations) |
| `other.rent_paid` | `rent` −`cost` |
| `tax.property_paid` / `tax.income_paid` | `tax_property` / `tax_income` −`paid` |
| `bounty.paid`, `paid_from=wallet` | `other_cost` −`amount` |
| `salvage.ship_recovered`, `fee_charged=true` | `service_fees` −`fee_amount` |
| `shipping.debt_paid` | `other_cost` −`credits` |
| `crafting.queued` | `job_fees` −`escrow_credits` |
| `crafting.completed` | `job_fees` +`refunded_credits`; output `crafted`, item = `recipe_id`, units = `runs` |
| `faction.facility_built`, `faction.facility_upgraded` | `capex_facilities` −`cost`, account `treasury`; one output `build_material` per entry of the `materials` JSON array (`item_id`, `quantity`) |
| `ship.bought_listing`, `ship.commissioned` | `capex_ships` −`price` |
| `trading.gift_sent` with `credits` | recipient in `ByUsername`: `transfer` −`credits`, `internal`, `CounterpartyFaction` = recipient's faction. Otherwise `other_cost` −`credits` |
| `trading.gift_received` with `credits` | sender in `ByUsername`: `transfer` +`credits`, `internal`. Otherwise `other_income` +`credits` |
| `faction.deposit` with `credits` | `transfer` −`credits` wallet, `internal`; mirror `transfer` +`credits`, account `treasury`, `FactionID` = data `faction_id` |
| `faction.deposit` with `item_id` | output `deposited` |
| `mining.yield` | output `mined`, item = `resource_id`, units = `quantity` |
| `drone.deposited` | output `drone_mined`, item = `item_id` |
| `session.daily_balance`, `tax.weekly_statement` | none, recognised (cash is handled by the roll) |
| any other type whose data has a numeric `credits`, `amount`, `cost`, `price`, `paid` or `total` | one `unclassified` entry, amount 0, `unknown`; `recognised=false` |
| anything else | none, recognised |

- [ ] **Step 1: Verify four facts against live data and record the answers in a comment at the top of `rules.go`.** Each has a decision rule:
  1. Does a buyer's `total` include `sales_tax`? Find one buy with `sales_tax` > 0 in an agent-day with few events and compare the day's balance change. If inclusive, book `purchases` −(`total` − `sales_tax`).
  2. Is `shipping.payout.reserve_bonus` inside `credits`? Same method. If not inside, add it.
  3. Amount field of `ship.commissioned`: `SELECT data_json FROM action_log_events WHERE event_type='ship.commissioned' LIMIT 3`. Use the field that holds the credits paid.
  4. Are builds paid from the treasury? Take one `faction.facility_built` and the builder's `session.daily_balance` on that day and the next. If the wallet dropped by `cost`, set the account to `wallet` for both build events.

  Query with `sqlite3 "file:/home/robert/spacemolt/spacemolt/data/assets.db?mode=ro"`.

- [ ] **Step 2: Write the failing tests.** One table-driven test `TestClassify` with a case per table row, each built from a real payload fetched with `SELECT data_json FROM action_log_events WHERE event_type=? ORDER BY created_at DESC LIMIT 1`, asserting the exact entries. Pin these by name:

```go
func TestClassifyRefuelAtEmpireStation(t *testing.T)
// {"base_id":"treasure_cache_trading_post","empire":"nebula","market_cost":"31","tax_amount":"32","total_cost":"63"}
// -> tax_fuel -32 external, fuel -31 external; no mirror
func TestClassifyRefuelAtOwnStation(t *testing.T)
// base c976fa7df53c87f9616165d7d411b41a owned by faction F, payer in faction G, total_cost 34, tax 0
// -> fuel -34 internal CounterpartyFaction=F; station_income +34 treasury FactionID=F CounterpartyFaction=G
func TestClassifyStationRevenueBooksNothing(t *testing.T) // entries empty, recognised true
func TestClassifyRepairNotDoubleCounted(t *testing.T) // ship.repair cost 225 -> repairs -225; service_fee reason repair -> nothing
func TestClassifyGiftToOutsider(t *testing.T) // recipient not in ByUsername -> other_cost
func TestClassifyUnknownMoneyEvent(t *testing.T) // mission.fixer_cargo_advanced {"amount":"1125"} -> one unclassified entry amount 0, recognised false
func TestClassifyBadAmount(t *testing.T) // {"total":"abc","role":"seller"} -> sales 0, no panic
```

- [ ] **Step 3: Run** `go test ./pkg/pnl -run Classify`. Expected: FAIL (undefined `Classify`).
- [ ] **Step 4: Implement `Classify`** as a `map[string]func(Event, World) ([]Entry, []Output)` keyed by event type, plus the fallback row.
- [ ] **Step 5: Run** `go test ./pkg/pnl -run Classify`: PASS. Lint: 0 issues.
- [ ] **Step 6: Commit** `git add pkg/pnl/rules.go pkg/pnl/rules_test.go && git commit -m "pnl: event rules"`

---

### Task 3: Roll

**Files:**
- Create: `pkg/pnl/roll.go`
- Test: `pkg/pnl/roll_test.go`

**Interfaces:**
- Consumes: Task 1 `Store`, `DayData`, `Reading`, `State`; Task 2 `Classify`, `World`, `Actor`, `Event`, `RulesVersion`.
- Produces:

```go
type RollOptions struct {
	FleetOf     map[string]string // agent id -> fleet, from balances.FleetsFromDir
	OwnStations map[string]string // config override, merged over the derived map
	Now         time.Time
}
type RollResult struct{ Days int; From, To string; Unclassified int }

func LoadWorld(ctx context.Context, assets *sql.DB, opt RollOptions) (World, error)
func Roll(ctx context.Context, assets *sql.DB, st *Store, opt RollOptions) (RollResult, error)
```

- `LoadWorld`: actors from `agents` LEFT JOIN `agent_profile` (agent id falls back to player id; faction `""`; fleet `other`), also one actor per distinct `player_id` in `action_log_events` that has neither row. `ByUsername` from `agents.username` and `agent_profile.username`. `OwnStations`: every `base_id` in `faction.facility_built` / `faction.facility_upgraded` events mapped to the faction of the event's player, then `opt.OwnStations` on top.
- `Roll`: days are UTC. Range = from the earliest `created_at` (first run, or when the stored `RulesVersion` differs) or `LastDay − 2 days` (so the trailing 3 days are redone), through yesterday. For each day: read that day's events (`created_at >= day AND created_at < next`, one query per day using `idx_action_log_events_type` is not required; a range scan on `created_at` per day is too slow without an index, so read the whole range once ordered by `created_at` and split by day in Go), classify, aggregate to `Row`s keyed by (player, account, bucket, counterparty, counterparty faction, faction), `ReplaceDay`. `Cash` for a day comes from `session.daily_balance` rows whose data `date` equals the day (latest wins). Then `AddReadings` from `faction_profile` (`treasury`, `captured_at`), and `SetState`.

- [ ] **Step 1: Write the failing tests** with a fixture assets DB built in the test (`agents`, `agent_profile`, `faction_profile`, `action_log_events` with the live column names):

```go
func TestRollBackfillsFromEarliestEvent(t *testing.T)   // events on 3 days -> 3 days in ledger, State.LastDay = yesterday
func TestRollIsIdempotent(t *testing.T)                 // Roll twice: SUM(amount), COUNT(*) unchanged
func TestRollPicksUpLateEvent(t *testing.T)             // roll; insert an event dated 2 days ago; roll again -> it is in the ledger
func TestRollIgnoresEventOlderThanTrailingWindow(t *testing.T) // event dated 10 days ago inserted after a roll is NOT added (documents the limit)
func TestRollUnknownPlayer(t *testing.T)                // player with no agents/agent_profile row -> AgentID == PlayerID, FactionID "", Fleet "other"
func TestRollStoresCashAndReadings(t *testing.T)        // daily_balance {"balance":"500","date":"2026-12-20"} -> cash row; faction_profile row -> treasury row; second roll adds no duplicate reading
func TestRollDerivesOwnStations(t *testing.T)           // a facility_built at base B by an agent of faction F makes a later refuel at B internal
func TestRollRulesVersionChangeRerollsAll(t *testing.T) // State.RulesVersion = RulesVersion-1 -> full range rolled again
```

- [ ] **Step 2: Run** `go test ./pkg/pnl -run Roll`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement `LoadWorld` and `Roll`.**
- [ ] **Step 4: Run** `go test ./pkg/pnl`: PASS. Lint: 0 issues.
- [ ] **Step 5: Commit** `git add pkg/pnl/roll.go pkg/pnl/roll_test.go && git commit -m "pnl: daily roll"`

---

### Task 4: Statement builder

**Files:**
- Create: `pkg/pnl/statement.go`
- Test: `pkg/pnl/statement_test.go`

**Interfaces:**
- Consumes: Task 1 `Store` (tables), bucket constants from Task 2.
- Produces:

```go
type Scope struct { // All=true is the global view; otherwise one faction, "" = No faction
	All       bool
	FactionID string
}
type Config struct {
	TradingFleets []string          // default: haul, mb
	CostCenters   []string          // default: mining, crft-mining, craft, route
	FleetNames    map[string]string // display names; default: the fleet key
}
type Line struct{ Key, Label string; Amount float64; Events int }
type BusinessLine struct{ Fleet, Label string; CostCenter bool; Revenue, Costs, Net float64; Agents int }
type ProductionLine struct{ Kind, ItemID string; Units float64 }
type Statement struct {
	Scope            Scope
	WeekID           string // "" for a non-week range
	From, To         string // days, To exclusive
	Provisional      bool   // backfilled or not yet frozen
	Notes            []string
	Revenue          []Line // sales, missions, shipping, fares, other_income; + station_income only in a faction view when the payer is another of our factions
	CostOfGoods      []Line
	Operating        []Line // goods bought, fuel, job fees, service fees, rent, repairs, other cost, treasury net
	Taxes            []Line // fuel, sales, property, income
	Capital          []Line
	Transfers        []Line // below net profit; faction views only
	TotalRevenue, GrossProfit, TotalOperating, TotalTaxes, NetProfit, TotalCapital float64
	InterFactionIncome, InterFactionCosts float64 // faction views only; 0 globally
	OpeningCash, ClosingCash, CashChange, Unexplained float64
	TreasuryCaptured bool // false -> treasury left out of cash and "not yet captured" shown
	Lines            []BusinessLine // fleets, then one "Shared costs" line
	Production       []ProductionLine
	Memo             []MemoLine // filled by Task 5; nil here
	MissingAgents    []string   // agents of the scope with no ledger row and no cash row in the range
	Unclassified     int
}
type RunRate struct { // one day or an average of days
	Income, Costs, CostsBeforeTaxes, Net, CoveredPct, NetPerHour float64
	IncomeEvents, CostEvents int
}
type TrendPoint struct{ Start string; Revenue, Costs, Net, Capital float64 }

func WeekStart(t time.Time) time.Time     // Monday 00:00 UTC of t's week
func WeekID(t time.Time) string           // "2026-W52"
func ParseWeekID(id string) (time.Time, error)
func Build(ctx context.Context, st *Store, cfg Config, sc Scope, from, to time.Time) (Statement, error)
func RunRates(ctx context.Context, st *Store, sc Scope, lastDay time.Time) (day, avg7 RunRate, err error)
func Trend(ctx context.Context, st *Store, sc Scope, weekly bool, points int, lastDay time.Time) ([]TrendPoint, error)
func Factions(ctx context.Context, st *Store) ([]string, error) // distinct faction ids in ledger and treasury
```

**Rules `Build` applies** (the decisions the tests pin):

- Scope filter: global = all rows; faction = rows with that `faction_id`.
- Eliminations. Global: drop every `internal` row and every `transfer` row. Faction F: drop `internal` rows whose `counterparty_faction` is F or empty; keep `internal` rows with another faction: `station_income` goes to `InterFactionIncome` and a Revenue line "Inter-faction income"; internal `fuel` / `service_fees` / `repairs` go to `InterFactionCosts` and an Operating line "Inter-faction costs"; `transfer` rows go to `Transfers` and stay out of net profit.
- `purchases` by an agent whose fleet is in `TradingFleets` is Cost of goods; by any other fleet it is the Operating line "Goods and materials bought".
- `TotalRevenue` = sum of Revenue. `GrossProfit` = revenue + cost of goods. `NetProfit` = gross + operating + taxes (costs are negative). `TotalCapital` = sum of Capital.
- Treasury residual, per faction in scope: for each pair of consecutive readings whose later reading falls in [from, to): residual = (later − earlier balance) − sum of `treasury_events` amounts with `at` in (earlier, later]. The sum over pairs is the Operating line "Treasury, net of unlogged items". `TreasuryCaptured` is true only if every faction in scope that has any reading has one at or before `from` and one in the range; otherwise the line is absent and a note says "Treasury: not yet captured".
- Cash: opening = sum of `cash.balance` on the day before `from` for the scope's players (a player with no row that day uses its latest earlier row), plus, when `TreasuryCaptured`, each faction's latest reading at or before `from`. Closing likewise at `to`. `CashChange` = closing − opening. `Unexplained` = `CashChange` − (`NetProfit` + `TotalCapital` + net transfers in scope).
- Business lines: per fleet, revenue and costs from wallet rows after the scope's eliminations; `CostCenter` from the config; the last line "Shared costs" holds `tax_property`, `tax_income`, treasury-account rows and the treasury residual.
- `RunRates`: income = external revenue buckets; costs = cost of goods + operating + taxes after eliminations, no capital, no transfers; `CostsBeforeTaxes` excludes the four tax buckets; `CoveredPct` = income / −costs × 100 (0 when costs are 0); `NetPerHour` = net / 24.
- `Trend`: weekly points are Monday weeks ending at the last complete week; daily points are days ending at `lastDay`.
- `Provisional` is set by the caller (Task 6/7), not by `Build`.

- [ ] **Step 1: Write the failing tests.** A helper `fixtureStore(t)` writes two factions A and B, three agents (a1 in A fleet `haul`, b1 in B fleet `mining`, n1 in no faction fleet `other`), one week of rows, cash rows and readings. Tests:

```go
func TestWeekHelpers(t *testing.T) // WeekStart(2026-12-27 Sun) = 2026-12-21; WeekID(2026-12-21) = "2026-W52"; ParseWeekID round-trips; ParseWeekID("x") errors
func TestBuildGlobalTotals(t *testing.T) // golden: sales 1000, missions 500, purchases(haul) -400, fuel -100, tax_fuel -20 -> TotalRevenue 1500, GrossProfit 1100, NetProfit 980
func TestBuildReconciles(t *testing.T) // NetProfit + TotalCapital + transfers + Unexplained == CashChange, to the cent
func TestBuildEliminatesOwnStationPayment(t *testing.T) // a1 (faction A) pays 34 fuel + 200 toll at B's station: absent from the global statement
func TestBuildFactionView(t *testing.T) // same flows: A shows Inter-faction costs -234; B shows Inter-faction income +234; NetProfit(A)+NetProfit(B)+NetProfit(none) == global NetProfit
func TestBuildPurchasesSplitByFleet(t *testing.T) // haul buy -> CostOfGoods; mining buy -> Operating "Goods and materials bought"
func TestBuildTreasuryResidual(t *testing.T) // readings 1,000,000 then 900,000; treasury_events between: -60,000 -> line amount -40,000
func TestBuildTreasuryNotCaptured(t *testing.T) // one reading only -> TreasuryCaptured false, no treasury line, note present, cash excludes treasury
func TestBuildNoFactionScope(t *testing.T) // Scope{FactionID:""}: only n1's rows; no treasury
func TestBuildMissingAgents(t *testing.T) // an actor with rows in an earlier week and none in this one is listed
func TestRunRates(t *testing.T) // income 745716, costs -174039 -> CoveredPct 428 (rounded), Net 571677, NetPerHour 23819.875
func TestTrendWeekly(t *testing.T) // 3 weeks of rows -> 3 points, ascending, capital separate from costs
```

- [ ] **Step 2: Run** `go test ./pkg/pnl -run 'Week|Build|RunRates|Trend'`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement `statement.go`.** Load the range's rows once and fold in Go; no per-line SQL.
- [ ] **Step 4: Run** `go test ./pkg/pnl`: PASS. Lint: 0 issues.
- [ ] **Step 5: Commit** `git add pkg/pnl/statement.go pkg/pnl/statement_test.go && git commit -m "pnl: statement builder"`

---

### Task 5: Purchases-avoided memo

**Files:**
- Create: `pkg/pnl/memo.go`
- Test: `pkg/pnl/memo_test.go`

**Interfaces:**
- Consumes: `production` table kinds `crafted` and `build_material` (Task 2/3); `Scope` (Task 4).
- Produces:

```go
type MemoLine struct {
	Label    string
	Units    float64
	Estimate *float64 // nil when no price is known: the page shows units only
	Basis    string   // e.g. "median of 31 station fuel prices today"
}
func Memo(ctx context.Context, st *Store, market *sql.DB, sc Scope, from, to time.Time) ([]MemoLine, error)
```

- Two lines. "Fuel made in-house": units = `crafted` rows whose `item_id` (the recipe id) contains `fuel`, priced at the median `fuel_price` over `station_fuel_prices`. "Build materials from own stock": one estimate summing, per item, units × the median `close_price` of `market_ohlcv` sell-side candles for that item; items with no candle add units but no credits, and `Basis` says how many items were unpriced.
- Departure from the spec, forced by the data: `station_fuel_prices` holds only the latest price per station, and `market_ohlcv` keeps 14 days, so "30-day median" becomes "current station median" for fuel and "median of the candles on hand" for materials. `Basis` states this on the page.
- `market == nil` returns lines with units and nil estimates.

- [ ] **Step 1: Check the column names**: `sqlite3 "file:/home/robert/spacemolt/spacemolt/data/market.db?mode=ro" ".schema market_ohlcv"`, and list the fuel recipe ids: `SELECT DISTINCT json_extract(data_json,'$.recipe_id') FROM action_log_events WHERE event_type='crafting.completed' AND data_json LIKE '%fuel%'`. If a fuel recipe id does not contain `fuel`, list the ids in a package variable instead of the substring match.
- [ ] **Step 2: Write the failing tests**

```go
func TestMemoFuel(t *testing.T)            // 300 units crafted, station prices 2,4,9 -> Estimate 1200
func TestMemoMaterialsUnpriced(t *testing.T) // steel_plate 100 @ median 10, control_node 5 with no candle -> Estimate 1000, Units 105, Basis mentions "1 item unpriced"
func TestMemoNilMarket(t *testing.T)       // both lines, Estimate nil
func TestMemoNeverInTotals(t *testing.T)   // Build(...) then Memo(...): Statement totals identical before and after attaching Memo
```

- [ ] **Step 3: Run** `go test ./pkg/pnl -run Memo`: FAIL. **Step 4: Implement.** **Step 5: Run**: PASS; lint 0 issues.
- [ ] **Step 6: Commit** `git add pkg/pnl/memo.go pkg/pnl/memo_test.go && git commit -m "pnl: purchases-avoided memo"`

---

### Task 6: Frozen weeks and the roll job

**Files:**
- Create: `pkg/pnl/freeze.go`, `pkg/pnl/statement.html.tmpl` (embedded), `cmd/tools/pnl-roll/main.go`
- Modify: `docs/COLD_START.md` (add a section after §5 `market-prune`)
- Test: `pkg/pnl/freeze_test.go`

**Interfaces:**
- Consumes: `Build`, `Memo`, `Factions`, `WeekStart`, `WeekID`, `State`, `Roll`.
- Produces:

```go
type Frozen struct {
	WeekID   string
	FrozenAt time.Time
	Global   Statement
	Factions map[string]Statement // faction id, "" = No faction
}
func FreezeDue(ctx context.Context, st *Store, cfg Config, market *sql.DB, dir string, now time.Time, force string) ([]string, error) // returns the week ids written
func LoadFrozen(dir, weekID string) (Frozen, bool, error)
func FactionTags(ctx context.Context, assets *sql.DB) (map[string]string, error) // faction id -> tag from faction_profile
```

- `FreezeDue` writes `<dir>/<week>.json`, `<dir>/<week>.html` and `<dir>/<week>-<tag>.html` per faction (`none` for No faction) for every week W where: W's Monday ≥ `WeekStart(State.FirstRun)`, `now` ≥ W's end + 48 h, and `<week>.json` does not exist. `force` = a week id rewrites that week regardless. Files are written to a temp name and renamed.
- The printable HTML is one self-contained file (inline CSS, no scripts): title, period, statement of operations, taxes, contribution by business line, capital and cash, production, memo marked "Estimate, not in any total", notes.
- `cmd/tools/pnl-roll` flags: `--assets-db data/assets.db`, `--market-db data/market.db` (`""` skips the memo), `--pnl-db data/pnl.db`, `--fleet-dir data/overmind`, `--statements data/pnl/statements`, `--config` (optional yaml: `trading_fleets`, `cost_centers`, `fleet_names`, `own_stations`), `--once`, `--watch`, `--refreeze <week>`. `--watch` rolls at start, then at 00:20 UTC each day; it waits with a timer on the next 00:20, and exits cleanly on SIGINT/SIGTERM. Each run logs one line: days rolled, range, unclassified count, weeks frozen.
- COLD_START section: launch line `setsid nohup ./bin/pnl-roll --watch >> data/overmind/pnl-roll.log 2>&1 < /dev/null &`, placed with the unsupervised daemons, noting it only reads `assets.db` and `market.db`.

- [ ] **Step 1: Write the failing tests**

```go
func TestFreezeDueWaits48Hours(t *testing.T)        // week ended 47h ago -> nothing; 48h -> json + html + one html per faction
func TestFreezeDueNeverRewrites(t *testing.T)       // freeze; add ledger rows for that week; FreezeDue again -> file bytes unchanged
func TestFreezeDueSkipsBackfilledWeeks(t *testing.T) // State.FirstRun in week N -> weeks before N never frozen
func TestFreezeForce(t *testing.T)                  // force=week id rewrites it with the new rows
func TestLoadFrozenRoundTrip(t *testing.T)          // statements equal after JSON round trip; missing week -> ok=false, nil error
```

- [ ] **Step 2: Run** `go test ./pkg/pnl -run 'Freeze|LoadFrozen'`: FAIL.
- [ ] **Step 3: Implement `freeze.go`, the template and `cmd/tools/pnl-roll/main.go`; add the COLD_START section.**
- [ ] **Step 4: Run** `go test ./pkg/pnl` PASS; `go build -o bin/pnl-roll ./cmd/tools/pnl-roll`; lint 0 issues.
- [ ] **Step 5: Backfill check against live data, writing to a scratch file:**

Run: `./bin/pnl-roll --once --assets-db /home/robert/spacemolt/spacemolt/data/assets.db --market-db "" --fleet-dir /home/robert/spacemolt/spacemolt/data/overmind --pnl-db /tmp/pnl-check.db --statements /tmp/pnl-check-statements`

Then: `sqlite3 /tmp/pnl-check.db "SELECT bucket, counterparty, ROUND(SUM(amount)) FROM ledger WHERE day>='2026-12-21' AND day<'2026-12-28' GROUP BY 1,2"`

Expected, within 1% (figures measured from the raw log for that week): `sales` +2,879,534; `fares` +1,159,376; `missions` +4,213,657; `shipping` +1,448,110; `rent` −1,386; `tax_property` −31,680; `capex_facilities` −10,469,600; `fuel` + `tax_fuel` ≈ −1,183,724 with `tax_fuel` −207,564; `purchases` + `tax_sales` ≈ −8,188,096. A bucket outside 1% means a rule is wrong: fix the rule and its test before going on. Record the run time of the backfill in the commit message.

- [ ] **Step 6: Commit** `git add pkg/pnl/freeze.go pkg/pnl/freeze_test.go pkg/pnl/statement.html.tmpl cmd/tools/pnl-roll docs/COLD_START.md && git commit -m "pnl: frozen weeks and the roll job"`

---

### Task 7: Dashboard module and page

**Files:**
- Create: `pkg/dashboard/pnl/module.go`, `pkg/dashboard/pnl/web/index.html`, `web/pnl.js`, `web/pnl.css`, `web/charts.js`, `pkg/dashboard/pnl/jstest/charts.test.js`
- Modify: `cmd/dashboard/main.go:19-31` (import and add `pnl.New()` to `registry()`)
- Test: `pkg/dashboard/pnl/module_test.go`

**Interfaces:**
- Consumes: `pnl.OpenReadOnly`, `Build`, `Memo`, `RunRates`, `Trend`, `Factions`, `FactionTags`, `LoadFrozen`, `ParseWeekID`, `WeekID`, `WeekStart`, `State`, `Config`.
- Produces: `func New() dashboard.Module` with `ID() "pnl"`, `Title() "P&L"`, `FullBleed() false`.

- Settings (yaml, with defaults): `pnl_db: data/pnl.db`, `assets_db: data/assets.db`, `market_db: data/market.db`, `statements: data/pnl/statements`, `cache: 300`, `trading_fleets: [haul, mb]`, `cost_centers: [mining, crft-mining, craft, route]`, `fleet_names: {}`. Follow `pkg/dashboard/balances/module.go` for `Mount`, `openRO`, caching and `Close`. If `pnl.db` does not exist at mount, mount anyway and have every API return 503 "no ledger yet: run bin/pnl-roll --once" (re-check the file on each request until it opens).
- Routes:
  - `GET /{$}`, `/pnl.js`, `/pnl.css`, `/charts.js`: embedded files.
  - `GET /api/meta` → `{"weeks":[{"id":"2026-W52","from":"2026-12-21","to":"2026-12-28","frozen":true,"provisional":false}],"factions":[{"id":"","tag":"All"},{"id":"e727…","tag":"CRFT","name":"…"},{"id":"none","tag":"No faction"}],"last_day":"2026-12-27","stale":false,"unclassified":3}`. `stale` is true when `last_day` is more than 36 hours before now. Weeks run from the first ledger day to the current week, newest first; the current, unfinished week is listed and marked provisional.
  - `GET /api/statement?week=<id>&faction=<id|none|empty>` → `{"statement":Statement,"previous":Statement}` (previous = the week before, for the tile deltas). A frozen week is served from `LoadFrozen`; any other week from `Build` + `Memo` with `Provisional=true` and, for weeks before `State.FirstRun`, the note "backfilled: no treasury history, today's fleet and faction assignments".
  - `GET /api/runrate?faction=` → `{"day":RunRate,"avg7":RunRate,"date":"2026-12-27"}`.
  - `GET /api/trend?mode=weekly|daily&faction=` → `[]TrendPoint` (26 weekly points or 60 daily).
  - `GET /statements/{file}` → the frozen `.html` or `.json`; `file` must match `^\d{4}-W\d{2}(-[A-Za-z0-9]+)?\.(html|json)$`, else 404.
  - Unknown `week`, `faction` or `mode` → 400 with a plain-text reason.
- Page: build it from the approved mockup `.superpowers/brainstorm/1895314-1798432989/content/pnl-layout.html` (in the main checkout at `/home/robert/spacemolt/spacemolt/`); keep its section order, class names and palette. Sections top to bottom: stale banner; week picker + faction chips + "Saved statement" link (shown for frozen weeks); daily run-rate strip (last full day and 7-day average: recurring income, recurring costs, net recurring, "% of recurring costs covered", net per hour, "before taxes" figure, receipt counts, two horizontal bars); five tiles (revenue, operating costs, net profit, capital spending, net change in cash, each with the change against the previous week); statement of operations (with Taxes detail and the Inter-faction and Transfers lines in a faction view); contribution by business line; capital spending and cash, ending with "Unexplained, net"; two donuts (income buckets, cost buckets); trend graph with a weekly/daily toggle (revenue, costs, net as lines; capital as bars); production table; purchases-avoided memo with its "estimate, not in any total" label; footer with notes, missing agents and the unclassified count.
- Amounts: millions with two decimals (`2.88M`), exact credits in the `title` tooltip; negatives in parentheses on the statement. Selected week and faction live in the URL query so a view can be linked.
- `charts.js` exports pure functions used by the page and by the Node test: `donutArcs(values) -> [{start,end,share}]`, `linePath(points, width, height, min, max) -> string`, `niceScale(min, max) -> {min,max,step}`, `fmtM(n) -> string`.

- [ ] **Step 1: Write the failing Go tests** in `module_test.go` (build a `pnl.db` with `pnl.Open` + `ReplaceDay`, mount on an `http.ServeMux`, use `httptest`):

```go
func TestMetaListsWeeksAndFactions(t *testing.T)   // weeks newest first; factions start with All and end with No faction
func TestStatementGlobalAndFaction(t *testing.T)   // 200; faction=<A> returns only A's revenue; faction=none returns the no-faction rows
func TestStatementBadParams(t *testing.T)          // week=nope -> 400; faction=unknown -> 400; mode=x on /api/trend -> 400
func TestStatementServesFrozenWeek(t *testing.T)   // a frozen json on disk wins over the ledger and Provisional is false
func TestStaleFlag(t *testing.T)                   // last_day 2 days before now -> stale true
func TestNoLedgerYet(t *testing.T)                 // missing pnl.db -> Mount ok, /api/meta 503
func TestStatementsFileNameGuard(t *testing.T)     // /statements/../x and /statements/a.txt -> 404
```

- [ ] **Step 2: Write the failing JS tests** in `jstest/charts.test.js` (same harness as `pkg/dashboard/resources/jstest`):

```js
test('donutArcs sums to a full circle and skips zero slices', ...)   // [3,1,0] -> 2 arcs, shares .75 and .25, last end == 2π
test('donutArcs of all zeros is empty', ...)
test('linePath handles a single point and a flat series', ...)        // no NaN in the path
test('niceScale spans negative and positive values', ...)             // (-1.2e6, 4.7e6) -> min <= -1.2e6, max >= 4.7e6, step > 0
test('fmtM', ...)                                                      // 2879534 -> "2.88M", -31680 -> "(0.03M)", 0 -> "0.00M"
```

- [ ] **Step 3: Run** `go test ./pkg/dashboard/pnl` and `node --test pkg/dashboard/pnl/jstest/`. Expected: both FAIL.
- [ ] **Step 4: Implement the module, the page and `charts.js`; add `pnl.New()` to `registry()`.**
- [ ] **Step 5: Run** `go test ./pkg/dashboard/... ./pkg/pnl/... ./cmd/dashboard/...` and `node --test pkg/dashboard/pnl/jstest/`: PASS. `go build ./...`; `golangci-lint run ./pkg/pnl/... ./pkg/dashboard/pnl/... ./cmd/tools/pnl-roll/... ./cmd/dashboard/...`: 0 issues.
- [ ] **Step 6: See it with real data.** Build `bin/dashboard` in the worktree, start it on a spare port (`--addr :8097`, config pointing `pnl_db` at `/tmp/pnl-check.db` from Task 6 and the other DBs at the live read-only files), open `/pnl/` and check: the week of 21 Dec shows revenue near 9.7M; switching the faction chip changes every section; the weekly/daily toggle redraws; no console errors; the page is readable at phone width. Save a screenshot for the operator. Stop the test dashboard afterwards.
- [ ] **Step 7: Commit** `git add pkg/dashboard/pnl cmd/dashboard/main.go && git commit -m "dashboard: P&L page"`

---

## After the last task

Going live is the operator's call and is not part of this plan: build `bin/pnl-roll` and `bin/dashboard` from the merged branch, run `bin/pnl-roll --once` against `data/pnl.db` (first treasury readings start that day), start `--watch`, and restart the dashboard.
