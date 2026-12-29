package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/lock"
	"github.com/elevenetc/clarity/cli/internal/mergequeue"
	"github.com/elevenetc/clarity/cli/internal/runner"
	"github.com/elevenetc/clarity/cli/internal/store"
	"github.com/elevenetc/clarity/cli/internal/taskbranch"
)

// Exit codes of run, approve and create-pr, after 1 for errors and 2 for wrong usage.
const (
	exitDone        = 0
	exitNeedsUser   = 3
	exitFailed      = 4
	exitInterrupted = 5
	exitWaiting     = 6
)

func (e env) newRunner() *runner.Runner {
	r := runner.New(e.projectsDir())
	r.Warn = func(message string) { fmt.Fprintln(e.stderr, message) }
	return r
}

// stopOnSignal stops the agents like quitting the app does, so that they resume at the next start. A second signal ends
// the process at once.
func stopOnSignal(r *runner.Runner) (stopped <-chan struct{}, release func()) {
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	received := make(chan struct{})
	done := make(chan struct{})
	go func() {
		select {
		case <-signals:
			close(received)
			r.StopAll()
		case <-done:
			return
		}
		select {
		case <-signals:
			os.Exit(130)
		case <-done:
		}
	}()
	return received, func() {
		signal.Stop(signals)
		close(done)
	}
}

// outcome describes the state a run left the task in.
func outcome(task doc.Doc) (int, string) {
	subTasks := store.TaskSubTasks(task)
	done := 0
	for _, subTask := range subTasks {
		if subTask["state"] == "done" {
			done++
		}
	}
	status := doc.Str(task, "status")
	parts := []string{fmt.Sprintf("%s: %d/%d sub-tasks done", status, done, len(subTasks))}
	code := exitNeedsUser
	branch, hasBranch := doc.Object(task["taskBranch"])
	switch {
	case status == "failed":
		code = exitFailed
	case status == "interrupted":
		code = exitInterrupted
	case task["branchFinalized"] == true && doc.Truthy(task["featureBranch"]):
		code = exitDone
		parts = append(parts, "kept as "+doc.Str(branch, "name"))
		switch {
		case doc.Truthy(task["pullRequestUrl"]):
			parts = append(parts, "pull request "+doc.Str(task, "pullRequestUrl"))
		case doc.Truthy(task["pullRequestError"]):
			code = exitFailed
			parts = append(parts, "pull request failed")
		case taskbranch.IsPullRequestPending(task):
			code = exitInterrupted
			parts = append(parts, "pull request not created yet")
		}
	case task["branchFinalized"] == true:
		code = exitDone
		parts = append(parts, "merged into "+doc.Str(branch, "target"))
	case task["waitingForTarget"] == true:
		code = exitWaiting
		parts = append(parts, "waiting for a clean checkout of "+doc.Str(branch, "target"))
	case task["awaitingReview"] == true:
		code = exitDone
		parts = append(parts, "awaiting review")
	case !hasBranch && store.AllDone(subTasks, store.TaskProblems(task)):
		code = exitDone
	}
	summary := strings.Join(parts, ", ")
	for _, key := range []string{"error", "mergeError", "pullRequestError"} {
		if text := doc.Str(task, key); text != "" {
			summary += "\n" + text
		}
	}
	return code, summary
}

func runTask(e env, args []string) error {
	flags := flag.NewFlagSet("run", flag.ContinueOnError)
	resume := flags.Bool("resume", false, "")
	until := flags.String("until", "done", "")
	asJSON := flags.Bool("json", false, "")
	positional, err := parseInterspersed(flags, args)
	if err != nil {
		return err
	}
	if err := expectArgs(positional, "<task>"); err != nil {
		return err
	}
	if *until != "done" && *until != "merged" {
		return usagef("--until is done or merged")
	}
	taskDir, err := resolveTask(e, positional[0])
	if err != nil {
		return err
	}
	if err := checkUnowned(taskDir); err != nil {
		return err
	}
	r := e.newRunner()
	defer r.Close()
	interrupted, release := stopOnSignal(r)
	defer release()
	start := r.Start
	if *resume {
		start = r.Resume
	}
	if err := start(taskDir); err != nil {
		return err
	}
	r.WaitIdle()
	if *until == "merged" {
		waitForMerge(e, r, taskDir, interrupted)
	}
	task, err := store.ReadTask(taskDir)
	if err != nil {
		return err
	}
	code, summary := outcome(task)
	if *asJSON {
		if err := printJSON(e.stdout, task); err != nil {
			return err
		}
	} else if err := printLine(e, summary); err != nil {
		return err
	}
	if code != exitDone {
		return exitError{code}
	}
	return nil
}

// checkUnowned refuses a task that another process runs. The app does not lock its tasks, so a running task without a
// lock may belong to it, or to a process that died.
func checkUnowned(dir string) error {
	if pid := lock.Holder(dir); pid != 0 {
		return &lock.HeldError{Dir: dir, PID: pid}
	}
	state, err := store.ReadState(dir)
	if err != nil {
		return err
	}
	if state["status"] == "draft" {
		return fmt.Errorf("%s is a draft, implement it first with `clarity draft implement`", dir)
	}
	if state["status"] == "running" || state["specStatus"] == "running" {
		return fmt.Errorf("%s has the status running, but no clarity process runs it. If the app does not run it either, "+
			"mark it as interrupted with `clarity recover`", dir)
	}
	return nil
}

func waitForMerge(e env, r *runner.Runner, taskDir string, interrupted <-chan struct{}) {
	queue := mergequeue.New(e.projectsDir(), r.Locker(), func(message string) { fmt.Fprintln(e.stderr, message) })
	defer queue.Close()
	if err := queue.Retry(taskDir); err != nil {
		fmt.Fprintln(e.stderr, err)
		return
	}
	for {
		task, err := store.ReadTask(taskDir)
		if err != nil || task["waitingForTarget"] != true {
			return
		}
		select {
		case <-interrupted:
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func stop(e env, args []string) error {
	flags := flag.NewFlagSet("stop", flag.ContinueOnError)
	subTaskID := flags.String("sub-task", "", "")
	wait := flags.Bool("wait", false, "")
	positional, err := parseInterspersed(flags, args)
	if err != nil {
		return err
	}
	if err := expectArgs(positional, "<task>"); err != nil {
		return err
	}
	taskDir, err := resolveTask(e, positional[0])
	if err != nil {
		return err
	}
	request := runner.Request{Action: "stop"}
	if *subTaskID != "" {
		request = runner.Request{Action: "stop-sub-task", SubTaskID: *subTaskID}
	}
	if err := send(taskDir, request); err != nil {
		return err
	}
	if !*wait || *subTaskID != "" {
		return nil
	}
	for lock.Holder(taskDir) != 0 {
		time.Sleep(100 * time.Millisecond)
	}
	return nil
}

func send(taskDir string, request runner.Request) error {
	err := runner.Send(taskDir, request)
	if errors.Is(err, runner.ErrNoOwner) {
		return fmt.Errorf("No clarity process runs %s. A task that the app runs can only be changed in the app", taskDir)
	}
	return err
}

func resume(e env, args []string) error {
	if err := expectArgs(args, "<task>"); err != nil {
		return err
	}
	taskDir, err := resolveTask(e, args[0])
	if err != nil {
		return err
	}
	if lock.Holder(taskDir) == 0 {
		return fmt.Errorf("No clarity process runs %s, resume it with `clarity run --resume`", taskDir)
	}
	return send(taskDir, runner.Request{Action: "resume"})
}

func deleteSubTask(e env, taskDir, subTaskID string) error {
	if lock.Holder(taskDir) != 0 {
		return send(taskDir, runner.Request{Action: "delete-sub-task", SubTaskID: subTaskID})
	}
	if err := checkUnowned(taskDir); err != nil {
		return err
	}
	r := e.newRunner()
	defer r.Close()
	if err := r.DeleteSubTask(taskDir, subTaskID); err != nil {
		return err
	}
	r.WaitIdle()
	return nil
}

func diff(e env, args []string) error {
	flags := flag.NewFlagSet("diff", flag.ContinueOnError)
	asJSON := flags.Bool("json", false, "")
	positional, err := parseInterspersed(flags, args)
	if err != nil {
		return err
	}
	if err := expectArgs(positional, "<task>"); err != nil {
		return err
	}
	taskDir, err := resolveTask(e, positional[0])
	if err != nil {
		return err
	}
	value, err := taskbranch.TaskDiff(e.projectsDir(), taskDir)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(e.stdout, value)
	}
	return printLine(e, value.Diff)
}

func approve(e env, args []string) error {
	flags := flag.NewFlagSet("approve", flag.ContinueOnError)
	tip := flags.String("tip", "", "")
	initial := flags.String("initial", "", "")
	positional, err := parseInterspersed(flags, args)
	if err != nil {
		return err
	}
	if err := expectArgs(positional, "<task>"); err != nil {
		return err
	}
	taskDir, err := resolveTask(e, positional[0])
	if err != nil {
		return err
	}
	approval := taskbranch.Approval{Tip: *tip, Initial: *initial}
	if approval.Tip == "" || approval.Initial == "" {
		current, err := taskbranch.TaskDiff(e.projectsDir(), taskDir)
		if err != nil {
			return err
		}
		approval = current.Approval
	}
	return finishInForeground(e, taskDir, func(r *runner.Runner) error { return r.Approve(taskDir, &approval) })
}

func createPullRequest(e env, args []string) error {
	if err := expectArgs(args, "<task>"); err != nil {
		return err
	}
	taskDir, err := resolveTask(e, args[0])
	if err != nil {
		return err
	}
	return finishInForeground(e, taskDir, func(r *runner.Runner) error { return r.CreatePullRequest(taskDir) })
}

// finishInForeground waits for the pull request that the action may start.
func finishInForeground(e env, taskDir string, action func(*runner.Runner) error) error {
	r := e.newRunner()
	defer r.Close()
	_, release := stopOnSignal(r)
	defer release()
	if err := action(r); err != nil {
		return err
	}
	r.WaitIdle()
	return reportOutcome(e, taskDir)
}

func reportOutcome(e env, taskDir string) error {
	task, err := store.ReadTask(taskDir)
	if err != nil {
		return err
	}
	code, summary := outcome(task)
	if err := printLine(e, summary); err != nil {
		return err
	}
	if code != exitDone {
		return exitError{code}
	}
	return nil
}

func reportTask(e env, taskDir string) error {
	task, err := store.ReadTask(taskDir)
	if err != nil {
		return err
	}
	_, summary := outcome(task)
	return printLine(e, summary)
}

func retryMerge(e env, args []string) error {
	if err := expectArgs(args, "<task>"); err != nil {
		return err
	}
	taskDir, err := resolveTask(e, args[0])
	if err != nil {
		return err
	}
	task, err := store.ReadTask(taskDir)
	if err != nil {
		return err
	}
	if task["waitingForTarget"] != true {
		return errors.New("Task does not wait for a merge")
	}
	if err := taskbranch.Finish(taskDir); err != nil {
		return err
	}
	return reportTask(e, taskDir)
}

func clarifyProject(e env, args []string) error {
	if err := expectArgs(args, "<project>"); err != nil {
		return err
	}
	projectDir, err := absolute(args[0])
	if err != nil {
		return err
	}
	if _, err := store.ReadProject(projectDir); err != nil {
		return fmt.Errorf("Not a project directory: %s", projectDir)
	}
	if err := checkUnowned(projectDir); err != nil {
		return err
	}
	r := e.newRunner()
	defer r.Close()
	_, release := stopOnSignal(r)
	defer release()
	if err := r.ClarifyProject(projectDir); err != nil {
		return err
	}
	r.WaitIdle()
	state, err := store.ReadState(projectDir)
	if err != nil {
		return err
	}
	summary := doc.Str(state, "specStatus")
	if text := doc.Str(state, "specError"); text != "" {
		summary += "\n" + text
	}
	if err := printLine(e, summary); err != nil {
		return err
	}
	switch state["specStatus"] {
	case "failed":
		return exitError{exitFailed}
	case "interrupted":
		return exitError{exitInterrupted}
	}
	return nil
}

func recoverInterrupted(e env, args []string) error {
	if err := expectArgs(args); err != nil {
		return err
	}
	resumable, err := store.RecoverInterruptedExcept(e.projectsDir(), func(dir string) bool { return lock.Holder(dir) != 0 })
	if err != nil {
		return err
	}
	for _, dir := range resumable {
		if err := printLine(e, dir); err != nil {
			return err
		}
	}
	return nil
}
