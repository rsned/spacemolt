---
name: project_haul_money_leak_20261204
description: "12-04 haul diagnosis: banker hit its 1M/day cap every day from 11-30 because haulers chased phantom contraband lanes and lost goods; scanner contraband-source rule + liquidation fill check shipped; D (loss accounting) and leftovers policy open"
metadata:
  node_type: memory
  type: project
  originSessionId: 01717b0d-a100-4320-9393-83b1a4fc69ea
  modified: 2026-12-04T20:06:05.525Z
---

**Symptom (2026-12-04):** realized haul trips fell from ~35/day to 5-10/day on 11-29; 12 of 32 haulers idled
broke all day and 13 sat quarantined, while the scanner made 30-45k opps/day. The banker paid its full 1M
daily cap every day from 11-30 on (credit-requests-history.jsonl), mostly to re-fund the same haulers.

**Causes found:**
- The scanner paired ANY ask with any bid. Operator rule: contraband is bought only at the 9 pirate strongholds,
  `treasure_cache_trading_post`, or from CRFT faction storage. Empire-station contraband asks are craftsman-1's own
  listings (placed to catch station-manager demand), which station managers clear first. Since 11-29: ghost_rounds
  63 claims / 1 sale, nerve_burn 130 / 1. nebula_stellar_vintage was a server price bug (fixed in v0.750.2).
- `liquidateCargo` counted an ACCEPTED sell as a fill. trader-8: 301 "liquidations", 1 real fill (a nerve_burn bought
  at 20,065 and sold for **2 cr**). hauler-0: 841. Each one repeated the pass every ~30s for hours.
- `haul_results` records only successful sales, so every recorded trip looks profitable. Losses are invisible.
- `haulPostCostOrder` lists cargo at cost when demand is thin (47 listings in one day). This is the operator's
  "money tied up forever" problem.
- The worker status file was wrong for every quarantined hauler checked: all 21 were really DOCKED (GSA-towed).
  Verify live with play_as `get_status` before rescuing.

**Shipped 12-04, committed 12-07:** `ScanOptions.ContrabandItems/ContrabandSources/ExcludeItems`;
the scanner reads `--kb-path` (items category=contraband, bases empire=pirates by poi_id, + treasure cache) and
fails loudly if the KB is unreadable; `--exclude-items`. `soldFill` checks `quantity_sold` after `ClearRawJSON("sell")`.
Scanner restarted 11:42, haul fleet 12:03. Backups: `bin/*.prev-1204`.
`haulDumpLeftovers` now re-reads cargo after the gifts (send_gift does not update the cached hold; trader-4
re-dumped gifted cargo every pass, 45 insufficient_cargo failures). Committed 12-07 but NOT DEPLOYED: the live
bin/worker predates it; build from a clean worktree (hunt session's hunt*.go edits are uncommitted in main).

**Open:** D = carry the cost basis with the cargo so losses get recorded; a `capture_orders` command (nothing
captures an agent's open orders); a leftovers policy in place of list-at-cost; trader-4 loops on "no customs-free route" while holding
contraband (claim never released). Krynn backdoor = Hadar wormhole The Frying Pan -> GSC-0036 (exit beside
The Furnace, radiation 4); usable only once charted by the agent or ITS OWN faction's intel. trader-4 is YSMT;
operator is having smt_boss build a YSMT Intel Terminal at CJ (12-05).

Related: [[reference_book_depth_is_the_real_haul_ceiling]] · [[reference_stale_rescue_records_outlive_the_strand]] · [[project_banker_fleet]]
