package main

import (
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/elevenetc/clarity/cli/internal/agentlog"
	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/events"
	"github.com/elevenetc/clarity/cli/internal/git"
	"github.com/elevenetc/clarity/cli/internal/result"
	"github.com/elevenetc/clarity/cli/internal/store"
	"github.com/elevenetc/clarity/cli/internal/trace"
)

func dispatch(e env, command string, args []string) error {
	switch command {
	case "board":
		return board(e, args)
	case "projects":
		return projects(e, args)
	case "settings":
		return settings(e, args)
	case "spec":
		return readSpec(e, args)
	case "branch":
		return branch(e, args)
	case "task":
		return task(e, args)
	case "results":
		return results(e, args)
	case "trace":
		return readTrace(e, args)
	case "project":
		return project(e, args)
	case "draft":
		return draft(e, args)
	case "sub-task":
		return subTask(e, args)
	case "reply":
		return reply(e, args)
	case "start-all":
		return startAll(e, args)
	case "clarify":
		return clarify(e, args)
	case "run":
		return runTask(e, args)
	case "stop":
		return stop(e, args)
	case "resume":
		return resume(e, args)
	case "diff":
		return diff(e, args)
	case "approve":
		return approve(e, args)
	case "create-pr":
		return createPullRequest(e, args)
	case "retry-merge":
		return retryMerge(e, args)
	case "recover":
		return recoverInterrupted(e, args)
	case "serve":
		return serve(e, args)
	default:
		return usagef("Unknown command: %s", command)
	}
}

func printJSON(out io.Writer, value any) error {
	data, err := doc.Marshal(value)
	if err != nil {
		return err
	}
	_, err = out.Write(data)
	return err
}

func expectArgs(args []string, names ...string) error {
	if len(args) != len(names) {
		return usagef("Expected %s", strings.Join(names, " "))
	}
	return nil
}

// resolveTask accepts the directory of a task or its id.
func resolveTask(e env, arg string) (string, error) {
	if strings.ContainsRune(arg, filepath.Separator) {
		return store.CheckedTaskDir(e.projectsDir(), arg)
	}
	matches, _ := filepath.Glob(filepath.Join(e.projectsDir(), "*", "tasks", arg, "state.json"))
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("Unknown task: %s", arg)
	case 1:
		return filepath.Dir(matches[0]), nil
	default:
		return "", fmt.Errorf("Task id %s is ambiguous, use its directory", arg)
	}
}

func board(e env, args []string) error {
	if err := expectArgs(args); err != nil {
		return err
	}
	all, err := store.ListProjects(e.projectsDir())
	if err != nil {
		return err
	}
	return printJSON(e.stdout, all)
}

func projects(e env, args []string) error {
	if err := expectArgs(args); err != nil {
		return err
	}
	all, err := store.ListProjects(e.projectsDir())
	if err != nil {
		return err
	}
	table := tabwriter.NewWriter(e.stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "PATH\tTASKS\tRUNNING\tDIRECTORY")
	for _, project := range all {
		tasks := store.ProjectTasks(project)
		running := 0
		for _, task := range tasks {
			if task["status"] == "running" {
				running++
			}
		}
		fmt.Fprintf(table, "%s\t%d\t%d\t%s\n", doc.Str(project, "path"), len(tasks), running, doc.Str(project, "dir"))
	}
	return table.Flush()
}

func settings(e env, args []string) error {
	if len(args) > 0 && args[0] == "set" {
		return settingsSet(e, args[1:])
	}
	if err := expectArgs(args); err != nil {
		return err
	}
	values, err := store.ReadSettings(e.home)
	if err != nil {
		return err
	}
	return printJSON(e.stdout, values)
}

func readSpec(e env, args []string) error {
	if err := expectArgs(args, "<project-or-task>"); err != nil {
		return err
	}
	directory := args[0]
	if !strings.ContainsRune(directory, filepath.Separator) {
		taskDir, err := resolveTask(e, directory)
		if err != nil {
			return err
		}
		directory = taskDir
	}
	content, err := store.ReadSpec(directory)
	if err != nil {
		return err
	}
	return printJSON(e.stdout, content)
}

func branch(e env, args []string) error {
	if err := expectArgs(args, "<dir>"); err != nil {
		return err
	}
	name := git.CurrentBranch(args[0])
	if name == "" {
		return fmt.Errorf("No current branch in %s", args[0])
	}
	_, err := fmt.Fprintln(e.stdout, name)
	return err
}

func task(e env, args []string) error {
	if len(args) == 0 {
		return usagef("Expected a task command")
	}
	command, args := args[0], args[1:]
	switch command {
	case "show":
		return taskShow(e, args)
	case "events":
		return taskEvents(e, args)
	case "log":
		return taskLog(e, args)
	case "duration":
		return taskDuration(e, args)
	case "create":
		return taskCreate(e, args)
	case "delete":
		return taskDelete(e, args)
	default:
		return usagef("Unknown task command: %s", command)
	}
}

func taskShow(e env, args []string) error {
	if err := expectArgs(args, "<task>"); err != nil {
		return err
	}
	dir, err := resolveTask(e, args[0])
	if err != nil {
		return err
	}
	value, err := store.ReadTask(dir)
	if err != nil {
		return err
	}
	return printJSON(e.stdout, value)
}

func taskEvents(e env, args []string) error {
	if err := expectArgs(args, "<task>"); err != nil {
		return err
	}
	dir, err := resolveTask(e, args[0])
	if err != nil {
		return err
	}
	value, err := events.ReadTask(dir)
	if err != nil {
		return err
	}
	return printJSON(e.stdout, value)
}

// parseInterspersed accepts flags before and after the positional arguments.
func parseInterspersed(flags *flag.FlagSet, args []string) ([]string, error) {
	flags.SetOutput(io.Discard)
	var positional []string
	for {
		if err := flags.Parse(args); err != nil {
			return nil, usagef("%s", err)
		}
		if flags.NArg() == 0 {
			return positional, nil
		}
		positional = append(positional, flags.Arg(0))
		args = flags.Args()[1:]
	}
}

func taskLog(e env, args []string) error {
	flags := flag.NewFlagSet("task log", flag.ContinueOnError)
	subTask := flags.String("sub-task", "", "")
	positional, err := parseInterspersed(flags, args)
	if err != nil {
		return err
	}
	if err := expectArgs(positional, "<task>"); err != nil {
		return err
	}
	dir, err := resolveTask(e, positional[0])
	if err != nil {
		return err
	}
	value, err := agentlog.ReadSubTask(dir, *subTask)
	if err != nil {
		return err
	}
	return printJSON(e.stdout, value)
}

func taskDuration(e env, args []string) error {
	if err := expectArgs(args, "<task>", "<sub-task>"); err != nil {
		return err
	}
	dir, err := resolveTask(e, args[0])
	if err != nil {
		return err
	}
	value, err := result.ReadSubTaskDuration(dir, args[1], time.Now())
	if err != nil {
		return err
	}
	return printJSON(e.stdout, value)
}

func results(e env, args []string) error {
	if len(args) == 0 {
		return usagef("Expected <task>...")
	}
	dirs := make([]string, len(args))
	for i, arg := range args {
		dir, err := resolveTask(e, arg)
		if err != nil {
			return err
		}
		dirs[i] = dir
	}
	return printJSON(e.stdout, result.ReadTasks(dirs))
}

func readTrace(e env, args []string) error {
	if err := expectArgs(args, "<task>"); err != nil {
		return err
	}
	dir, err := resolveTask(e, args[0])
	if err != nil {
		return err
	}
	value, err := trace.Read(dir)
	if err != nil {
		return err
	}
	return printJSON(e.stdout, value)
}
