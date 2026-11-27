---
name: refit-ship
description: refit_ship is free, needs a dock, resets an old-spec hull to the current class stats and default modules, and moves ALL cargo and the old modules to that station's storage
metadata:
  type: reference
---

`refit_ship` (no parameters; play_as passes it straight through) tried on pirate-5 at Ramen's Rest, Last Light, 2026-11-27. Free (operator). Result: "5 module(s) and all cargo moved to station storage. Default loadout installed." Gauntlet went from 220 hull / 150 shield (old spec: 2 Autocannon II, Railgun I, Armor Plate II, Shield Booster II) to 285 / 85 with the default fit (2 Autocannon II, Flak Cannon II, Armor Plate II, Shield Booster II), CPU 16/22, power 23/50, `loadout_version` 1, utility slot empty (room for a Cargo Expander III: 3 CPU, 3 power, +100 cargo).

Gotchas: the hold is emptied too, so spare ammo and loot stay at that station; the new guns arrived loaded (650/650/800) and the hunt worker reprovisioned on its next sortie. Do it at a station the agent returns to. To run on a fleet hunter: wait for a sortie close, add to hunt-overrides removed + SIGHUP, pipe `get_ship / refit_ship / get_ship` into play_as, remove + SIGHUP (script: scratchpad refit5.sh pattern). pirate-10's fit is the operator's own choice; do not refit it.

Related: [[take-agent-out-for-play-as]], [[war-wagon-hauler-fit]]
