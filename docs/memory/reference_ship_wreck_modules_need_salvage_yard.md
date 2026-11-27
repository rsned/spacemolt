---
name: ship-wreck-modules-need-salvage-yard
description: fitted modules on a ship wreck cannot be looted in space; the wreck must be towed to a station with a salvage yard (operator 2026-11-27)
metadata:
  type: reference
---

Operator correction 2026-11-27 (pirate-7's Gauntlet wreck at birchwood_vapor_fields, modules Flak Cannon II + Armor Plate II): `loot_wreck` takes a ship wreck's cargo only. Its modules are "not lootable, the wreck needs to be towed to a salvage_yard". The comment on `Client.LootWreck` in `pkg/game/client_commands.go` ("loots the whole wreck, all cargo and all modules") is wrong for this case; I repeated it and was corrected.

Recovery flow (operator, same day): `tow_wreck` to a salvage-yard station, then `scrap_wreck`, which returns the fitted modules plus some percentage of the hull's original build components. So scrapping does NOT destroy the modules (I had guessed it did). The alternative at the yard is `sell_wreck`, which sells the whole wreck for its `salvage_value` in credits.

`get_wrecks` rows carry `modules[]`, `salvage_value`, and `expire_tick` (0 on that wreck a day after the loss). Salvage-yard stations are in KB `base_services` (service_name like '%salvage%', 40 known). Nearest to Birchwood: Starfall Salvage Station (7 jumps), Frontier Station (8), Conjunction Junction (11); Dross Citadel (7) is a pirate station.

Related: [[cloudwhale-too-tough-to-hunt]], [[index_combat_wildlife]]

**Measured yield (operator scrapped the Gauntlet wreck 2026-11-27):** `scrap_wreck` deposited 136 items to storage at that station: both modules, plus armor_plate 9, engine_core 3, fury_alloy 3, hull_plating 8, railgun_capacitor 1, titanium_alloy 30, tungsten_rod 47, weapon_core 9, weapon_housing 24. Roughly 11k at market bids, ~224k at asks (week medians, rough), against 33,849 from `sell_wreck`. Scrap when the parts feed our own builds; sell when only cash is wanted.

**Scrap feeds a commission (operator 11-27):** the yield was ~90% of each line of the Gauntlet's `ship_build_materials` (whole-unit lines in full); short only armor_plate 1, fury_alloy 1, titanium_alloy 5, tungsten_rod 3, weapon_core 1, weapon_housing 1 (~21k at asks) versus 180,808 to buy the hull. So: tow a lost hull's wreck to a yard, scrap it, and supply the parts to `commission_ship`. See [[commission-supply-materials]].
