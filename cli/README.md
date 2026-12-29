# Clarity CLI

The orchestration core of Clarity as a Go binary, for the terminal, scripts, containers and benchmarks. Part of the
[Clarity repository](../README.md). Work in progress, see the [plan](../docs/roadmap/cli.md): only the read-only
commands exist so far.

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

A task is its directory or its id. Everything but `projects` and `branch` prints JSON. Exit code 1 is an error, 2 a
wrong usage.

## Parity with the app

Until the app uses the CLI, the JS core in `app/src` and the Go core must read the same files the same way. Compare
them on a Clarity home:

```sh
node scripts/parity.js [clarity-home]
```
