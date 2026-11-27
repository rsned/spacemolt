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
- `cut_it_apart_yourself` (Stronghold Wreck Boss, all 9 pirate strongholds incl. voss_redoubt, dross_citadel): deliver 1 wreck to a stronghold salvage dock -> "switch your dock access over to scrapping". 750 cr, +2 pirate rep. Shortcut for a pirate-unlocked agent.
- Galactic Insurance "Wreck Recovery" (salvage_recovery) missions: tow a named wreck to a named station; payouts 1k to 1.35M.

Related: [[ship-wreck-modules-need-salvage-yard]], [[stronghold-routing-requires-pirate-unlock]]
