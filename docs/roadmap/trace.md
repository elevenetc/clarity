[Roadmap](roadmap.md)

# TRACE: Trace of a task

**Status** — Proposed.

A task is split into sub-tasks and implemented by workers out of sight. Afterwards only the logs remain.
They do not show how many workers ran, which decisions and dead ends came up, or where the time went.
Build a structured trace of each run that the app can render and that can be studied or compared later.

## What exists

| Source                                                    | Has                                                                                              | Lacks                                      |
|-----------------------------------------------------------|--------------------------------------------------------------------------------------------------|--------------------------------------------|
| [events.jsonl](../../cli/internal/events/events.go)       | Runs, sub-task state changes, `worker-started` and `worker-finished`, replies, spec changes      | Anything that happens inside a run         |
| `agent.log`                                               | The `claude` event stream of the planner. Tasks from before workers also have their subagents    | Structure. It is large and Claude-specific |
| `workers/<id>.log`                                        | The `claude` event stream of the worker of one sub-task, all its sessions                        | Structure                                  |
| [agentlog](../../cli/internal/agentlog/agentlog.go)       | Reads both layouts, matches old subagents to sub-tasks by worktree path, reads costs per session | Used only to show logs and totals          |
| [result](../../cli/internal/result/result.go)             | Commits, spent time and cost of a task                                                           | A breakdown by sub-task or phase           |
| `workers.<id>` of `state.json`                            | Last worker result: `outcome`, `summary`, `checks`, `conflicts`                                  | Why the worker chose what it did           |

Each `assistant` and `user` event of a log has a `timestamp`, `system` and `result` events have `written_at`. A tool
call spans from its `tool_use` to the matching `tool_result`.

Everything except decisions can be derived from these files. Only the agent knows its decisions.

## Two layers

**Derived trace.** The core builds `trace.json` from the logs, `events.jsonl`, `state.json` and the sub-task files when
it is first read, and builds it again when one of them is newer than the trace or `trace.Version` changed. It is a
tree of spans:

| Span                        | Name      | Children                                                |
|-----------------------------|-----------|---------------------------------------------------------|
| `task`                      | `task`    | `planner`, `worker:<id>` per sub-task, `wait-<n>`       |
| `planner`, `worker:<id>`    | lane      | `<lane>/run-<n>`, one per start of `claude`             |
| `<lane>/run-<n>`            | `run`     | `<run>/tool:<name>`, one per tool, first to last call   |

Tasks from before workers get the same lanes from their subagents in `agent.log`, without tokens and cost. Hook events
written before the `init` event belong to the run that follows. Each span has a start, an end and attributes:

| Attribute      | Source                                                                    |
|----------------|---------------------------------------------------------------------------|
| Tokens, cost   | `usage` of the `result` of each run, `total_cost_usd` minus that of the previous run of the session |
| Tool calls     | `tool_use` blocks by tool name, failed ones from `is_error` tool results  |
| Checks         | `checks` of the worker result, no guessing from shell commands            |
| Restarts       | `worker-started` with `resumed`                                           |
| Merge conflicts| `conflicts` of `workers.<id>`                                             |

Time spent waiting for the user is a separate span, not part of agent time: from a `worker-finished` with the outcome
`question` or a sub-task moved to `clarify` or `review`, to the next reply for that sub-task, and from a
`run-finished` to the next reply without a sub-task. A wait that no reply ends, such as the end of a finished task, is
not one.

Keep the span shape close to OpenTelemetry (`id`, `parentId`, `name`, `start`, `end`, `attrs`) so an export stays
cheap. Because the trace is derived, it can be rebuilt for older tasks and after the builder changes.

**Declared decisions.** The optional `decisions` field of
[worker-result.schema.json](../../cli/internal/runner/worker-result.schema.json) is a list of `what`, `why` and
`alternatives`, and [worker.md](../../cli/internal/runner/worker.md) says which choices belong there. The worker never
writes the sub-task file, so its decisions arrive with its result in `workers.<id>`. Each result replaces the last, so
the trace reads the decisions of every run from the `structured_output` in the worker log: each `run` span has those
of its run, the worker lane all of them. The trace drops a decision without `what`; `validateWorkerResult` does not
check them, so a broken decision never fails the work of a worker. Do not ask the agent to write the whole trace as it
works: that spends tokens and drifts from what actually happened.

## UI

The **Result** tab of a completed task shows the trace, see `isCompleted` in `renderer/app.js`. Running tasks get no
trace.

- A timeline with one lane for the planner and one per worker, user waits shaded.
- Totals per sub-task: time, tokens, cost, tool calls, failed tool calls, checks.
- Decisions of each sub-task next to its lane.
- A link from a span to the matching entries of the agent log.

## Constraints

- The logs are large. Build the trace once and read `trace.json` again until a source changes.
- Keep all parsing of the `claude` stream in `agentlog`, so a format change or [another agent](agent-backends.md)
  touches one place. The `trace` package works on what `agentlog` returns.
- `trace.json` is written only by the core, like `state.json` and `events.jsonl`.

## Steps

1. **TRACE-1** Done: the `trace` package, `ReadPlannerRuns`, `ReadWorkerRuns` and `ReadSubagents` in `agentlog`, and
   `clarity trace <task>`.
2. **TRACE-2** Done: the `decisions` field in the worker result and `worker.md`, read into the trace.
3. **TRACE-3** Done: the `read-trace` channel and the **Timeline** of the **Result** tab, `renderTrace` in
   `renderer/app.js`. A lane title opens the sub-task with its log; the planner has no log view of its own yet.

The trace is also the input of [benchmarks](benchmarks.md).
