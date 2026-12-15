# Archimedes miner refit — design (short)

2026-12-15, operator request.

## Intent
Move the miningbots out of Cobbles and Theorias into Archimedes mining ships, fitted with the modulated mining lasers we build at Beid plus cargo expanders. More ore per cycle and per trip. This runs as a side task beside normal mining.

## Facts
- Archimedes is a tier-1 Solarian miner: 4 utility slots, 1 weapon slot, 1 defense slot, CPU 18, power 34, cargo 80. It has +20% ore yield and 50% ore cargo efficiency built in.
- Listings at Grand Exchange Station (Haven), 2026-12-15 (operator's live browse): 18 Archimedes at 20,000 each, one per seller (a player's sold-off mining fleet; the KB capture showed 6 modules fitted on each). Sol Central had none. That makes 360k for all 18.
- Design approved by the operator, 2026-12-15.
- Target fit: 2 modulated_mining_laser (CPU 7, power 12, mining 18 each), 1 cargo_expander_iii (CPU 3, power 3, +100), 1 cargo_expander_i (CPU 1, power 1, +20). Total CPU 18/18, power 28/34, mining power 36, cargo 200 (about 400 ore). Two CE IIIs would need CPU 20, so they don't fit. Every default or listed module comes off first, the pulse laser included.
- The modulated laser has variable power (precision_factor 0.5), so thin deposits are fine (operator).
- Stock: 121 modulated lasers in CRFT faction storage at Beid. CE III: 100 at CJ (faction), 19 at Beid (faction). CE I: to check, it is cheap.

## Approaches
- **A — each bot buys and flies its own ship (chosen by operator).** New worker verbs. Each bot runs its own steps through fleet-do: travel, buy, switch, refit.
- B — one buyer, then hull hand-offs. Rejected: hull gifts and garages only work at our own stations, so it means a play_as session per bot.

## Design
1. **`buy_listed_ship CLASS MAX_PRICE`** (new, pkg/worker). Docked only. Calls browse_ships at the docked station and picks the cheapest listing of CLASS at or below MAX_PRICE. It does not buy if the agent already owns a stored hull of that class at this station, which keeps it safe to retry. Then buy_listed_ship. Logs the listing id and price.
2. **`refit_mining`** (new, pkg/worker). Docked only, flying the target hull. Uninstalls every installed module, then installs 2 modulated_mining_laser, 1 cargo_expander_iii and 1 cargo_expander_i from the agent's station storage or cargo. Strip-then-install reuses the fit_drones helpers (`installedModule`, uninstall by instance id). Removed modules go to station storage. Fails clearly if a part is missing. When the fit is already complete it does nothing.
3. **Existing verbs:** `switch_hull archimedes` boards the bought hull, because it checks the agent's own stored hulls first. `deliver` stages the parts.
4. **Per-bot run** (a scratchpad script, through fleet-do):
   1. Banker override credit request: 25,000.
   2. An officer delivers 2 modulated lasers + 1 CE III + 1 CE I into the bot's storage at Grand Exchange.
   3. The bot runs `autopilot` to Haven, `dock`, `buy_listed_ship archimedes 25000`, `switch_hull archimedes`, `refit_mining`.
   4. The bot's overmind pin sends it home.
5. **Pilot:** 2 pipeline miners. Measure ore per hour for 24h against their Cobble baseline (assets action log and storage deltas). Then roll out to as many bots as there are listings.

## Left to the builder
- Response field names for browse_ships listings, buy_listed_ship, and list_ships hull class: read the live replies (pkg/game/serverapi) before coding.
- Which 2 pilot bots: two pipeline miners on full-size belts near Haven.

## Non-goals
- Selling the old Cobbles and Theorias (they stay stored where they are).
- Buying new Archimedes from a shipyard.
