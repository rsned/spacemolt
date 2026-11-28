---
name: salvage-yard-unlock-chain
description: sell_wreck/scrap_wreck need a mission unlock (operator 2026-11-27); legit chain first_haul -> a_lucrative_sideline, pirate shortcut cut_it_apart_yourself
metadata:
  type: reference
---

Operator 2026-11-27: an agent must finish an unlock mission chain before a salvage yard will let it sell or scrap wrecks.

From KB mission_templates (data/spacemolt-knowledge.db):
- `first_haul` (Salvage Yard Supervisor; seen at grand_exchange, starfall_salvage, treasure_cache_trading_post, node_beta, unknown_edge_waystation): sell 1 wreck at a salvage yard; needs a **Basic Tow Rig** in a utility slot. 500 cr.
- `a_lucrative_sideline` (Retired Salvager; first_step_memorial, frontier_station, grand_exchange, node_beta, blood_forge...): sell 3 wrecks; required_modules basic_tow_rig. Teaches breaking wrecks down = scrap access. 1,000 cr.
- `cut_it_apart_yourself` (Stronghold Wreck Boss, all 9 pirate strongholds incl. voss_redoubt, dross_citadel): deliver 1 wreck to a stronghold salvage dock -> "switch your dock access over to scrapping". 750 cr, +2 pirate rep. Shortcut for a pirate-unlocked agent, BUT operator (11-27): only offered after the agent logs its first kill (KB requirements field is empty, so this gate is not in our data).
- Galactic Insurance "Wreck Recovery" (salvage_recovery) missions: tow a named wreck to a named station; payouts 1k to 1.35M.

Related: [[ship-wreck-modules-need-salvage-yard]], [[stronghold-routing-requires-pirate-unlock]]

Tow rigs (operator 11-27): advanced_tow_rig has 25% speed reduction while towing vs basic_tow_rig 50%; that is the main difference. Basic = craft (5 steel_plate, 3 flex_polymer, 1 circuit_board), not on markets; Advanced ~1,500 cr at many empire stations.

Tow tier limit (operator 11-27): a towing ship can pull only wrecks of tier <= its own hull tier. Salvager-class hulls come with basic_tow_rig fitted and have ships.tow_speed_bonus; Finders Keepers (T1, outerrim, tow bonus 25, speed 5, cargo 70) is the operator pick and needs no piloting skill.

Salvage yards (operator 11-27): ONE per empire (KB: Alpha Centauri Colonial=solarian, Cargo Lanes Freight Depot=nebula, Node Alpha Processing=voidborn, The Anvil Arsenal=crimson, Frontier Station + Starfall Salvage=outerrim, none seen for confederacy), plus 9 pirate strongholds and ~21 player stations incl. CJ. Grand Exchange has none. Insurance Wreck Recovery missions (per empire, insured empire hulls) deliver to the empire capital, not a yard.

Piloting gates hull tier (operator 11-27): piloting 10 -> T2 hulls, 20 -> T3. looter levels by towing; step it up to T2/T3 Salvagers for bigger wrecks.
