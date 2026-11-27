---
name: reference_mining_beam_power_floor
description: "Mining lock floor = 2.5 x total beam power (live 2026-11-27, fighter-5 Harmonic): 4 modulated lasers = 72 power needs a deposit >=180 units; stacking lasers raises the floor; yield 30/cycle at Beid Belt"
metadata:
  type: reference
---

Live test 2026-11-27, fighter-5 in a Harmonic with 4x modulated_mining_laser (18 power each):

- **Beid Belt (copper, 44k units):** 10 cycles, exactly 30 copper_ore each, ~20s/cycle (~90/min, ~5.4k/hr).
- **Cloverfield Belt (copper/iron 137, zinc 111):** 25/25 refused: "Deposits here are too sparse for your mining array... The richest deposit holds 136 units; your array needs at least 180 to get a lock. Beam power sums fitted lasers and loaded mining guns, and yours totals 72: unfit one to lower it, or relocate to a denser field."
- So the floor is **2.5 x total beam power** (72 -> 180). More lasers = higher floor. Mining "thin/depleted" deposits means FEWER lasers (1 MML = 18 -> 45), not stacking them. The MML's low power (18 vs ML IV 40) is what keeps its floor low.
- **Refit is NOT possible in space:** uninstall_mod undocked -> not_docked ("docked at a station, have a Ship Maintenance Bay fitted, or be at the same POI as an undocked faction-mate whose ship has one"). Swap laser counts at a dock.
- **2 lasers (36 power, floor 90) on Cloverfield Belt (~105-135 units):** locks, but only 2-6 ore/cycle (iron 3, zinc 2, copper 3-6) vs 30/cycle with 4 on a 44k belt. Not yet separated: how much of the drop is beam power vs the thin deposit (test 2 lasers at Beid to split them).
- `loop -f 25 mine` keeps going past refusals (operator's usual form).

Related: [[project_modulated_laser_chain]]
