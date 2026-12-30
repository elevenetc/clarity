[Roadmap](roadmap.md)

# BENCH: Benchmarks

**Status** — Proposed. Builds on the [trace](../../cli/internal/trace/trace.go) of a task.

Measure how changes to Clarity, prompts or models affect the outcome, time and cost of real tasks.

## Main points

- Run headless on CI with [`clarity run`](../../cli/README.md): a fixed project revision, a fixed task, then store the
  [trace](../../cli/internal/trace/trace.go) of the run, `clarity trace <task>`. Add a container image with `git`, `claude` and `clarity` when the first CI run needs it.
- Start with a fixture repository and briefs for one sub-task, a dependency chain, parallel sub-tasks and a stop during
  parallel work. A script runs each brief several times with `clarity run --until merged --json`, collects
  `clarity results` and writes `baseline.json`. Runs before and after commit `8466ef3`, where the core
  took over scheduling and merging sub-tasks from the planner, show whether it pays off.
- Each benchmark task has a pass or fail check, such as a test script. Without it, fewer tokens can simply mean less
  work done.
- Runs are not deterministic. Run each case several times and compare medians and ranges, not single runs.
- Compare success rate, active elapsed time, tokens, cost, number of subagents, tool calls, failed test runs and
  reopened sub-tasks.
- Keep results with the Clarity revision, model and settings, so two runs can be compared later.
- Allow a [local or other model](agent-backends.md) in place of Claude to keep runs cheap.
- `fakeclaude` stays for tests of Clarity itself, not for benchmarks.
