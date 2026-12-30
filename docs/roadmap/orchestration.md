[Roadmap](roadmap.md)

# ORCH: Move routine orchestration into the core

**Status** — ORCH-2 done: `StartWorker` and `StopWorker` run one worker per sub-task, nothing calls them yet. Next: ORCH-3.

Claude decides today which sub-tasks are ready, creates their worktrees, merges them and writes their state. Stopping
one sub-task restarts the whole session. Move those routine decisions into a scheduler in the Go core and keep Claude
responsible for planning, implementation and review. The aim: stopping one sub-task leaves the others running, and fewer
turns are spent on bookkeeping and on reconstructing progress after interruptions.

## Where work repeats

[The runner](../../cli/internal/runner/runner.go) starts or resumes one Claude session per task.
[The orchestrator prompt](../../cli/internal/runner/orchestrator.md) asks that session to plan the work, pick ready
sub-tasks, create their branches and worktrees, launch subagents, review their output, merge them into the task branch
and keep the sub-task files up to date.

Consider three independent sub-tasks running in parallel. When the user stops one, `stopSubTask` marks it in
`stoppedSubTasks` and stops the whole session with the reason `restart`. The runner starts it again, and the
orchestrator launches new subagents for the other two sub-tasks, which first have to find out what they already did in
their worktrees. Deleting a sub-task interrupts the session the same way.

## Already addressed in the prompt

`orchestrator.md` already targets some of the repeated work, without a scheduler:

- The orchestrator reuses passing checks for the same commit and runs only targeted checks on review, never the full
  suite again.
- A subagent of a sub-task worked on before is told what is already done and verified.
- Subagent limits: targeted tests during the work, one full-suite run before the commit, at most 3 verification
  attempts, short handoffs.
- Stopped sub-tasks keep their branch and worktree, the restarted session starts new subagents in the existing
  worktrees.

A scheduler has to beat these rules, not the state before them.

## Proposed division of work

Clarity means the Go core.

| Responsibility                                                | Today                           | Proposed |
|---------------------------------------------------------------|---------------------------------|----------|
| Understand requirements, produce the spec                     | Claude                          | Claude   |
| Split the work into sub-tasks, identify dependencies, overlap | Claude                          | Claude   |
| Decide which sub-tasks the user started in manual mode        | Clarity (`StartDecisions`)      | Clarity  |
| Validate dependencies and determine which sub-tasks are ready | Claude                          | Clarity  |
| Schedule parallel work by priority and mode                   | Claude                          | Clarity  |
| Enforce a concurrency limit across projects                   | No limit                        | Clarity  |
| Create sub-task branches and worktrees                        | Claude                          | Clarity  |
| Implement changes and run checks                              | Claude                          | Claude   |
| Review diffs and verification results                         | Claude                          | Claude   |
| Resolve merge conflicts                                       | Claude                          | Claude   |
| Merge clean sub-task branches into the task branch            | Claude                          | Clarity  |
| Task branch, final merge, feature branch, pull request        | Clarity (`taskbranch`)          | Clarity  |
| Decide whether a change needs human review                    | Claude                          | Claude   |
| Enforce per-sub-task review requirements                      | Claude                          | Clarity  |
| Persist sub-task state transitions                            | Claude                          | Clarity  |
| Stop, resume and retry individual workers                     | Clarity marks, session restarts | Clarity  |
| Interpret user feedback and replan affected work              | Claude                          | Claude   |

For each active sub-task, the runner would track a separate `claude` process, session and log. It would reject missing
dependencies and cycles, enforce manual starts and stops, and serialize merges into each task branch. Before marking a
merged sub-task done, it would verify that the task branch contains its commits. Workers would report commit IDs,
checks, unresolved questions and any need for review.

Keep the existing board and file formats where possible, but break them where that is simpler: there is no need to keep
older tasks or `state.json` working. Workers return structured results. The core checks each result against the current
attempt and Git state before applying it. A late result must never revive a stopped or deleted sub-task.

## Decisions

| Question                                      | Decision                                                                                                                                          |
|-----------------------------------------------|---------------------------------------------------------------------------------------------------------------------------------------------------|
| Who reviews the diff of a worker              | The worker verifies its own change and reports `needsReview`. The core trusts the result, the user can still require review of every sub-task.    |
| How the core knows sub-tasks must not overlap | The planner writes `exclusiveWith: [slugs]` into the sub-task file. Exclusive sub-tasks never have workers at the same time, in either direction. |
| Planner and workers at the same time          | Allowed. The planner edits only `todo` and `clarify` sub-tasks. If it moves a running sub-task to `clarify`, the core stops that worker.          |
| Concurrency limit                             | `maxWorkers` in the settings, default 3, per process: the app and a `clarity run` in a terminal do not share it.                                  |

Replies `start`, `resume`, `approve` and `changes` go to the core and the worker of the sub-task. Only `answer` and
`clarify-again` start the planner.

## Incremental rollout

1. **ORCH-1 Pick sub-tasks.** Done. [schedule](../../cli/internal/schedule/schedule.go): `Ready` picks the sub-tasks
   that get a worker, sub-tasks in progress first, then by priority, within the free slots. It respects the mode,
   stopped sub-tasks, dependencies and `exclusiveWith`. `Problems` reports missing dependencies and cycles, which block
   a sub-task.
2. **ORCH-2 Worker process.** Done. [worker.go](../../cli/internal/runner/worker.go): `StartWorker` runs one `claude`
   per sub-task in its worktree, logs to `workers/<id>.log` and records the session, status and result in
   `workers.<id>` of `state.json`. A worker that ran before resumes its session. [worker.md](../../cli/internal/runner/worker.md)
   is its prompt, the subagent limits moved to `limits.md`, shared with `orchestrator.md`. The result comes through
   `--json-schema` (`structured_output` of the `result` event): `committed`, `nothing-to-build`, `question` or `waiting`,
   with commits, checks and `needsReview`. `fakeclaude` follows `script-<worktree>.json` for a worker.
3. **ORCH-3 Core phase 2.** The planner session ends after phase 1 and writes `exclusiveWith`. The core runs the loop:
   schedule, create branch and worktree, spawn workers, apply results. On a result it merges the task branch into the
   sub-task branch, resumes the worker on a conflict, then merges into the task branch, checks that its commits are
   there and writes `done` and `commits`. The core writes `in_progress`, `review` and `done`, the planner the rest.
   Replace the current phase 2 for all tasks.
4. **ORCH-4 Replies, stop and delete per worker.** `start`, `resume`, `approve` and `changes` without the planner.
   Stopping or deleting a sub-task kills only its worker. Events per worker, `agentlog`, `result` and the costs read the
   worker logs, `EVENT_ENTRIES` in the renderer shows the new events.
5. **ORCH-5 Recovery.** Stop one of three workers and verify that the other two keep their sessions. Kill the core after
   a commit and again after a merge but before the sub-task update. Reconcile persisted state with Git and verify that
   no commit, merge or user reply is applied twice. A sub-task in progress without a worker continues with `--resume`.

[BENCH](benchmarks.md) runs before and after ORCH-3 show whether the change pays off in cost and active time.

## Tool choice

Stay with the `claude` CLI and the Go standard library. Workers can return structured results through `--json-schema` or
a result file in the worktree, which the core validates. If several backends exist by then, use the runner interface of
[BACKEND](agent-backends.md) instead of calling `claude` directly. A worker lifecycle with explicit states and Go tests
on `fakeclaude` should be enough. Add a workflow engine only if durable checkpoints or replay become necessary, and
first decide how its checkpoints would coexist with Clarity's files and Git.
