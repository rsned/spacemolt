# Resources page — design

Date: 2026-12-12. Status: draft for operator approval (builder check done).

## Intent

One page in the `bin/dashboard` launcher that answers "how much of X do we hold, and where is it?" for every item we own. Today that answer is spread across faction storage at 3–4 CRFT stations, the personal storage of ~250 agents at ~73 stations, and ships' holds, and it takes ad-hoc SQL each time (station #3 build planning, exotic-matter tallies, upkeep stock).

## What the operator decided

- **Top level is `item, SUM(quantity) GROUP BY item`.** One row per item type, with its total across everything we hold.
- **Category is a section header.** Items sit under their category section; sections and items within them are alphabetical.
- **Modules group by their module type**, since they have no category: sections "Module - Defense", "Module - Mining", "Module - Utility", "Module - Weapon" (from the knowledge base's `item_modules.type`).
- **Faction breakdown has two tiers:** "Faction Storage" (the faction's shared store at each station) and "Faction Agents Storage" (each member's personal storage, per agent and station). It's mostly for CRFT.
- **Agents with no faction** group under **"Independent"** (agents' storage only; there is no faction tier). Agents in other factions show under that faction's name, with the same two tiers.
- **Ship cargo counts**, shown as its own line under the agent next to their station storage.
- **craftsman-1 counts like any other agent.** The page only reads, so this changes nothing about how its stock is handled.
- **Approach A:** the module serves the flat holdings rows as JSON; the browser does the totals, grouping and regrouping.

## Goals

- Every item we hold, with one total, grouped into sections.
- Expanding an item shows where it is, by faction then tier then station/agent (default), or by station.
- The age of every number is visible, because snapshot ages range from minutes (faction storage, hourly) to weeks (agents who rarely dock).
- Opening and regrouping is cheap on the live `assets.db` shared with ~300 workers.

## Non-goals

- No actions: no moving, selling, or withdrawing from this page.
- No prices or value. (A later column could add a market value; not now.)
- No history or trends; current holdings only.
- Not a replacement for the Stations page's facility/maintenance views.

## Anti-goals

- Showing a total without its age, so a weeks-old snapshot reads as current.
- Double-counting a store: every source contributes only its latest snapshot.
- Writing to or migrating `assets.db` / the knowledge DB from this module (it opens both read-only).

## Data

All from `data/assets.db`, opened read-only (`mode=ro`), plus `data/spacemolt-knowledge.db` (read-only) for item names and categories.

| Source | Table | Latest-snapshot rule | Notes |
|---|---|---|---|
| Faction storage | `faction_storage_items` (faction_id, base_id, item_id, name, quantity, captured_at) | latest `captured_at` per (faction_id, base_id) | Captured hourly. Faction name from `faction_profile`. |
| Agent storage | `agent_storage_items` (player_id, base_id, item_id, name, quantity, captured_at) | latest `captured_at` per (player_id, base_id) | Agent id from `agents` (player_id → agent_id); agent faction from `agent_profile.faction_id`. |
| Ship cargo | `agent_cargo` (player_id, ship_id, item_id, name, quantity, unit_size, captured_at) | the current rows per (player_id, ship_id) — the writer replaces them on each capture | **Empty today: nothing schedules `capture_cargo`.** This project schedules it (below). |

Verify each latest-snapshot rule against the writer before relying on it (some writers replace rows, some append); `pkg/market/spike_holdings.go` already sums these three tables and is the closest existing reference.

Station display names come from the knowledge DB `bases` table (fall back to the raw base id). Base ids are dual-named (POI id vs base id) — see the memory note on station id aliases; join on what each table actually stores.

### Item → section

1. `items.category` non-empty → that category, title-cased ("refined" → "Refined").
2. Else `item_modules.type` present → "Module - <Type>".
3. Else the item id starts with `package:` → "Packages", listed by the stored `name` (each package is a unique id, qty 1; e.g. "Workshop Power Tools materials (1/4)").
4. Else → "Uncategorized" (today: 6 items the KB doesn't know: chaff_bundle, echo_cell, ecm_jammer_pod, mirror_facet, sensor_jammer, thermal_flare).

Today's held items: 784 distinct; 148 are modules, 178 packages, 6 unknown, the rest categorized.

## Part of this project: capture ship cargo

Operator decision: the cargo capture ships WITH the page (its roles.yaml change, seeding and a rollout check are tasks in this plan, not a later step). Cost accepted: `capture_cargo` makes one live `get_cargo` call per agent per capture — ~300/hour fleet-wide (~5/min) over connections the workers already hold, so no login-gate impact.

Schedule the existing worker verb `capture_cargo` (writes `agent_cargo`; `pkg/assets/capture_cargo.go`) hourly for every fleet's roles in `data/overmind/roles.yaml`. Schedule seeding is additive only and takes effect as agents' schedules are seeded/restarted (see the memory note). Until an agent has captured, its cargo line reads "no snapshot".

## The page

```
Resources                                  [search item…]   Group: (Faction ▾)   as of 21:50Z
─────────────────────────────────────────────────────────────────────────────────────────
Ammo
  ferrous_slug_case                       12,400   ▸
Component
  circuit_board                           61,200   ▾
    CRFT
      Faction Storage                     58,600
        Voss Redoubt                      58,600   20m
      Faction Agents Storage               2,600
        miningbot_0000 @ Conjunction J.    2,400   2h
        trucker-117 · cargo                  200   1h
    Independent
      Agents Storage                           0
…
Module - Mining
  mining_laser_i                              46   ▸
Packages
  Workshop Power Tools materials (1/4)         1   ▸
Uncategorized
  echo_cell                                   12   ▸
```

- Item rows show the total; click to expand the breakdown. Section headers collapse too.
- **Group modes** (operator asked for location, faction and combinations):
  - **Faction** (default): Faction → Tier (Faction Storage / Faction Agents Storage; Independent has only Agents Storage) → station (faction storage) or "agent @ station" / "agent · cargo".
  - **Station**: Station → Faction → Tier → agent; cargo lines grouped under "In transit (cargo)".
  - **Faction → Station**: Faction → Station → Tier → agent.
- **Freshness:** each leaf line shows its snapshot age; group lines show the age of their OLDEST contributing snapshot. Ages past a threshold are highlighted: faction storage > 2 h, agent storage > 1 day, cargo > 2 h (builder's call to tune; settings below). The header shows the newest capture time.
- **Search** filters item rows by id or name, live.
- Zero-quantity rows are hidden.
- Standard module page: includes `/_shell/nav.js`, all other URLs relative, not full-bleed.

## Module (approach A)

- `pkg/dashboard/resources`, registered in `cmd/dashboard/main.go` after the existing modules; ID `resources`, title "Resources"; enabled by default.
- Settings (yaml, via `DefaultSettings`): `assets_db: data/assets.db`, `kb: data/spacemolt-knowledge.db`, `cache: 60` (seconds), stale thresholds `stale_faction: 2h`, `stale_agent: 24h`, `stale_cargo: 2h`.
- `GET api/holdings` → JSON: `{generated_at, rows: [{item, name, section, faction, tier, agent, station, source: "faction"|"agent"|"cargo", qty, captured_at}]}`. ~8k rows today. Cached in memory for `cache` seconds; concurrent requests share one build (single-flight).
- Mount opens both DBs read-only (missing DB → Mount error, like Stations) and returns at once; no background work. Close closes them.
- The browser builds totals, groupings and freshness from the rows; regrouping never calls the server.

## Tests the builder should include

- Latest-snapshot rule per source (older snapshot rows ignored).
- Section mapping: category, module type, package, uncategorized.
- Faction tiering: CRFT faction storage vs member agent storage; no-faction agent → Independent; agent in another faction → that faction.
- Cargo rows appear under their agent; missing cargo capture doesn't break the page.
- Relative-URL test and nav.js include, as the other modules have.
- JS grouping: at minimum, totals per item equal the sum of rows (a small Node-free check, or verify via the Go side by also returning per-item totals in a test-only path — builder's call).

## Left to the builder

- Exact SQL; JS structure; styling consistent with the other modules.
- Faction display name fallback when `faction_profile` lacks a row (short id).
- Whether to stagger `capture_cargo` across roles (e.g. different minute offsets) if the schedule format supports it.

## Verified against the data (builder check, 12-12)

- The three tables' primary keys exclude `captured_at` and the writers replace per store, so every store's rows share one `captured_at`: "latest snapshot per store" is simply all current rows.
- Every `agent_storage_items.base_id` resolves in the KB `bases`; every storage player is in `agents` and `agent_profile`; every storage faction is in `faction_profile`.
- 101 agents have an empty `agent_profile.faction_id` → Independent.
