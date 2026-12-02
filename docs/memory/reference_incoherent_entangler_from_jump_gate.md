---
name: reference-incoherent-entangler-from-jump-gate
description: incoherent_entangler comes from a player-built JUMP GATE (recipes from Sinter's chain end, the_method; craftsman-1 has them) - an entangler in the gate's upkeep storage goes incoherent; needed for First Step mission it_hums
metadata:
  type: reference
---

An `incoherent_entangler` is not bought or crafted. It comes from a **jump gate**: a player-built structure, NOT an ordinary system jump (operator, 2026-11-27, correcting my first reading). it_hums lore: "An entangler sits in a gate's storage, waiting for its upkeep cycle. Then one day it's wrong." So quantum_entanglers are gate upkeep and some turn incoherent.

Gate recipes come from **the_method** (Sinter, Starfall Salvage Station), the last mission of the Sinter chain (... taking_the_machine_apart -> bench_test -> the_method). craftsman-1 completed it 2026-11-22, so it holds the recipes. Parts: Lane Anchor (one each end), lots of Fold Lattice, Gate Regulators; upkeep shims are seam_glass. "Every empire's materials and a lot of the frontier's"; expensive to build and to run. The KB `recipes` table has NONE of these recipes yet (only seam_glass exists as an item).

Context: craftsman-1 accepted a First Step Memorial Station mission (Historian Mira & Dr. Nadia Korin, difficulty 6) to bring an Incoherent Entangler to Dr. Korin. On 2026-11-27 craftsman-1 held 2 quantum_entangler in personal storage at grand_exchange_station (data/assets.db agent_storage_items); faction storage held none.

Storage lookups: use data/assets.db (agent_storage_items, faction_storage_items, captured daily), NOT the KB's storage tables (stale since 2026-07).

**Gate input sources (operator 2026-11-27):** echo_cell and fold_knot drop from **repeaters** (hostile_types repeater_sliver 100/150, pane 400/600, spire 1600/2400, monolith 6400/9600 hull/shield). Repeaters are in the hostile_* tables, NOT wildlife_*. Sightings to 11-24: pane 54 POIs/47 systems, sliver 44, spire 32, monolith 1 (gloaming/the_threshold, 11-13). Which tier drops fold knots is not recorded. Repeaters reflect damage ([[reference_repeater_reflection_damage]]). Recipes: kb/data/recipes_unlisted.json (lane anchor, fold lattice, gate regulator, fold shim, lane anchor prototype). Stock 11-27: echo_cell 9 (craftsman-1, Grand Exchange), fold_knot 0.

**Repeaters guard seam_glass mining POIs (operator 2026-11-27).** seam_glass is mined (poi_resources), not crafted. KB 11-27: gloaming_shell 6000 (2 pane+spire), cast_shell (gloaming) 4000 (2 pane+spire), tinsel_shell 1500 (2 pane, 4 sliver, 2 spire), ash_ring (ash_halo) 900, halo_shell (long_ember) 600, old_clock_shell 440/1500, lace_shell (burnt_lace) 400 and terminus_zero (the_sanctum) 55 with no guards sighted. So one trip = kill the guards (echo cells, maybe fold knots) then mine the glass.

**fighter-5 is the seam-glass miner (operator 2026-11-27).** Its tank fit (Harmonic: Quantum Shield IV, Reactive Armor Hardener, Damage Control; 1150 shield/700 hull; Pathfinder Drive; 4 modulated lasers; 1640 hold) is so it can sit on a guarded seam-glass POI while an ESCORT kills the repeaters as they respawn. Gloaming, Tinsel, Ash Halo, Long Ember are off-lane (no lane path from Cloverfield in KB connections) -> pathfinder needed for miner AND escort; Old Clock is 28 lane jumps.

**⚠️ Repeater Monoliths are extremely dangerous and currently undefeatable (operator 2026-11-27); every kill spawns 2 more.** Only monoliths multiply; sliver/pane/spire kills just respawn normally (operator 2026-11-27). Never target a monolith. A player fought monoliths continuously for 8 hours, could NOT escape, killed 354, then died (operator 2026-11-27): a monolith fight is a trap with no exit, so the flee gate cannot be relied on there. Stay out of any POI with a monolith. The only monolith sighted is at gloaming/the_threshold, the same system as the two biggest seam-glass shells, so Gloaming carries monolith risk; prefer Tinsel/Ash Halo/Long Ember until that's understood.

**Update 2026-11-27 (operator): gates already exist, built by ANOTHER player (not CRFT).** The first gate was built by another player; a 2nd gate is under construction. The operator found incoherent entanglers in gate storage: the 1st in the unfinished 2nd gate's storage (on its inaccessible side), the 2nd and 3rd in the active gate's storage. The it_hums mission text was later changed to explain how to get them. So the way to get one is to fly through or interact with an existing gate and check its storage, not to build our own. The client has no gate commands yet (only a `jump_gate` POI type and `gate_crossings`/`gate_sites_founded` stats); gate locations are not in my notes, and KB system_gates is empty.

**Repeater drops (get_wrecks captures in data/stations/cloverfield/events.jsonl, 11-21..11-25; operator: loot drops are captured by get_wrecks and logged):** sliver = 1 mirror_facet + 5 seam_glass at tinsel (5 trade_crystal elsewhere); pane = 1 echo_cell + 2 mirror_facet; spire = 2 echo_cell + 4 mirror_facet, and 1 fold_knot in 1 of 4 spire kills (tinsel_shell 11-21). Tinsel guard set respawns as 2 sliver + 1 pane + 1 spire per round.

**Seam glass census (hint from player JoiFu, 2026-11-27): 10 systems, ~17,700 total.** Matches ours: Long Ember 600, Tinsel 1500, Burnt Lace 400, Ash Halo 900, Old Clock 1500 (max), Gloaming 4000+6000, The Sanctum 0. **3 we have NOT mapped: 400, 1500, 900.** JoiFu shares hints only, not locations. Best leads: the 9 repeater systems the frontier sweep refused on sight (no survey, so hidden nebula POIs never revealed), heaviest guards first: Brushfield, Clear Burn, Faint Reach.
**Frontier size (JoiFu hint 2026-11-27): 270 frontier systems.** We know 240 (data/sweep/frontier-run.json, built 11-18; KB systems position_source measured/estimate = 238). So ~30 frontier systems are undiscovered; some of the 3 missing seam-glass systems may be among them.

**Gate command (live 2026-11-27, craftsman-1 play_as):** `build_gate_site` payload is `{"name": "<label>", "far_system": "<system id>"}`; `system_id` is rejected (invalid_payload). play_as raw form: `build_gate_site --far_system=<id> --name="<label>"`. Our client has no typed wrapper yet. Operator started a site toward luminous_frame ("To Luminous Frame") 11-27; player stat fields gate_sites_founded / gate_crossings exist.
**First CRFT gate site founded 2026-11-28 03:28Z (craftsman-1):** "To Luminous Frame" in alhena, poi 2423d5ca868f0f415c0c16eefee87a5d, base 52a487de9bb26731a6ed24fceccd77f7, fee 2,500,000 cr, public_access false. Server hint: deposit construction materials into faction storage AT the site; each facility cycle builds a share of the current phase and pays LABOR from the faction treasury; `station` info shows phase + what it still needs; found the far end the same way (in luminous_frame, far_system=alhena); gate opens when both ends are built and both hold upkeep. craftsman-1 play_as gate work is recorded to data/stations/gates (operator switched --record-dir 2026-11-28 ~03:35Z; earlier gate events incl. the founding are in data/stations/cloverfield/events.jsonl).

**Gate rules learned 11-27 (player-reported unless noted):** one gate PAIR per faction at a time — a 2nd build_gate_site fails `build_failed: your faction is already building a gate (<name>)` during phases 2 and 3; sites have >= 3 phases. Our pair = "To Luminous Frame" (alhena end, founded 11-27; far end must be founded at luminous_frame). Open-gate upkeep per END per ~100-tick cycle: 5 fuel_cell, 0.5 circuit_board, 0.2 coolant_loop, 0.1 fold_shim, 1 quantum_entangler/200 cycles, 600 cr labor (~52k cr/day/end). Site = outpost, 12k hull, 0 shield, no weapons, visible in get_system (measured). Public KB guide: kb guides/jump-gates.md (hints only, never name our systems/agents).
**Gate phases (measured 11-27, station info at our alhena site):** 4 phases. Phase 1 "Base platform": 500 hull_plating, 300 reinforced_bulkhead, 300 structural_frame, 100 cycles, 37,000 cr labor/cycle from the FACTION TREASURY (3.7M/phase/end, ~3.2M/day). Unknown: whether labor bills with no materials deposited. Our stock 11-27 is scattered in agent storage (hull_plating ~3.3k, bulkhead ~830, frame ~900 + 210 frame in GE faction storage).
**Phase labor (player-reported 11-27):** p2 6k, p3 25k, p4 18k cr/cycle; if 100 cycles each, ~8.6M/end, ~17M/gate labor.
**Phase cycles (player-reported 11-27):** 100/150/150/200 → labor 3.7M+0.9M+3.75M+3.6M = ~11.95M per end, ~23.9M per gate, ~7 days per end at 86.4 cycles/day.

## Our site ATTACKED (2026-11-27 21:15:33 PT) — survived
"To Luminous Frame" (alhena end, base 52a487de…) was destroyed by **Stalwart, an NPC pirate** (operator 11-29: only NPC pirates attack the outpost)
(attacker_id 10bbdee6c6fd7f63f9ff66a63f9fc235) 1 h 48 min after founding (19:27:51).
No materials had gone in. CORRECTION (11-28): station info AFTER the attack still shows the site, phase 1, gate block intact — the site was NOT lost; base_destroyed ≠ site gone. Unknown: hull/storage/services state after it. Sites are visible to all in get_system,
12k hull / 0 shield / no weapons, Lawless: found ONLY with an escort on station for the
whole ~7-day build. Unknown: wreck/refund, whether the faction's one-pair slot is freed.
Client now handles the `base_destroyed` push (fields: attacker_id, attacker_name, base_id,
base_name, owner_id, system_id).

## Phase materials per end (LT1428's station info, 2026-11-28; LT1428's pair goes to mile_mark)
- P1 Base platform: 500 hull_plating, 300 reinforced_bulkhead, 300 structural_frame (100 cyc, 37k/cyc)
- P2 Infrastructure: 300 circuit_board, 60 control_node, 150 coolant_loop, 2 station_reactor (150 cyc, 6k)
- P3 Gate frame: 90 docking_ring, 20 fold_lattice, 220 reinforced_frame (150 cyc, 25k)
- P4 (name unknown): 20 fold_lattice, 10 gate_regulator, 1 lane_anchor, 60 quantum_control_core, 1 quantum_entangler (200 cyc, 18k)
Per gate: 900 seam glass, 240 echo cells, 20 mirror facets, 2 fold knots for the parts.
Public guide credits this only as "another builder's site" (hints-only: no player names).
get_base after attack: wrecked:true, hull 2280/12000, armor 8; repairs block: hull_required 6000
(half max), Faction Lockbox damaged → needs 60 steel_plate + 15 circuit_board in CRFT faction
storage AT the site; repair starts next station repair cycle. base_destroyed == wrecked, repairable.
Wrecked-hull regen MEASURED: 2280 @ 02:29:39 → 5520 @ 10:31:11 (11-28) = +3240 in 8h01m ≈ 404/h.
3240 = 27 × 120 (1% of max 12000) — hypothesis: +1% max hull per station cycle (27 cycles seen vs ~29 expected; unconfirmed).
Repair materials (60 steel_plate + 15 circuit_board) deposited by 10:28; Lockbox ready_to_start.
Next reading: 5640 (+120 exactly) with Lockbox "repairing", ticks_until_complete 61 — supports +1% max hull per 100-tick station cycle (~17.8 min/step at observed tick pace). Still open: does wrecked clear at 6000 and does regen continue to 12000.

**11-28 11:45:53 get_base:** hull 6000/12000 (repair target reached), repairing_count 0, waiting 0 — Lockbox repair DONE. Still `wrecked: true`; remediation: "Facility and hull repair requirements are satisfied. The station will return online on the next station repair cycle." Open: when wrecked clears, and whether hull keeps regenerating to 12000 after.
**11-28 11:47:18 station_repaired push** (base_id, base_name, system_id) — site BACK ONLINE, 85 s after the 6000 reading. Client + play_as now handle the push. Open: does hull regen continue to 12000?
**11-28 11:51:07 get_base:** hull 6120, no `wrecked`/`repairs` keys — repaired is a clean end state; regen continues +120/cycle toward 12000 (~49 cycles, ~14–15 h). Operator expects a re-attack: use it to re-measure the wreck hull floor, +120/cycle regen, repair start/finish timing, and the station_repaired gap.

**Battle cc56fd0b… (ticks 2529851–869, 19 ticks), exported by battle_bot1 (a NON-participant can read any battle log by id) to data/battles/cc56fd0b4b44f97c5346820dc9f0a5c1{,.raw}.json:** the attackers are the **Voss Redoubt stronghold's own fleet** — 11 NPC pirates (Commandant Voss 1110/450, Decimator + Fortress 480/200, Munitions-Train 300/50, Sentinel-Prime 250/90, Stalwart/Recon-Alpha/Titan-Class/Vanguard-Prime 200/140, Ironhold 120/100, Quartermaster-1 40/0; total ~3,580 hull + 1,650 shield), with Voss Redoubt Station (145k/30k) on their side but firing nothing. Every pirate targeted the outpost (chatter reason npc_close_firing). Outpost 11,760 → 798 in 18 ticks, ~610 hull/tick, mostly kinetic+explosive; outcome pirate victory (1 kill = outpost wrecked). Drone math: 65 combat drones max (13 CRFT bays) × 8 dmg ≈ 520/tick vs ~5,230 pirate EHP; pirates' ~610/tick would kill ~12 50-hull drones a tick if they switched targets — drone defense looks unlikely to hold here.

## Site REMOVED BY ADMIN 2026-11-29 19:27:51Z (found 12-02)
CRFT faction action log: `faction.station_removed_by_admin` — "The DevTeam removed We're going to gargle Nyx's balls. Its facilities and storage are gone. Reason: Inappropriate station name." The site had been renamed from "To Luminous Frame" between the 11-28 05:15Z wreck (Stalwart) and the 19:47Z repair; wrecked again 11-29 09:01Z by Commandant Voss; Lockbox repair paid 09:07Z. Lost: 2.5M fee, repair mats, 250 combat_drone + 14 repair_drone (deposited 18:48Z, 39 min before removal), 3 modules. **Lesson: a player-visible station name can get the whole base deleted, storage included.** Event only appears in the FACTION log (get_action_log with faction_id; action-log-scan --faction-id), not the personal one.
Toll lines: craftsman-1 paid 200 toll at two other gates (c4d82c6e…, 81f7eb7c…) and the same toll also booked as CRFT faction revenue — looks like a server double-booking, not gates we own.
