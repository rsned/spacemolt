# Persona event memory: design

Date: 2026-12-08. Builds on `2026-12-03-agent-persona-layer-design.md`.

## Intent

Persona pilots have no memory. Each call sees a fixed character, the present
moment and the pilot's own last few lines, so a merchant greets the pirate who
robbed them yesterday exactly as before. The operator wants a pilot's manner
toward a particular pilot to be earned by what that pilot did.

Later (not in this design) the operator wants an escalation arc: merchants who
have been pushed around too often start to stand up, and pirates answer. The
memory must keep score well enough that this can be read off it.

## Goals

- A pilot's prompt carries a few true facts about the pilots present, drawn
  from recorded events.
- Two grades. Regular events fade: specific while fresh, a pattern when
  repeated, then gone. Core events stay for months.
- No calendar dates ever reach the prompt; time is relative ("yesterday",
  "four times this week", "a while back").
- A per-pair and per-crew count that the later escalation work can read.
- Usable now, before real piracy exists, with staged events in shadow mode.

## Non-goals

- No behaviour change. Nothing here alters a move choice, a toll or a fight.
- No automatic capture of real encounters, between our pilots or with
  outside players; events are staged or entered by the operator.
- No memory of conversations, only of events.
- No witnesses or gossip: only the pilots involved in an event remember it.
  An encounter may have several pilots on each side (3 against 2, 5 against 1).
- No model-judged importance: grade is fixed by event kind.

## Anti-goals

- Staged (fictional) events leaking into live speech once real events exist.
- A pilot stating history that is not in its memory lines as if it were.
- Invented history about a real player: a staged event never involves a
  player outside our fleet.
- Memory of an outside player turning into threats or insults aimed at them.

## Constraints

- Rendered prompt stays within 1,300 tokens (`render.MaxTokens`); the worst
  case today is about 1,100.
- The shadow service sends nothing to the game.
- The pilot who remembers is always a persona pilot of our fleet; the
  denylist (craftsman-1, the_banker) applies. The other party may be an
  outside player (see Outside players).
- Go 1.24+, golangci-lint clean, no new dependencies (sqlite is already used).

## Approaches considered

- **A. Memory first, staged events (chosen).** Build the event record, recall
  and prompt lines now. Events come from an operator command and from a
  shadow-only stager. Real capture later writes the same records. Chosen
  because the memory can be read and judged this week, and the operator noted
  a cutoff can exclude the fictional entries when the rest goes live.
- **B. Encounters first.** Build the toll encounter in the workers, then
  memory. Real from day one, but large, touches live credits and combat
  limits, and memory arrives last.
- **C. Mine existing logs.** Derive events from gifts and battle logs. No
  pirate tolls anyone today, so it would find nothing.

## The encounter ladder (operator-approved starting point)

1. Demand: a pirate in the same system hails a merchant and names the toll.
2. Paid or refused.
3. Enforcement: on a refusal the pirate fires; the merchant flees. Ships are
   never destroyed.
4. Standing up (later): refusing, warning fellow members, shooting back.
5. Escalation (later): higher tolls, ganging up, singling out.

## Event kinds and grades

| Kind | Grade | Actor → target |
|---|---|---|
| `toll_paid` | regular | pirate took a toll from merchant |
| `toll_refused` | regular | pirate's toll was refused by merchant |
| `fired_on` | core | actor fired on and damaged target |
| `stood_ground` | core | actor shot back at / faced down target |
| `ganged_up` | core | actor, with others, cornered target |
| `warned` | core | actor warned target off a danger |
| `rescued` | core | actor got target out of trouble |
| `ship_lost` | core | target lost their ship to actor |

The actor is always the one who acted on the other; for both toll kinds
that is the pirate who made the demand, so `--actor` is the pirate.

An encounter with several pilots on a side writes one row per actor and
target pair, all sharing one `encounter` id, so every pilot involved
remembers it. Recall merges those rows into one line per pilot: the target
sees "Roland Redbeard and two others shot you up", an actor sees "You and two
others shot up Marcus". Counts (patterns and standing) count encounters, not
rows, and a toll amount is the encounter's toll repeated on each row, never
summed.

One encounter may also write more than one kind. A refusal that ends in fire is a
`toll_refused` row and a `fired_on` row sharing one `encounter` id, so the
refusal still counts in standing. When recall shows a core line, it drops the
regular line from the same encounter, and "and you let it go" is used only
when the encounter has no `fired_on` row.

The table lives in code (`pkg/persona/memory`). Adding a kind is a code
change with its templates.

## Outside players

Other players' agents may attack or help ours without being part of any
planned story (operator, 2026-12-08: one player's agents have started
attacking others). The memory allows for that:

- A party to an event may be an outside player, written `player:<game
  player id>`, with the name they were using stored on the row
  (`actor_name` / `target_name`). At least one party of every row is ours.
- Only our pilots remember. The same kinds, grades, fading, group merging
  and standing apply.
- Outside-player events are real or absent. The stager never creates one,
  and the operator command refuses `--staged` with an outside party.
- Remembering does not license hostility. The existing rule stands: no
  threat, taunt or insult is aimed at a player outside our fleet, and the
  guard that enforces it is unchanged. A remembered attack may make a pilot
  wary or cool toward that player, and may inform a move choice.
- Recall for an outside player happens when our pilot is answering that
  player's chat (the service knows the sender). Outside players merely
  present in the system are not known to the persona service today.
- In the decision log, an outside player's name inside a memory line is
  replaced by the hashed id the log already uses for outside players.
- Entering these events is by the operator command for now. Capturing them
  automatically from battle records is the natural next project and is not
  in this design.

## Creatures and hazards

A party may also be a danger of the world, not a person: `creature:<type>`
(for example `creature:molt_leviathan`) or `hazard:<type>` (for example
`hazard:radiation`), with a readable name stored on the row ("a Molt
Leviathan", "radiation"). It is only ever the actor. With the `ship_lost`
kind this lets a pilot remember "You lost your ship to a Molt Leviathan at
Kitalpha last week" or "You lost your ship to radiation at Oxbow a while
back".

In this design such a memory is entered by hand and is recalled when the
pilot is in the system where it happened. A follow-on project (not planned
here) adds the rest of the danger memory: recall when heading for the place,
losses shared across a crew ("the crew lost seven ships to leviathans"),
lines for a danger gone quiet ("nobody lost to a leviathan this week"), and
automatic capture of wildlife and POI hazard losses.

## Storage

One sqlite file, `data/personas/memory.db`, one table:

`events(id, encounter, at, kind, actor, target, actor_name, target_name, system_id, poi_id, amount, staged, source)`

- `encounter`: shared by rows from one meeting; equals `id` for a lone event.

- `actor`, `target`: fleet pilot ids, or `player:<id>` for an outside player,
  whose name at the time goes in `actor_name` / `target_name`. The actor may
  also be `creature:<type>` or `hazard:<type>`, with its name in `actor_name`. `amount`: credits, 0 when not applicable.
- `staged`: 1 for fictional entries (stager, or the command with `--staged`).
- `source`: `operator`, `stager`, later `worker`.
- Append-only. Nothing is summarised or rewritten in storage; fading is
  computed at recall time, so the numbers below can change without migration.
- The file is in WAL mode so the service and the operator command can use it
  together. Only the shadow service opens it; no other mode creates it.
- There is no purge path yet: memory.db keeps outside player ids and the names
  they used, with no retention limit. A purge is separate work.

## Recall

`Recall(pilot, present, now) []string` returns at most three lines about
pilots in `present` (the pilots in the same system, plus the sender of the
line being answered). Core lines first, then regular, newest first; at most
one regular line and at most two core lines per other pilot.

Fading (durations configurable, these are the defaults):

| Grade | Age | What is shown |
|---|---|---|
| regular | ≤ 3 days (`toll_refused`: ≤ 7) | the latest event, specific: "took a toll off you yesterday" |
| regular | ≤ 14 days | counted toward a pattern only |
| regular | older | nothing; the event no longer counts |
| core | ≤ 30 days | specific with place: "shot you up at Treasure Cache last week" |
| core | ≤ 180 days | faded: "shot you up a while back" |
| core | older | nothing |

Recall reads whole encounters: the pilot's events and every other row
sharing their `encounter` ids (`Store.Recollect`, used by both the service
and the operator command). An encounter is recalled when at least one party
on the other side is present (or, for a creature or hazard, when the pilot is
in the system where it happened). The line names the first present party in
id order, never an absent one, and "and N others" counts the whole encounter.
A rendered party or place name is cut to 40 characters.

Pattern: two or more of one kind from one pilot in 7 days adds "N times this
week"; otherwise three or more in 14 days adds "N times in the last two
weeks". A single regular event older than its specific window is not shown.

Lines are fixed templates per kind, per side (actor or target) and per stage.
No model writes them. Relative time words only: today, yesterday, N days ago,
last week, N weeks ago, a while back. Amounts appear only in the fresh stage.
Example templates (the full set is content the operator reads before enabling):

- target, `toll_paid`, fresh: "{actor} took a toll of {amount} cr off you {when}"
- actor, `toll_paid`, fresh: "You took a toll of {amount} cr off {target} {when}"
- target, `fired_on`, specific: "{actor} shot you up at {place} {when}"
- target, `fired_on`, faded: "{actor} shot you up a while back"
- actor, `toll_refused`, fresh: "{target} refused your toll {when} and you let it go"

`{place}` is the system's display name, looked up from the knowledge
database the service already opens read-only; if the lookup fails the place
is left out.

## Prompt

`render.Situation` gains `Memory []string`, rendered after the present-pilots
line:

```
What you remember of those here (true; add nothing to it):
- Roland Redbeard took a toll of 1,000 cr off you yesterday; four times this week.
- Yancy Yellowbeard shot you up at Treasure Cache a while back.
```

When a pilot has no memory lines for those present, the block is left out
entirely. If the rendered prompt is over `render.MaxTokens`, memory lines are
dropped from the end one at a time until it fits or none are left (logged
once), so memory never silences a pilot; the decision log lists only the lines
actually sent. After a memory store error, memory is skipped for one minute. Memory is supplied for every contract (speech and move choice). The rendered
prompt is already the figure guard's source, so a quoted amount passes. The
decision log records the lines shown (`memory` on the decision) and the review
page displays them beside the line.

## Standing (the score for later)

`Standing(pilot, other, now)`, `CrewStanding(pilot, crew, now)` and
`CrewVsCrew(crew, crew, now)` return counts each way: tolls paid and tolls
refused in the last 14 days, and core events in the last 180 days. Printed by
the operator command. They are computed from the event rows on demand and are
not written to the decision log: the rows carry their own times, so any past
standing can be recomputed later and no log format is fixed now. Nothing
reads standing to decide behaviour in this design.

## Staged events and the cutoff

- `memory.since` in `data/personas/config.yaml`: events before this time are
  ignored by recall and standing. Empty means no cutoff.
- Staged events are used only in shadow mode. Any other mode ignores rows
  with `staged = 1` regardless of config.
- The stager (shadow only, `memory.stage.enabled`): when an enrolled pirate
  and an enrolled merchant are docked at the same station, it may record one
  staged encounter, at most `per_day` (default 1) per pirate per UTC day and
  never twice for the same pair in a day. The outcome is drawn by a seeded
  hash of pirate, merchant and day from configured weights (default
  `toll_paid` 0.7, `toll_refused` 0.2, refusal followed by `fired_on` 0.1).
  Co-docked merchants are tried in a seeded hash order of pirate, merchant
  and day, not by id. A staged encounter is counted under "staged" in the
  pirate's daily counts but does not become its last trigger.
  The toll amount is `memory.stage.toll` (default 1000). No model is called
  and no trigger is raised; the memory shows up in whatever the pilots say next.

## Operator commands

- `persona remember --kind K --actor A --target T --system S [--poi P]
  [--amount N] [--at TIME] [--staged]`: add one event. `A` and `T` may be
  comma-separated lists for a group encounter. Refuses unknown kinds,
  unknown or denylisted pilots, and actor equal to target.
- `persona memory --pilot P [--present a,b]`: print the lines P would see
  (default present: everyone P has events with) and the standing counts.
- `persona memory --crew A --vs B`: print what crew A (pilots whose persona
  file names crew A) has done to and received from crew B.
- `persona memory --list [--pilot P]`: print raw events.
- The `memory` commands are read-only: they never create memory.db and exit 2
  when it does not exist. `--pilot` needs a persona file. `--config` defaults
  to `<root>/personas/config.yaml` when present, so `memory.since` applies as
  in the service. `remember` refuses a negative `--amount` and more than one
  outside player on a side.

## Config

```yaml
memory:
  enabled: false        # shipped off; on for the trial
  max_lines: 3
  since: ""             # RFC 3339; events before it are ignored
  stage: {enabled: false, per_day: 1, toll: 1000}
```

Fading durations and stager weights have defaults in code and may be
overridden under `memory:`.

## Testing

- Recall: table tests with a fixed `now` covering each grade and stage, the
  two pattern rules, the line caps, both sides of an event, the cutoff, and
  staged rows ignored outside shadow.
- Store: in-memory sqlite, append and query.
- Stager: deterministic outcome for a fixed pair and day; daily caps.
- Render: memory block placement; the cohort budget test with three
  worst-case lines stays within `MaxTokens`.
- No test output contains a calendar date in a memory line.

## Left to the builder

- Exact schema types and indexes, package layout inside `pkg/persona/memory`.
- Wording of the remaining templates, following the examples; the operator
  reads the full set before `memory.enabled` is turned on.
- How the review page lays out the memory lines.

## Calls made without the operator (to check)

- Only the pilots involved remember an event; no witnesses. Group
  encounters are one row per pair; the stager itself only stages one pirate
  against one merchant.
- The stager's outcome is scripted by weights, not chosen by a model, and it
  raises no trigger of its own.
- Memory also feeds move choices, not only speech.
- A refused toll stays specific for 7 days (other regular events 3); all
  regular events stop counting at 14 days.
- The actor on both toll kinds is the pirate; a refusal that ends in fire
  is two rows under one encounter.
- Standing is computed on demand and not logged.
- Invented history is held back by the prompt wording only ("true; add
  nothing to it"); there is no guard rule for it. The review page labels are
  how it gets caught. A guard would be separate work.
- Events are never deleted from storage; fading is a view.
