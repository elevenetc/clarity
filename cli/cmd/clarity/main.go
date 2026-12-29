// Command clarity runs the orchestration core of Clarity without the desktop app.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const usage = `Usage: clarity [--home DIR] <command> [arguments]

Commands:
  board                                  All projects with their tasks, as JSON
  projects                               Projects and their task counts
  settings                               Settings of the app, as JSON
  spec <project-or-task>                 Spec of a project or a task, as JSON
  branch <dir>                           Current git branch of a directory
  task show <task>                       Task with its sub-tasks, as JSON
  task events <task>                     Events of a task, as JSON
  task log <task> [--sub-task ID]        Log entries of the main agent or of a sub-task, as JSON
  task duration <task> <sub-task>        Time a sub-task spent in progress so far, in milliseconds
  results <task>...                      Commits, time and cost of the done sub-tasks, as JSON

A task is its directory or its id. The home directory defaults to $CLARITY_HOME, then ~/.clarity.
`

type usageError struct{ message string }

func (e usageError) Error() string { return e.message }

func usagef(format string, args ...any) error { return usageError{fmt.Sprintf(format, args...)} }

type env struct {
	home   string
	stdout io.Writer
}

func (e env) projectsDir() string { return filepath.Join(e.home, "projects") }

func defaultHome() string {
	if home := os.Getenv("CLARITY_HOME"); home != "" {
		return home
	}
	userHome, _ := os.UserHomeDir()
	return filepath.Join(userHome, ".clarity")
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("clarity", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	home := flags.String("home", defaultHome(), "")
	if err := flags.Parse(args); err != nil || flags.NArg() == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	err := dispatch(env{home: *home, stdout: stdout}, flags.Arg(0), flags.Args()[1:])
	var invalid usageError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &invalid):
		fmt.Fprintf(stderr, "%s\n\n%s", invalid.message, usage)
		return 2
	default:
		fmt.Fprintln(stderr, strings.TrimSpace(err.Error()))
		return 1
	}
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
