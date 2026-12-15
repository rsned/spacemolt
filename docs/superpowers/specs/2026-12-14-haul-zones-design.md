# Haul zones: hub-and-spoke drone-output hauling + zones map

Date: 2026-12-14. Status: draft for operator review.

## Why

About 54 stations host our drones. A station's personal storage holds at most
100,000 of each item. When any item a drone carries is at the cap, that drone
cannot unload and stops mining altogether. On 12-14 about 38 stations had at
least one capped item (Zosma was found that way and unblocked by hand).
Nothing moves drone output home today except a handful of single-item routes.

The operator's goal: one trucker per drone station moving goods to the three
home stations (Conjunction Junction "CJ", Beid, Stairway To Heaven), with
storage_extensions at the homes holding the uncommon and rare output. Far
zones (Crimson space is 25+ jumps) make one-trucker-per-station wasteful, so
the network is hub-and-spoke: **no leg longer than 12 hops**, and every hub
sells fuel, so refuelling stops being a planning concern.

## Goals

1. Every drone station has an assigned leg that clears its uncommon-and-up
   output (catalog `rarity` uncommon, rare, exotic, legendary) to a hub or home.
2. Every leg is at most 12 jumps and starts and ends at a station that sells
   fuel (one documented exception, below).
3. One file describes the whole network, and the agents' schedules are made to
   match it by a tool (dry-run diff first, then apply).
4. A `/zones` page on `bin/dashboard` (:8090) shows the network on a galaxy map
   with live status, so a stalled station or a failing leg is visible at a glance.
5. The plan states exactly how many new trucker accounts to register.

## Non-goals

- Hauling common bulk (argon, neon, iron, copper, nitrogen ice, ...). Measured
  output is up to ~31k/day of bulk at one station; a 1,900-unit hold cannot
  keep up. Bulk stalls are solved separately (local sell orders or crafts,
  operator decides per station). The map still **shows** bulk stalls.
- Retargeting drones (operator: we cannot control what drones harvest).
- Changing the overmind React map.
- Automatic storage_extension builds: every CJ/Beid/Stairway build needs the
  operator's approval. The page reports home storage fill so the operator can
  decide.

## Anti-goals

- A leg that routes through a stronghold with a trucker lacking the pirate
  unlock (standing rule; strongholds are dead ends without it).
- Gifting from cargo (standing rule). All handoffs go storage to storage.
- Silent removal of existing schedule tasks: schedule seeding is additive only;
  the sync tool adds and reports, and removes only tasks it created itself
  (tagged) when the yaml drops them.

## The network (from 12-14 jump-graph analysis)

Hops are BFS over KB connections. Stronghold systems marked (S).

| Zone | Hub (fuel) | Spokes, hops to hub | Trunk |
|---|---|---|---|
| Near | none (direct) | Zosma 1→CJ, Sulafat 3→CJ, First Step 2→Beid, The Levy 4→CJ, Void Gate 2→Beid, Unknown Edge 4→Beid | — |
| Nebula | none (direct) | Gold Run 6→CJ, Cargo Lanes 7→CJ, Factory Belt 4→Stairway, Haven 6→Stairway, Market Prime 7→CJ, Treasure Cache 4→Stairway | — |
| Deep + Crimson | BD+20 2457, The Veil Anchor (marketbot_007) | Alpheratz, GSC-0019, Arneb, Crosshaven, Diphda, GSC-0034, Lilii Borea, Saiph, Thuban, GSC-0010, Kornephoros, 40 Eridani (1-4); GSC-0008 (S) 7; Crimson: The Crucible, Iron Reach, Blood Forge, Krynn, The Anvil, Alzirr, Ironhearth (6-9) | BD+20 → Procyon 11 |
| Solarian | Procyon Colonial | Alpha Centauri, Sol, Nova Terra, Sirius (1-4), Algol (S) 9 | Procyon → Beid 10 |
| Voidborn | The Experiment | Node Alpha, Node Beta, Node Gamma, Nexus Prime (2-3) | Experiment → Beid 12 |
| West | Hive Segin (marketbot_031 returns to its pin) | Zaniah (S) 8, Barnard 44 (S) 11, Bellatrix (S) 11 | Segin → CJ 8 |
| Outliers | — | Gliese 581 (S) → Nova Terra 11 (then Solarian spoke); Xamidimura (S) → Winterhold 12 → Beid 9; Sheratan (S) → Stairway 12; Dheneb → Beid 12; Winterhold → Beid 9 | — |

Exception: Winterhold (Carnegie Hall) sells no fuel. The Xamidimura leg
refuels at Kael Arsenal and Beid; the 9-hop Winterhold→Beid leg runs on that tank.
Backup deep-cluster relay: Hive Antares (marketbot_024's pin), 10-11 in, 12 to Beid.

Stronghold spokes (GSC-0008, Algol, Zaniah, Barnard 44, Bellatrix, Gliese 581,
Xamidimura, Sheratan) get pirate-unlocked truckers only (trucker-110..127 have it).

## How goods move (approach chosen: config file + sync tool + `/zones` page)

Per spoke, every hour:
1. The station's marketbot gifts its uncommon-and-up stock above a keep floor
   from its storage to the spoke trucker's storage at the same station.
2. The spoke trucker flies there, loads a **mixed hold** of all uncommon-and-up
   items from its own storage, flies to the hub (or home) and gifts them into
   the trunk trucker's storage at the hub (or deposits to faction storage at a home).
3. The trunk trucker does the same hub → home, ending in faction storage.

Per-item `release` / `deliver` tasks would mean one trip per item and one task
per item per station (hundreds), and would go stale whenever drone output
changes. So two worker verbs are added (my call):

- `release_rarity MIN_RARITY STATION RECIPIENT KEEP` — like `release`, for
  every item in own storage at STATION whose catalog rarity >= MIN_RARITY,
  gifting all above KEEP each.
- `haul_rarity MIN_RARITY FROM TO RECIPIENT` — like `deliver`, but takes every
  qualifying item from own storage at FROM into one mixed hold (fill by
  quantity, repeat trips until FROM has none left or the task's time budget
  ends), then gifts to RECIPIENT at TO, or `faction` deposits at a home.
  Must keep `deliver`'s guarantees: recipient resolved before any withdraw,
  never gift from cargo, stronghold gate, resume after server restart.

Rarity comes from `data/game-api/latest/catalog_items.json` (`rarity` field;
items with no rarity are treated as common).

### Settled details (answers to the builder check)

- **Who holds hub stock.** There is no separate keeper: each spoke names its
  `recipient`, which is a trunk trucker, and the gift lands in that trucker's own
  storage at the hub. The trunk trucker's `haul_rarity` then reads its own
  storage, so "from own storage" holds everywhere. A hub with two trunk
  truckers splits its spokes between them in the yaml.
- **Gifts to absent agents.** `send_gift` puts goods in the recipient's storage
  at that station whether or not the recipient is docked, and creates the
  storage if needed. This was done on 11-22 and 12-14, when 2k and 60k were
  parked in trucker-100's storage at Zosma while it was away.
- **Ending at a home.** A `faction` destination deposits to faction storage.
  Depositing needs membership, not officer rank (only withdrawing needs
  officer), as trucker-110's steel delivery to the gate site on 12-14 shows.
  Faction storage is not held to the 100k-per-item cap (CJ holds 500k neon).
  Every trucker must be a CRFT member, so new accounts join CRFT during rollout.
- **Run bounds (my call).** A worker runs one schedule task at a time, so runs
  never overlap. Each hourly `haul_rarity` run makes at most 2 round trips or
  stops at 55 minutes of travel, whichever comes first. What it doesn't move
  waits for the next run.
- **Throughput (measured 12-07..12-14 with `drone-rates`).** Uncommon-and-up
  output totals about 62k/day across stations that are still mining.
  Stations stalled at the cap read 0, so the real figure is higher, perhaps
  about 100k/day. The largest are:

  | Station | Per day |
  |---|---|
  | Node Beta | 7.1k |
  | Nova Terra | 5.9k |
  | Krynn | 5.9k |
  | Node Alpha | 5.7k |
  | Gold Run | 4.6k |
  | Node Gamma | 4.3k |
  | Sol | 4.1k |
  | Void Gate | 3.7k |
  | The Experiment | 3.5k |
  | Algol | 3.3k |

  The busiest trunk, Procyon → Beid, carries Solarian (~13k) plus whatever
  comes from BD+20 (~13k+). That is about 14 holds a day, within one trucker's
  ~24 hourly runs. `haul-zones check` warns when a leg's measured inflow
  exceeds 12 holds a day, so a second trucker can be added there.
- **Marketbot stock that must stay.** `release_rarity` skips any item the
  marketbot lists in its own `consign` or `shopkeep` config (for example,
  marketbot_015 consigns platinum_ore to explorer-3). Otherwise the keep floor
  is 0. Marketbot crafts use common ores only, so they are unaffected.
- **Station status freshness.** Marketbots capture storage twice a day today,
  which is too slow to catch a stall. `haul-zones sync` adds an hourly
  `capture_storage` to every drone-host marketbot in the yaml.
- **Trucker position and fuel.** These come from the overmind status files, the
  same source the overmind map uses. Each marker shows the data's age, and any
  reading older than 15 minutes is drawn hollow. Those files can be stale, so
  the page treats them as hints only. Leg status comes from task-outcomes.json.
- **Old route tasks.** A trucker can keep its old single-item `deliver` tasks
  alongside the new ones, because tasks run one at a time. `check` warns when an
  old task's source matches a new leg's spoke, so the operator can retire it.

### Config: `data/overmind/haul-zones.yaml`

Single source of truth for the map and the sync tool. Shape (builder may refine):

```yaml
min_rarity: uncommon
keep: 0
homes: [{ name: CJ, base: c976fa7d... }, { name: Beid, base: b7ecd9b1... }, { name: Stairway, base: 3d68842d... }]
zones:
  - name: Deep + Crimson
    color: "#c0392b"
    hub: { base: 59b10227... }
    trunk: [{ trucker: trucker-125, to: procyon_colonial_station, recipient: trucker-1xx }]
    spokes:   # recipient = the trunk trucker whose hub storage receives the drop
      - { base: 7d1f9798..., source: marketbot_004, trucker: trucker-1xx, recipient: trucker-125 }
```

A trucker may serve several spokes (one task each). A spoke with no trucker yet
is legal and shows as "unassigned" on the map.

### Sync tool: `cmd/tools/haul-zones`

- `haul-zones check` — validates the yaml: every base resolves to a system;
  every leg <= 12 hops; every leg endpoint sells fuel unless listed in
  `fuel_exceptions`; stronghold legs have a pirate-unlocked trucker; no agent
  double-booked as a drone host and a trucker. Prints leg table.
- `haul-zones sync [--apply]` — diffs the yaml against each agent's
  `schedule.json`; without `--apply` prints adds/removes; with it, appends the
  `release_rarity` (marketbot, hourly) and `haul_rarity` (trucker, hourly)
  tasks. Tasks it creates carry a marker (e.g. a `source: haul-zones` field) so
  later syncs can remove only its own tasks.
- `haul-zones need` — prints the count of unassigned spokes/trunks = new
  trucker accounts required.

### Dashboard: `/zones` module in `bin/dashboard`

Plain HTML/JS/SVG embedded module, same pattern as `pkg/dashboard/resources`
and `pkg/dashboard/stations` (no React build). The map drawing is ported from
`frontend/src/components/galaxy/GalaxyMap.tsx`: system dots at KB coordinates,
connection lines, empire territory blobs (blur+threshold metaball filter),
scroll zoom and drag pan.

Overlay:
- Each zone a tinted hull/blob in its colour; hubs as rings, homes as large rings.
- Lines spoke → hub → home; line colour = leg status; width ~ items moved/day.
- Station dot colour = storage status: **stalled** (any item >= 99% of 100k),
  **near cap** (>= 80%), **ok**; grey = data older than 24h.
- Trucker markers at their current system (from overmind status files), with
  fuel %.

Leg status (from `data/agents/<trucker>/task-outcomes.json`):
**ok** (last run ok, within 2h), **failing** (last run failed; reason in
tooltip), **idle/stale** (no run in 2h), **unassigned** (no trucker).

Side panel on click: zone → its stations with capped items, uncommon stock
waiting, trucker, last run and reason; homes show faction storage fill (for
storage_extension decisions). Data refresh: page polls a JSON API every 60s;
the server caches its build for 60s (as resources does).

Data sources: `haul-zones.yaml`; `data/assets.db` (agent_storage_items,
faction_storage_items); KB systems/connections/bases/base_services;
task-outcomes.json; overmind status files.

## Rollout (operations, after the code lands)

1. Fill the yaml with today's assignments: reuse route truckers whose current
   single-item runs already match a leg (101/102 treasure cache, 103 cargo
   lanes, 104 ironhearth, 105 unknown edge, 106 nova terra, 107 haven,
   108 nexus prime, 113/125-127 BD+20, 109/112 winterhold, 114 lilii borea) and
   the idle 115/117/119/120. Their old tasks stay until the operator says to
   remove them.
2. `haul-zones need` → register that many new trucker accounts
   (`register-agent`, then `clerk-sync`); each needs the gift unlock; stronghold
   legs need the pirate unlock too.
3. Move marketbot_031 back to Hive Segin and marketbot_024 to Hive Antares.
4. Collect the 60k argon/neon/lithium parked in trucker-100's storage at Zosma
   (bulk; operator decides where it goes).
5. Watch `/zones`; propose storage_extension builds when a home's faction
   storage passes 80% (operator approves each).

Estimated trucker need: ~25 total, of which ~19 exist; ~6-10 new accounts.
`haul-zones need` gives the exact figure.

## Left to the builder

- Exact yaml field names and Go types; how the dashboard reads overmind status files.
- `haul_rarity` trip loop details (hold fill order, time budget per run).
- Map styling beyond the statuses above.
- Test fixtures (small KB + assets DB).
