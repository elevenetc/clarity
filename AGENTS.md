# Clarity

Three parts in one repository:

- `skill/`: the `clarify` Claude Code skill. Markdown only, no build.
- `app/`: Electron app that runs the `claude` CLI headless and shows its progress as a board. Plain CommonJS JavaScript,
  no bundler. The only runtime dependency is `marked`, loaded by the renderer from `node_modules`.
- `cli/`: the orchestration core ported to Go, see [the plan](docs/roadmap/cli.md). Runs agents in the foreground, the
  app does not use it yet. No runtime dependencies beyond the standard library.

## Commands

Run in `app/`:

```sh
npm install
npm test
npm start
```

Tests use `node:test`, temporary directories and a fake `claude` executable: they need no login and spend no tokens.
`npm start` works with the real `~/.clarity` and the real CLI. Set `CLARITY_HOME` to a temporary directory when trying
things out.

Run in `cli/`:

```sh
go test ./...
go run ./cmd/clarity board
node scripts/parity.js
```

## App layout

| File                  | Responsibility                                                            |
|-----------------------|---------------------------------------------------------------------------|
| `src/main.js`         | Window, IPC handlers                                                      |
| `src/preload.js`      | `window.clarity`, the only API the renderer has                           |
| `src/agent.js`        | Starts, resumes and stops `claude`, parses its event stream               |
| `src/events.js`       | Records the events of a task in `events.jsonl` and reads them             |
| `src/log.js`          | Reads `agent.log` and picks the entries of the subagent of a sub-task     |
| `src/result.js`       | Reads what the done sub-tasks of a task accomplished: commits from git, time from the events. Also the same for several tasks with their costs, and the live duration of one sub-task |
| `src/task-branch.js`  | Prepares the task branch and worktree, reviews and merges the task into its initial branch |
| `src/merge-queue.js`  | Watches dirty target checkouts and retries queued task merges |
| `src/git.js`          | Reads the current branch of a directory                                   |
| `src/environment.js`  | Environment of child processes, with the `PATH` missing in Finder starts  |
| `src/store.js`        | All reads and writes of state files and attachments, validation of user input |
| `src/spec.js`         | Reads `spec.json`, drops broken items                                     |
| `src/orchestrator.md` | System prompt of the agent. `{{NAME}}` placeholders are filled in `agent.js` |
| `src/renderer/`       | UI without a framework, polls the board every second                      |

## Contracts to keep in sync

- Go core: `cli/internal` mirrors `store.js`, `spec.js`, `events.js`, `log.js`, `result.js`, `git.js`, `agent.js`
  (`runner`), `task-branch.js` and `merge-queue.js`. A change to these needs the same change in Go, its tests ported, and a
  green `cli/scripts/parity.js`. `cli/internal/runner/orchestrator.md` is a copy of `src/orchestrator.md`, a Go test
  fails when they differ. The Go core
  keeps state and sub-task files as maps, because the JS core passes unknown fields through.

- Sub-task states: `SUB_TASK_STATES` and `REPLY_KINDS` in `store.js`, `COLUMNS` and `TASK_STATE_PRIORITY` in
  `renderer/app.js`, the `<state>-icon` templates in `renderer/index.html`, the tables in `orchestrator.md`, and
  `app/README.md`.
- Task statuses: `store.js` and `agent.js` write `status` to `state.json`, `statusText` in `renderer/app.js` turns it into
  text. Only `implementDraft` in `store.js` ends the status `draft`. The description and the attachments change only while
  a task is a draft.
- Spec phase: `isSpecPhase` in `renderer/app.js` decides whether **Stop**, **Resume** and the spinner of a running task
  belong to the **Spec** tab. It relies on `isRechecking` in `store.js`, which knows the states a recheck may change, see
  "Clarify again" in `orchestrator.md`.
- Stop reasons: `agent.js` writes `stopReason` to `state.json`, `STOP_REASONS` in `renderer/app.js` turns it into text,
  `RESUMABLE_STOP_REASONS` in `store.js` lists those that resume at the next start. A task with a `stopReason` that still
  has the status `running` is being stopped. `restart` starts the agent again once the process has exited,
  `sub-task-deletion` once the files of the deleted sub-task are removed after that.
- Stopped sub-tasks: `stoppedSubTasks` in `state.json` holds their ids, their state stays `in_progress`. `agent.js` names
  them in each message, `orchestrator.md` says what that means. `readTask` in `store.js` turns them into `stopped`.
- Deleted sub-tasks: `deletedSubTasks` in `state.json` holds their ids for good. `agent.js` names them in each message to a
  resumed session, `orchestrator.md` says what that means. `removeSubTask` in `store.js` relies on the worktree path
  `worktrees/<slug>`, never on the `worktree` field.
- Text field of a draft: `renderDraft` in `renderer/app.js` creates it once per opened draft. A refresh must not replace
  it, otherwise the user loses focus, caret and undo history. Render everything else of a draft separately.
- Brief of a sub-task: `isBriefEditable` in `renderer/app.js` and `describeSubTask` in `store.js` must allow it for the same
  sub-tasks, `todo` without a pending reply. "Sub-task file" in `orchestrator.md` tells the agent to keep the user's edits.
- Sub-task popup: each refresh runs `renderSubTask` in `renderer/app.js` on the open popup. While `hasUnsavedInput` is
  true it updates only the state and the dates. Render new parts there, with `sub-task-` keys, which `openSubTask` clears.
- Sub-task file fields: `orchestrator.md` defines them, `store.js`, `result.js` and `renderer/app.js` read them.
  `questions` holds IDs of spec questions, `parseQuestions` in `store.js` looks them up with `findQuestion` of `spec.js`
  and still accepts the question objects of older tasks. `commits` is the only link from a done sub-task to its commits,
  its branch is gone by then.
- Task events: `events.js` and `agent.js` define the kinds and their fields, `EVENT_ENTRIES` in `renderer/app.js` turns
  them into text. The renderer skips unknown kinds. `spentMs` in `result.js` computes the spent time from the run and
  sub-task events, including `stoppedSubTasks` of `run-started`.
- Task branch: `task-branch.js` pins the initial branch at first start. The agent merges sub-tasks into the
  task branch. The app merges the task locally or keeps its feature branch for a PR. `awaitingReview` in `store.js` puts a task with done cards in Review.
  `queuedMergeTip` pins the automatic merge while the target is dirty. `waitingForTarget` displays all done cards in
  Review with one shared task merge, without enabling manual review or changing sub-task files.
  Keep `tasksToFold` and `statusText` gated on `branchFinalized` for tasks with `taskBranch`. Exclude feature
  branches from `tasksToFold`. `readState` maps old `autoMerge` to the inverse `requireReview`. Tasks without
  either field predate task branches. For feature branches, the agent writes `branch-name.txt`. The app applies the
  name before final review and keeps the generated name if the suggestion is invalid or unavailable.
- Completed tasks: `isCompleted` in `renderer/app.js` decides which tasks the **Result** tab of a project and of all
  projects lists and whether the tab is shown. `readProjectResults` reads them again only when their data changed or the
  tab is opened, because the agent logs are large. `taskTotals` computes the totals of a task for its own tab and for its
  entry on the other two.
- View of all projects: `ALL_PROJECTS` in `renderer/app.js` takes the place of a project directory in
  `selectedProjectDir`. It is not a directory: never pass it to `window.clarity`.
- IPC channels: `main.js` and `preload.js`.
- Log format: `agent.js` writes the `claude` event stream to `agent.log`, `log.js` parses it. Subagents are matched to
  sub-tasks by the worktree path in their prompt, as `orchestrator.md` asks.
- `run.lock` and `requests/` in task and project directories belong to the CLI: the process that runs the agent holds
  the lock and follows the requests of other processes.
- `state.json`, `events.jsonl` and `attachments/` are written only by the app, `sub-task-*.json`, `title.txt`, `branch-name.txt` and
  `new-project.json` only by the agent. There are two exceptions: the app changes the `description` of a `todo` sub-task,
  and it removes the file of a sub-task the user deletes and its id from `dependsOn` of the others.
- New project: `clarifyProject` in `agent.js` asks the agent to write `new-project.json` for a directory without code,
  `createNewProjectTask` in `store.js` turns it into one manual task, once per project (`newProjectTask` in the project
  `state.json`).
- Project spec refresh: `createTask` in `store.js` attaches the project spec to every task. `tasksToFold` in `store.js`
  lists finished tasks not in `specTasks` of the project `state.json`. `clarifyProject` in `agent.js` asks the skill
  for `refresh` mode with them and records them in `specTasks` after a clean run. `projectClarifyLabel` in
  `renderer/app.js` shows their number. The `refresh` mode in `skill/SKILL.md` folds them in.
- `orchestrator.md` calls the skill by the name `clarify` and passes it an output path. Keep both working when changing
  the skill.
- Spec sections: `skill/SKILL.md`, `skill/template.md` and `skill/spec.schema.json`, read by `spec.js` and rendered by
  `jsonSpecNodes` in `renderer/app.js`. The skill writes JSON when its output file ends with `.json`, the app always asks
  for `spec.json`. `existingSpecOf` in `store.js` falls back to the `spec.md` of older tasks and projects, and
  `{{SPEC}}` in `orchestrator.md` is that file.

## Conventions

- Prefer functions over classes. Keep state in files, not in memory, unless it belongs to a running process.
- Do not comment self-explanatory code.
- Do not add more runtime dependencies without a strong reason.
- Render user and agent text with `textContent`, never as HTML. The only exceptions are the Markdown fields of `spec.json`
  (`goal`, `body` of flows) and the `spec.md` of older tasks, rendered with `marked` with raw HTML escaped.
- Cover changes in `store.js`, `agent.js`, `events.js`, `log.js`, `result.js` and `spec.js` with tests.
- Use neutral examples such as `my-service` and `PROJ-123`: no personal paths, internal project names or real tickets.
