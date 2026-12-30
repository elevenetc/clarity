# Clarity CLI

The orchestration core of Clarity as a Go binary, for the terminal, scripts, containers and benchmarks. Part of the
[Clarity repository](../README.md). The [desktop app](../app/README.md) runs it as its core: Electron cannot import
Go, and a process per request would be too slow for the board poll and could not own running agents, so the app keeps
one `clarity serve --stdio` running.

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
| `trace <task>`                    | Spans of the planner, the workers and the user waits, cached in `trace.json` |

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
| `create-pr <task>`                            | Creates the pull request of a finished task after a failure  |
| `retry-merge <task>`                          | Retries a merge that waits for a clean checkout              |
| `recover`                                     | Marks tasks whose process died as interrupted                |
| `serve --stdio`                               | Core of the desktop app: one JSON request per line on stdin, one response per line on stdout |

`run`, `approve`, `create-pr` and `project clarify` exit with 0 for a done task or one awaiting review, 3 when the agent
waits for the user, 4 for a failure, 5 for an interrupted run and 6 for a merge that waits for a clean checkout. Ctrl-C
stops the agent like quitting the app: the next `run` resumes it. A second Ctrl-C ends the process at once.

`task create --feature-branch --create-pr` opens a GitHub pull request once the feature branch is finished, after the
approval if the task needs a review. `run` and `approve` push the branch, without force, to the remote of the initial
branch or else to `origin`, reuse its open pull request or run `gh pr create`, and print the URL. This needs the
[GitHub CLI](https://cli.github.com), logged in with `gh auth login`. If it fails, they print the error, exit with 4 and
keep the local branch: fix the cause and run `create-pr`. Without `--create-pr` the setting `createPullRequest`
decides, which is off by default. A branch without changes is not pushed.

A task is its directory or its id. A text of `-` is read from stdin. The read commands but `projects` and `branch`
print JSON. Exit code 1 is an error, 2 a wrong usage.

The process that runs an agent holds `run.lock` in its directory, and follows the requests that other `clarity`
processes leave in `requests/`. A reply, `start-all` or `clarify` restarts the agent there, like in the app. The app runs
`clarity serve --stdio` and takes part the same way. A task with the status `running` that no process owns was left by
a process that died: `clarity recover` marks it as interrupted, the app does that at its start.
