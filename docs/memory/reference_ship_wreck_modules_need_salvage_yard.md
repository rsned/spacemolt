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
