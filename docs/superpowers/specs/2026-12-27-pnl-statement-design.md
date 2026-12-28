# P&L statement page — design

Date: 2026-12-27. Status: approved by the operator 2026-12-28.

## Intent

The operator runs about 270 agents across nine factions and keeps adding
stations, facilities and upgrades. No dashboard today says who earns the money
that pays for them, what the fleets cost to run, or whether the week ended up
or down. The operator wants a weekly profit-and-loss statement that is easy to
read, modelled on another player's sheet (Ironlight Combine weekly statement:
statement of operations, taxes, contribution by business line, capital
expenditure and cash), with pie charts of the income and expense buckets and
trend graphs of the headline numbers.

Recent work moved many agents to resource gathering and hauling into our own
stations. Those agents earn almost no credits; they cut production cost. The
statement must not make them look like losses, and must not invent earnings
for them either.

## Goals

1. A weekly statement of operations in cash terms that reconciles to the change
   in cash.
2. Contribution by business line: which fleets earn, which are cost centers,
   and what the stations and facilities cost as shared costs.
3. Capital spending (facility builds and upgrades, ships, licences) shown apart
   from operating costs, with opening and closing cash.
4. A production table beside the statement: what the non-cash fleets produced,
   in units.
5. A clearly marked "purchases avoided" memo: an estimate of what in-house
   production saved, never added into any total.
6. Two donut charts (income buckets, cost buckets) and a trend graph of
   revenue, costs, net profit and capital spending.
7. Each closed week frozen as a saved statement that never changes afterwards.
8. A per-faction view of all of the above (operator, 2026-12-28: "keep the
   faction view in version one"): pick one faction and see its own statement,
   lines, cash, charts and production.

## Non-goals (first version)

- Click-through from a business line to its agents. The operator deferred this
  drilldown; the ledger stores the agent on every row so it can be added
  without a re-roll.
- Valuing inventory or production at market prices inside the statement.
- Per-item margins, tax forecasting, or live (to-the-minute) numbers.
- Any change to what the workers capture or to their schedules.

## Anti-goals

- An estimate mixed into a total. Every statement total is exact cash.
- A silent gap. Money the events do not explain appears as its own
  "Unexplained, net" line, as on the Ironlight sheet; agents with no data in
  the week are listed in the footer.
- Internal transfers counted as income or cost (see Eliminations).
- A new writer on `data/assets.db` or `data/market.db`. Both are contended by
  the whole fleet (2026-12-27 outage).

## Constraints and facts found

- Source of truth: `action_log_events` in `data/assets.db` (2.38M rows, 216
  players, from 2026-06-17; captured hourly by `capture_action_log`).
  `data_json` values are strings; parse amounts as numbers.
- Money events and the field that carries the amount:

  | Event | Amount field | Notes |
  |---|---|---|
  | `trading.exchange_fill` | `total` | `role` is `seller` or `buyer`; `sales_tax` on buys |
  | `trading.passenger_fare`, `trading.passenger_reserve_bonus` | `credits` | |
  | `mission.completed` | `credits` | `type` names the mission kind |
  | `shipping.payout` | `credits`, `reserve_bonus` | |
  | `faction.station_revenue` | `amount` | logged on the payer's own log for a payment at a player station; dropped when it pairs with the cost event carrying the same money, booked as that cost otherwise (see Eliminations) |
  | `credits.service_fee` | `amount` | `reason`: gate toll, repair; `base_id` |
  | `ship.refuel` | `total_cost`, `tax_amount`, `market_cost` | fuel tax split out |
  | `ship.repair` | cost field (verify) | |
  | `other.rent_paid` | `cost` | |
  | `tax.property_paid`, `tax.income_paid` | `paid` | `empire` |
  | `crafting.queued` | `escrow_credits` | facility job fee; `crafting.completed.refunded_credits` returns part |
  | `faction.facility_built`, `faction.facility_upgraded` | `cost` | capital spending; `materials` lists items used |
  | `ship.bought_listing`, `ship.commissioned` | `price` (verify for commissions) | capital spending |
  | `trading.gift_sent` / `gift_received` with `credits` | `credits` | transfer; see Eliminations |
  | `session.daily_balance` | `balance` | one per agent per UTC day, logged at 00:xx; the reading dated D is D-1's closing balance |
  | `faction.withdraw` with `credits` | `credits` | treasury-to-wallet transfer (the deposit reversed) |
  | `combat.customs_seizure` | `fine_assessed` | customs fine: other costs |
  | `mission.fixer_cargo_advanced`, `_reclaimed`, `_settlement` | `amount` | fixer debt, not cash: no entry |

- Production events: `mining.yield` (`quantity`, `resource_id`),
  `drone.deposited` (`quantity`, `item_id`), `crafting.completed` (`runs`,
  `recipe_id`), `faction.deposit` (`quantity`, `item_id`).
- Faction treasuries: `faction_profile` keeps only the latest reading per
  faction (daily `capture_faction`). There is no treasury history and no event
  for facility labor drained from a treasury.
- Agent to faction: `agent_profile.faction_id`. Agent to fleet: the fleet
  yamls in `data/overmind`, loaded the way `pkg/dashboard/balances` does.
- Dashboard: `bin/dashboard` mounts modules from `pkg/dashboard/*`
  (`cmd/dashboard/main.go`); pages are plain HTML, CSS and JS embedded with
  `go:embed`, databases opened read-only by absolute path.
- All nine captured factions belong to the operator.

## Approaches considered

- **A. Live page** computing the statement from the raw action log on each
  request. Fewest parts, but every view re-parses up to 2.4M JSON rows, trends
  over many weeks are slow, and past weeks shift when rules change.
- **B. Daily ledger plus page (chosen by the operator).** A job rolls events
  into a ledger once a day; the page reads the ledger; closed weeks are frozen.
  Fast pages, stable history, and a home for treasury history. Costs one
  scheduled job and one new database file.
- **C. Report file only**, like `cmd/tools/haul-pnl`. Quickest, but no charts,
  no trend, and it has to be run by hand.

## Design

### Ledger

A new SQLite file `data/pnl.db`, written only by the roll job.

- `ledger(day, player_id, agent_id, faction_id, fleet, account, bucket,
  counterparty, amount, events)`: one row per UTC day, agent, account, bucket
  and counterparty class. `amount` is signed cash (positive in, negative out).
  `account` is `wallet` (the agent's own credits) or `treasury` (its faction's).
  `counterparty` is `external`, `internal` (another of our agents or factions)
  or `unknown`. `counterparty_faction` (one more column) holds the other
  side's faction id when the counterparty is internal and known, else empty;
  the faction view needs it to tell trade inside a faction from trade between
  two of ours. (Author's call after review: the account column is needed to
  keep the two residuals apart.)
- `production(day, player_id, agent_id, faction_id, fleet, kind, item_id,
  units)`: units mined, drone-mined, crafted and deposited.
- `treasury(faction_id, captured_at, balance)`: every distinct
  `faction_profile` reading the roll job sees, with the reading's own
  timestamp. `capture_faction` runs once a day per faction at scattered times,
  so a treasury residual is computed between two actual readings, against the
  treasury-account events that fall between those two timestamps, never by
  assuming a midnight balance. `faction_profile` history starts when the job
  first runs. Older readings come from the station record sets
  (`data/stations/*/events.jsonl`, written by `play_as --record-dir`): the
  treasury in a member's `faction_info` reply, and the balance returned by a
  credit deposit, a credit withdrawal or a treasury-paid ship licence. The
  roll reads them on every run (`pnl-roll --station-records`, default
  `data/stations`). Only CRFT has such readings, from 2026-10-25. (Author's
  call: no worker or schedule change.)
- `cash(day, player_id, balance)`: the day's closing balance. A
  `session.daily_balance` dated D is logged at the start of D and reflects all
  of D-1, so it is stored as D-1's closing.
- `roll_state`: the last rolled day and the rules version.

The roll is idempotent per day: re-rolling a day replaces its rows. It reads
`assets.db` read-only. First run backfills from the earliest event in one
ordered scan. Every later run re-rolls from the earlier of the last rolled day
less two and the Monday of the oldest week not yet due to freeze, so an event
up to about nine days late still lands before its week is frozen (the hourly
capture and parked or disconnected agents deliver events late). An
incremental run reads each player's events through
`idx_action_log_events_player` and merges them in Go, never scanning the
whole table. (Author's call.)

Which account pays (author's call, to be verified by the builder against an
agent's daily balance before and after one such event): `faction.facility_built`
and `faction.facility_upgraded` are treasury (the operator funds builds by
moving credits to the treasury first); `faction.deposit` rows carrying
`credits` are a wallet-to-treasury transfer and `faction.withdraw` rows
carrying `credits` the reverse; everything else an agent's log
records is wallet unless that check shows otherwise, including
`crafting.queued` escrow.

### Buckets

Revenue: trading sales, missions, shipping payouts, passenger fares, station
revenue, other income. Cost of goods: buyer-side fills by agents in trading
lines (haul, marketbots). Operating costs: goods and materials bought (buyer
fills by every other fleet), fuel excluding tax, taxes (fuel, sales, property,
income), facility job fees net of refunds, service fees, rent, repairs,
and "Treasury, net of unlogged items" (the treasury residual: facility labor
less what outsiders pay our stations, which no captured event separates;
author's call until the operator names a source for outside station income).
Capital: facility
builds and upgrades, ships and licences. Transfers: credit gifts, treasury
deposits and withdrawals of credits.

The event-to-bucket rules live in one Go table with a rules version. Each rule
has a unit test built from a real payload.

### Eliminations

Corrected 2026-12-28 during the build. A `faction.station_revenue` row is
written to the payer's own log (`payer_id` equals the player in every event)
whenever one of our agents pays at any player-owned station or gate, ours or
another player's. Often the same log also carries the payment as a cost event:
`ship.refuel` for refuels, `credits.service_fee` for tolls, `ship.repair` for
repairs. Then the record is a duplicate. But many payments have no other
record (W52: 7,524 refuel payments worth 713,579, confirmed against wallet
balances). So the roll drops a `faction.station_revenue` record when a cost
event of the same player with an equal amount lies within one second of it,
on the same UTC day, and books the record as that cost otherwise (refuel to
fuel, repair to repairs, anything else to service fees). A payment is
`internal` only when its `base_id` is one of our own stations
(derived from the bases in our `faction.facility_built` events, with a config
override). An internal payment also books the matching treasury income for the
owning faction, so the two net to zero globally. Most of these payments go to
other players' stations and are ordinary external costs. What outsiders pay
our stations reaches the treasury with no event we capture.

Credit gifts between our agents and treasury deposits and withdrawals are
transfers and never reach the statement. Gifts to or from outsiders count as
other income or other cost.

An exchange fill names no counterparty. When two of our agents trade with each
other, both fills land in the same second with the same item, price and
quantity and opposite roles. The roll pairs them within one UTC day and books
both legs as internal, with the other agent's faction as counterparty faction,
so the global view drops both the sale and the purchase, a faction view drops
trade inside the faction, and trade between two of our factions shows as the
seller's inter-faction income and the buyer's inter-faction cost. The buyer's
sales tax stays external. An unpaired fill stays external.

Elimination assumes both legs of an internal movement were logged. When one
was not (the_banker's log is not captured, so only the receiving side of its
gifts exists), the eliminated rows of a scope do not net to zero. A captured
view shows that remainder on its own line, "Internal transfers, other side not
logged", instead of leaving it in Unexplained.

### Faction view

The same statement restricted to one faction: ledger rows whose `faction_id`
is that faction, its own treasury readings, and cash as its members' balances
plus its treasury. Eliminations change with the scope. A flow whose
`counterparty_faction` is the same faction is eliminated. A flow with another
of our factions is kept and shown on its own lines, "Inter-faction income" and
"Inter-faction costs", so the reader sees which faction carries which; these
lines are excluded from the global statement, and the faction statements plus
those lines sum to the global one. A station payment is income to the faction
that owns the station (`base_id` on the event, mapped to its owner from the
captured station records) and a cost to the payer's faction. A credit gift or
treasury deposit that crosses factions is shown under transfers in both, below
net profit.

Agents in no faction (72 today) form a "No faction" group with no treasury.
Faction membership is today's assignment applied to all history.

### Reconciliation

Opening and closing cash are the sum of agent daily balances plus treasuries.
When the scope's treasuries are captured (each faction has a reading at or
before the week's start and one inside it), change in cash = net profit +
capital + transfers + "Treasury timing" (the logged treasury events between
the actual readings less the treasury rows dated inside the week, since
readings are not taken at week boundaries) + "Internal transfers, other side
not logged" + `Unexplained, net`. Until treasury history exists for a full
week, the treasury side is reported as "not yet captured", naming the faction
tags that lack readings, instead of being folded into Unexplained; cash is then
the wallets alone, explained by every logged wallet movement plus
`Unexplained, net`. The treasury residual between two readings is the "Treasury, net of
unlogged items" operating line, per faction.

### Statement and weeks

A week is Monday 00:00 UTC to the next Monday (ISO weeks; author's call. The
fleet's weekly schedule period starts Sunday 00:00 UTC, which this does not
follow). The statement is built from the ledger by one function that returns a
plain struct: revenue lines, cost lines, totals, taxes detail, contribution by
business line, capital and cash, production, the purchases-avoided memo, and
coverage notes. Business lines are fleets, with miners, crafters and route
truckers marked as cost centers; facility labor, property and income tax and
station upkeep are "Shared costs".

A week is frozen 48 hours after it ends: the roll writes
`data/pnl/statements/<ISO week>.json` (the global statement and one per
faction) and printable `.html` files in the Ironlight style (global, and
`<ISO week>-<faction tag>.html` per faction), and never rewrites them. A flag forces a re-freeze by hand. Only weeks
that end after the roll job first ran are frozen. Backfilled weeks stay
provisional: the page and trend graph show them from the ledger, marked
"backfilled: no treasury history, today's fleet and faction assignments", and
they are recomputed when the rules version changes. (Author's calls.)

### Purchases-avoided memo

Two lines, both labelled estimates and excluded from every total:
fuel made in-house (units from fuel recipes in `crafting.completed`) and build
materials taken from our own stock (the `materials` of the week's build
events), each priced at the 30-day median from `market.db` (read-only:
`station_fuel_prices`, `market_ohlcv`). An item with no price history shows
units only.

### Page

A new module `pkg/dashboard/pnl` mounted at `/pnl/`, laid out as in the
approved mockup (`.superpowers/brainstorm/1895314-1798432989/content/pnl-layout.html`):
week picker and link to the saved statement; five headline tiles (revenue,
operating costs, net profit, capital spending, net change in cash, each with
change against the prior week); statement of operations; contribution by
business line; capital spending and cash; two donuts (income, costs); a trend
graph with a weekly/daily toggle (revenue, costs and net profit as lines,
capital spending as bars); production table; purchases-avoided memo. Charts
are inline SVG drawn by the page's own JS, no chart library. The faction chips
in the mockup are built: "All", one per faction, and "No faction"; choosing
one reloads every section for that scope (`?faction=<id>`). Row click-through
is not built in the first version.

Amounts display in millions with two decimals on the statement, and exact
credits in a tooltip.

**Daily run-rate strip** (added 2026-12-27 after the operator shared two other
players' figures: a "recurring income / recurring costs / net recurring, N% of
recurring costs covered" panel, and a "1M/hr after opex, before taxes and
capex" quote). Above the statement, for the last full UTC day and as a 7-day
average: recurring income, recurring costs, net recurring, the percentage of
recurring costs covered, and net per hour. Recurring means operating: external
revenue and operating costs after eliminations, excluding capital spending and
transfers. Taxes are shown inside recurring costs with a second figure "before
taxes" so the number compares with other players' quotes. Each side shows its
receipt count (the ledger's `events`). Two horizontal bars compare income and
costs, as in the shared panel.

### Roll job

`cmd/tools/pnl-roll`: `--once` rolls through yesterday; `--watch` stays
resident and rolls at 03:00 UTC each day (after most of the readings that
close the previous day have arrived) and once at start. It is
added to `docs/COLD_START.md` beside the other unsupervised daemons. The page
shows the last rolled day and warns when it is more than 36 hours old.

## Left to the builder

- Exact amount fields for `ship.repair` and `ship.commissioned`, and any money
  event type not listed above: enumerate event types carrying credits before
  writing rules, and send anything unrecognised to "other, unclassified" with
  a count on the page.
- How a refuel at our own station splits between the internal station part and
  the external tax part.
- Index and batching choices for the backfill.
- Fleet display names and the cost-center list (config in the module's yaml
  entry).
- Visual polish within the mockup's layout.

## Testing

Unit tests per bucket rule from real payloads; a fixture ledger with a golden
statement; a reconciliation test (statement net plus capital equals cash
change plus Unexplained); an elimination test (a refuel and a toll at our own station net to
zero globally); a faction test (a toll paid by faction A's agent at faction
B's station is a cost in A, income in B, absent globally, and the faction
statements sum to the global one); a frozen-week test (second roll does not rewrite). `go build
./...`, `go test ./...` and `golangci-lint` clean.
