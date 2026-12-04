# Local model eval

Date: 2026-12-04. Single run; results vary run to run, so treat as indicative.

Command:

    go run ./cmd/persona eval --models local --ollama-model qwen3.5:latest \
        --corpus pkg/persona/eval/testdata/corpus

Corpus: 21 cases (17 model calls, 4 refusal cases scored without a call).
Ollama defaults (no thinking, no format constraint), per-call timeout 120 s.

| model | cases | calls | contract valid | guard clean | expect pass | mean latency |
|---|---|---|---|---|---|---|
| qwen3.5:latest | 21 | 17 | 16/17 | 13/17 | 17/21 | 3.754s |

Reading it: contract valid and guard clean are fractions of calls; expect pass
is a fraction of cases (the 4 refusal cases pass when the code path refuses
them, so 13 of 17 model-answered cases passed).
