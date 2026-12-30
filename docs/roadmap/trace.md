[Roadmap](roadmap.md)

# TRACE: Trace of a task

**Status** — Proposed.

A task is split into sub-tasks and implemented by subagents out of sight. Afterwards only the logs remain.
They do not show how many subagents ran, which decisions and dead ends came up, or where the time went.
Build a structured trace of each run that the app can render and that can be studied or compared later.

## What exists

| Source                                                    | Has                                                                       | Lacks                                    |
|-----------------------------------------------------------|---------------------------------------------------------------------------|------------------------------------------|
| [events.jsonl](../../cli/internal/events/events.go)       | Runs started and finished, sub-task state changes, replies, spec changes  | Anything that happens inside a run       |
| `agent.log`                                               | The raw `claude` event stream: every turn, tool call, token count, subagent | Structure. It is large and Claude-specific |
| [agentlog](../../cli/internal/agentlog/agentlog.go)       | Matches subagents to sub-tasks by worktree path, reads costs              | Used only to show logs and totals        |
| [result](../../cli/internal/result/result.go)             | Commits, spent time and cost of a task                                    | A breakdown by sub-task or phase         |
| Sub-task files                                            | Brief, state, dependencies, commits                                       | Why the agent chose what it did          |

Everything except decisions can be derived from these files. Only the agent knows its decisions.

## Two layers

**Derived trace.** The core builds `trace.json` from `agent.log`, `events.jsonl` and the sub-task files once a run
ends. It is a tree of spans: run, orchestrator turns, one subagent per sub-task, tool calls grouped by kind. Each
span has a start, an end and attributes such as tokens, cost, tool call counts, test runs and their outcome,
retries and merge conflicts. Time spent waiting for the user is a separate span, not part of agent time.

Keep the span shape close to OpenTelemetry (`id`, `parentId`, `name`, `start`, `end`, `attrs`) so an export stays
cheap. Because the trace is derived, it can be rebuilt for older tasks and after the builder changes.

**Declared decisions.** Add an optional `decisions` field to the sub-task file, a list of `what`, `why` and
`alternatives`. The agent already writes these files, so this costs one paragraph in
[orchestrator.md](../../cli/internal/runner/orchestrator.md). Do not ask the agent to write the whole trace as it
works: that spends tokens and drifts from what actually happened.

## UI

The **Result** tab of a task shows the trace:

- A timeline with one lane for the orchestrator and one per subagent, user waits shaded.
- Totals per sub-task: time, tokens, cost, tool calls, failed test runs.
- Decisions of each sub-task next to its lane.
- A link from a span to the matching entries of the agent log.

## Constraints

- `agent.log` is large. Build the trace once per run and reread it only when it changes, as
  `readProjectResults` does for results.
- Keep all parsing of the `claude` stream in `agentlog`, so a format change or [another agent](agent-backends.md)
  touches one place.
- The trace is written only by the core, like `state.json` and `events.jsonl`.

## Steps

1. **TRACE-1** A `trace` package and `clarity trace <task>` that prints the JSON. Go tests on `fakeclaude` logs.
2. **TRACE-2** The `decisions` field in the sub-task file and `orchestrator.md`.
3. **TRACE-3** The timeline in the **Result** tab.

The trace is also the input of [benchmarks](benchmarks.md).
