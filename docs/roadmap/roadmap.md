# Clarity roadmap

## IDs

Each proposal has an ID, each numbered step or phase in it `<ID>-<n>`, for example `CLI-5`. Use them in docs, commits
and tasks to refer to an item. IDs never change or get reused, even when an item is dropped or reordered.

## Proposed improvements

| ID      | Proposal                                                    | Goal                                                                                          | First step                                                                 |
|---------|-------------------------------------------------------------|-----------------------------------------------------------------------------------------------|----------------------------------------------------------------------------|
| ORCH    | [Move routine orchestration into the app](orchestration.md) | Reduce the cost and duration of multi-card tasks and let users stop one worker independently. | Measure how much time and model usage goes into coordination and recovery. |
| CLI     | [Move the orchestration core into a Go CLI](cli.md)         | Test and benchmark orchestration without the UI, run it headless in a container.              | Port the read-only core and compare its output with the JS core.            |
| TRACE   | [Trace of a task](trace.md)                                 | Show how a task was implemented: subagents, decisions, where the time and cost went.          | `clarity trace <task>` building `trace.json` from existing logs.           |
| BENCH   | [Benchmarks](benchmarks.md)                                 | Compare outcome, time and cost of fixed tasks across Clarity revisions, prompts and models.   | Run one fixed task in a container on CI and store its trace.               |
| BACKEND | [Agent backends](agent-backends.md)                         | Let users run Claude, Codex or another agent behind one interface.                            | Normalize the event stream of `claude` behind a runner interface.          |

The last three are related: the trace feeds benchmarks, and backends make benchmarks cheap. Each ships separately.
