# Hunt model: from decision records to a trained local model

Date: 2026-12-04
Status: approved 2026-12-04 (operator answered the open decisions)
Follows: `2026-11-21-hunt-decision-capture-design.md` (the capture design)

## Intent

The capture design made the hunt fleet write decision records. This design
covers what comes after: turning those records into a dataset, holding part of
it back, measuring baselines, fine-tuning a small local model, and putting it
behind the decision seam. The model is worth having only if it makes the
hunt's judgment calls **better than the rules do**; a copy of the rules is not
a result.

## Where the data stands (2026-12-04)

- 25,991 decision records and about 8,000 sorties from seven hunters. About
  4,100 decisions predate the training cutoff (2026-11-24 16:27 PT) and stay
  excluded.
- Every decision so far is the rule's pick (`source: rule`, epsilon 0):

  | Kind | Records | Chosen |
  |---|---|---|
  | `provision` | 7,960 | `reloads_2` in all but 3 |
  | `return` | 9,771 | `continue` in all but 21 |
  | `target` | 8,260 | always the rule's pick; 5,038 offered 2 or more admissible creatures |

- `ground`, `range` and `job` are not captured (capture phases 3 to 5 are
  partly done: `target` is behind the seam, without exploration).
- The dataset tool (capture phase 6) is not built.
- Exploration for `provision` (0.15), `return` (0.05) and `target` (0.15) is
  set in the hunt fleet yaml for the seven hunters (2026-12-04). It takes
  effect when the hunt overmind is restarted on a current binary: the running
  one predates the `hunt_explore` field and ignores it. Records before that carry no information
  about alternatives.

## Goals

1. A dataset in which each decision is scored against the outcome it
   controls, with enough explored (non-rule) choices to compare options.
2. A hold-back set fixed before any training and never tuned against.
3. An eval harness and baselines that exist before the first fine-tune, so
   the fine-tune is judged against something.
4. A fine-tuned model that runs on the operator's machine and answers a
   decision in well under one game tick.
5. A staged path to live use: shadow, then one hunter.

## Non-goals

- A model that plays the whole game or issues raw commands. It picks one
  option id from a list the worker built.
- Replacing the hard gates. Danger score, hull floor, policed-only routes and
  the rest stay in code and filter options before the model sees them.
- The `range` decision in the first model (operator: later).

## Anti-goals

- **Training on rule-only data and calling it a model.** Agreement with the
  rules is a sanity check, never the success measure.
- **Leaking the hold-back set.** No prompt wording, filter threshold or
  hyperparameter is chosen by looking at hold-back results.
- **Losing ships to the model.** A model pick outside the offered options, or
  a malformed answer, falls back to the rule's pick.

## Constraints

- Hardware: one RTX 2000 Ada (16 GB VRAM), 32 GB RAM, 8 cores. `ollama` is
  installed; no PyTorch environment yet. The hunt fleet and every other fleet
  run on the same machine, so training must not starve them.
- A 16 GB card fits QLoRA (4-bit base, LoRA adapters) for models up to roughly
  7 to 8 B parameters, and full-precision LoRA only for 1 to 3 B models.
- Seven hunters produce about 3,000 to 5,000 decisions a day. At 0.15
  exploration that is a few hundred explored decisions a day, most of them
  `provision`.
- Game facts (creature stats, drop odds, fuel prices) change with server
  versions. They go in the prompt from the fact tables, not into the weights.

## Approaches considered

1. **Behaviour cloning of the rules.** Train on what the rules chose. Cheap
   and possible today, but the best outcome is the rules at higher cost.
   Dropped as a goal; kept as a pipeline smoke test.
2. **Outcome-filtered cloning (recommended).** Explore, score every decision
   by its outcome, and train on the choices that scored well in comparable
   states. Standard, simple, and uses the records as designed. Needs explored
   data, so it waits on volume.
3. **Tabular model on option features.** Each decision is a short list of
   options with numeric features. A gradient-boosted or logistic model per
   decision kind predicts the outcome score and picks the best. Trains in
   seconds, runs in microseconds, and needs no GPU. Kept as a **required
   baseline**: if it matches the fine-tuned LLM, the LLM has to earn its place
   some other way (free-text context, new decision kinds without new feature
   code).

The plan is approach 2 judged against approach 3 and the rules.

## Design

### Stage A: more and better records (fleet work)

- Exploration on for `provision`, `return` and `target` (configured 2026-12-04;
  live after the hunt overmind restart).
- `job` behind the seam with exploration (capture phase 5). This is the
  decision that drives profit: the fleet has been net negative on every
  measured window, mostly on fuel against small rewards.
- `ground` behind the seam with exploration, bounded by extra jumps (capture
  phase 3 remainder).
- `target` explores only among creatures that pass the quarry and danger
  gates; refused creatures are recorded and never picked.

### Stage B: dataset tool (`cmd/tools/hunt-dataset`, capture phase 6)

As the capture design specifies: fact tables, scored decisions, chat-format
training examples with scores as side columns, and a coverage report. Added
here:

- Each example carries `sortie_id`, hunter, date, decision kind, `source`
  (rule or explore), the probability the choice was made with, and the split
  it belongs to.
- The tool is deterministic: the same records give the same files.
- Pre-cutoff records and sorties marked `corrected` are handled explicitly
  (excluded, or relabelled as recorded).

### Stage C: hold-back

- Split **by sortie**, never by step.
- **Time hold-back**: the most recent whole days at freeze time (suggested:
  the last 20% of sorties by start time). This is the main test set; it
  measures what matters, which is behaviour on days the model has not seen.
- **Hunter hold-back** (optional): one hunter's sorties kept out entirely, to
  see whether the model generalises across ships and fits. With seven
  near-identical Gauntlets this adds little until hulls diverge.
- A small **validation** slice taken from the training period, by sortie, for
  early stopping and prompt choices.
- Assignment is by a hash of `sortie_id` plus a date boundary written to a
  manifest file, so re-running the tool never moves a sortie between splits.
  New records after the freeze go to training or to a later, separate test
  set; the frozen one does not grow.

### Stage D: eval harness and baselines

Metrics, per decision kind:

- **Valid-output rate**: the answer is one of the offered option ids.
- **Rule agreement**: sanity check only.
- **Outcome score on explored decisions**: for decisions where the logged
  choice was random with a known probability, an inverse-propensity estimate
  of the score the policy would have earned. This is the headline number.
- **Regret against the best-scoring option** in states where several options
  were tried in comparable conditions.
- Latency per decision.

Baselines, all run on the frozen hold-back before any fine-tune:

1. The rules.
2. Uniform random among explorable options.
3. The tabular model (approach 3).
4. An untuned small model given the state, options and fact tables.

### Stage E: base model and runtime

- Candidates: instruct models in the 1 to 4 B range with permissive licences
  that `ollama` can serve from a GGUF with a LoRA adapter merged in. Exact
  choice is made in this stage from a short bake-off on baseline 4.
- Serving: `ollama` (already installed) behind a `Decider` implementation
  that sends the same chat-format prompt the dataset tool writes and
  constrains the answer to the offered option ids.
- Training environment: a Python venv with PyTorch, `peft`, `transformers`
  and `bitsandbytes`, outside the Go repo's build.

### Stage F: QLoRA fine-tune

- 4-bit base, LoRA on attention and MLP projections, rank 8 to 16 to start.
- Train on examples filtered to choices that scored at or above the rule's
  typical score in comparable states; the filter threshold is chosen on
  validation, never on hold-back.
- One adapter for all decision kinds first; per-kind adapters only if one
  kind drags the others down.
- Every run records the dataset manifest hash, base model, hyperparameters
  and hold-back results in one file per run.

### Stage G: shadow, then live

- **Shadow**: the model `Decider` runs beside the rules on every hunter; its
  pick is recorded on the decision record and never acted on.
- **One hunter live**: the model decides for one hunter, kind by kind,
  starting with the lowest-risk kind. Gates unchanged; rule fallback on any
  invalid answer or timeout.
- Promotion needs the hold-back headline number above the rules and the
  tabular baseline, and a live window with no loss and P&L not worse than the
  other hunters.

## Order of work

1. Stage A exploration (configured) and Stage B dataset tool, in parallel with
   Stage A's `job` and `ground` capture.
2. Stage C freeze, once the coverage report shows explored decisions in every
   kind that will be trained.
3. Stage D baselines.
4. Stages E and F.
5. Stage G.

Stages B to D need no GPU and can start now on the rule-only data to shake
out the pipeline; their numbers are not meaningful until explored data exists.

## Operator decisions (2026-12-04)

1. **Explore `target`: yes.** Among creatures that pass the quarry and danger
   gates only, at 0.15. Configured 2026-12-04.
2. **`return` exploration stays at 0.05.** The extra fuel is accepted while
   the fleet is learning what works.
3. **`range` is out** of the first model; revisit later.
4. **Freeze floor: 500 explored decisions per trained kind**, as a starting
   point.
5. **A tabular model may go to production** if it matches the fine-tune.

## Left to the builder

- The exact score formula per decision kind, starting from the capture
  design's "scored decisions" list.
- What "comparable states" means for the filter and the regret metric
  (bucketing by species, hull fraction, jumps and so on).
- Prompt wording and how fact tables are trimmed to fit a small context.
