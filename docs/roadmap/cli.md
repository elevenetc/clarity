[Roadmap](roadmap.md)

# CLI: Move the orchestration core into a Go CLI

**Status** — Phase 4 done: the app runs `clarity serve --stdio` as its core, the JS core is gone. Next: a container
image (phase 5) and the benchmark (phase 6).

Testing orchestration today means testing the Electron app. Performance runs (create a task, let it work, merge it,
measure, compare with a baseline) would need a UI testing framework as well. Running Clarity in a container without a
display is not possible at all.

Move everything below the IPC layer into a Go binary, `clarity`. The terminal, scripts, containers and benchmarks call
it directly. The Electron app starts it as a long-lived sidecar and becomes a viewer.

## Architecture

```
Electron renderer ──IPC──▶ main.js (thin proxy) ──JSON-RPC/stdio──▶ clarity serve
                                                                      │
terminal / container / bench ─────────────────────▶ clarity <command>─┤
                                                                      ▼
                                                     Go core ──▶ ~/.clarity files, git, claude
```

- Electron cannot import Go, so the core is shared through a process, not a library. Starting a process per IPC call
  would be too slow for the board poll every second and could not own running `claude` processes, hence the sidecar.
- `renderer/` and `preload.js` stay unchanged. `main.js` keeps the window and forwards each IPC channel to the RPC
  method of the same name.
- File formats under `~/.clarity` stay the same. Existing projects and tasks keep working.

## Layout

The Go module lives in `cli/`, next to `app/` and `skill/`.

| Package                | Port of                             | Notes                                                                                   |
|------------------------|-------------------------------------|-----------------------------------------------------------------------------------------|
| `cmd/clarity`          | —                                   | Commands, stdlib `flag`                                                                 |
| `internal/store`       | `store.js`                          | State files, tasks, projects, sub-tasks                                                 |
| `internal/spec`        | `spec.js`                           |                                                                                         |
| `internal/events`      | `events.js`                         |                                                                                         |
| `internal/agentlog`    | `log.js`                            | Stream-json parsing, cost                                                               |
| `internal/result`      | `result.js`                         |                                                                                         |
| `internal/git`         | `git.js`, `environment.js`          | Calls the `git` binary                                                                  |
| `internal/taskbranch`  | `task-branch.js`                    |                                                                                         |
| `internal/runner`      | `agent.js`                          | Spawns `claude`, restart and stop state machine, `orchestrator.md` through `go:embed`   |
| `internal/mergequeue`  | `merge-queue.js`                    | `fsnotify` on the git directory and the dirty paths of waiting checkouts, plus a 5 second poll |
| `internal/lock`        | —                                   | `run.lock` with `flock` in each task and project directory an agent runs for           |
| `internal/rpc`         | IPC handlers of `main.js`           | Line-delimited JSON-RPC, method names equal the current IPC channels                    |

The only dependency is `fsnotify`. The merge queue watches the git directory and the dirty paths of a checkout, not
the whole tree: kqueue on macOS needs a file descriptor per watched file. `internal/doc` holds the lenient JSON accessors, `internal/fixture` writes
homes, projects and tasks for tests.

## Commands

| Command                                                                         | Owns processes        | Purpose                                                        |
|---------------------------------------------------------------------------------|-----------------------|----------------------------------------------------------------|
| `projects`, `board`                                                             | no                    | Read state                                                     |
| `project create <dir>`                                                          | until the spec is done | Phase 2 only adds the project, phase 3 clarifies it           |
| `task create [--project <dir>] [--draft] [--auto] [--review] [--feature-branch] [--create-pr] [--attach <file>] <text>` | no | Prints the task directory                   |
| `task show`, `task events`, `task log <task> [--sub-task <id>]`                 | no                    |                                                                |
| `reply`, `start-all`, `clarify`, `draft …`, `sub-task describe`, `settings set` | no                    | Write files, the owner of the task picks the change up         |
| `project delete`, `task delete`                                                 | no                    | Refuse running tasks                                           |
| `sub-task delete <task> <id>`                                                   | while deleting        | Asks the owner, or deletes and continues the agent itself      |
| `run <task> [--resume] [--until done\|merged] [--json]`                         | yes                   | Foreground, exit code per final status                         |
| `stop <task> [--sub-task <id>] [--wait]`, `resume <task>`                       | —                     | Ask the owner of the task                                      |
| `project clarify <project>`                                                     | yes                   | Foreground, starts the task of a new project too               |
| `approve <task> [--tip <hash> --initial <hash>]`, `diff <task>`, `retry-merge <task>` | no              | Merge or feature branch follow the options of the task         |
| `create-pr <task>`                                                              | while creating        | Creates the pull request of a finished task after a failure    |
| `recover`                                                                       | no                    | Marks tasks of dead processes as interrupted                   |
| `results <task>…`                                                               | no                    | JSON for performance runs                                      |
| `serve --stdio`                                                                 | yes                   | Sidecar of the app, recovers interrupted tasks, merge queue    |

## New parts

| Part                                              | Why                                                                                     |
|---------------------------------------------------|-----------------------------------------------------------------------------------------|
| `run.lock` per task with pid and `flock`          | `serve` and a `run` from the terminal must never drive the same task                    |
| `requests/` per task, polled by the owner         | `stop`, `resume` or `reply` from the terminal must reach a task that another process owns |
| Signal handling, SIGTERM and SIGINT as `app-quit` | Replaces `stopAllAgents` on `will-quit`                                                 |
| `--json` and meaningful exit codes                | Scripts and benchmarks                                                                  |

## Phases

Each phase ships with green tests.

1. **CLI-1 Skeleton and read-only core.** `store` reads, `spec`, `events`, `agentlog`, `result`, `git`, and the read
   commands. A temporary parity script compares `listProjects` of the JS core with `clarity board` on the same
   `CLARITY_HOME`.
2. **CLI-2 Writes.** Task and project creation, drafts, replies, settings, deletions. Port the rest of `store.test.js` and
   `events.test.js`. The parity script also runs one write scenario through both cores.
3. **CLI-3 Runner.** `runner`, `taskbranch`, `mergequeue`, `run`, lock, signals. Port `agent.test.js` and
   `task-branch.test.js` case by case. The fake `claude` becomes a small Go program built by the tests, `internal/fakeclaude`,
   which follows a JSON script. The app does not lock its tasks yet: the CLI refuses tasks with the status `running`
   that no clarity process owns.
4. **CLI-4 Sidecar.** `serve --stdio`, `main.js` becomes a proxy, `npm start` builds the binary first. Delete the JS core
   and its tests, update `AGENTS.md` and `app/README.md`. The app holds the lock of the agents it runs, and forwards
   actions on tasks that a `clarity run` in a terminal owns to that process. `app/test` checks the proxy against the
   real binary.
5. **CLI-5 Headless.** Dockerfile with `git`, `claude` and `clarity`, `CLARITY_HOME=/data`, authentication from the
   environment or a mounted configuration.
6. **CLI-6 Bench.** A fixture repository and briefs (one card, a dependency chain, parallel cards, a stop during parallel
   work). A script runs each brief several times with `run --until merged`, collects `results`, and writes
   `baseline.json`. Compare medians and ranges, see [orchestration](orchestration.md#establish-a-baseline).

## Risks

- The restart and stop logic of `agent.js` is subtle: `stopReason`, `sub-task-deletion`, requeued replies. Port its
  tests before changing anything.
- The app has to bundle one binary per architecture once it is packaged. Today it builds `app/bin/clarity` with the
  local Go.
- The scheduler proposed in [orchestration](orchestration.md) moves to `internal/runner` in Go.
