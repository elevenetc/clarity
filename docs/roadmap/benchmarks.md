[Roadmap](roadmap.md)

# BENCH: Benchmarks

**Status** — Proposed. Depends on the [trace](trace.md).

Measure how changes to Clarity, prompts or models affect the outcome, time and cost of real tasks.

## Main points

- Run headless in a container on CI with the [Go CLI](cli.md): a fixed project revision, a fixed task, then store
  the [trace](trace.md) of the run.
- Each benchmark task has a pass or fail check, such as a test script. Without it, fewer tokens can simply mean
  less work done.
- Runs are not deterministic. Run each case several times and compare medians and ranges, not single runs.
- Compare success rate, active elapsed time, tokens, cost, number of subagents, tool calls, failed test runs and
  reopened sub-tasks.
- Keep results with the Clarity revision, model and settings, so two runs can be compared later.
- Allow a [local or other model](agent-backends.md) in place of Claude to keep runs cheap.
- `fakeclaude` stays for tests of Clarity itself, not for benchmarks.
