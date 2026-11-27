# Looter: tow and scrap the wrecks the hunters see — design

## Intent

The hunt fleet (pirate-6..10 and others, `role: hunt`) sees every wreck at every POI
it fights at, but uses only its own carcass. Ship wrecks hold fitted modules and,
scrapped at a salvage yard, about 90% of their hull's build materials. Those parts
are exactly what `commission_ship` needs to build new or replacement hulls (the
Gauntlet wreck scrap, 2026-11-27, covered all but ~21k of a 180,808 cr hull). A new
agent, **looter** (operator, 2026-11-27), turns those sightings into parts: it tows
ship wrecks to a salvage yard and scraps them, and picks up the creature parts
hunters leave behind when their holds are full.

## Goals

- Hunters record every wreck their existing post-kill `get_wrecks` scan returns,
  not only their own carcass, at no extra game calls.
- looter works through those sightings while the hunters are out: tow ship wrecks
  to a salvage yard and **scrap by default** (operator); loot leftover creature
  parts into its hold.
- At every POI looter visits, before leaving, it checks the POI's wrecks again
  (operator): loots carcasses with parts while hold space lasts, and records any
  ship wreck it can't take on this trip so the next trip comes back for it.

## Non-goals

- The unlock path. looter finishes the pirate unlock (unlock fleet, in progress),
  then flies a Salvager hull (see Hull below; it comes with a Basic Tow Rig and needs
  no piloting skill), then runs
  **First Haul** (sell 1 wreck) and **A Lucrative Sideline** (sell 3 wrecks) by hand
  with play_as (operator, 2026-11-27: these two are easiest; Cut It Apart Yourself
  needs a first kill). The worker only needs a `sell` mode to finish those four
  sales; mission accept/complete stays manual.
- Galactic Insurance "Wreck Recovery" missions: **phase 2** (operator, 2026-11-27).
  See Phase 2 below. Phase 1 still records `insurance_policy_id` on every sighting.
- Hauling the scrapped parts from a remote yard to CJ, and commissioning hulls.
- Hunting, fighting, or entering strongholds without the pirate unlock.

## Anti-goals

- looter must never take a hunter's own fresh carcass before the hunter loots it.
- A tow must never be dropped in space with nothing done (a wreck left mid-route
  is lost work and maybe someone else's gain); on any failure, keep it or release
  it only at the yard POI. **The one exception is the ship's survival** (my call):
  if a fight starts and fleeing needs the tow released, release it, flee, and record
  the wreck where it was dropped as an `open` sighting. A hull is worth more than any
  wreck.

## Answered during review

- **Which wrecks:** anything that can be towed (operator, 2026-11-27). No filter on
  owner, killer or insurance: our own losses, NPC kills and other players' wrecks
  alike. The only filters are the tier limit, untowed, and not about to expire.

- **Scrap keeps the modules** (measured 2026-11-27, Gauntlet wreck): `scrap_wreck`
  returned both fitted modules plus ~90% of build materials into the yard station's
  storage. No `loot_wreck` step is needed at the yard. Ship wreck *cargo* can be
  looted in space and is, in the POI sweep, before towing.
- **Value** in the pick formula is `salvage_value` (the only number the read gives;
  module worth is not priced) — my call.
- **Docking and jumping while towing** are unmeasured. looter's First Haul tow is
  done by hand in play_as; record there whether a towing ship can jump and dock,
  whether docking keeps the tow, and whether `scrap_wreck`/`sell_wreck` run docked.
  The worker's delivery step is written to that answer.
- **Fleet:** looter joins the **hunt fleet** yaml as `role: tow` (my call: the
  operator framed it as hunt-fleet work, and the hunt overmind already runs from
  Frontier Station), moved out of unlock-fleet.yaml following the removed-set
  override rule. No new fleet, so COLD_START.md is unchanged.

## Approaches

1. **Hunters record sightings to a KB table; looter flies the list** — CHOSEN.
   No new game calls; one shared store all hunters already have open.
2. A JSON file under data/overmind written by the hunters — simpler, but up to ten
   hunters write concurrently; rejected.
3. looter scans POIs itself — duplicates what the hunters already see and wastes
   its trips; rejected.

## Design

### 0. Hull and the tier limit

A towing ship can pull only a wreck whose hull **tier is less than or equal to its
own** (operator, 2026-11-27). The pick filter (step 1 below) drops any wreck whose
`ship_class` tier (KB `ships.tier`) is above looter's current hull tier; those stay
`open` for a bigger tower later.

looter flies a **Salvager-class hull**, Finders Keepers to start (operator), or any
other Salvager. Every tier-1 Salvager comes with a `basic_tow_rig` fitted by default
(Finders Keepers: basic_tow_rig + autocannon_i), so no rig needs crafting for the
unlock missions, and Salvager hulls carry a `tow_speed_bonus` (Finders Keepers 25,
base speed 5, cargo 70). The operator is gifting looter a Finders Keepers at
First Step Memorial Station (2026-11-27); looter collects it there after the pirate
unlock. For later hulls: none is listed right now; the cheapest Salvagers in our
scans are Appraisal at Treasure Cache (where looter is, 16,721 cr; 150 cargo,
speed 1) and Losers Weepers at The Obsidian Well (22,394; 205 cargo, speed 4).
Tier 1 means tier-1 wrecks only; tier-2+ Salvagers (Yard Sale tow bonus 80,
Write-Off, Chop Shop...) widen that later. Finders Keepers has no skill requirement:
any pilot can fly it (operator; KB `required_skills` is empty).
Towing trips level looter's piloting quickly (operator, 2026-11-27): piloting 10
unlocks tier-2 hulls and 20 unlocks tier 3, so the hull steps up to a tier-2 and then
tier-3 Salvager as it levels, and the tier filter widens to more valuable wrecks on
its own (it reads the current hull tier every trip). The hull swap itself is an
operator step.

### 1. Sightings (hunters)

In `huntLootCarcass` (`pkg/worker/hunt.go`), after parsing `GetWrecksResponse`,
record **every** wreck in `resp.Wrecks` into a new KB table `wreck_sightings`
(new migration in `pkg/knowledge/sqlite_migrations.go`), keyed by wreck `id`,
upserted each time it is seen:

- `wreck_id`, `type` (`creature` or ship), `ship_class`, `poi_id`, `system_id`,
  `victim_name`, `killer_name`
- `modules` (JSON of `[]LootedModule`), `cargo` (JSON of `[]CargoItem`),
  `salvage_value`, `insurance_policy_id`, `towed_by_player_id`, `expire_tick`
- `seen_tick`, `seen_by` (agent id), and a `status`: `open`, `taken` (towed or
  emptied by us), `gone` (not there on a later read).

The hunter's own carcass is recorded **after** its loot attempt, so its row shows
what the hunter left behind (parts left because the hold was full), not what was
there. Fields come straight from `serverapi.Wreck`; nothing new on the wire.

### 2. looter role `tow` (new worker role)

One loop, one wreck per trip:

1. **Pick.** From `wreck_sightings` with `status = open`, `towed_by_player_id`
   empty and `expire_tick` comfortably ahead (margin = the trip's estimated jumps
   in ticks plus a buffer), choose ship wrecks by value per jump from looter's
   position. Carcasses are not targets of their own; they are picked up in step 3.
   Skip anything reachable only through a stronghold looter may not enter, or an
   avoided system (same gates the other workers use).
2. **Go and tow.** Fly to the POI, `get_wrecks`, confirm the wreck is there and
   untowed, `tow_wreck`. If it is gone or towed by someone else, mark it `gone`
   and continue with step 3 at this POI.
3. **Sweep the POI before leaving** (operator). From the same `get_wrecks` read:
   `loot_wreck` every creature carcass with cargo, while hold space lasts; upsert
   every other ship wreck as `open` sightings for a later trip. Never touch a
   carcass whose `killer_name` is one of our hunters and whose `seen_tick` is
   within the last few minutes (the hunter may still be looting it).
4. **Deliver.** Fly the tow to a salvage yard and `scrap_wreck` (default) or
   `sell_wreck` (`mode: sell`, used for the unlock missions). Mark it `taken`.
5. **Unload.** Creature parts and scrap output that land in looter's hold or
   station storage at CJ are `faction_deposit`ed when looter is docked at CJ.

### 3. Where to scrap

Salvage yards are sparse: **each empire has only one station with a salvage yard**
(operator, 2026-11-27). KB `base_services` (2026-11-27) lists: Solarian Alpha Centauri
Colonial Station, Nebula Cargo Lanes Freight Depot, Voidborn Node Alpha Processing
Station, Crimson The Anvil Arsenal, Outer Rim Frontier Station and Starfall Salvage
Station (two rows; one may be stale), no Confederacy yard seen; the 9 pirate
strongholds (looter is pirate-unlocked); and ~21 player stations including CJ.
Candidate yards are that list, refreshed from the KB, never hard-coded.

Scrap output goes into storage **at the yard's station** (measured 2026-11-27),
and the parts are wanted at CJ (Fabrication Yard, commissions). CJ has a salvage
yard (`base_services`), and so does Frontier Station, the hunters' home. Default:
**CJ** when it is within a few jumps more than the nearest yard; otherwise the
nearest yard, and the parts wait there for a later haul (out of scope). The exact
margin is the builder's call, a yaml setting.

### 4. Fleet config

looter joins the hunt fleet yaml as
`role: tow` with optional `tow_mode: scrap|sell` (default scrap) and
`tow_home_station` (default CJ). It is added only after the unlock steps above.

## Left to the builder

- The value-per-jump formula and the expire-tick margin.
- Whether to refresh a stale sighting (old `seen_tick`) before flying to it or just
  go and check; how long until an unvisited `open` sighting is dropped.
- Whether a tow rig can pull more than one wreck: try a second `tow_wreck` once
  in play_as and record the answer; design assumes one.
- Speed/fuel effect of towing on route planning: measure on the first tow. Towing
  slows the ship; the **Advanced Tow Rig has half the Basic rig's speed penalty**
  (25% vs 50% speed reduction; operator, 2026-11-27), which is the main difference between them.
- Flee and hazard behaviour: the standard non-hunt `battle stance flee` gate.

## Phase 2: insurance recovery missions

Insured wrecks of empire ship models have per-empire Galactic Insurance "Wreck
Recovery" missions (operator, 2026-11-27), offered at the empire capitals (Crimson War
Citadel, Central Nexus, Confederacy Central Command, Grand Exchange, Frontier
Station) and delivering to the offering capital. Each mission's objective names the
wreck id ("Tow wreck <id> to <station>"), so a sighting matches its mission exactly
through KB `mission_objectives`. Payouts run from ~1k (Floor Price) to 1.35M (Opus
Magna), but the large ones are high-tier hulls a tier-1 Salvager cannot tow. Phase 2:
when a towable sighting has an `insurance_policy_id` and a known recovery mission,
accept it at the capital, tow there, and compare reward against scrap value. Worth
building once looter flies a tier-3/4 Salvager (Liquidator, Archive).

## Rollout

1. Ship the hunter sightings change first; let the table fill for a day.
2. looter: finish pirate unlock → tow rig fitted → First Haul and A Lucrative
   Sideline by hand (worker in `mode: sell` can do the tows) → swap the Basic rig
   for an **Advanced Tow Rig** (25% speed reduction instead of 50%; ~1,500 cr at Sol
   Central, Nexus Prime, Nova Terra, Krynn and others) → switch to scrap. The Basic
   rig is kept only because A Lucrative Sideline lists `basic_tow_rig` as a
   required module. The faster tow leg is the point: looter gets back out sooner, so more trips a day (operator).
