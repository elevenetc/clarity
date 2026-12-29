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

  settings set <key>=<value>...          Changes settings, values are JSON or text
  project create <dir>                   Adds the project of a source directory, prints its directory
  project delete <project>               Deletes a project directory with its tasks, not the sources
  task create [options] <text>           Creates a task, prints its directory
      --project DIR                      Source directory, defaults to the current one
      --draft                            Keeps the task as a draft
      --auto=BOOL                        Starts sub-tasks without asking, defaults to the setting
      --review=BOOL                      Waits for a review before the merge, defaults to the setting
      --feature-branch=BOOL              Keeps a feature branch instead of merging, defaults to the setting
      --attach FILE                      Attaches a file, repeatable
  task delete <task>                     Deletes a task that is not running
  draft describe <task> <text>           Changes the description of a draft
  draft attach <task> <file>...          Attaches files to a draft
  draft detach <task> <name>             Removes an attachment from a draft
  draft implement <task> [<text>]        Turns a draft into a task, optionally with a new description
  sub-task describe <task> <id> <text>   Changes the brief of a sub-task in To do
  reply <task> <sub-task> <kind> [<text>]
                                         Replies to a sub-task: start, answer, resume, approve or changes
  start-all <task>                       Starts every sub-task in To do and switches the task to auto
  clarify <task>                         Asks the agent to clarify the task again

A task is its directory or its id. A text of - is read from stdin. The home directory defaults to $CLARITY_HOME,
then ~/.clarity. Commands only write files: the agent picks the change up at its next start.
`

type usageError struct{ message string }

func (e usageError) Error() string { return e.message }

func usagef(format string, args ...any) error { return usageError{fmt.Sprintf(format, args...)} }

type env struct {
	home   string
	stdin  io.Reader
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

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("clarity", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	home := flags.String("home", defaultHome(), "")
	if err := flags.Parse(args); err != nil || flags.NArg() == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	err := dispatch(env{home: *home, stdin: stdin, stdout: stdout}, flags.Arg(0), flags.Args()[1:])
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
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
