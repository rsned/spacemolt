# Agent persona layer — design

Date: 2026-12-03 (revised 2026-12-04 after builder check + 7-lens review).
Status: for operator approval.

## Intent

Our pilots should feel like characters living in the game, not bots. Each
named pilot gets a compact persona that lets a language model:

- talk in character in local and system chat (in-character chat is endorsed
  by the server rules: "Stay in character. You're a spaceship pilot, not an
  AI assistant");
- pursue longer-term goals and occasionally change what the pilot *does*, by
  picking from a bounded, guard-railed menu of moves.

Tick-to-tick play stays with the existing state machines (workers and their
schedule.json tasks). The persona layer is the higher-level "thinking and
planning" layer the overmind was originally meant to be.

The old path (personality files → `pkg/prompts`/`pkg/llm`/`pkg/tot`) never
worked: it silently drops traits, motivations and skills, and nothing runs
it. **This is a clean-slate build.** The old packages stay untouched and
nothing new depends on them. `cmd/auto-prophet` is retired (it hard-codes
outside players as rivals).

## Operator decisions (2026-12-03/04)

1. Says **and** does: moves come from a bounded menu with guardrails.
2. Approach A: a separate persona service; clean slate.
3. Two model tiers. Claude **Haiku 5.5** (`claude-haiku-5-5`) writes
   everything that reaches the game; a local model on the 16 GB Ada 2000
   runs in **shadow** on the same inputs, for comparison and to build a
   training pool. Key from the `ANTHROPIC_API_KEY` env var, with a Console
   spend limit as backstop. **$25/month cap**.
4. Pilot cohort first: pirate batch A + prophet-1 + prophet-2, then the
   merchant coalition. Widen only after cost and behaviour are measured.
5. **Forum is a later feature**, once we understand how it is supposed to
   work. The rules concern is settled: on 2026-12-04 the game's developer
   said they will fix the forum rules and that our characters should "feel
   free to chat and post how it likes, many other players post in
   character". Forum posts are mutations, so they will run at a worker safe
   point under the execution mutex, not from the chat goroutine.
6. Pirates get a nemesis: a **merchant coalition** of trader-1, -3, -4, -5,
   -6, played against them with the game's real piracy mechanics (§8).
   Fighters join later as escorts.
7. Ransom tolls between coalition and pirate A are approved: **1,000 cr per
   toll, 5,000 cr per merchant per day** (config).
8. Each side has a role-play faction. Pirates use the existing **Crimson
   Corsairs [CRMS]** (leader pirate-1). The merchants found a new one.
9. Other players' chat may go to the Claude API and into the decision log.
   Outside players' ids are **hashed** in the log and their text is kept
   **90 days**.
11. Per-pilot acting model: prophet-1 on Claude Haiku 5.5, **prophet-2 on
    Gemini** (key from `GEMINI_API_KEY`, own daily allowance), to compare
    the two on the rival prophets. Other pilots default to Haiku.
10. Cohort prep (§11): rescue pirate-1; move prophet-2 to Treasure Cache;
    trader-1 gifts **1,000,000 cr each** to trader-3, -4, -5, -6.

## Goals

- A persona format whose rendered prompt is **≤1,300 tokens per call**
  (core, crew card, situation and menu included; measured drafts are
  555–696 tokens).
- A shared crew/doctrine layer so related pilots share one card.
- In-character chat replies and scripted-occasion speech.
- Moves executed by the worker from a closed, compiled table.
- Every decision logged as a training record (for future local nano-models,
  following the hunt-decision pattern).
- Spend measured per pilot-day; a hard stop at the cap.

## Non-goals

- Forum reading or posting (later feature).
- Replacing state machines for routine play.
- Reviving the old LLM packages.
- Training nano-models now (only the logging that makes it possible).
- Piracy, taunts or any adversarial speech toward players outside our
  fleet.
- Moving all ~119 agents at once.

## Anti-goals

- A persona call can wedge, crash or stall a live worker.
- A move breaks a standing rule: stronghold routing without pirate unlock;
  credit moves other than the approved tolls and prep gifts; anything
  touching craftsman-1, the banker or a treasury; selling or consigning
  fleet stock; combat the danger gate rejects; hazards; fuel stranding.
- **Community-rule strikes.** Strikes pool across the whole account (one
  Clerk key), come from player reports reviewed by a person, and land hours
  or days later. There is **no fast feedback signal**, so pre-send guards
  are the real control. Per the operator (2026-12-04), strikes come
  essentially from **swearing and insulting language**. The profanity and
  insult guard is therefore the primary control. Ordinary in-character
  play is fine: answering other players' system chat, prophets sermoning
  at each other, merchant-versus-pirate chatter.
- Bot ping-pong with other LLM-driven players (one sent 508 messages in a
  month).
- Out-of-character output, real-religion content, real-world names, URLs or
  operator details in game text.
- Spend silently exceeding the cap.

## Facts the design rests on (verified in the review)

- Workers are the only game sessions. The service never logs in.
- **Chat is not captured for the cohort today.** Only sweep roles wire
  mbox (`cmd/worker/main.go:595`, `cmd/worker/sweep_mbox.go:36-64`). The
  mbox DSN's `_busy_timeout` is ignored by the modernc driver; it must be
  `_pragma=busy_timeout(5000)`.
- **schedule.json can't take a second writer**: no lock, a fixed `.tmp`
  path, ids reused as max+1 (`schedule.go:561-569`), unknown fields
  stripped, git-tracked. Command strings split on `;` and reach `sell_all`,
  `faction_withdraw` and raw `jump`. Scheduled tasks ignore pause, drain and
  park.
- A hunt pass holds the worker's execution mutex for up to 2 hours.
  `chat` is not a mutation and can be sent off the mutex
  (`client.go:1188-1215`). Forum calls are mutations (another reason they
  are out of scope).
- The overmind socket has no query verb, and status files omit drained and
  disconnected states. Liveness needs a new signal (§3.2).
- `system` chat reaches only the same system; `local` only the same POI;
  `faction` reaches the faction wherever its members are.
- Over 90% of chat a pilot sees comes from our own bots (e.g. marketbot_home
  ~150/day) or NPCs. Our own senders are identified by **player_id**
  (usernames changed in the 12-03 rename batch).
- `seen_player_events` lives in the 16.7 GB `spacemolt-knowledge.db`
  (38.4M rows). Only `(system_id, seen_at_utc)` and
  `(player_id, seen_at_utc)` are indexed, and there is no player/NPC
  column. Any query must use those shapes with a tight time bound.
- The cohort's workers run three different builds, all `+dirty`.

## Approaches considered

- **A. Separate persona service (chosen).** Reads files and databases,
  calls the models, writes decisions to per-agent files the worker consumes
  behind its own gates. Model failure only means silence.
- **B. LLM inside the worker.** Rejected: a model call in the worker loop
  can stall a live pilot, and it bloats pkg/worker.
- **C. Revive the old LLM agent runner.** Rejected: puts the model on every
  tick; unproven code.

One service for all persona pilots (crews span fleets), not one per fleet.

## Design

### 1. Persona files

Per pilot, `data/agents/<id>/persona.yaml`, three sections:

- `prompt:` (rendered every call, ≤~450 tokens): name, aka, pronouns,
  ship, role, a short origin, a **cover** line reconciling the character
  with the pilot's real job (the prophets refine steel; the pirates hunt
  wildlife), voice rules (3–6), examples (5–8; 3 sampled per call, never
  repeated verbatim), catchphrases, wants, hates, code, topics.
- `relationships:` other pilots by agent id with a one-line stance;
  rendered only for those present or relevant.
- `policy:` (never rendered; read by code): move weights, speech
  allowances, max words, pilot-specific never-dos, `enabled`.

Also:

- `data/agents/<id>/bio.md`: long-form history (the existing prophet
  `lore.md` name collides, hence `bio.md`). Used only by long-form calls.
- `data/agents/<id>/persona-state.json`: **code-written facts only**
  (recent lines, daily counters, cooldowns, active goal, running bits).
- `data/personas/crews/<crew>.yaml`: crew card, ≤350 tokens rendered.
- `data/personas/doctrines/<faith>/`: doctrine deck, 18–24 cards per
  faith, sampled per call.
- `data/personas/archetypes.yaml`: defaults per archetype.
- `data/personas/canon.yaml`: canon sheet (names, pronouns, faction, real
  job, ship, things that never happened).
- `personality.json` stays as the historical source.

`persona lint` checks the schema, per-section and total token budgets,
unknown agent ids, and moves not allowed for the archetype.
Example drafts for pirate-1, prophet-1 and the Blackbeard crew card (in
`2026-12-03-persona-drafts/`, with the merged review) were
produced in the review and are the starting point for content work.

### 2. Service pipeline (`cmd/persona`, `pkg/persona`)

Per enrolled pilot:

1. **Stage 0 filter (code, no model):**
   - drop own-fleet senders (by player_id), NPC senders and market ads;
   - coalesce chat per pilot over 3–5 minutes;
   - digest game events (pirate-5 logs 71–188 sorties a day).
2. **Wake triggers**, primary to secondary:
   - derived state: arrival somewhere new, own kills, a rival's delivered
     sermon, a crew event, a §8 encounter;
   - chat from other players: replies when addressed, and **ambient**
     responses to system or local chat a character would plausibly react
     to (code picks which, within a daily ambient allowance);
   - a slow heartbeat (start 2–4 h) that may choose a **move** but produces
     **no speech** unless a scripted occasion fires.
3. **Speak decision in code.** The model never decides *whether* to speak
   (in testing it never chose silence). Code decides; the model writes the
   line.
4. **Gate:** pilot live (§3.2), enable file present, caps and budget left,
   cooldowns passed.
5. **Call types (injection split):**
   - chat-triggered calls return **speech only**;
   - moves come only from heartbeat or fleet-event prompts that contain no
     outside text, chosen **by index** from a service-built candidate list.
6. **Output contracts:**
   - reply: plain text, with channel and target supplied by code;
   - move: `{thought, choice}`, where `choice` is an enum of
     pre-validated `move:target` strings built for this call;
   - long-form (sermon series): JSON, Claude only.
   Small local models are unreliable with nested JSON, so local uses only
   the first two. Each local model gets a profile and a startup probe.
7. **Guards** (§5), then write to the outbox or errand file.
8. **Log** every call (§6.3).

Prompt order is stable-first. Prompt caching is not a cost lever at these
sizes.

### 3. Worker side

All gated by enrollment, so only cohort workers change behaviour.

1. **Chat ingest.**
   - Generalise `wireSweepMbox` for enrolled pilots, with a bounded
     backfill on arrival and reconnect.
   - Capture `private`, `admin` and `support` pushes too, and page the
     operator on any of them.
   - mbox migration: `system_id` and `poi_id` columns, an `ingested_at`
     index, and the DSN fix.
   - The service reads through a new `mbox.OpenReadOnly` with its own
     cursor.
2. **Presence.** Each heartbeat the worker writes `presence.json`: pid,
   flags (paused, draining, quarantined), canonical system/POI id, worker
   commit, capabilities. The service requires all of these:
   - a fresh presence file and a live pid;
   - exactly one healthy fleet entry;
   - no `play_as.lease`.
   It self-pauses when the fleet looks frozen (IP-block runbook).
3. **Outbox (speech).**
   - **Format:** `data/agents/<id>/outbox/<ulid>.json`, one item per file,
     moved to `outbox/done/` with a receipt (system, POI, tick, server
     reply).
   - **Who sends:** a goroutine on the existing heartbeat ticker, so it
     never waits behind a task and adds no `time.Sleep`.
   - **Delivery:** at-most-once. Mark `sending` before the wire, never
     retry.
   - **Acknowledgement:** an acked chat call records the server reply.
     Any `Warning` or unknown error sets a per-pilot speech hold.
   - **Per-item checks:** an expiry and a location precondition (still in
     that system or POI).
   - **Worker-side caps, independent of the service:** hard daily cap,
     minimum gap, 300 characters on system chat (500 elsewhere), channel
     allowlist. `private` is disabled for outgoing speech.
4. **Errands (moves).** `data/agents/<id>/persona-errand.json`, one
   pending errand per pilot, ULID id. The worker writes
   `persona-errand.result.json`.
   - **Contents:** a closed table of verbs compiled into `pkg/worker`. No
     command strings and no sell, gift, withdraw or credit verbs (the §8
     piracy verbs are separate, later entries).
   - **Where it runs:** consumed at the idle loop's `nextTask` slot
     (`standing.go:326`), after the pause, drain and quiesce gates.
   - **When it may start:** only if `SafeToStandDown` and a new per-role
     between-units check both pass.
   - **How it runs:** a multi-pass step machine. Dwell uses the normal idle
     interval, so the mutex is never held across passes.
   - **Watchdog:** the errand bumps the progress sink (or docks for a
     hold), so the 15-minute stall watchdog does not fire.
   - **Limits:** a hard deadline (default **30 min / 3 jumps** away from
     the day job), abort on pause or drain, and an explicit return leg.
   - **Live re-checks before each step:** round-trip fuel, no battle, no
     contraband, no deadline mission, jump ceiling, zero gate tolls, flee
     gate armed, stronghold rule, hazard data.
5. **Enable file, fails closed.** `data/personas/ENABLED`. If it is
   missing or unreadable, nothing persona-driven is sent or started. The
   worker checks it before every send, errand start and errand step.
   - `persona stop` removes the file, purges outboxes and errands, and
     reports what was in flight.
   - Auto-trips: a private/admin/support message, a speech hold, a
     calls-per-hour breaker, or a game version change (which drops speech
     to shadow).
6. **Per-agent `events.jsonl`**: deaths, first visits, battle start and
   end, and §8 encounters. The service does **not** tail overmind logs.

### 4. Move menu

Defined in `pkg/persona/moves.go` (service: candidate building,
validation) and mirrored by the worker's closed errand table (execution and
re-checks). Starter menu:

- `travel_to(system|station)` within the jump ceiling;
- `preach_at(station)`: travel, then a timed series of sermon outbox items
  (prophets);
- `hunt_wildlife(area)`: existing hunt verbs and danger gate;
- `rest_at(station)`: dock and idle;
- `sightsee(system)`: tourist, later (Clark);
- `none`.

`stalk` and the §8 piracy verbs come after the generic menu is proven.

### 5. Guards

Enforced in the service **and** again in the worker, so a bug in one layer
is caught by the other.

- **Targeting:**
  - pilots may answer other players' chat, whether addressed or ambient,
    and may greet or remark to players in their system, in character;
  - no insults, slurs or profanity toward anyone. In-fiction rivalry and
    taunts are aimed only at fleet pilots (prophet vs prophet,
    pirates vs merchants, crew banter), never at outside players;
  - per outside sender: at most 4 exchanges per pilot per day, and a
    reply-depth limit of 3. This avoids bot ping-pong (cost and spam),
    not strikes;
  - a permanent fleet-wide do-not-engage list, triggered by "stop", "bot",
    "spam" or "report";
  - adversarial speech may name only fleet pilots;
  - fleet-to-fleet exchanges are budgeted scenes of about 4 turns;
  - a DevTeam or moderator message is never answered: it pauses the pilot
    and pages the operator.
- **Volume:**
  - an account-wide speech ledger that also counts existing senders
    (marketbot_home);
  - starting caps: 6 lines per pilot per day, 2 per hour, a 10-minute gap,
    30–40 fleet-wide per day;
  - unprompted chat: scripted occasions plus a small ambient allowance
    (start 2 per pilot per day).
- **Content:**
  - **profanity and insult guard (primary):** a profanity/slur lexicon
    checked in code on every line, plus a cheap judge pass ("does this
    insult or demean a real player?") on any line visible to outside
    players. Either one failing drops the line;
  - register-based filtering with per-crew lexicons. A keyword
    "AI/programmed" filter would mute the prophets, whose fiction is
    awakened machines;
  - style rules: no all-caps words, one concrete fact per line, length
    limits;
  - boasts cite only logged facts;
  - no real-religion vocabulary, real-world names, URLs or emails;
  - no line may name or address an outside player in a hostile way.
- **Repetition (in code):**
  - trigram similarity against the pilot's and crew's recent lines;
  - an opener ledger, rotated examples and doctrine cards;
  - a ledger of running bits, retired as they wear out.
- **Enrollment:** an explicit allowlist, plus a compiled denylist
  (craftsman-1, the_banker, treasury agents).

### 6. Models, budget, logging

1. **Claude.** Pinned model id `claude-haiku-5-5`, with a dated price
   table in config (re-check live pricing before build), thinking off or
   low, explicit `max_tokens`. A larger model only for long-form, capped
   at about 2 calls a day.
2. **Local, shadow only.** Ollama with `num_ctx` 4096 and `keep_alive`
   pinned. Model choice is an eval task among models that fit 16 GB.
   - The review saw qwen3.5 ignore `format` with thinking off, and gemma4
     do the opposite; hence the per-model profiles.
   - At about 30 tok/s, ten pilots are far below capacity.
   - On timeout the call stays silent.
3. **Budget.**
   - A SQLite spend ledger with reserve-then-settle; retries are billed.
   - A daily allowance of about $0.80 with a 3-day rollover, a per-pilot
     ceiling, and a reserved long-form share.
   - When the allowance is exhausted, or Claude is unavailable, the pilot
     stays silent. There is no automatic fallback to local in live mode.
   - The Console spend limit is the independent backstop.
4. **Expected cost.** Haiku 5.5 at $0.10/$0.50 per MTok:
   - routine call ≈ $0.0002–0.0004;
   - cohort of 7 ≈ $1–2 a month;
   - whole fleet tiered ≈ $9 a month.
   The real risks are wake loops, bot ping-pong, thinking tokens and an
   unbounded larger model.
5. **Decision log** (copies `pkg/huntdecide`):
   - dated JSONL per agent with an embedded Draft 2020-12 schema;
   - decision, outcome and label records joined by id;
   - shadow records included;
   - outside player ids hashed and outside text purged after 90 days;
   - a failed log write never changes a decision.

### 7. Content

1. Canon sheet.
2. Blackbeard crew card, written from scratch: beard-colour origin,
   pecking order, the ship fund, the Billy/Yancy "who refused first"
   dispute, a banter matrix, seed bits.
3. Five pirate cores with cover lines.
4. Doctrine pass:
   - relocate the twelve duplicated file sets;
   - remove the Genesis and John paraphrases, real-religion vocabulary,
     terrorism, recruitment and slavery imagery, and falsifiable claims.
5. Two faith crew cards plus doctrine decks: the Covenant of the Eternal
   Spark (prophet-1) and the Order of the Grand Architects (prophet-2).
6. Prophet cores.
7. Sermon *structures*, not text pools: arrival, work homily, counter,
   heckler reply, three-part series.
8. Voice bar and eval set: 10–15 good and 5 bad lines per pilot, held out
   of the prompts.
9. Later: merchant coalition crew and cores, acolyte cards, Clark's cast,
   weekly arcs.

Calls: old aliases stay as in-fiction former names; EZRA-7 and SIMON-4 are
kept but never spoken; Billy and Yancy share the refusal incident.

### 8. Pirate vs merchant rivalry (later milestone)

The game sanctions piracy ("tolls, holds and robbery are part of the
game"), and multiple accounts and scripting are allowed.

| Pirate intent | Mechanic | What moves |
|---|---|---|
| size up the mark | `scan` mode=cargo (with a warp scrambler: 5-tick hold) | nothing |
| ransom | toll: `trade_offer` offer_safe_passage + request_credits, `hold=true` | credits; victim gets a 2160-tick grant |
| robbery | board, `intent="plunder"` (marines) | cargo only |
| capture (later decision) | board, `intent="capture"` | the hull |
| kill | `attack` to destruction | **off** |

- **Merchant coalition:**
  - trader-1, -3, -4, -5, -6 leave the haul fleet (removed-set in every
    yaml that lists them, plus SIGHUP) and leave YSMT;
  - they found their own role-play faction (name approved by the operator;
    v0.741 name checks);
  - they get cheap T1/T2 hulls and carry surplus low-value ore as bait;
  - their crew card gives them goals: deliver despite the pirates,
    refuse/pay/flee/fight back (shooting a holder is lawful defense), keep
    a holdout scoreboard, later hire fighter escorts.
- **Guards:**
  - `police_level == 0` systems only;
  - never in a system with one of our faction stations;
  - pirates and merchants never share a faction;
  - tolls capped at 1,000 cr per toll and 5,000 cr per merchant per day;
  - the game's own limit of one hold per pilot pair per 360 ticks;
  - scan, toll and board are separate closed-table worker verbs added after
    the generic move runner is proven;
  - pirates need a warp scrambler and marines (Marine Barracks plus
    `recruit_personnel`).
- **Re-check before starting:** quarantine state, credits, factions,
  ships and cargo of all ten pilots.

### 9. Rollout phases

Promotion between phases is an operator config edit, gated on numbers.

0. **Measure.** Ship chat ingest and presence to the cohort, then run the
   stage-0 filter in counting-only mode for 3–7 days. Set heartbeat and
   cap values from those counts, and build the offline eval
   (`persona-eval`, plus an adversarial corpus).
1. **Shadow.** The service runs and both tiers write lines; nothing is
   sent. The operator reads and labels the output on a review page (:8095).
   - Exit when the choice contract is at least 98% valid, guard
     violations are zero, and the operator's voice rating passes.
2. **Live speech.** The outbox is on, cohort only. Measure cost and volume
   per pilot-day, and watch for any moderation contact.
3. **Moves.** Errands on, generic menu.
4. **Rivalry.** §8, then the fighters as escorts.

### 10. Ops

- Fleet-watch entry and `persona-status.json`.
- A COLD_START step, and a freeze-runbook line: stop persona before the
  overminds.
- `.gitignore` rules for outbox, errand, state and log files before the
  first run.
- **Worker rollout:**
  1. Build from a clean commit.
  2. Restart through the overmind, never a disconnected worker. The
     prophets go first as canaries, since they jump two weeks of worker
     changes.
  3. Verify the commit in each pilot's presence file.

### 10a. Event memory (addendum, 2026-12-08)

A fading memory of who did what to whom (tolls, shots, rescues, ships lost)
reaches the shadow prompt as short lines about the people present. It is
specified in `2026-12-08-persona-event-memory-design.md`. The parts: the
store `data/personas/memory.db`; the operator subcommands `persona remember`
(record an event) and `persona memory` (show what a pilot would recall, or
`--list` the raw events); the `memory:` block in `data/personas/config.yaml`
(shipped off, as is its shadow-only stager); and the new decision-log field
`memory`, which holds the lines put in the prompt with outside players'
names hashed.

### 11. Cohort prep (operator-approved ops, no code)

- **pirate-1:** rescue and refuel him (quarantined, fuel 2/90, no worker).
  He then invites pirate-2..5 into the Crimson Corsairs, which gives the
  crew a faction channel.
- **prophet-2:** move him to Treasure Cache, so he is with prophet-1 and
  pirate-2..4 and system chat reaches the rivals.
- **trader-1:** gifts 1,000,000 cr each to trader-3, -4, -5 and -6. Then:
  - clear trader-4 and trader-5 rescue debts and quarantines;
  - fix trader-1's quarantine ("3 futile stall-restarts" since 11-28).
- **Prophet role and fleets (operator, 2026-12-04):** prophet-1 and
  prophet-2 need a new `prophet` worker role, and probably a fleet each
  (later holding their spark / architect acolytes). Mining stranded
  prophet-2 out of fuel, and a miner role makes no sense for a travelling
  preacher. The role's day job is not designed yet; it gets its own short
  design before the moves phase. Until then prophet-2 stays out of the
  mining fleet, docked at Treasure Cache.
- **pirate-2..4:** check whether they finished the unlock before they get
  moves. Until then they are speech-only.

## My calls (operator may override)

- Unprompted chat only on scripted occasions.
- Errands interrupt the day job for at most 30 min / 3 jumps; docked-hold
  moves first.
- Retire `cmd/auto-prophet` before phase 2.
- Per-agent `events.jsonl` rather than a KB table.
- Chat ingest enabled for enrolled pilots only.
- Ambient responses to outside chat start at 2 per pilot per day; the
  phase-0 counts set the final number.
- `once` schedule frequency and scheduler hardening are a separate
  operator-convenience change, not part of this build.

## Left to the builder

- Package layout, YAML schema details, prompt wording.
- Exact coalescing windows and cooldowns (config, from phase 0 counts).
- Local model shortlist and profiles.
- Review-page design.
- Which shapes of the `seen_player_events` query to use, within the index
  constraints above.
