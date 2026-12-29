# Clarity CLI

The orchestration core of Clarity as a Go binary, for the terminal, scripts, containers and benchmarks. Part of the
[Clarity repository](../README.md). Work in progress, see the [plan](../docs/roadmap/cli.md): it runs agents in the
foreground, the app does not use it yet.

## Run

Requires Go 1.25 or newer and git.

```sh
go test ./...
go run ./cmd/clarity projects
go run ./cmd/clarity task show 20260102-030405-echo-service
go run ./cmd/clarity run 20260102-030405-echo-service --until merged
```

The tests build `internal/fakeclaude`, a stand-in for `claude` that follows a JSON script: they need no login and spend
no tokens.

`clarity` reads `$CLARITY_HOME`, then `~/.clarity`. `--home DIR` overrides both.

| Command                           | Output                                                        |
|-----------------------------------|---------------------------------------------------------------|
| `board`                           | All projects with their tasks, as the app shows them          |
| `projects`                        | Table of projects and their task counts                       |
| `settings`                        | Settings of the app                                           |
| `spec <project-or-task>`          | Spec of a project or a task                                   |
| `branch <dir>`                    | Current git branch                                            |
| `task show <task>`                | Task with its sub-tasks                                       |
| `task events <task>`              | Events of a task                                              |
| `task log <task> [--sub-task ID]` | Log entries of the main agent or of the subagent of a sub-task |
| `task duration <task> <sub-task>` | Milliseconds a sub-task spent in progress so far              |
| `results <task>...`               | Commits, time and cost of the done sub-tasks                  |

| Command                                       | Change                                                       |
|-----------------------------------------------|--------------------------------------------------------------|
| `settings set <key>=<value>...`               | Settings, values are JSON or text                            |
| `project create <dir>`                        | Adds the project of a source directory, prints its directory |
| `project delete <project>`                    | Deletes the project directory with its tasks, not the sources |
| `task create [options] <text>`                | Creates a task, prints its directory, see `clarity` for the options |
| `task delete <task>`                          | Deletes a task that is not running                           |
| `draft describe\|attach\|detach\|implement …`  | Changes a draft or turns it into a task                      |
| `sub-task describe <task> <id> <text>`        | Brief of a sub-task in To do                                 |
| `reply <task> <sub-task> <kind> [<text>]`     | Replies to a sub-task                                        |
| `start-all <task>`, `clarify <task>`          | Starts all sub-tasks in To do, asks to clarify again         |
| `sub-task delete <task> <id>`                 | Deletes a sub-task and continues the agent with the others   |

| Command                                       | Agent                                                        |
|-----------------------------------------------|--------------------------------------------------------------|
| `run <task> [--resume] [--until done\|merged]` | Runs the agent in the foreground until it stops for good, then merges, keeps the feature branch or leaves the task for review |
| `stop <task> [--sub-task ID] [--wait]`        | Asks the process that runs the task to stop it or one sub-task |
| `resume <task>`                               | Asks the process that runs the task to resume its stopped sub-tasks |
| `project clarify <project>`                   | Writes or refreshes the project spec in the foreground       |
| `diff <task>`, `approve <task>`               | Reviews and approves a task awaiting review                  |
| `retry-merge <task>`                          | Retries a merge that waits for a clean checkout              |
| `recover`                                     | Marks tasks whose process died as interrupted                |

`run` and `project clarify` exit with 0 for a done task or one awaiting review, 3 when the agent waits for the user,
4 for a failure, 5 for an interrupted run and 6 for a merge that waits for a clean checkout. Ctrl-C stops the agent
like quitting the app: the next `run` resumes it. A second Ctrl-C ends the process at once.

A task is its directory or its id. A text of `-` is read from stdin. The read commands but `projects` and `branch`
print JSON. Exit code 1 is an error, 2 a wrong usage.

The process that runs an agent holds `run.lock` in its directory, and follows the requests that other `clarity`
processes leave in `requests/`. A reply, `start-all` or `clarify` restarts the agent there, like in the app. The app
does not lock its tasks yet: the CLI refuses to run or delete a task with the status `running` that no `clarity`
process owns, and a write at the same moment as one of the app may get lost. `clarity recover` marks such tasks as
interrupted once the app is closed.

## Parity with the app

Until the app uses the CLI, the JS core in `app/src` and the Go core must read and write the same files the same way.
The script compares their reads on a Clarity home, and their writes in a scenario in temporary homes:

```sh
node scripts/parity.js [clarity-home]
```
