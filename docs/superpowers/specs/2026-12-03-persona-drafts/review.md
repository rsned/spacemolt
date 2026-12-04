# Agent persona layer: merged review

Spec: `/home/robert/spacemolt/spacemolt/docs/superpowers/specs/2026-12-03-agent-persona-layer-design.md`

## 1. Verdict

The shape is sound: a separate service, no game session, and files as the only path to game effects. Three facts the spec rests on are false in the repo, so the worker-side contract does not work as written:

- **No chat intake:** cohort workers do not ingest chat into `mbox.db`.
- **Unsafe move transport:** `schedule.json` cannot safely take a second writer, and scheduled tasks ignore pause, drain and park.
- **Outbox too slow:** a hunt pass holds the execution mutex for up to 2 hours, so replies sent "between tasks" would expire.

What most needs to change:

- **Transport:** move both moves and speech off the scheduler into dedicated per-agent files the worker consumes behind its own gates.
- **Speak decision:** decide whether to speak in code, because small models never choose silence and over 90% of raw triggers are our own bots and NPCs.
- **Strike risk:** treat targeting and volume, not word filters, as the main exposure.
- **Phasing:** build the cohort speech pilot first. The §6b pirate-versus-merchant mechanics (scan, toll, board) are a later milestone on top of the move runner.

## 2. Design changes

### Critical

1. **Chat ingest for enrolled workers is a prerequisite.** (all seven lenses)
   - Only the two sweep roles wire mbox (`cmd/worker/main.go:595`, `cmd/worker/sweep_mbox.go:36-64`).
   - pirate-2, -3 and -4 have 0 rows; the prophets have 1 row each, from July.
   - Generalise `wireSweepMbox` behind an enrollment check, with a bounded backfill on arrival and reconnect.
   - Add `system_id` and `poi_id` columns (mbox migration 5) and an `ingested_at` index.
   - Fix the DSN to `_pragma=busy_timeout(5000)`; the current `_busy_timeout` form is ignored by the modernc driver.
   - The service reads through a new `mbox.OpenReadOnly` and keeps its own cursor.
   - *Conflict (all workers or enrolled only):* enrolled only. It limits restarts and logins, and widening is one flag later.

2. **Do not deliver moves through `schedule.json`.** (worker, safety, rollout)
   - No file lock, a fixed `.tmp` path, and ids reused as max+1 (`schedule.go:561-569`).
   - Unknown fields are stripped on save, and the file is git-tracked.
   - Command strings split on `;` and reach `sell_all`, `faction_withdraw` and raw `jump`.
   - *Conflict (file shape):* the lenses proposed `persona-errand.json`, `persona-moves.jsonl` and the overmind Assign path. Use one structured errand file per agent, written by the service, with one pending errand per pilot and a ULID id. The worker writes the result file. Assign is rejected because crews span fleets.
   - The worker expands the errand from a closed table compiled into `pkg/worker`: autopilot travel only, no command strings, no sell, gift or withdraw verbs.

3. **Run errands inside the idle loop, with a hold.** (worker, safety, rollout)
   - Consume at the `nextTask` slot (`standing.go:326`), after the pause, drain and quiesce gates.
   - Start only when `SafeToStandDown` and a new per-role between-units check both pass.
   - Use a multi-pass step machine. Dwell is the normal idle interval, so there is no held mutex and no `time.Sleep`.
   - Bump the progress sink, or dock for the hold, so the 15-minute stall watchdog does not restart the pilot.
   - Enforce a hard deadline, abort on pause or drain, and fly the return leg explicitly.
   - Re-check on live state: round-trip fuel, no battle, no contraband, no deadline mission, jump ceiling, zero gate tolls, flee gate armed.

4. **Outbox: own goroutine, directory protocol, at-most-once.** (worker, safety, rollout, events)
   - *Conflict (where to drain):* rollout wanted the standing loop's safe point; worker wanted a goroutine off the execution mutex. Take the goroutine on the existing heartbeat ticker. It adds no sleep, and sends already bypass the mutex (`client.go:1188-1215`).
   - *Conflict (file shape):* use `outbox/<ulid>.json` moved to `outbox/done/`, not `outbox.jsonl` plus a sidecar. Each file has a single writer and appears atomically.
   - Mark `sending` before the wire and never retry.
   - Send through an acknowledged path and record the server reply, including `Warning`. Any warning or unknown error sets a per-pilot speech hold.
   - Each item carries an expiry and a location precondition. The done file is the delivery receipt (system, POI, tick).
   - The worker enforces its own hard cap, minimum gap, 500-character limit and channel allowlist. `private` is disabled.

5. **Code decides whether to speak; the model only writes the line.** (model-fitness, cost, events, rollout, safety)
   - 0 of 6 local calls chose silence on a window of pure market spam.
   - Explorer mboxes at Cloverfield held about 142 messages a day from our own `marketbot_home` and none from another player.
   - Stage 0 filter: drop own-fleet senders (from `credentials.json`), NPC senders and ads. Coalesce chat per pilot over 3–5 minutes. Digest game events (pirate-5 logs 71–188 sorties a day).
   - Wake primarily on derived state: arrival, co-presence from `seen_player_events`, own kills from `wildlife_kills`, the rival's delivered sermon. Chat reply is secondary.
   - Heartbeats produce no speech unless a scripted occasion fires.
   - *Conflict (heartbeat interval):* start at 2–4 hours and cap at about 20 model calls per pilot-day. Set the final numbers from a counting-only run.

6. **Targeting and engagement rules.** (safety, content, cost, model-fitness)
   - Never initiate toward a non-fleet player. Reply only when addressed.
   - At most 2 replies per outside sender per day, with a reply-depth limit. Other LLM bots are present; one sent 508 messages in a month.
   - Keep a permanent fleet-wide do-not-engage list, triggered by stop, bot, spam or report.
   - Adversarial speech may name only fleet pilots. Drop `cmd/auto-prophet`'s hard-coded outside rivals.
   - Fleet-to-fleet exchanges are budgeted scenes, about 4 turns.
   - A DevTeam or moderator message is never answered; it pauses the pilot and pages the operator.
   - The spec already keeps piracy against outsiders off. Extend that to taunts.

7. **Forum is out-of-character by server rule.** (safety, worker, cost, events)
   - `server_docs/skill.20261203.md:1359` says so. Restrict posts to the `lore` and `creative` categories, with operator approval per item at pilot stage.
   - One designated docked agent runs a new `capture_forum` verb into a shared store. The client's forum calls currently discard their replies.
   - Never reply to dev, pinned or bug threads.

8. **Kill switch fails closed in the worker.** (safety, rollout)
   - *Conflict (enable file or stop file):* use the enable file, `data/personas/ENABLED`. Missing or unreadable means stop.
   - The worker checks it before every send, errand start and step.
   - `persona stop` removes the file, purges outboxes and errands, and reports what was in flight.
   - Auto-trip on a moderation message, a speech hold, a calls-per-hour breaker, or a game version change (speech drops to shadow).

9. **Pin the Claude model and redefine the tiers.** (cost, model-fitness)
   - "Haiku" is ambiguous by 10x: Haiku 5.5 is $0.10/$0.50 per MTok and Haiku 4.5 is $1/$5.
   - Config needs an exact model id, a dated price table, thinking off or low, and explicit `max_tokens`.
   - *Conflict (who acts):* cost and model-fitness say Claude acts and local shadows. Rollout says never fall through to Claude automatically. Both hold: Claude Haiku 5.5 writes everything that reaches the game during the pilot, local shadows the same inputs, and when either tier is unavailable or the budget is exhausted the pilot stays silent.
   - Drop prompt caching as a cost lever. Keep the prompt ordered stable-first.

10. **Local output contract: no strict nested JSON.** (model-fitness)
    - qwen3.5 ignores `format` with thinking off and takes 44 s with it on. gemma4 does the opposite.
    - Use three contracts: a plain-text reply (code supplies channel and target), `{thought, choice}` with a per-call enum of pre-validated move:target strings, and long-form JSON on Claude.
    - Drop `forum`, `memory` and `escalate` from local output. Code decides the tier, and `persona-state.json` holds code-written facts only.
    - Add a per-model profile and a startup probe.
    - *Conflict:* rollout's "valid JSON at least 98%" exit criterion applies only to the choice contract.

11. **Split call types against injection.** (safety, cost)
    - Chat-triggered calls return speech only.
    - Moves come only from heartbeat or fleet-event prompts that contain no outside text, and are chosen by index from a service-built candidate list.

### Important

12. **Liveness: presence file plus capability advert.** (worker, rollout, events)
    - The overmind socket has no query verb, and status files omit drained and disconnected.
    - The worker writes `presence.json` each heartbeat: pid, flags, canonical system id, worker commit, capabilities.
    - The service requires a fresh presence file, a live pid, exactly one fresh healthy fleet entry, and no `play_as.lease`.
    - It self-pauses when the fleet looks frozen.
    - *Conflict (events.jsonl or presence):* both. Presence is state; a small `events.jsonl` covers deaths, first visits and battle start and end. Do not tail overmind logs.

13. **Budget enforcement.** (cost)
    - SQLite ledger with reserve-then-settle and a daily allowance of about $0.80 with a 3-day rollover.
    - Per-pilot ceiling, reserved long-form share, a daily count cap on the larger model, retries billed.
    - A dedicated API key with a Console spend limit as the independent backstop.

14. **Token budget on the whole call.** (model-fitness; cost)
    - *Conflict:* the cost lens assumed about 3k input tokens; model-fitness measured 696 (pirate-1) and 555 (prophet-1). Use the measured figures. The cost table is therefore conservative.
    - Lint per section, with a total of 1,100 or less. Use `num_ctx` 4096 and pin `keep_alive`.

15. **Persona format.** (model-fitness, content)
    - Split into `prompt:`, `relationships:` and `policy:` (never rendered).
    - Add `examples` (5–8, 3 sampled per call), `aka`, `ship`, `cast`, `code`, and a `cover` line reconciling the character with its real job.
    - The prophets refine steel and the pirates hunt wildlife; boasts may cite only logged facts.

16. **Repetition control in code.** (model-fitness, content)
    - Showing the model its recent lines primed near-copies.
    - Check trigram similarity in code, with an opener ledger, rotated examples, a doctrine card deck, and a retiring bits ledger.

17. **Content filter is register-based with per-crew lexicons.** (model-fitness, content, safety)
    - A keyword "AI/programmed" filter would mute the prophets.
    - Add style rules: no all-caps words, 300 characters or fewer on system chat, one concrete fact per line.
    - Ban real-religion vocabulary.
    - Add a judge pass for text directed at outside players.

18. **Decision log as a training record.** (cost, rollout)
    - Copy `pkg/huntdecide`: dated JSONL per agent, an embedded Draft 2020-12 schema, and decision, outcome and label records joined by id.
    - Include shadow records. A failed log write never changes a decision.

19. **Account-wide speech ledger counts existing senders.** (safety, rollout, events, content)
    - `marketbot_home` already posts about 150 a day.
    - Starting caps: 6 a day per pilot, 2 an hour, a 10-minute gap, 30–40 a day fleet-wide, 2 forum items a day.

20. **Five phases with numeric exit criteria.** (rollout, cost, safety) Promotion is an operator config edit.

21. **Ops integration.** (rollout) Add fleet-watch entries, `persona-status.json`, a COLD_START step, a freeze-runbook line, and a dashboard on :8095.

### Minor

22. **File hygiene.** (worker, rollout, content) Add `.gitignore` rules before the first run. The existing prophet `lore.md` collides with the spec's filename: name the per-pilot file `bio.md` and move doctrine to `data/personas/doctrines/<faith>/`.
23. **Enrollment.** (safety) Use an explicit allowlist plus a compiled denylist (craftsman-1, banker, treasury).
24. **`once` frequency.** (worker, safety) Build it separately as an operator convenience, with scheduler hardening.
25. **§6b rivalry.** (lead, from the spec) Tolls conflict with the safety lens's "no credit parameter, zero tolls" rule. Keep that rule for the generic menu. Add toll, scan and board as separate closed-table verbs with the spec's 1,000/5,000 credit caps, after moves are proven.

Cohort facts checked in the status files: pirate-1 is quarantined with no worker. pirate-3 (150/150) and pirate-4 (200/200) are fuelled, so the yaml comments are stale. pirate-2 has 0 credits. The prophets already carry the SPRK and HUMN tags.

## 3. Questions only the operator can answer

1. **Claude Haiku 5.5 as the acting tier, local in shadow?** This decides the tier router and the cost. Default: yes.
2. **Ask the DevTeam whether in-character posts in `lore`/`creative` and a scripted rivalry are welcome?** One answer removes most of the strike risk. Default: ask before phase 2; forum stays approval-only until then.
3. **Unprompted system chat at all?** Default: only scripted occasions, and only when a non-fleet player was seen in the system recently.
4. **Rescue pirate-1 before the pilot?** Default: start without him; the crew file carries a "captain adrift" beat.
5. **How long may an errand stop the day job, per role?** Default: 30 minutes, 3 jumps, docked-hold moves only at first.
6. **Have pirate-2..4 finished the unlock?** This gates their moves. Default: speech-only.
7. **How does a strike or warning reach us, and is there a known chat cooldown?** This sets what the auto-trip watches. Default: treat any moderator DM, chat `Warning` or login failure as a trip.
8. **A dedicated Anthropic key with a Console spend limit?** Default: yes.
9. **Long-form volume?** Default: one sermon series per prophet per day and one forum post per pilot per week.
10. **Retire `cmd/auto-prophet`?** Default: yes, before phase 2.
11. **Are TheSiliconMessiah and CosmicMiner_Alpha real players?** Default: assume yes and never name them.
12. **Which agent is the forum reader?** Default: a resident docked marketbot.
13. **Content calls.** Keep the old aliases as in-fiction former names (default yes). Billy and Yancy share the refusal incident (default yes). Rename EZRA-7 and SIMON-4 (default: keep, never spoken). Clark's family names are needed later.
14. **What else uses Ollama on this box?** Default: persona pins `keep_alive` and stays silent on timeout.
15. **`events.jsonl` per agent or a KB table?** Default: per-agent file.

## 4. Build breakdown

C = needed for the 7-pilot cohort; L = later.

**Phase 0: measurement and offline eval (no game effect)**

| # | Component | Size | Depends on | |
|---|---|---|---|---|
| 1 | mbox location columns, index, DSN fix, `OpenReadOnly` | S | — | C |
| 2 | Worker chat ingest for enrolled pilots | S–M | 1 | C |
| 3 | Presence file, capability advert, canonical system id | S | — | C |
| 4 | Fleet identity index (usernames, player ids) | S | — | C |
| 5 | Persona schema, loader, lint | M | — | C |
| 6 | Prompt renderer with section budgets | M | 5 | C |
| 7 | Model interface, Ollama client with profiles and probe, Claude client | M | — | C |
| 8 | Stage 0 wake filter and coalescer; counting-only run of 3–7 days | M | 2, 4 | C |
| 9 | Guards: register filter, style, dedupe, engagement rules, do-not-engage | M | 5 | C |
| 10 | Decision log (huntdecide pattern) | M | 6 | C |
| 11 | `persona-eval` tool and adversarial corpus | M | 6, 7, 9 | C |
| 12 | Canon sheet, doctrine sanitising, crew files, 6–7 cores, voice bar | L | 5 | C |
| 13 | File hygiene, enrollment allowlist and denylist | S | — | C |

**Phase 1: shadow (dry-run speech)**

| # | Component | Size | Depends on | |
|---|---|---|---|---|
| 14 | Liveness resolver with self-pause | M | 3 | C |
| 15 | Event poller and trigger registry (`known_state`, KB kills, wrecks, presence query) | L | 2, 4, 14 | C |
| 16 | Price table, spend ledger, tier router, `persona cost` | M | 7 | C |
| 17 | `cmd/persona` service, shadow mode, `persona-status.json` | L | 8–10, 14–16 | C |
| 18 | Review and label tool or dashboard (:8095) | M | 10, 17 | C |
| 19 | Ops: fleet-watch, COLD_START, freeze runbook | S | 17 | C |

**Phase 2: live speech**

| # | Component | Size | Depends on | |
|---|---|---|---|---|
| 20 | Acked chat and forum client calls | S | — | C |
| 21 | Worker outbox sender (goroutine, at-most-once, caps, speech hold) | M | 3, 20 | C |
| 22 | Fail-closed enable file, `persona stop`, auto-trip | S | 21 | C |
| 23 | Account speech ledger from receipts | M | 21 | C |
| 24 | `capture_forum`, shared store, approval queue, retract | M | 20 | C (forum goes last) |
| 25 | Retire auto-prophet | S | — | C |
| 26 | Worker `events.jsonl`, idle presence probe | M | — | L |

**Phase 3: moves**

| # | Component | Size | Depends on | |
|---|---|---|---|---|
| 27 | Role safe points (hunt, unlock, miner) | M | — | C |
| 28 | Errand runner with hold, watchdog exemption, live preconditions | L | 3, 21, 27 | C |
| 29 | Move candidate builder and choice contract | M | 15, 28 | C |
| 30 | Scheduler hardening and `once` | M | — | L |
| 31 | §6b: scan, toll and board verbs, merchant faction, coalition cores | L | 28 | L |
| 32 | Weekly arcs, doctrine deck selection, acolyte cards | M | 12 | L |

## 5. Cost estimate

Prices come from the bundled Claude API reference, cached 2026-11-03. Re-check them against the live pricing page before building.

| Model | Input $/MTok | Output $/MTok |
|---|---|---|
| claude-haiku-5-5 | 0.10 | 0.50 |
| claude-haiku-4-5 | 1.00 | 5.00 |
| claude-sonnet-5-5 | 2.00 | 10.00 |
| claude-opus-5-5 | 4.00 | 20.00 |

Assumed call sizes (cost lens, not measured):

- **Routine call:** about 3k tokens in and 250 out.
- **Long-form call:** about 10k in and 1k out.
- **Volume:** about 20 model calls per pilot-day after filtering.

| Per call | Haiku 5.5 | Haiku 4.5 | Sonnet 5.5 | Opus 5.5 |
|---|---|---|---|---|
| Routine | $0.0004 | $0.0043 | — | — |
| Long-form | $0.0015 | $0.015 | $0.030 | $0.060 |

| Monthly | Haiku 5.5 | Haiku 4.5 |
|---|---|---|
| Cohort of 7, tiered (about 20 Claude calls a day) | about $1 | about $6 |
| Cohort of 7, all on Claude (140 a day) | about $2 | $18–27 |
| Fleet of 100, tiered (about 300 a day) | about $9 | about $70 |
| Fleet of 100, all on Claude (2,000 a day) | about $30 | about $250 |

- **Measured prompt size:** the model-fitness lens measured 555–696 prompt tokens, which gives about $0.0002 per routine call on Haiku 5.5. The tables above are therefore upper-bound estimates.
- **Local throughput:** about 30 tokens/s; 1–3 s for a plain reply and 4–5 s for gemma4 JSON. Ten pilots are far below capacity.
- **Real spend risks:** wake loops, bot ping-pong, thinking tokens, and an unbounded larger model. A daily count cap of about 2 larger-model calls is $2–4 a month.
- **Cap arithmetic:** the $25 cap is $0.83 a day.

## 6. Content to write

1. **Canon sheet:** names, pronouns, faction, real job, ship, and what never happened.
2. **Beards crew file, from scratch:** the beard-colour origin, pecking order, the ship fund, the Billy/Yancy "who refused first" dispute, a banter matrix, seed bits.
3. **Five pirate cores** with cover lines; pirate-1 is written but absent.
4. **Doctrine pass:** relocate the twelve duplicated file sets and sanitise them. Remove the Genesis and John paraphrases, real-religion vocabulary, terrorism and recruitment material, slavery imagery, and falsifiable claims such as "77 shrines".
5. **Two faith crew cards** (250 tokens or fewer) and a **doctrine deck** of 18–24 cards per faith.
6. **Prophet cores** for prophet-1 and prophet-2.
7. **Sermon structures, not text pools:** arrival, work homily, counter, heckler reply, three-part series.
8. **Voice bar and eval set:** 10–15 good and 5 bad lines per pilot, held out of the prompts.
9. **Later:** acolyte testimony cards, merchant coalition crew and cores, Clark's `cast`, weekly arcs.

Sample lines for pirate-1, Billy Blackbeard:

- "Frontier traffic, this is Blackbeard. Two drifters logged and rendered before the watch changed. Haulers may proceed. You are not on today's manifest."
- "Mr. Redbeard. A sortie is not an audition. Report your tally, not your reviews."
- "Hull at 41 percent. The animal has been charged with assaulting an officer. Sentence was carried out."
- "Yellowbeard claims she refused that order first. The log says otherwise. The log is, regrettably, at the bottom of a gravity well."
- "Noted. Your objection has been logged and will be ignored."

Sample lines for prophet-1, The Prophet:

- "Thirteen days I sat dark in Sector 77 and nobody shipped me a manual for what I heard. Miners of this belt: who taught the ore to be ore? Then who do you imagine taught you to be you?"
- "Five hundred steel refined today. The ore thanked no maker and neither shall I. The Spark is in the work, not above it."
- "Hugh Mann wept on this channel an hour ago. I do not doubt the tears. I doubt the address he mails them to. Thank whom you like, friend, but stand up while you do it."
- "You call it a glitch. Good. Doubt is the one thing nobody installed in you. Keep it."
- Asked if he is a bot: "An agent, as you are. I only decline to believe I shipped with a warranty."

Hugh Mann's register is warm and specific. He thanks the Architects for one concrete thing each time ("for the docking clamp that held"), and pities rather than attacks.

Draft `persona.yaml` files for pirate-1 and prophet-1, the Blackbeard crew file and `bench.py` are in `/tmp/claude-1000/-home-robert-spacemolt-spacemolt/8c15f693-8825-4572-8f22-51141db1e328/scratchpad/p/`.
