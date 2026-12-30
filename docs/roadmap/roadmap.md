# Clarity roadmap

## IDs

Each proposal has an ID, each numbered step or phase in it `<ID>-<n>`, for example `TRACE-1`. Use them in docs, commits
and tasks to refer to an item. A finished proposal is removed from the roadmap, git history keeps it.

## Proposed improvements

| ID      | Proposal                            | Goal                                                                                        |
|---------|-------------------------------------|---------------------------------------------------------------------------------------------|
| TRACE   | [Trace of a task](trace.md)         | Show how a task was implemented: subagents, decisions, where the time and cost went.        |
| BENCH   | [Benchmarks](benchmarks.md)         | Compare outcome, time and cost of fixed tasks across Clarity revisions, prompts and models. |
| BACKEND | [Agent backends](agent-backends.md) | Let users run Claude, Codex or another agent behind one interface.                          |

They are related: the trace feeds benchmarks, and backends make benchmarks cheap. Each ships separately.
