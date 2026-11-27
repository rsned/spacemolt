---
name: facility-labor-drain
description: own-station facilities bill flat labor to the treasury every 100 ticks (~86x/day); CJ+Beid ~177k cr/day; drained the 1M floor in <1 week (2026-11-27)
metadata:
  type: reference
---

Measured 2026-11-27 from `get_action_log --category faction --faction_id <CRFT id>` (`faction.maintenance_paid`, `data.labor_cost`, `data.facility_id`, `data.base_id`): 37 facilities (27 CJ = base c976fa7d..., 10 Beid = b7ecd9b1...) each charge a fixed labor fee on the 100-tick rent clock, not the 3,000-tick upkeep cycle. Total 2,043/cycle = ~176.5k/day (CJ ~137.6k, Beid ~38.9k). Daily cost = labor_per_cycle x 86.4. Defense (17 facilities) ~68k/day.

Empty treasury: only some facilities get paid per cycle, partial amounts, items still consumed with labor_cost 0; all resume after a deposit. Treasury refilled 1M from the_banker via explorer-6 on 11-27.

Counting log rows without grouping by facility_id misleads (operator caught it). Written into the KB guide ~/spacemolt/kb/guides/player-stations.md "Running costs" (kb commit 4b0afed41e).

Related: [[project_cloverfield_home_station]], [[reference_facility_rent_cycle]]
