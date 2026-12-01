# Market spike watch — design

Date: 2026-12-01 · Status: draft for operator approval

## Why

On 2026-12-01 the operator noticed by eye that Station Manager bids for
`nebula_stellar_vintage` had reached 227k–316k (normal: ~1.5k) and sold 70
units from craftsman-1's storage for ~16M. Nothing in the fleet noticed. The
same evening a 637k bid for one `heavy_mass_driver` (normal 23) and smaller
jumps in red_mist, thermal_ceramic, ghost_rounds sat unseen.

Station Manager bids (`market_orders.source = 'station'`) are the signal: the
station is short of something and pays what it takes. The operator wants
these caught as they happen, and acted on.

## Goals

1. Detect sudden or sustained jumps in Station Manager buy prices, per item,
   against that item's own recent history.
2. Classify each spike so its urgency is obvious:
   - **blocker** — one station, depth ≤ 2, extreme ratio. Read as a ship
     commission missing one part (operator's read of the heavy_mass_driver
     bid). Filled by the first seller; minutes to hours.
   - **ramp** — the bid climbs day over day at several stations while
     unfilled. Read as a station upkeep/maintenance shortage (operator's read
     of the vintage across nebula stations: 1.3k 11-24 → 19k 11-28 → 74k 11-30
     → 316k 12-01). Lasts days.
   - **shortage** — any other qualifying spike.
3. Join each spike against what we hold (data/assets.db) and route it:
   - **craftsman-1's stock → tell the operator, never act.** craftsman-1 is
     the operator's own play_as agent and its storage is the operator's call.
   - **Everyone else's stock (CRFT faction storage, other agents) → act
     autonomously**, by flying the stock to the bid (operator chose "fly stock
     in, gated on value").
4. Operator alerting = a section on the :8093 line dashboard **plus** a
   one-line alert log that a Claude session Monitor tails (operator choice).

## Non-goals / anti-goals

- No desktop popups (operator turned notify-send off 2026-11-10).
- Never sell, gift, or move craftsman-1's stock.
- No new hauling machinery: the trip uses the existing consignment pipeline.
- Not a general arbitrage engine; the scanner already does spreads.
- No alert flood: one alert per (item, station, kind) until it changes
  materially (see Alert lifecycle). Matches the standing "monitor reporting:
  actionable only" rule.

## Approach (chosen)

Considered:

- **A. Detector feeding the consignment pipeline (CHOSEN).** Reuses the live
  `consign_offer` → `consign_stock` → scanner `withdraw_then_sell` → hauler
  claim → handoff gift → sell path (proven on lead_shielding since 11-29).
- B. A new worker verb where each holder fetches and sells its own stock.
  Covers roaming holders too, but interrupts their roles and means new
  code in the haul fuel and danger paths.
- C. Alerts only. Cheapest, but drops the autonomy the operator asked for.

Operator: "go with A, should time it with the arbitrage runs since that's
when station market updates occur."

Known gap of A, accepted: stock held by an agent that does not run a pinned
resident worker with spike consignment enabled (e.g. explorer-3's 101 vintage
at Nova Terra) is alerted on the dashboard but not moved.

## Design

### 1. Where it runs — inside arbitrage-scanner `watch`

The live scanner runs as
`bin/arbitrage-scanner watch --interval 10m --offset 3m` (pid 62999 on
12-01). Each watch cycle gains a spike pass that runs **before** the scan, so
consign stock reported for spike items since the last cycle becomes routes in
the same cycle. A one-shot `arbitrage-scanner spikes [--json]` subcommand
prints the current spike table for ad-hoc checks.

### 2. Detection

Inputs: `market_orders` (current books, `source='station'`, side `buy`) and
`market_ohlcv` (hourly buckets: `high_price` per station/item/side).

- **Current bid** per (item, station): top Station Manager buy level from the
  station's latest capture. It MUST use the station-latest liveness gate from
  the demand ledger (`datetime()` on both sides; see project_demand_ledger
  memory). A plain per-(station,item) MAX resurrects filled orders.
- **Baseline** per item: median over the previous 7 days, excluding the last
  24h, of each day's max buy `high_price` across all stations. Using the item
  rather than the station means a station that only just started bidding is
  still compared to the market.
- **Qualifies** when current bid ≥ `--spike-ratio` × baseline (default 5) and
  current bid ≥ `--spike-min-price` (default 1,000/unit). An item with no
  baseline (never bid before) qualifies when its bid is at least
  `--spike-min-price` × 10.
- **Kind:**
  - ramp: the item's daily max bid rose on ≥ 3 of the last 4 days AND ≥ 2
    stations currently qualify.
  - blocker: exactly one station qualifies, its depth at the spike price is
    ≤ 2, and the ratio is ≥ 50.
  - shortage: otherwise.

### 3. Holdings join

Read `agent_storage_items`, `faction_storage_items`, `agent_cargo` from
data/assets.db (agents table maps player_id → agent_id). Holdings are
snapshots and can be up to a day old; show each holding's `captured_at` age.

Each spike row carries: item, kind, station(s), bid, depth, baseline, ratio,
first-seen time, and holdings split into **craftsman-1** and **fleet**
(everyone else, faction storage listed as CRFT@station).

### 4. State and alert lifecycle — new market.db table `market_spikes`

One row per (item_id, station_id), columns: kind, bid, depth, baseline,
first_seen, last_seen, peak_bid, status (`active`/`gone`), alerted_bid.

- A spike is **new** when no active row exists → alert.
- **Re-alert** only when the bid rises ≥ 50% over `alerted_bid` (ramps climb;
  the operator wants to hear "now 316k" but not every 10 minutes).
- When the bid leaves the book (filled or withdrawn) → status `gone`, no
  alert.
- Created via the market DB's existing migration path. Never edit an applied
  migration.

### 5. Operator alerting

- **Alert log** `data/market/spike-alerts.log`, one line per new/re-alert
  spike **that craftsman-1 holds stock for**, e.g.
  `2026-12-01T23:03Z SPIKE blocker heavy_mass_driver 637,079 x1 @ blood_forge_smelting_works (27,700x) — craftsman-1 holds 11 @ frontier_station`.
  Spikes with no craftsman-1 stock go to the dashboard only. A Claude session
  Monitor tails this file and posts the line.
- **Dashboard**: a "Spikes" section on the :8093 line dashboard listing
  active spikes, newest first, with kind, bid, ratio, depth, craftsman-1
  holdings, fleet holdings, and whether a consign route is live for it.

### 6. Autonomous action (fleet stock)

A spike item becomes **spike-consignable** when the best route it could
produce clears the value gate: bid × min(depth, fleet units held) ≥
`--spike-min-value` (default 500,000). The scanner keeps a spike allow-list
(market.db, derived from `market_spikes` each cycle) of consignable items.

- Workers opt in with a new fleet-yaml field `spike_consign: true` (forwards
  `--spike-consign`). On each idle pass such a worker treats every item on
  the current spike allow-list as if it were in its `consign_offer` list,
  so it reports its stock to `consign_stock`. Explicit `consign_offer`
  entries keep working unchanged.
- **Faction storage**: a worker that also has `spike_consign` and
  `faction_pull` rights (initially miningbot_0000 at Conjunction Junction)
  pulls allow-listed spike items from CRFT faction storage into personal
  storage first, then reports them. Only spike items, and only while they
  are on the list.
- The scanner turns that stock into `withdraw_then_sell` routes as today. For
  routes whose item is on the spike list, the route's minimum profit is the
  spike value gate, not the global `--min-profit`.
- craftsman-1 is never a source: it runs no fleet worker. The detector also
  hard-excludes it from the allow-list's holder set, so this stays true if
  it ever joins a fleet.
- Sell on detection: autonomous sellers do not try to ride a ramp. Selling
  into the bid while it is there beats a bid that may be gone, and the
  operator decides the ride for craftsman-1 stock.

### 7. Rollout

1. Ship detector + `spikes` subcommand + table + alert log; restart the
   scanner with the new binary.
2. Dashboard section.
3. Worker `--spike-consign` + yaml field; enable on miningbot_0000 first, then
   other pinned residents the operator names.
4. Start a session Monitor on the alert log.

## Settled during review

Answered from the code:

- **Strongholds.** Haul workers already strip stronghold markets for any hauler
  without the pirate unlock (`dropStrongholdPrices`, haul.go /
  haul_reroute_stronghold_test.go). The scanner may emit stronghold spike
  routes; only unlocked haulers will take them. No new filter is needed.
- **Dashboard access.** linedash already opens market.db read-only
  (pkg/linedash/market.go). It reads `market_spikes` the same way and also
  opens assets.db read-only for holdings.
- **Faction storage.** The operator chose this ("if it's in faction_storage
  or some other agent, then they should be able to act on their own").

Builder's calls, marked here so the operator can overrule them:

- **Baseline from market_ohlcv, player bids included.** OHLCV has no
  `source` column. Building a station-only history would mean scanning the
  6.5M-rows-per-2h market_orders table or new capture. Player bids rarely
  exceed Station Manager bids, so the 5x ratio is robust to that noise.
  `market_spikes` builds station-only history going forward.
- **Lag is accepted.** A spike detected in cycle N goes on the allow-list
  immediately. Workers report stock on their next idle pass, and the route
  appears in the scan of cycle N or N+1, so about 10–25 minutes. Ramps and
  shortages last hours to days. Most blockers will be gone before any
  hauler arrives; that is fine, because blockers mostly matter as
  craftsman-1 alerts.
- **Two value gates.** Allow-list membership uses assets.db snapshot
  holdings, which only answers "is it worth asking". The route itself is
  gated on the units actually reported to `consign_stock`. A stale snapshot
  costs at most one wasted report.
- **Value = bid × quantity.** Consigned stock has a zero cost basis
  (haul.go: "a consigned route has a zero cost basis"), so spike route
  profit is gross proceeds.
- **Depth means the top Station Manager level only.** It is the units at
  the spike price, not cumulative.
- **Optional reserve.** `--spike-keep item:n` on the faction puller holds
  back units that crafting needs. It is empty by default.

## Left to the builder

Exact SQL, package placement (pkg/market vs a new pkg), dashboard markup,
flag names beyond those above, test fixtures. The default thresholds above
are the starting values; they are flags so they can be tuned without code.
