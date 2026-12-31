# Clarity

Three parts in one repository:

- `skill/`: the `clarify` Claude Code skill. Markdown only, no build.
- `cli/`: `clarity`, the orchestration core in Go: state files, agents, task branches and merges. Usable from the
  terminal, and the sidecar of the app. The only runtime dependency is `fsnotify`, for the merge queue.
- `app/`: Electron app that shows the core as a board. Plain CommonJS JavaScript, no bundler. It starts
  `clarity serve --stdio` and forwards its IPC channels to it. The only runtime dependency is `marked`, loaded by the
  renderer from `node_modules`.

## Commands

Run in `cli/`:

```sh
go test ./...
go run ./cmd/clarity board
```

Run in `app/`:

```sh
npm install
npm test
npm start
```

Both need Go: `npm start` and `npm test` build `app/bin/clarity` first. Tests use temporary directories and
`cli/internal/fakeclaude`, a fake `claude` that follows a JSON script: they need no login and spend no tokens.
`npm start` works with the real `~/.clarity` and the real CLI. Set `CLARITY_HOME` to a temporary directory when trying
things out, `CLARITY_BIN` to use another `clarity` binary.

## Layout

| Path                          | Responsibility                                                                    |
|-------------------------------|-----------------------------------------------------------------------------------|
| `cli/cmd/clarity`             | Commands of the binary, `serve --stdio` for the app                                |
| `cli/internal/rpc`            | Line-delimited JSON requests of the app, one method per IPC channel               |
| `cli/internal/runner`         | Starts, resumes and stops `claude`, drives a task in `drive.go`                   |
| `cli/internal/runner/orchestrator.md` | System prompt of the planner. `{{NAME}}` placeholders are filled in `prompt.go` |
| `cli/internal/runner/worker.md` | System prompt of the worker of one sub-task, filled in `worker.go`           |
| `cli/internal/runner/reviewer.md` | System prompt of the reviewer of a finished task, filled in `reviewer.go`  |
| `cli/internal/store`          | All reads and writes of state files and attachments, validation of user input     |
| `cli/internal/events`         | Records the events of a task in `events.jsonl` and reads them                     |
| `cli/internal/agentlog`       | Reads `agent.log` of the planner and `workers/<id>.log` of the workers            |
| `cli/internal/result`         | Commits from git and time from the events of done sub-tasks, costs, live duration |
| `cli/internal/trace`          | `trace.json`: spans of the planner, the workers, their runs and tools, user waits |
| `cli/internal/taskbranch`     | Task branch and worktree, sub-task branches and their merges, the final merge     |
| `cli/internal/mergequeue`     | Watches dirty target checkouts and retries queued task merges                     |
| `cli/internal/schedule`      | Picks the sub-tasks that get a worker next: dependencies, mode, exclusive ones    |
| `cli/internal/lock`           | `run.lock`: one process per running agent                                         |
| `cli/internal/spec`           | Reads `spec.json`, drops broken items                                             |
| `cli/internal/git`            | Runs git, environment of child processes with the `PATH` missing in Finder starts |
| `cli/internal/doc`            | Lenient accessors for JSON files kept as maps                                     |
| `app/src/main.js`             | Window, IPC handlers, starts and restarts the core                                |
| `app/src/sidecar.js`          | Client of `clarity serve --stdio`                                                 |
| `app/src/preload.js`          | `window.clarity`, the only API the renderer has                                   |
| `app/src/renderer/`           | UI without a framework, polls the board every second                              |

## Contracts to keep in sync

- JSON of the core: the store keeps state and sub-task files as maps and passes unknown fields through, the renderer
  reads them. Field names in Go output are the names the renderer uses.
- Sub-task states: `SubTaskStates` and `ReplyKinds` in `store/task.go`, `COLUMNS` and `TASK_STATE_PRIORITY` in
  `renderer/app.js`, the `<state>-icon` templates in `renderer/index.html`, the tables in `orchestrator.md`, and
  `app/README.md`.
- Task statuses: the store and the runner write `status` to `state.json`, `statusText` in `renderer/app.js` turns it into
  text. Only `ImplementDraft` in the store ends the status `draft`. The description and the attachments change only while
  a task is a draft.
- Spec phase: `isSpecPhase` in `renderer/app.js` decides whether **Stop**, **Resume** and the spinner of a running task
  belong to the **Spec** tab. It relies on `isRechecking` in `store/task.go`, which knows the states a recheck may change, see
  "Clarify again" in `orchestrator.md`.
- Stop reasons: the runner writes `stopReason` to `state.json`, `STOP_REASONS` in `renderer/app.js` turns it into text,
  `ResumableStopReasons` in the store lists those that resume at the next start. A task with a `stopReason` that still
  has the status `running` is being stopped. `user` and `app-quit` stop the planner and all workers, `isStopping` in
  `runner.go`. `sub-task-deletion` holds only the planner until the files of the deleted sub-task are removed.
- Stopped sub-tasks: `stoppedSubTasks` in `state.json` holds their ids, their state stays `in_progress`. Stopping one
  stops only its worker, `schedule` skips it until a `resume` reply. A worker that fails is stopped the same way, with
  the error in `note`. `ReadTask` in the store turns them into `stopped`.
- Deleted sub-tasks: `deletedSubTasks` in `state.json` holds their ids for good. `buildMessage` names them in each message to
  a resumed session, `orchestrator.md` says what that means. `RemoveSubTask` in the store relies on the worktree path
  `worktrees/<slug>`, never on the `worktree` field. It also removes the worker log and `workers.<id>`, and the id from
  `dependsOn` and `exclusiveWith` of the others.
- Text field of a draft: `renderDraft` in `renderer/app.js` creates it once per opened draft. A refresh must not replace
  it, otherwise the user loses focus, caret and undo history. Render everything else of a draft separately.
- Brief of a sub-task: `isBriefEditable` in `renderer/app.js` and `DescribeSubTask` in the store must allow it for the same
  sub-tasks, `todo` without a pending reply, while no sub-task of the task is `in_progress`, `review` or `done`.
  `isStartable` does not depend on the other sub-tasks: a manual task needs **Start** after others have started. "Sub-task file" in `orchestrator.md` tells the agent to keep the user's edits.
- Sub-task popup: each refresh runs `renderSubTask` in `renderer/app.js` on the open popup. While `hasUnsavedInput` is
  true it updates only the state and the dates. Render new parts there, with `sub-task-` keys, which `openSubTask` clears.
- Task problems: `ReadTask` adds missing dependencies and dependency cycles of sub-tasks that are not done, from
  `schedule.Problems`, to `problems`. The renderer shows them with the other errors of the task.
- Sub-task file fields: `orchestrator.md` defines them, the store, `schedule`, `result` and `renderer/app.js` read them.
  `exclusiveWith` keeps two sub-tasks from running at the same time.
  `questions` holds IDs of spec questions, `parseQuestions` in the store looks them up with `FindQuestion` of `spec`
  and still accepts the question objects of older tasks. `commits` is the only link from a done sub-task to its commits,
  its branch is gone by then.
- Task events: `events` and the runner define the kinds and their fields, `EVENT_ENTRIES` in `renderer/app.js` turns
  them into text. The renderer skips unknown kinds. `SpentMs` in `result` computes the spent time from the run and
  sub-task events, including `stoppedSubTasks` of `run-started`. `worker-started` and `worker-finished` (`status`,
  `outcome`, `error`) come from `worker.go`, `workerFinishedEntry` in the renderer skips stopped workers. `decision`
  (`what`, `why`, `alternatives`) follows `worker-finished` once per decision of the result. `planner-started` (`resumed`, `replies` the run handles) and
  `planner-finished` (`status`) come from `startPlanner` and `closePlanner`. `tool-failed` (`tool`, `input`, `error`,
  `minor`, `subTaskId` for workers) is recorded live from the event stream by `FailedCalls` of `agentlog`. `git`
  events (`action` and its fields) come from `record` in `taskbranch` right after each branch, worktree or merge
  operation, and from `startPullRequest` in the runner for `pull-request` and `pull-request-failed`. `GIT_TEXTS` in the
  renderer names the actions. `merge-failed` is recorded only when the error differs from `mergeError`, because the
  merge queue retries. `merge-triggered` comes from `Trigger` in `taskbranch` when the user merges a queued task, followed
  by `merge-queued` while the target is still not clean.
- Task branch: `taskbranch` pins the initial branch at first start. The core creates a branch
  `clarity/<task id>/<slug>` and the worktree `worktrees/<slug>` per sub-task and merges it into the task branch. The
  app merges the task locally or keeps its feature branch. `awaitingReview` in `ReadTask` puts a task with done
  sub-tasks in Review.
  `queuedMergeTip` pins the automatic merge while the target is dirty. `blockingPaths` in `taskbranch` decides what
  makes the target dirty: tracked changes and untracked or ignored files where the merge adds a file. The merge queue
  waits on tracked changes itself and leaves untracked files to `finalize`. `MergeBlockers` (`merge-blockers`) lists them
  for the merge popup. `waitingForTarget` displays all done sub-tasks in
  Review as one group, `renderBranchGroup` in `renderer/app.js`, with one shared task merge, without enabling manual review or changing sub-task files.
  Keep `tasksToFold` and `statusText` gated on `branchFinalized` for tasks with `taskBranch`. Exclude feature
  branches from `tasksToFold`. `ReadState` maps old `autoMerge` to the inverse `requireReview`. Tasks without
  either field predate task branches. For feature branches, the planner writes `branch-name.txt`. The app applies the
  name before final review and keeps the generated name if the suggestion is invalid or unavailable.
- Agent review: `requireReview` makes `review` in `runner/reviewer.go` run the reviewer once all sub-tasks are done,
  before `awaitingReview`, in the slot of the planner in `runs`, logging to `reviewer.log`. `reviewsAtTheEnd` in
  `drive.go` merges the sub-tasks of such a task even if their worker asked for review, `reviewerMessage` passes the
  reasons on. `reviewDue` picks the round and its range from `ReviewRange` in `taskbranch`: the whole task branch first,
  then each change the user requested. `reviews` in `state.json` holds the rounds (`round`, `status`, `from`, `tip`,
  `result`, `error`, `requested` indices of its concerns, `changes` the sub-task requested after it). A stopped round runs
  again, a failed one does not hold the task. `review-result.schema.json` defines the result, `reviewer.md` how to fill
  it. `request-changes` calls `RequestChanges` in the store, which writes a started sub-task `changes-<n>` with
  `AddSubTask`, the only sub-tasks the core creates. `boardState` in `renderer/app.js` keeps merged sub-tasks of such a task in progress until the branch is
  finalized. `reviewGuide` renders the guide in the review dialog,
  concerns as findings labelled `R<round>-<n>` like `Label` of `ConcernRef` in the store, which the
  sub-task `changes-<n>` uses too, with their `severity` and a checkbox next to their fix, checked for `high`, `reviewDecision` names its single button after the checked fixes
  and the text. Only **Mark as Done** approves, and its **Create PR** checkbox sends `createPullRequest` of `Approval` in
  `taskbranch`, which replaces the choice of a task with a feature branch. Its places and **Open in IntelliJ** call `open-in-ide` of `main.js` with the
  task worktree, which opens it as a project in IntelliJ IDEA and the file at the line. `review-started`
  (`round`) and `review-finished` (`round`, `status`, `concerns`, `error`) are task events.
- Pull request: `createPullRequest` counts only with `featureBranch`. The store drops it otherwise, both dialogs in
  `renderer/app.js` disable its switch. Only the core pushes and calls `gh`, after the branch is finalized. It writes
  `pullRequestUrl` or `pullRequestError` to `state.json`. A finished feature branch with a `featureCommit` and neither
  field is pending, see `IsPullRequestPending` in `taskbranch` and `pullRequestState` in `renderer/app.js`, which holds
  the cards in progress as one group while pending and in review while failed, so the task is done only with a pull request. The core
  continues pending ones at the next start. `create-pull-request` clears the error and tries again.
- Completed tasks: `isCompleted` in `renderer/app.js` decides which tasks the **Result** tab of a project and of all
  projects lists and whether the tab is shown. `readProjectResults` reads them again only when their data changed or the
  tab is opened, because the agent logs are large. `taskTotals` computes the totals of a task for its own tab and for its
  entry on the other two, its duration is `spentMs` of the results, `TaskSpentMs` in `result`: the time the planner and
  the workers ran. `renderTrace` shows the trace of a completed task below the totals and puts the result of each
  sub-task in the head of its lane. `traceScale` shrinks the `gaps` of the task span, the periods without any run, to
  narrow breaks, `TRACE_LANES` names the lane spans of `trace`.
- View of all projects: `ALL_PROJECTS` in `renderer/app.js` takes the place of a project directory in
  `selectedProjectDir`. It is not a directory: never pass it to `window.clarity`.
- IPC channels: `preload.js`, `CORE_CHANNELS` in `main.js` and the methods in `cli/internal/rpc`. `main.js` answers
  only the channels that need Electron: dialogs, the clipboard, opening files and the IDE. Pasted files cross as base64.
- Log format: the runner writes the `claude` event stream of the planner to `agent.log` and of each worker to
  `workers/<id>.log`, `agentlog` parses them. `trace` reads only what `agentlog` returns. Raise `trace.Version` when
  the trace changes, so that cached `trace.json` files are built again. Tasks from before workers have subagents in `agent.log`, matched to
  sub-tasks by the worktree path in their prompt.
- Driving a task: `advance` in `runner/drive.go` runs after every change. It applies worker results and the replies
  `start`, `resume`, `approve` and `changes`, each before marking it handled and only in the state it expects, so a
  replay after an interruption does nothing, starts the planner for new tasks and for `answer` and `clarify-again`
  (`PlannerReplyKinds` in the store), and starts workers for the sub-tasks `schedule.Ready` picks, at most `maxWorkers`
  of the settings, default 3. While the planner runs, only sub-tasks in progress continue. `plannerPending` in
  `state.json` restarts a planner that did not end cleanly.
- Workers: `StartWorker` in the runner runs one `claude` per sub-task in its worktree and records `sessionId`, `status`,
  `result`, `error`, `instruction` for its next start, `conflicts`, `pid` and `mergedCommits` in `workers.<id>` of
  `state.json`. `stopOrphan` stops a worker left by a core that died, if its command line names the worktree.
  `mergedCommits` lets `MergeSubTask` finish a merge that an interruption cut short. Results wait
  for the next start of a task that does not run, `applied` marks them used. `worker-result.schema.json` defines the
  result, `validateWorkerResult` checks the fields each `outcome` needs, `worker.md` tells the worker how to fill them.
- `run.lock` and `requests/` in task and project directories: the process that runs the agent, the app or
  `clarity run`, holds the lock and follows the requests of the others. The app sends a request instead of acting
  itself when another process holds the lock.
- `state.json`, `events.jsonl`, `trace.json` and `attachments/` are written only by the core, `title.txt`, `branch-name.txt` and
  `new-project.json` only by the planner. Sub-task files belong to the planner in `todo` and `clarify`, to the core in
  `in_progress`, `review` and `done`, see the table in `orchestrator.md`. The planner may move any sub-task to
  `clarify`, the core then stops its worker. The core also changes the `description` of a `todo` sub-task, and removes
  the file of a sub-task the user deletes and its id from `dependsOn` of the others.
- New project: `ClarifyProject` in the runner asks the agent to write `new-project.json` for a directory without code,
  `CreateNewProjectTask` in the store turns it into one manual task, once per project (`newProjectTask` in the project
  `state.json`).
- Project spec refresh: `CreateTask` in the store attaches the project spec to every task. `tasksToFold` in the store
  lists finished tasks not in `specTasks` of the project `state.json`. `ClarifyProject` asks the skill
  for `refresh` mode with them and records them in `specTasks` after a clean run. `projectClarifyLabel` in
  `renderer/app.js` shows their number. The `refresh` mode in `skill/SKILL.md` folds them in.
- `orchestrator.md` calls the skill by the name `clarify` and passes it an output path. Keep both working when changing
  the skill.
- Spec sections: `skill/SKILL.md`, `skill/template.md` and `skill/spec.schema.json`, read by `spec` and rendered by
  `jsonSpecNodes` in `renderer/app.js`. The skill writes JSON when its output file ends with `.json`, the app always asks
  for `spec.json`. `ExistingSpecOf` in the store falls back to the `spec.md` of older tasks and projects, and
  `{{SPEC}}` in `orchestrator.md` is that file.

## Conventions

- Prefer functions over classes. Keep state in files, not in memory, unless it belongs to a running process.
- Do not comment self-explanatory code.
- Do not add more runtime dependencies without a strong reason.
- Render user and agent text with `textContent`, never as HTML. The only exceptions are the Markdown fields of `spec.json`
  (`goal`, `body` of flows), the `spec.md` of older tasks, the read-only brief and the note in the sub-task popup,
  rendered with `marked` with raw HTML escaped.
- Cover changes in `cli/` with Go tests, and changes of the IPC proxy with `app/test`.
- Use neutral examples such as `my-service` and `PROJ-123`: no personal paths, internal project names or real tickets.
