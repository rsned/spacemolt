# Cold Start — bringing the fleets up from fully stopped

How to restart everything after a host reboot, a crash, or a deliberate full stop.

Last proven end-to-end: **2026-08-14**, recovering from a workstation crash (~75 min outage) —
seven fleets, 144 workers up, 0 restarts, all on one commit. The Checkpoints numbers come from
that run; the step-5 prune incident numbers are from the 2026-07-30 run that hit it.

The fleet set as of 2026-11-21 (twelve overminds): **mb / assist / hunt / shuttle / banker / craft /
unlock / mission-learn / mining / crft-mining / route / haul**, plus the `fleet-watch` monitor (step 7).
Only `idle` and the old `mission` fleet are retired. **Shuttle is NOT retired:** johnny_cab went
through the pirate-reputation unlock in August to reach more stations, then returned to the
shuttle fleet to haul passengers.

**Read this in order.** The order is the point: the fleets have a dependency chain
(marketbots feed `market.db` → the scanner reads it → haulers route on what the scanner
found), and two of the steps will actively break the others if run early.

---

## 0. Preflight

Run all of these before launching anything.

**a. Confirm nothing is still alive.** Scan `/proc`, not `pgrep -f` — `pgrep` matches the
command line of the shell running the scan and reports itself.

```bash
for d in /proc/[0-9]*; do c=$(tr '\0' ' ' < $d/cmdline 2>/dev/null); \
  case "$c" in *overmind*|*bin/worker*|*arbitrage-scanner*|*market-prune*|*fleet-secondment*) \
  echo "$(basename $d) ${c:0:100}";; esac; done
```

The scan must come back empty for all eleven overminds (step 3 and 4), their workers, and
`fleet-watch`, `play_as`, and the dashboards.

Then confirm no worker from a pre-merge build survives. A pre-Clerk binary still logs in with
the password outside the shared connection gate.

```bash
ps -eo pid,lstart,cmd | grep bin/worker    # must list nothing started before the new build
```

**b. Confirm it was a hard stop, and how long ago.** The last timestamp in each
`data/overmind/*-overmind.log` is the moment of death. If every log ends at the same second
with no `shutdown complete` banner, the processes were killed rather than drained — expect
in-flight work (jumps, freight, transits) to have been interrupted mid-action.

**The gap length matters**: if it exceeds the prune retain window (4h), see step 5.

**c. Remove stale sockets.** `net.Listen("unix")` fails on a leftover socket file, so a
relaunch silently dies without this.

```bash
rm -f data/overmind/{haul,mb,assist,hunt,shuttle,banker,unlock,craft,mission-learn,mining,crft-mining,route}.sock
```

**d. Check the rescue queue.**

```bash
cat data/overmind/rescue-queue.json     # `[]` is what you want
```

Any record whose status is not `done` causes `restoreQuarantine` to hold that worker out of
the fleet at boot — **silently, with no log line**. The tell afterwards is a worker showing
`0.0% no restarts=0` with zero spawn/connect lines. Restarting the fleet never fixes it;
re-arm or clear the record first (see the rescue-pipeline notes for the flock protocol).

A record stuck at `failed` with every assist worker in `failed_by` is not always a pipeline
fault: a strand at a **pirate stronghold** (e.g. Xamidimura) fails all rescuers by design,
because the station refuses the assists' dock. Those need a manual resolution, not a retry.

**Also check the secondment ledger** (`data/overmind/secondments.json`): an agent whose entry
is `phase=seconded` is *supposed* to be absent from its home fleet (it runs in the away fleet
via the overrides sidecars). `phase=failed` plus a non-empty `removed` list in the home
overrides plus no process = orphaned in no fleet; restore via the overrides + SIGHUP.

**e. Confirm the binaries are the build you think they are.**

```bash
ls -la bin/overmind bin/worker && git log -1 --format=%H
```

If they predate HEAD, rebuild before launching — a cold start is the cheapest possible moment
to roll a new binary, since nothing has to be drained.

---

## 1. Dashboards first

They are read-only observers of the status files, so they are safe to start before anything
exists to observe, and having them up means you can watch the rest of the sequence land.

```bash
go build -o bin/overmind-status    ./cmd/tools/overmind-status
go build -o bin/dashboard          ./cmd/dashboard
(cd frontend && npm ci && npm run build)   # Overmind module serves frontend/dist; it MUST be built for base /overmind/

ss -ltnp | grep ':8090 '        # pre-flight: must print nothing (a local battle-replay server,
                                # kb/data/battles/replay/replay_server.py, has held 127.0.0.1:8090;
                                # it also answers /healthz, with JSON "status":"ok")

setsid nohup ./bin/overmind-status --addr ":8087" --refresh 300 \
  >> data/overmind/overmind-status.log 2>&1 < /dev/null &             # :8087

setsid nohup ./bin/dashboard \
  >> data/overmind/dashboard.log 2>&1 < /dev/null &                   # :8090
[ "$(curl -s localhost:8090/healthz)" = ok ] && echo dashboard up     # exact match: JSON "status":"ok" is NOT ours

```

- If :8090 is taken, `bin/dashboard` logs `cannot listen on ... (is the address already in use? ...)` and exits 1 without mounting anything. Use another port with `-addr 127.0.0.1:PORT` or `addr:` in `data/dashboard.yaml`.
- **Cutover: go side by side.** Start and verify `bin/dashboard` first (the old dashboards stay on :8091/:8093/:8094), check `/overmind/` renders (needs the `frontend/dist` build above; the Overmind module refuses to mount a dist built for a different base, so a failed ⚙ entry means rebuild), then stop the old :8091/:8093/:8094 processes.
- `bin/dashboard` is the ONE launcher for every fleet dashboard (config `data/dashboard.yaml`, written with defaults on first run; `--addr` overrides the port). Module paths: Home `/`, Alerts `/alerts`, Modules `/modules`, Lines `/lines/`, Stations `/stations/`, Overmind `/overmind/`, Market `/market/`, Craft `/craft/` (these two are disabled until enabled in `data/dashboard.yaml`) and Resources `/resources/`. It replaces the old line-dashboard (:8093), station-console (:8094), overmind-dashboard, market-dashboard and craft-dashboard binaries; there are no redirects from their old ports.
- The Overmind module serves a built `frontend/dist` and logs `overmind: 505 systems loaded`.
- `overmind-status` logs the sources it found:
  `[Haul, Marketbots, Assist, Craft, Missions, Hunt, Unlock]`. The list is `defaultSources()`
  in `cmd/tools/overmind-status/main.go` — a new fleet is invisible on :8087 until it is added
  there and the viewer rebuilt.
- **Do not use `scripts/start-overmind-status.sh` right after a build.** Its singleton guard is
  `pgrep -f bin/overmind-status`, which also matches a concurrent `go build -o bin/overmind-status`,
  so it refuses to start and blames a process that is really the compiler.
- The lines dashboard is now the `lines` module of the launcher (`:8090/lines/`). It DERIVES every line on each
  rebuild from the agents' `schedule.json`, the fleet yamls, `data/spacemolt-knowledge.db` (stations,
  recipes, our facilities) and our asks in `market.db`; the only hand-kept file is
  `data/overmind/line-overrides.yaml` (thresholds + rename/recategorise/hide). The "why" comes from each
  agent's `task-outcomes.json` and queue backlog from `craft-queue.json`, both written by the worker.
  Every DB is opened read-only; a source it cannot read shows as a `data stale` badge, and capture
  cadence or override problems as warnings at the top of the board.

- The `stations` module of the launcher (`:8090/stations/`) serves the CJ hologram console from `data/assets.db` (hourly `capture_base`,
  `capture_facilities`, `capture_station_passengers` on miningbot_0000) and the station meshes in
  `~/spacemolt/kb/data/mesh_bakeoff/out-stations` (the `models` setting in `data/dashboard.yaml`). It shows a STALE banner when the
  newest reading is over 2 h old.

**Checkpoint:** all four return HTTP 200.

```bash
curl -s -o /dev/null -w "%{http_code}\n" http://localhost:8090/overmind/
curl -s -o /dev/null -w "%{http_code}\n" http://localhost:8087/
curl -s -o /dev/null -w "%{http_code}\n" http://localhost:8090/lines/healthz
curl -s -o /dev/null -w "%{http_code}\n" http://localhost:8090/stations/api/state
```

---

## 2. The arbitrage scanner

No game logins, so it costs nothing to start early — and the haul fleet earns **nothing**
without it. It is unsupervised: no overmind restarts it and nothing alerts when it dies.

```bash
setsid nohup ./bin/arbitrage-scanner watch --interval 10m --offset 3m \
  --market-db-path data/market.db \
  >> data/overmind/arbitrage-scanner.log 2>&1 < /dev/null &
```

The binary's own defaults (`30m`/`5m`) are **not** the live cadence — pass both flags
explicitly. If in doubt about the current cadence, read the `watch:` banner the scanner prints
at startup in its own log rather than trusting any note.

Its first scan or two may fail with `SQLITE_BUSY` if the marketbots are mid-burst; it says
`(will retry at next boundary)` and recovers on its own. Persistent failure is step 5's trap.

---

## 3. The fleets, sequenced

**Logins are paced by one host-wide gate, not by hand.** Every worker takes a single-use Clerk
ws-token (minted over HTTP, then presented on the websocket) and every dial passes through a
rolling 60 s budget shared by all processes on the host. The server allows 100 dials/min per IP;
the gate holds to 60. Password logins, the fallback, have their own tighter budget of 20/min
(server 30). The 60 is deliberate headroom under the server's 100, not a limit to tune up — keep it.
So **fleets may launch back-to-back** — there is no `--stagger` and no waiting between launches.
`--stagger` now defaults to 0; do not pass it.

Retries are automatic. At a fresh start each worker gets 3 gated login tries; a server 429 or a
close 4003 with `retry_after` is recorded on the shared gate, so every process on the host waits it
out together instead of each hammering the server.

Prerequisites, once per host:

- **Clerk API key.** Read from `SPACEMOLT_CLERK_API_KEY`, else the file named by
  `SPACEMOLT_CLERK_KEY_FILE`, else `~/.config/spacemolt/clerk_api_key`. Without it every worker
  falls back to password login, which still works but is metered at 20/min. `clerk-sync` and
  `login-probe --mode clerk` check the key against `GET /api/me` first: **401 = the key is bad**
  (regenerate it on the website); **503 = Clerk is down — wait the stated Retry-After, do NOT
  rotate the key**. A worker that gets a 503 while minting records the wait on the host gate and
  re-mints; it never falls back to a password for an outage.
- **`player_id` in each agent's `credentials.json`.** Run `go run ./cmd/tools/clerk-sync` once,
  and again after any new account is registered or claimed (`--dry-run` previews;
  `--agents data/agents` is the default root). It prints Written / Unchanged / Unmatched /
  Orphans / Ambiguous. Exit 1 means Ambiguous matches that need a human; exit 2 means no key.
  Unmatched dirs are agents the key's account does not own; they keep using password login.
- **After regenerating the Clerk key, restart every fleet.** Running processes hold the old key
  in memory, so their mints fail and they fall back to password logins.

`--connect-budget N` on the overmind is the one pacing knob (default 60 dials/min; the server
limit is 100). It is exported to the workers as `SPACEMOLT_CONNECT_BUDGET`. Leave it alone unless
a block log says otherwise. Pass the same `--connect-budget` to every overmind on the host: the
window is shared, so the largest value governs.

What the logs tell you:

- `auth=clerk player_id=…` at worker boot: logged in with a ws-token. The normal case.
- `auth=password reason=no_key|not_owned|list_failed`: fell back. `no_key` — no Clerk key found;
  `not_owned` — the key's account does not own this agent (run `clerk-sync`, check Unmatched);
  `list_failed` — the ownership lookup errored.
- `WARN: clerk mint failed (...); falling back to password`: a token mint failed for a reason
  other than a rate limit, so that one login try used the password instead. Every such try falls
  back, but the line is logged only once per process. A rate-limited mint never falls back; it
  records a gate block instead.
- A per-player `clerk_login_token` rate limit (10 logins/min per account) is not a gate block.
  The worker waits the server's `retry_after` itself and re-mints; other workers are unaffected.
- `WARN: auth_timeout (4002): reconnecting`: the socket opened but did not authenticate in time.
  The worker reconnects through the gate on its own.
- `gate block source=<src> for=<d> until=<t>`: the gate saw a rate-limit signal and is holding
  every dial in every process until `until`. Where a signal states no duration the gate holds
  for 5 minutes (observed bare blocks ran 7–29 minutes; under-holding is the costly error).
  Do not restart workers to "clear" it; the held dials resume on their own.
- A worker showing `displaced` in the heartbeat is parked on purpose: it got close code 4001
  (`session_replaced`) because another session logged in as the same player. The supervisor logs
  once and never restarts it. `play_as` writes a lease (`data/agents/<agent>/play_as.lease`)
  while it runs. The displaced worker waits for the lease to clear and then takes its session
  back within 10 minutes. A worker that stays displaced with no lease is visible in the overmind
  log. If `play_as` is itself displaced, it prints `session replaced by another client` and
  exits instead of parking. A `play_as` killed with SIGKILL leaves its lease behind; delete the
  file by hand or the worker stays parked.

Every fleet carries `--assets-db-path data/assets.db`. The overmind forwards it to each worker
it spawns, which is what turns on the scheduled `capture_profile` / `capture_storage` /
`capture_faction` passes. **Omitting it fails silently**: the captures still fire on schedule
and still log `⏰ [scheduled hourly] capture_profile`, but a nil store makes each one a no-op,
so the ledger stays empty while the logs look healthy. The file is created on first write — a
missing `data/assets.db` is not something to pre-create. Confirm it took with
`ASSET LEDGER FRESHNESS` on :8090/overmind/, or `agents` counts in
`/overmind/api/overmind/agents` → `asset_coverage`.

Launch in this order — marketbots first, because everything downstream needs the market data
they produce: **mb → assist → hunt → craft → unlock → mission-learn**, then haul (step 4).

### 3a. Marketbots (54) — ~9 min

```bash
setsid nohup ./bin/overmind --fleet data/overmind/mb-fleet.yaml --socket data/overmind/mb.sock \
  --worker-bin bin/worker --status-file data/overmind/mb-status.json \
  --history-file data/overmind/mb-history.jsonl --market-db-path data/market.db \
  --assets-db-path data/assets.db \
  >> data/overmind/mb-overmind.log 2>&1 < /dev/null &
```

### 3b. Assist (5) and hunt (5)

Assist is the fuel-rescue fleet — bring it up early so it is available if anything strands.
Hunt is the wildlife-cull pool (pirate-6..10).

```bash
setsid nohup ./bin/overmind --socket data/overmind/assist.sock --fleet data/overmind/assist-fleet.yaml \
  --status-file data/overmind/assist-status.json --history-file data/overmind/assist-history.jsonl \
  --assets-db-path data/assets.db >> data/overmind/assist-overmind.log 2>&1 < /dev/null &

setsid nohup ./bin/overmind --socket data/overmind/hunt.sock --fleet data/overmind/hunt-fleet.yaml \
  --worker-bin bin/worker --status-file data/overmind/hunt-status.json \
  --history-file data/overmind/hunt-history.jsonl \
  --assets-db-path data/assets.db >> data/overmind/hunt-overmind.log 2>&1 < /dev/null &
```

### 3b′. Shuttle (1) and banker (1)

Shuttle is the passenger taxi (johnny_cab, `role: shuttle`). Banker is the_banker, the faction
float. Both are single-member fleets: an override cannot remove a fleet's only member, so to take
one of them over with `play_as`, let the lease park it (or SIGSTOP the worker).

```bash
setsid nohup ./bin/overmind --socket data/overmind/shuttle.sock --fleet data/overmind/shuttle-fleet.yaml \
  --worker-bin bin/worker --status-file data/overmind/shuttle-status.json \
  --history-file data/overmind/shuttle-history.jsonl \
  --assets-db-path data/assets.db >> data/overmind/shuttle-overmind.log 2>&1 < /dev/null &

setsid nohup ./bin/overmind --socket data/overmind/banker.sock --fleet data/overmind/banker-fleet.yaml \
  --worker-bin bin/worker --status-file data/overmind/banker-status.json \
  --history-file data/overmind/banker-history.jsonl \
  --assets-db-path data/assets.db >> data/overmind/banker-overmind.log 2>&1 < /dev/null &
```

### 3c. Craft (9)

`--plan-queue` is required or the plan runner stays silently disabled.

```bash
setsid nohup ./bin/overmind --socket data/overmind/craft.sock --fleet data/overmind/craft-fleet.yaml \
  --status-file data/overmind/craft-status.json --history-file data/overmind/craft-history.jsonl \
  --plan-queue data/overmind/craft-queue --assets-db-path data/assets.db \
  >> data/overmind/craft-overmind.log 2>&1 < /dev/null &
```

Expect the banner `plan runner enabled: queue=… state=… roster=9 managed=54`. No banner means
no runner.

### 3d. Unlock (25 of 46) — ~4.5 min

The pirate-reputation unlock pool. The roster carries 46 specs, but
`unlock-overrides.json` removes the 21 haul agents (`by: secondment-activation`) —
they only enter this fleet one at a time when the secondment daemon loans them in.
25 launched is the correct count, not a fault.

```bash
setsid nohup ./bin/overmind --socket data/overmind/unlock.sock --fleet data/overmind/unlock-fleet.yaml \
  --worker-bin bin/worker --status-file data/overmind/unlock-status.json \
  --history-file data/overmind/unlock-history.jsonl \
  --assets-db-path data/assets.db \
  >> data/overmind/unlock-overmind.log 2>&1 < /dev/null &
```

### 3e. Mission-learn (40 of 41) — ~7 min

```bash
setsid nohup ./bin/overmind --socket data/overmind/mission-learn.sock \
  --fleet data/overmind/mission-learn-fleet.yaml \
  --worker-bin bin/worker --market-db-path data/market.db \
  --status-file data/overmind/mission-learn-status.json \
  --history-file data/overmind/mission-learn-history.jsonl \
  --assets-db-path data/assets.db \
  >> data/overmind/mission-learn-overmind.log 2>&1 < /dev/null &
```

The roster is 41 but the launched count is lower — `mission-learn-overrides.json` holds a
`removed` list (1 entry as of 2026-08-14). A short fleet is not necessarily a fault; check
the sidecar before investigating.

### 3f. Mining and crft-mining

`mining` is the general miner pool; `crft-mining` is the CRFT contraband pipeline's miners
(`role: pipeline_miner`, pinned by `pipeline:` in the yaml, plus miningbot_0000 resident at
Conjunction Junction). Launched counts are below the yaml rosters when `<fleet>-overrides.json`
removes entries — check the sidecar before calling a short fleet a fault. The shared handoff
queue (`--handoff-queue`) and the fleet name (socket basename) come from the defaults.

```bash
setsid nohup ./bin/overmind --socket data/overmind/mining.sock --fleet data/overmind/mining-fleet.yaml \
  --worker-bin bin/worker --market-db-path data/market.db \
  --status-file data/overmind/mining-status.json --history-file data/overmind/mining-history.jsonl \
  --assets-db-path data/assets.db >> data/overmind/mining-overmind.log 2>&1 < /dev/null &

setsid nohup ./bin/overmind --socket data/overmind/crft-mining.sock \
  --fleet data/overmind/crft-mining-fleet.yaml \
  --worker-bin bin/worker --market-db-path data/market.db \
  --status-file data/overmind/crft-mining-status.json \
  --history-file data/overmind/crft-mining-history.jsonl \
  --assets-db-path data/assets.db >> data/overmind/crft-mining-overmind.log 2>&1 < /dev/null &
```

### 3g. Route (30) — the trucker-100..129 station haulers

`route` carries the ten CRFT trucker accounts (in-game names `u_mother_trucker_1NN`). Each one is
pinned to one explicit station route. The routes live in each trucker's `schedule.json`, as
hourly or daily `deliver ... <station> <CJ base> faction` tasks; the fleet yaml marks them
`role: idle`. Owners at the far stations hand stock to the truckers with ten_minutely
`release` tasks in their own schedules, so bring this fleet up after mb and crft-mining.
Since 2026-11-21 the truckers fly Congregations (1,900 cargo) from the CJ faction garage.
Design: `docs/superpowers/specs/2026-11-20-route-fleet-stock-to-cj-design.md`.

```bash
setsid nohup ./bin/overmind --socket data/overmind/route.sock \
  --fleet data/overmind/route-fleet.yaml \
  --worker-bin bin/worker --market-db-path data/market.db \
  --status-file data/overmind/route-status.json \
  --history-file data/overmind/route-history.jsonl \
  --assets-db-path data/assets.db >> data/overmind/route-overmind.log 2>&1 < /dev/null &
```

### 3h. Persona service (count/shadow) — optional, once the workers are up

`cmd/persona` is a separate service that reads what the workers write (chat in each agent's
`mbox.db`, `presence.json`) and tallies — in shadow mode also drafts — what each enrolled pilot's
persona would say. **In `count` and `shadow` mode it sends nothing to the game**; it holds no game
login and never talks to the server. It is not part of the fleet set: nothing depends on it, and
it is not in the `fleet-watch` process census.

Prerequisites:

- `ANTHROPIC_API_KEY` in the environment (the Claude tier; a tier whose key is missing is disabled
  at startup with a warning).
- Optional `GEMINI_API_KEY`. Before a pilot is pointed at the Gemini tier, set `gemini.model` in
  `data/personas/config.yaml` AND add that model's row under `prices:`; without both, its calls
  are skipped as `no_model` / `no_price`. (Shipped: `acting.prophet-2: gemini`, model empty.)
- Optional local Ollama for the local tier (`ollama.model`; empty = local tier off).
- **Enrolled workers must run a `bin/worker` built from the `persona-phase01` branch or later.**
  An older worker writes presence without location ids, and every trigger is then dropped as
  "moved".

```bash
go build -o bin/persona ./cmd/persona
# phase 0: count only, no model calls
setsid nohup ./bin/persona count --config data/personas/config.yaml --root data \
  >> data/personas/persona.log 2>&1 < /dev/null &
# phase 1: shadow (model calls, would-send log). Stop count first; run one or the other.
setsid nohup ./bin/persona shadow --config data/personas/config.yaml --root data \
  >> data/personas/persona.log 2>&1 < /dev/null &
# the review page (loopback only by default)
./bin/persona review --addr 127.0.0.1:8095
```

`review` serves on loopback by default. For LAN use pass `--addr :8095` (plus `--allow-host <name>`
for any host name other than an IP or localhost); there is **no authentication**. Other
subcommands: `persona lint` (checks persona files) and `persona eval` (runs a corpus through local or fake models).

Status file: `data/personas/persona-status.json`, rewritten every tick (30 s), frozen ticks
included. Healthy: `written_at` within the last minute, `mode` as launched, `frozen: false`, and
each enrolled pilot has `live: true` with `counts_today` growing as chat arrives; `live: false`
carries a `reason`. `fleet-watch` alerts when the file exists and `written_at` is older than 10
minutes (`--persona-stale`); an absent file is not watched. Counts are per UTC day.

The service opens the workers' SQLite databases read-only, yet SQLite may still create `-wal` /
`-shm` files beside a WAL-mode database it reads. That is expected.

Personas ship `enabled: false` (`data/agents/<id>/persona.yaml`). Enable them one at a time, only
after you have read that persona's content.

**Stopping it on purpose.** `fleet-watch` alerts once the status file is stale, so a service you
stopped deliberately (the end of phase 0, or the freeze in step 8) alerts every pass until you
tell the watcher. Either delete `data/personas/persona-status.json` (an absent file is not
watched; the service recreates it on its next start), or restart `fleet-watch` with
`--persona-status=` (an empty value disables the watch). `--persona-stale` only changes the
threshold.

**Enrolment rollout (operator checklist).** `data/personas/enrolled.yaml` ships as `pilots: []`.

1. Build `bin/worker` from a clean commit (`git status` shows no `pkg/` or `cmd/` changes).
2. Set `enrolled.yaml` to `[prophet-1, prophet-2]` (prophets first).
3. Restart exactly those two workers through their overmind. **Never restart a disconnected
   worker** — only the connection gate reconnects it; skip any that is disconnected.
4. Verify each `presence.json` shows the new commit and the `chat_ingest` capability, and that
   its `mbox.db` gains rows with `system_id`.
5. Then add pirate-2..5 (and pirate-1 once rescued) and restart them the same way.

What to expect while rolling out: an enrolled pilot with no running worker (prophet-2 has no
fleet entry or worker today) shows `live: false` with reason `no_presence`, and never-started
workers do not count towards a fleet freeze. In shadow mode every trigger of a pilot is dropped
as `no_persona` until you set `enabled: true` in that pilot's `persona.yaml`; count mode counts
regardless. A pilot only answers on the channels its persona's `policy.speech` switches on
(drop reason `channel` otherwise; emergency broadcasts and stored server events always drop),
at most `max_per_day` lines per channel (`channel_day`).

**Phase 0 (count).** Run `bin/persona count` for 3–7 days. Read the counts in
`persona-status.json`; set `heartbeat`, `coalesce` and `caps` in `config.yaml` from them and
record the numbers in `data/personas/phase0-counts.md`.

**Phase 1 (shadow).** Run `bin/persona shadow` and `bin/persona review --addr :8095`. Exit
criteria (spec §9): choice contract at least 98% valid; zero guard violations in would-send
output; the operator's labels pass. Report spend per pilot-day. Phase 2 is planned only after
that; nothing here ever sends to the game.

**First shadow hour: confirm the judge parses (UNCONFIRMED against the live API).** The Claude
client reads only `text` content blocks and sends no field to control thinking; whether
`claude-haiku-5-5` answers the insult judge with a usable "yes"/"no" inside its 64-token
allowance has not been checked against the real API. In the first live shadow hour, open the
decision log (`data/agents/<id>/persona-decisions/<UTC date>.jsonl`) and
`persona-status.json`: acting-tier rows must show clean lines as `would_send: true` and
`dropped_today` must not be dominated by `claude:judge_error` (or `claude:model_error`, a reply
with no text block). If they are, stop the service and fix the client before reading any
phase 1 numbers.

---

## 4. Haul — last, and gated

**Do not launch haul on the same pass as the others.** Haulers route on the arbitrage pool,
and the pool is only as good as the market data underneath it. Coming up on a stale pool means
21 workers burning fuel chasing opportunities that no longer exist.

Wait for **both** gates:

1. **A marketbot capture cycle has landed.** `update_market` is scheduled `ten_minutely`, so
   this is a ≤10 minute wait once the fleet is healthy.

   ```bash
   sqlite3 data/market.db "select strftime('%H:%M',captured_at) m,
     count(*) rows, count(distinct station_id) st from market_orders
     where captured_at > strftime('%Y-%m-%dT%H:%M:%SZ','now','-40 minutes')
     group by m order by m;"
   ```

   Healthy (54-bot fleet, 2026-08-14): a ~40k-row burst across ~48 stations landing at
   every `:x0` bucket, with smaller trickle rows between bursts.

   **Compare `captured_at` against `strftime('%Y-%m-%dT%H:%M:%SZ',…)`, never `datetime(…)`.**
   The column is ISO-8601 (`2026-07-31T16:04:01Z`) while `datetime()` emits a space-separated
   form (`2026-07-31 16:04:01`), and `'T' > ' '` in a string compare — so a `datetime()` bound
   silently matches *every row of the day* and any window you ask for looks healthy. Times are
   stored in UTC; use `strftime('%H:%M', captured_at)` to read them, and add `'localtime'` only
   for display.

2. **The scanner has scanned against that data.**

   ```bash
   grep "^scan @" data/overmind/arbitrage-scanner.log | tail -3
   sqlite3 data/market.db "select count(*) from arbitrage_opportunities where status='available';"
   ```

   Healthy: ~320–400 available (2026-08-14 scale; it was ~98 when the mb fleet was 35).
   ~30 means the pool is starved and haul will idle.

Then:

```bash
setsid nohup ./bin/overmind --socket data/overmind/haul.sock \
  --fleet data/overmind/haul-fleet.yaml \
  --status-file data/overmind/haul-status.json --history-file data/overmind/haul-history.jsonl \
  --assets-db-path data/assets.db --secondment-ledger data/overmind/secondments.json \
  >> data/overmind/haul-overmind.log 2>&1 < /dev/null &
```

Since 2026-08-13 haul writes `haul-status.json` / `haul-history.jsonl` — it no longer uses the
default `fleet-status.json` / `fleet-history.jsonl`, so both flags must be passed.
`--secondment-ledger` is what lets a hauler that sells in nebula space nominate itself for the
pirate-unlock loan; without it the secondment pipeline silently gets no new nominations.

Expect fewer than 21 workers if any are seconded away (check `secondments.json` for
`phase=seconded`; those live in the unlock fleet until they graduate).

**Checkpoint:** within seconds of the first worker connecting you should see it claim work —
`haul: opp NNNNN <item>: buy N @<station> -> sell @<station>`. That single line proves the whole
chain (marketbots → market.db → scanner → pool → hauler) is live.

---

## 5. `market-prune` — after the fleets, and staged after downtime

> **This step caused the only real incident of the 2026-07-30 cold start. Read it before running it.**

The prune deletes `market_orders` rows older than `--retain`. In steady state that is a small
incremental slice every 30 minutes and it is harmless.

**After an outage longer than the retain window, it is not.** If the fleets were down for 6h and
the retain window is 4h, then *every row in the table* is older than the window, and the routine
restart becomes an unbatched `DELETE` of the entire table.

Observed on 2026-07-30 against a 20.4M-row table: ~10 minutes at 96% CPU, 64.5 GB written, WAL
inflated to 50 GB, and the write lock held throughout. Downstream, **all 35 marketbots failed
every `update_market`** — 144 × `database is locked (5) (SQLITE_BUSY)` across 45 scheduled fires,
with **zero rows landing** — and the scanner's first two scans died the same way.

**The diagnostic tell:** `market-prune` logs *nothing at all* while it runs — it only logs on
completion. So a silent prune process combined with `SQLITE_BUSY` everywhere else is the
signature. Confirm by watching its `wchar` climb into the tens of GB:

```bash
cat /proc/<prune-pid>/io | head -4
```

`kill -TERM` on the prune frees the lock immediately; SQLite rolls the transaction back cleanly
and captures resume within seconds.

**Staging the retain window does NOT work** — tried 2026-07-31 and it cannot produce a small
enough slice. `market_orders.bucket_utc` is **hour-granular**, so a sub-hour cutoff
(`--retain 16h30m`) deletes nothing at all, and the smallest slice the flag can express is one
whole hour bucket — 4.4-4.7M rows in normal traffic. That still does not finish inside two
minutes and still locks out the fleet while it runs.

**Use batched deletes instead**: many small transactions, so the marketbots' existing retries
absorb the contention rather than failing outright. Measured on 2026-07-31 — 50k rows per
transaction takes ~3.5s, clears ~12k rows/sec, and produced **zero** `SQLITE_BUSY` across a
26.6M-row cleanup with all 36 marketbots writing:

```bash
CUTOFF="2026-07-31T05:00:00Z"   # keep everything at/after this bucket
while :; do
  n=$(sqlite3 data/market.db "PRAGMA busy_timeout=15000;
      delete from market_orders
       where rowid in (select rowid from market_orders where bucket_utc < '$CUTOFF' limit 50000);
      select changes();" | tail -1)
  [ -z "$n" ] && { sleep 10; continue; }   # locked: back off, don't exit
  [ "$n" -eq 0 ] && break
  sleep 1.5                                 # duty cycle: leave the lock free between batches
done
```

Once the backlog is gone, the resident daemon's incremental 30-minute slices are small enough
that the flag-driven path is fine again.

Then start the resident daemon at the normal window:

```bash
setsid nohup ./bin/market-prune --db-path data/market.db --retain 4h --interval 30m \
  >> data/overmind/market-prune.log 2>&1 < /dev/null &
```

Since 2026-11-03 each pass also prunes the hourly **history** to `--history-retain` (default 14d):
`market_ohlcv` in market.db, and `market_demand_history` / `market_supply_history` in the
knowledge DB (`--kb-path`, default `data/spacemolt-knowledge.db`; `""` skips it). All deletes are
batched (50k rows, lock released between batches). The first pass after this change worked
through ~20M OHLCV + ~25M KB history rows; later passes only trim a 30-minute slice.

**Never use `--vacuum` to clear a backlog**, and never on a live fleet: VACUUM needs an exclusive
lock, meaning every overmind and all ~109 workers stopped. For a genuinely huge backlog the fast
technique is a fresh-DB rebuild-and-swap, not DELETE+VACUUM.

**Watch the WAL.** `data/market.db-wal` sat at 50 GB against a 19.9 GB database after the
incident. With a large fleet holding readers open continuously, a TRUNCATE checkpoint may never
get its exclusive moment, so the WAL does not shrink on its own.

```bash
ls -la data/market.db data/market.db-wal && df -h /home/robert | tail -1
```

---

## 5a. `pnl-roll` — the profit-and-loss ledger

`pnl-roll` rolls the action log into the profit-and-loss ledger (`data/pnl.db`) and freezes each
week's statements into `data/pnl/statements/` (`<week>.json`, `<week>.html` and one
`<week>-<tag>.html` per faction) once the week has been over for 48 hours. Like `market-prune`
it is unsupervised: nothing restarts it. It makes no game logins and **only reads** `assets.db`,
`market.db` and `spacemolt-knowledge.db` (all opened read-only), so it can start any time.

```bash
setsid nohup ./bin/pnl-roll --watch --config data/pnl.yaml >> data/overmind/pnl-roll.log 2>&1 < /dev/null &
```

The operator creates `data/pnl.yaml` at go-live. It names the stations that are ours but have no
`faction.facility_built` event in the log (base id -> owning faction id), for example the far gate
end in Luminous Frame (CRFT):

```yaml
own_stations:
  fdcdd42bbe90263730f959a0c965f93d: e727c0e918d994c72db2978fe5b18edc
```

It rolls once at start, then at 03:00 UTC each day (after most of the daily balance readings
that close the previous day have arrived), logging one line per run (days rolled, range,
unclassified events, weeks frozen). The first run backfills the whole log (~1.5 min for 2.4M
events). Weeks before the first run are never frozen. To rewrite one week's files on demand
(refused until that week has been over for 48 hours):

```bash
./bin/pnl-roll --once --config data/pnl.yaml --refreeze 2026-W52
```

SIGTERM stops it cleanly.

---

## 6. The secondment daemon

`fleet-secondment` reconciles the haul↔unlock loans (nominate → drain from haul → run in
unlock → graduate → return). Like the scanner it is unsupervised — nothing restarts it, and
without it nominated haulers never move and graduated ones never come home. It performs no
game logins, so it can start any time after the haul and unlock overminds are up.

```bash
setsid nohup ./bin/fleet-secondment --watch 5m \
  >> data/overmind/secondment.log 2>&1 < /dev/null &
```

Defaults cover the rest (`--home haul --away unlock`, sockets, overrides sidecars,
`--ledger data/overmind/secondments.json`). `fleet-secondment --status` prints the ledger
read-only if you want to inspect it first.

## 7. `fleet-watch` — truly last

`fleet-watch` alerts when a fleet's log goes silent or disconnects go unmatched by reconnects.
**It fixes its watch list at startup from the overminds running at that moment**, so start it
only after every fleet — haul included — is up. Started early, it silently never watches the
fleets launched after it. Confirm the banner lists all twelve:
`watching fleets: assist, banker, craft, crft-mining, haul, hunt, mb, mining, mission-learn, route, shuttle, unlock`.

```bash
setsid nohup ./bin/fleet-watch --interval 60s --stale 3m \
  >> data/overmind/fleet-watch-daemon.log 2>&1 < /dev/null &
```

Health snapshot: `data/overmind/fleet-watch-status.json`. It also watches the persona service's
`data/personas/persona-status.json` (alert only if the file exists and is stale; step 3h); one-shot check:
`./bin/fleet-watch --once --notify=false`.

---

## 8. Freezing the fleet (IP block)

Order: **stop `cmd/persona` first, then the overminds, then the workers.** Stop the persona
service with SIGTERM (it finishes its current tick), using the `/proc` scan from step 0a rather
than `pgrep -f`. It matches `bin/persona` with or without arguments (and so also stops a running
`persona review`), but not other binaries whose names merely start with `persona`:

```bash
for d in /proc/[0-9]*; do c=$(tr '\0' ' ' < $d/cmdline 2>/dev/null); c=${c% }; \
  case "$c" in *bin/persona|*bin/persona\ *) kill -TERM $(basename $d);; esac; done
```

Then delete `data/personas/persona-status.json` so `fleet-watch` does not alert on the stopped
service (see 3h). Restart `bin/persona` after the fleets are back. For the freeze and thaw
procedure itself, see `docs/memory/reference_ip_block_20260909_freeze_and_staged_thaw.md`.

---

## Checkpoints

Every overmind writes a status file with the same shape. This is the fastest whole-system read:

```bash
python3 -c "
import json
for f in ['haul','mb','assist','hunt','craft','unlock','mission-learn']:
    d=json.load(open(f'data/overmind/{f}-status.json')); ws=d['workers']
    print(f'{f:14} {len(ws):3d} workers  {sum(1 for w in ws if w.get(\"healthy\")):3d} healthy  '
          f'restarts={sum(w.get(\"restarts\",0) for w in ws)}  {d.get(\"overmind_commit\")}')
"
```

Healthy full system, 2026-08-14:

| fleet | workers | notes |
|---|---:|---|
| haul | 20–21 | `haul-status.json`; short by however many are seconded away |
| marketbots | 54 | |
| mission-learn | 40 | roster 41 − overrides sidecar |
| craft | 9 | plan runner banner required |
| assist | 5 | all should be home-docked with full tanks |
| hunt | 5 | |
| unlock | 25 | roster 46 − the 21 secondment-held haul agents |
| route | 30 | added 2026-11-21 (100–109 routed haulers; 110–129 pirate-unlocking), so not part of the 2026-08-14 total |
| **total** | **~144** | **restarts=0, one shared `overmind_commit`** |

Data-layer health (2026-08-14 scale, 54-bot mb fleet):

| check | healthy value |
|---|---|
| stations captured, last 15 min (see the format warning above) | ~48 of 54 |
| rows per 10-minute capture burst | ~40,000 |
| `arbitrage_opportunities` available | ~320–400 (30 = starved) |
| `SQLITE_BUSY` in the mb log | 0 after the first minute |

---

## Traps specific to a cold start

**Status files survive the outage and lie until overwritten.** Every `*-status.json` still
holds the last pre-outage snapshot (full roster, all healthy), and a freshly launched overmind
takes a little while to overwrite it. Any script that waits on `len(workers)` to detect spawn
completion passes **instantly** against the stale file (observed 2026-08-05: a mission-learn
waiter saw "38 workers" from the Aug 2 file while the new fleet was at 1). Check
`overmind_commit` — or the file's mtime — matches the relaunch before trusting worker counts.

**Workers re-orient themselves — mostly.** On connect they backfill missed scheduled work
(`⏰ backfilling N missed scheduled task(s)`) and re-read live state, so stale cached positions
correct themselves: `dock` → `Already docked` → `refuel` is the normal, healthy sequence, not an
error. What does *not* self-correct is anything recorded in a queue file while the fleet was
down — most importantly a rescue record's POI, which is a snapshot and goes stale.

**Ships may have moved while you were down.** A drifting undocked ship gets auto-docked by the
Galactic Salvage Authority for a fee (`salvage.ship_recovered`), so an agent can come back up at
a station nobody routed it to. Trust `get_status` → `player.current_poi`, never a stored record.

**In-flight freight resumes only from disk.** There is no server-side listing of active
contracts; each agent's `data/agents/<id>/freight-held.json` is the only resume source. Do not
delete these during cleanup.

**`data/agents/*/schedule.json` churns constantly** — every worker rewrites `last_run`. This is
normal noise. Stage files explicitly when committing; never `git add -A` from the repo root.

**Do not infer the market cadence from the `⏰ [scheduled hourly]` log lines.** Those belong to
`kb_update`, `facilities`, and `capture_fuel`. `update_market` has its own `ten_minutely` entry
in the schedule, and it is the one that matters for haul. Read
`data/agents/<marketbot>/schedule.json` to confirm.
