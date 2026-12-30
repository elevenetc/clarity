[Roadmap](roadmap.md)

# ORCH: Move routine orchestration into the app

**Status** — Proposed. Cost and time savings are unmeasured.

Some tasks take longer and cost more than expected. One hypothesis is that Claude spends repeated turns
reading card files, checking dependencies and reconstructing progress after interruptions. Measure that
overhead first. If it is substantial, move those decisions into a small JavaScript scheduler and keep Claude
responsible for planning, implementation and review.

## Where work may repeat

Today [the runner](../../cli/internal/runner/runner.go) starts or resumes one Claude session per task.
[The orchestrator prompt](../../cli/internal/runner/orchestrator.md) asks that session to plan the work, launch
subagents, review their output, merge changes and keep the board up to date.

Consider three independent cards running in parallel. When the user stops one, `stopSubTask` marks it
stopped and interrupts the whole session. If work remains, the app restarts the orchestrator. It must
launch new subagents for the other two cards and determine what they already did in their worktrees.
Deleting a card also interrupts the task. The files survive, but the other workers lose their running context.

There are other plausible causes of slow runs. Each worker may run a full test suite, parallel builds can
compete for local resources, and a difficult change may need several attempts. Independent sessions also
have a cost if every worker has to read the same context. Measure these separately before expanding the change.

## Establish a baseline

Use a small set of repeatable tasks covering one card, a dependency chain, independent cards and a stop
during parallel execution. Compare repeated runs from the same Git revision with the same model, brief,
verification requirements and concurrency limit. Record the resulting card count and any differences in scope.

| Measure                      | How to interpret it                                                                                                                                                                                                                    |
|------------------------------|----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| Total reported cost per task | Use [ReadCost](../../cli/internal/agentlog/agentlog.go), which takes the latest reported total per session. Flag interrupted sessions with missing totals. Avoid counting nested usage twice.                                                         |
| Active elapsed time          | Use run intervals in [events.jsonl](../../cli/internal/events/events.go). Report user wait time separately. Parallel card durations overlap, so adding them overstates elapsed time.                                                               |
| Coordination work            | Separate parent and worker messages in `agent.log` using `parent_tool_use_id`. Classify parent turns as planning, scheduling, recovery or review. Report token usage where available. Parent turns alone do not establish wasted time. |
| Repeated work                | Count unrelated worker restarts, repeated checks on unchanged commits and delays between a dependency finishing and its successor starting. Record test durations where available.                                                     |

Add timestamps and worker identifiers where the existing logs cannot distinguish model calls from tool
execution. Compare median cost and active elapsed time, show the range, and include failed runs.
If test execution dominates, investigate verification and concurrency before replacing the scheduler.

## Proposed division of work

The table compares the current workflow with one possible split. Clarity means JavaScript running
in the app. The Git and review rows cover individual cards. The app already handles final task review
and local merging.

| Responsibility                                            | Today              | Proposed |
|-----------------------------------------------------------|--------------------|----------|
| Understand requirements                                   | Claude             | Claude   |
| Produce the spec with the `clarify` skill                 | Claude             | Claude   |
| Split the work into cards                                 | Claude             | Claude   |
| Identify dependencies and likely overlap                  | Claude             | Claude   |
| Validate dependencies and determine which cards are ready | Claude             | Clarity  |
| Schedule parallel work by priority and mode               | Claude             | Clarity  |
| Enforce a concurrency limit across projects               | No explicit limit  | Clarity  |
| Create sub-task branches and worktrees                    | Claude             | Clarity  |
| Implement changes and run checks                          | Claude             | Claude   |
| Review diffs and verification results                     | Claude             | Claude   |
| Resolve merge conflicts                                   | Claude             | Claude   |
| Merge clean sub-task branches into the task branch        | Claude             | Clarity  |
| Decide whether a change needs human review                | Claude             | Claude   |
| Enforce per-card review requirements                      | Claude             | Clarity  |
| Persist card state transitions                            | Primarily Claude   | Clarity  |
| Stop, resume and retry individual workers                 | Clarity and Claude | Clarity  |
| Interpret user feedback and replan affected work          | Claude             | Claude   |

For each active card, the app would track a separate CLI process, session and log. It would reject
missing dependencies and cycles, enforce manual starts and stops, and serialize merges into each task
branch. Before marking a merged card done, it would verify that the task branch contains its commits.
Workers would report commit IDs, checks, unresolved questions and any need for review.

Keep the existing board and file formats where possible. Transfer ownership of card writes to the app for
tasks using the new scheduler. Workers return structured results. The app checks each result against the
current attempt and Git state before applying it. A late result must never revive a stopped or deleted card.

Start independent cards together only when the plan indicates they can safely overlap. Run uncertain cases
sequentially. If an answer changes shared assumptions, pause affected work and ask the planner to reassess
the plan before continuing.

## Incremental rollout

1. **ORCH-1 Measure existing runs.** Capture the baseline above and identify the most expensive repeated operations.
2. **ORCH-2 Test scheduling without changing execution.** Write a pure function that selects eligible cards from
   persisted state. Compare its choices with recorded runs. Cover manual mode, pending answers, stopped
   dependencies, deletions and invalid graphs with the existing fake CLI and Node test suite.
3. **ORCH-3 Pilot independent workers on new tasks.** Keep existing tasks on their original execution path.
   Give the pilot exclusive ownership of scheduling, card writes and worktree operations. Reuse the CLI
   adapter and [task branch logic](../../cli/internal/taskbranch/taskbranch.go). Keep the planner available for questions
   and replanning. Preserve the existing review gates.
4. **ORCH-4 Exercise recovery.** Stop one of three workers and verify that the other two keep their sessions.
   Restart the app after a commit and again after a merge but before the card update. Reconcile persisted
   state with Git and verify that no commit, merge or user reply is applied twice.
5. **ORCH-5 Compare results before expanding.** Look for lower total cost and shorter active runs on multi-card
   tasks without a material single-card regression. Require equivalent verification, preserved user edits
   and no skipped approvals. Keep the existing path if the added coordination costs outweigh the savings.

## Tool choice

Start with plain CommonJS and the existing Claude CLI. Clarity already persists tasks, replies and events.
Adding LangChain would do little for the immediate problem of controlling individual worker processes.

Evaluate the [Claude Agent SDK](https://code.claude.com/docs/en/agent-sdk/structured-outputs) if handling
structured results through the CLI becomes cumbersome. Consider XState if lifecycle transitions become
difficult to test. Revisit [LangGraph](https://docs.langchain.com/oss/javascript/langgraph/overview) if
multiple workflows need durable checkpoints or replay. First decide how checkpoints would coexist with
Clarity's files and how to reconcile Git operations that succeeded just before an interruption.
