[Roadmap](roadmap.md)

# ORCH: Move routine orchestration into the core

**Status** — Proposed. Nothing measured yet, no step started.

Some tasks take longer and cost more than expected. One hypothesis is that Claude spends repeated turns reading card
files, checking dependencies and reconstructing progress after interruptions. Measure that overhead first. If it is
substantial, move those decisions into a scheduler in the Go core and keep Claude responsible for planning,
implementation and review.

## Where work may repeat

[The runner](../../cli/internal/runner/runner.go) starts or resumes one Claude session per task.
[The orchestrator prompt](../../cli/internal/runner/orchestrator.md) asks that session to plan the work, pick ready
cards, create their branches and worktrees, launch subagents, review their output, merge them into the task branch
and keep the card files up to date.

Consider three independent cards running in parallel. When the user stops one, `stopSubTask` marks it in
`stoppedSubTasks` and stops the whole session with the reason `restart`. The runner starts it again, and the
orchestrator launches new subagents for the other two cards, which first have to find out what they already did in
their worktrees. Deleting a card interrupts the session the same way.

There are other plausible causes of slow runs. Each worker may run a full test suite, parallel builds can compete for
local resources, and a difficult change may need several attempts. Independent sessions also have a cost if every
worker has to read the same context. Measure these separately before expanding the change.

## Already addressed in the prompt

`orchestrator.md` already targets some of the repeated work, without a scheduler:

- The orchestrator reuses passing checks for the same commit and runs only targeted checks on review, never the full
  suite again.
- A subagent of a card worked on before is told what is already done and verified.
- Subagent limits: targeted tests during the work, one full-suite run before the commit, at most 3 verification
  attempts, short handoffs.
- Stopped cards keep their branch and worktree, the restarted session starts new subagents in the existing worktrees.

Any scheduler has to beat this baseline, not the state before these rules.

## Establish a baseline

Use the runs of [BENCH](benchmarks.md): one card, a dependency chain, independent cards and a stop during parallel
work, repeated from the same revision with the same model, brief and verification. Record the resulting card count and
any differences in scope.

| Measure                      | Source                                                                                                                                                                             |
|------------------------------|------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| Total reported cost per task | [ReadCost](../../cli/internal/agentlog/agentlog.go) takes the latest reported total per session. Flag interrupted sessions with missing totals. Avoid counting nested usage twice. |
| Active elapsed time          | Run intervals in [events.jsonl](../../cli/internal/events/events.go), `SpentMs` in [result](../../cli/internal/result/result.go). Report user wait time separately. Parallel cards overlap. |
| Coordination work            | Orchestrator turns from the [TRACE](trace.md) spans, classified as planning, scheduling, recovery or review, with their tokens. Parent turns alone do not establish wasted time.    |
| Repeated work                | Session restarts caused by stops and deletions, repeated checks on unchanged commits, delays between a dependency finishing and its successor starting, test durations.             |

Compare median cost and active elapsed time, show the range, and include failed runs. If test execution dominates,
investigate verification and concurrency before replacing the scheduler.

## Proposed division of work

Clarity means the Go core.

| Responsibility                                            | Today                           | Proposed |
|-----------------------------------------------------------|---------------------------------|----------|
| Understand requirements, produce the spec                 | Claude                          | Claude   |
| Split the work into cards, identify dependencies, overlap | Claude                          | Claude   |
| Decide which cards the user started in manual mode        | Clarity (`StartDecisions`)      | Clarity  |
| Validate dependencies and determine which cards are ready | Claude                          | Clarity  |
| Schedule parallel work by priority and mode               | Claude                          | Clarity  |
| Enforce a concurrency limit across projects               | No limit                        | Clarity  |
| Create sub-task branches and worktrees                    | Claude                          | Clarity  |
| Implement changes and run checks                          | Claude                          | Claude   |
| Review diffs and verification results                     | Claude                          | Claude   |
| Resolve merge conflicts                                   | Claude                          | Claude   |
| Merge clean sub-task branches into the task branch        | Claude                          | Clarity  |
| Task branch, final merge, feature branch, pull request    | Clarity (`taskbranch`)          | Clarity  |
| Decide whether a change needs human review                | Claude                          | Claude   |
| Enforce per-card review requirements                      | Claude                          | Clarity  |
| Persist card state transitions                            | Claude                          | Clarity  |
| Stop, resume and retry individual workers                 | Clarity marks, session restarts | Clarity  |
| Interpret user feedback and replan affected work          | Claude                          | Claude   |

For each active card, the runner would track a separate `claude` process, session and log. It would reject missing
dependencies and cycles, enforce manual starts and stops, and serialize merges into each task branch. Before marking a
merged card done, it would verify that the task branch contains its commits. Workers would report commit IDs, checks,
unresolved questions and any need for review.

Keep the existing board and file formats where possible. Transfer ownership of card writes to the core for tasks
using the new scheduler. Workers return structured results. The core checks each result against the current attempt
and Git state before applying it. A late result must never revive a stopped or deleted card.

Start independent cards together only when the plan indicates they can safely overlap. Run uncertain cases
sequentially. If an answer changes shared assumptions, pause affected work and ask the planner to reassess the plan
before continuing.

## Incremental rollout

1. **ORCH-1 Measure existing runs.** Capture the baseline above from BENCH runs and their traces and identify the most
   expensive repeated operations. Stop here if coordination is not significant.
2. **ORCH-2 Test scheduling without changing execution.** Write a pure Go function in `runner` that selects eligible
   cards from persisted state. Compare its choices with recorded runs. Cover manual mode, pending answers, stopped
   dependencies, deletions and invalid graphs with Go tests on `fakeclaude`.
3. **ORCH-3 Pilot independent workers on new tasks.** Keep existing tasks on their original execution path. Give the
   pilot exclusive ownership of scheduling, card writes and worktree operations. Reuse the runner and
   [taskbranch](../../cli/internal/taskbranch/taskbranch.go). Keep the planner available for questions and replanning.
   Preserve the existing review gates.
4. **ORCH-4 Exercise recovery.** Stop one of three workers and verify that the other two keep their sessions. Kill the
   core after a commit and again after a merge but before the card update. Reconcile persisted state with Git and
   verify that no commit, merge or user reply is applied twice.
5. **ORCH-5 Compare results before expanding.** Look for lower total cost and shorter active runs on multi-card tasks
   without a material single-card regression. Require equivalent verification, preserved user edits and no skipped
   approvals. Keep the existing path if the added coordination costs outweigh the savings.

## Tool choice

Stay with the `claude` CLI and the Go standard library. Workers can return structured results through `--json-schema`
or a result file in the worktree, which the core validates. If several backends exist by then, use the runner interface
of [BACKEND](agent-backends.md) instead of calling `claude` directly. A worker lifecycle with explicit states and Go
tests on `fakeclaude` should be enough. Add a workflow engine only if durable checkpoints or replay become necessary,
and first decide how its checkpoints would coexist with Clarity's files and Git.
