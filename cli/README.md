# Clarity CLI

The orchestration core of Clarity as a Go binary, for the terminal, scripts, containers and benchmarks. Part of the
[Clarity repository](../README.md). Work in progress, see the [plan](../docs/roadmap/cli.md): it reads and writes
the files of the app, but does not run agents yet.

## Run

Requires Go 1.25 or newer and git.

```sh
go test ./...
go run ./cmd/clarity projects
go run ./cmd/clarity task show 20260102-030405-echo-service
```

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

A task is its directory or its id. A text of `-` is read from stdin. The read commands but `projects` and `branch`
print JSON. Exit code 1 is an error, 2 a wrong usage.

The commands only write files. A running agent picks a reply up when its current run ends, an idle task when the app
starts it. Until tasks get an owner lock, the CLI refuses to delete running tasks, and a write at the same moment as
one of the app may get lost.

## Parity with the app

Until the app uses the CLI, the JS core in `app/src` and the Go core must read and write the same files the same way.
The script compares their reads on a Clarity home, and their writes in a scenario in temporary homes:

```sh
node scripts/parity.js [clarity-home]
```
