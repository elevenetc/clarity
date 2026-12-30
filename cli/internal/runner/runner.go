// Package runner starts, resumes and stops the claude agents of tasks and project specs. A runner owns the agents it
// starts: it holds the lock of their directories and follows the requests that other processes leave there.
package runner

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/events"
	"github.com/elevenetc/clarity/cli/internal/git"
	"github.com/elevenetc/clarity/cli/internal/lock"
	"github.com/elevenetc/clarity/cli/internal/store"
	"github.com/elevenetc/clarity/cli/internal/taskbranch"
)

type Runner struct {
	projectsDir string
	// Claude is the executable of the agent, found on the PATH of child processes if empty.
	Claude string
	// Warn reports problems that must not stop a run.
	Warn func(string)

	mu           sync.Mutex
	runs         map[string]*run
	workers      map[string]map[string]*run
	pullRequests map[string]*pullRequest
	locks        map[string]*lock.Lock
	stop         chan struct{}
	done         chan struct{}
}

func New(projectsDir string) *Runner {
	r := &Runner{
		projectsDir:  projectsDir,
		Warn:         func(message string) { fmt.Fprintln(os.Stderr, message) },
		runs:         map[string]*run{},
		workers:      map[string]map[string]*run{},
		pullRequests: map[string]*pullRequest{},
		locks:        map[string]*lock.Lock{},
		stop:         make(chan struct{}),
		done:         make(chan struct{}),
	}
	go r.followRequests()
	return r
}

// Locker serializes other work on task branches, such as merges of the merge queue, with the runner.
func (r *Runner) Locker() sync.Locker { return &r.mu }

func (r *Runner) claude() string {
	if r.Claude != "" {
		return r.Claude
	}
	return git.Executable("claude")
}

func (r *Runner) warnf(format string, args ...any) { r.Warn(fmt.Sprintf(format, args...)) }

func key(dir string) string {
	absolute, _ := filepath.Abs(dir)
	return absolute
}

func (r *Runner) IsRunning(dir string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.runs[key(dir)] != nil || len(r.workers[key(dir)]) > 0
}

// Running lists the directories with a running agent.
func (r *Runner) Running() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	dirs := []string{}
	for dir := range r.runs {
		dirs = append(dirs, dir)
	}
	for dir := range r.workers {
		if r.runs[dir] == nil {
			dirs = append(dirs, dir)
		}
	}
	slices.Sort(dirs)
	return dirs
}

func (r *Runner) acquire(dir string) error {
	if r.locks[dir] != nil {
		return nil
	}
	held, err := lock.Acquire(dir)
	if err != nil {
		return err
	}
	r.locks[dir] = held
	return nil
}

func (r *Runner) releaseUnlessRunning(dir string) {
	if held := r.locks[dir]; held != nil && r.runs[dir] == nil && len(r.workers[dir]) == 0 && r.pullRequests[dir] == nil {
		held.Release()
		delete(r.locks, dir)
	}
}

// Wait returns once the agent of the directory is not running anymore, also after restarts, and its pull request has an
// outcome.
func (r *Runner) Wait(dir string) {
	r.waitFor(func(other string) bool { return other == key(dir) })
}

// WaitIdle returns once no agent runs and no pull request is being created, including the ones started meanwhile.
func (r *Runner) WaitIdle() { r.waitFor(func(string) bool { return true }) }

func (r *Runner) waitFor(isAffected func(string) bool) {
	for {
		r.mu.Lock()
		var waiting []chan struct{}
		for dir, current := range r.runs {
			if isAffected(dir) {
				waiting = append(waiting, current.done)
			}
		}
		for dir, current := range r.pullRequests {
			if isAffected(dir) {
				waiting = append(waiting, current.done)
			}
		}
		for dir, workers := range r.workers {
			for _, current := range workers {
				if isAffected(dir) {
					waiting = append(waiting, current.done)
				}
			}
		}
		r.mu.Unlock()
		if len(waiting) == 0 {
			return
		}
		for _, done := range waiting {
			<-done
		}
	}
}

// Close stops following requests. It does not stop the agents.
func (r *Runner) Close() {
	close(r.stop)
	<-r.done
}

func (r *Runner) Start(taskDir string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.start(key(taskDir))
}

func (r *Runner) tryRecordNewSubTasks(taskDir string, knownIDs []string) {
	if err := store.RecordNewSubTasks(taskDir, knownIDs); err != nil {
		r.warnf("Cannot record new sub-tasks of %s: %v", taskDir, err)
	}
}

func (r *Runner) recordChanges(taskDir string) {
	if err := events.RecordChanges(taskDir); err != nil {
		r.warnf("Cannot record the changes of %s: %v", taskDir, err)
	}
}

func (r *Runner) recordEvent(taskDir string, event doc.Doc) {
	if err := events.Record(taskDir, event); err != nil {
		r.warnf("Cannot record an event of %s: %v", taskDir, err)
	}
}

func (r *Runner) recordSpecWriting(taskDir string) {
	task, err := store.ReadTask(taskDir)
	if err != nil {
		r.warnf("Cannot read %s: %v", taskDir, err)
		return
	}
	if store.IsSpecPhase(task) {
		r.recordEvent(taskDir, doc.Doc{"kind": "spec", "change": events.SpecWriting})
	}
}

// restartIfStopping: the stop reason `restart` starts the agent again as soon as the stopped process has exited,
// `sub-task-deletion` once the files of the sub-task are removed after that.
func (r *Runner) restartIfStopping(taskDir string) error {
	state, err := store.ReadState(taskDir)
	if err != nil {
		return err
	}
	if state["stopReason"] == "user" {
		_, err = store.SetState(taskDir, doc.Doc{"stopReason": "restart"})
	}
	return err
}

func (r *Runner) recordStop(taskDir, reason string) {
	state, err := store.ReadState(taskDir)
	if err != nil {
		r.warnf("Cannot record the stop of %s: %v", taskDir, err)
		return
	}
	if slices.Contains([]any{"user", "app-quit"}, state["stopReason"]) {
		return
	}
	if reason != "restart" && reason != "sub-task-deletion" {
		r.recordEvent(taskDir, doc.Doc{"kind": "run-stopped", "reason": reason})
	}
	if _, err := store.SetState(taskDir, doc.Doc{"stopReason": reason}); err != nil {
		r.warnf("Cannot record the stop of %s: %v", taskDir, err)
	}
}

func (r *Runner) start(taskDir string) error {
	if r.runs[taskDir] != nil {
		return r.restartIfStopping(taskDir)
	}
	state, err := store.ReadState(taskDir)
	if err != nil {
		return err
	}
	if doc.Truthy(state["branchFinalized"]) {
		return r.startPullRequest(taskDir)
	}
	if err := r.acquire(taskDir); err != nil {
		return err
	}
	if err := r.prepareRun(taskDir); err != nil {
		r.releaseUnlessRunning(taskDir)
		return err
	}
	return nil
}

func (r *Runner) prepareRun(taskDir string) error {
	if err := taskbranch.Prepare(taskDir); err != nil {
		_, stateErr := store.SetState(taskDir, doc.Doc{"status": "failed", "error": err.Error()})
		return stateErr
	}
	knownIDs, err := store.ListSubTaskIDs(taskDir)
	if err != nil {
		return err
	}
	state, err := store.ReadState(taskDir)
	if err != nil {
		return err
	}
	if state["stopReason"] == "crash" {
		r.recordEvent(taskDir, doc.Doc{"kind": "run-stopped", "reason": "crash"})
	}
	r.recordChanges(taskDir)
	stopped, err := store.StillStopped(taskDir)
	if err != nil {
		return err
	}
	stoppedIDs := []any{}
	for _, id := range stopped {
		stoppedIDs = append(stoppedIDs, id)
	}
	r.recordEvent(taskDir, doc.Doc{"kind": "run-started", "resumed": doc.Truthy(state["sessionId"]), "stoppedSubTasks": stoppedIDs})
	state, err = store.UpdateState(taskDir, func(state doc.Doc) doc.Doc {
		return doc.Doc{
			"status":          "running",
			"error":           nil,
			"stopReason":      nil,
			"replies":         store.MoveReplies(doc.List(state, "replies"), "queued", "sent"),
			"stoppedSubTasks": stoppedIDs,
		}
	})
	if err != nil {
		return err
	}
	r.recordSpecWriting(taskDir)
	args, err := buildArguments(taskDir, state)
	if err != nil {
		return err
	}
	message, err := buildMessage(taskDir, state)
	if err != nil {
		return err
	}
	sourceDir, err := store.SourceDirOf(taskDir)
	if err != nil {
		return err
	}
	r.spawn(taskDir, spawnOptions{
		args:    args,
		cwd:     sourceDir,
		message: message,
		onSession: func(sessionID any) {
			if _, err := store.SetState(taskDir, doc.Doc{"sessionId": sessionID}); err != nil {
				r.warnf("Cannot save the session of %s: %v", taskDir, err)
			}
		},
		onToolResult: func() {
			r.tryRecordNewSubTasks(taskDir, knownIDs)
			r.recordChanges(taskDir)
		},
		onStop:  func(reason string) { r.recordStop(taskDir, reason) },
		onClose: func(stopped bool, failure any, _ doc.Doc) { r.closeTask(taskDir, knownIDs, stopped, failure) },
	})
	return nil
}

func (r *Runner) closeTask(taskDir string, knownIDs []string, stopped bool, failure any) {
	r.tryRecordNewSubTasks(taskDir, knownIDs)
	r.recordChanges(taskDir)
	if !stopped {
		if failure != nil {
			r.recordEvent(taskDir, doc.Doc{"kind": "run-failed", "error": failure})
		} else {
			r.recordEvent(taskDir, doc.Doc{"kind": "run-finished"})
		}
	}
	clean := !stopped && failure == nil
	status, repliesTo := "idle", "handled"
	switch {
	case stopped:
		status, repliesTo = "interrupted", "queued"
	case failure != nil:
		status, repliesTo = "failed", "queued"
	}
	state, err := store.UpdateState(taskDir, func(state doc.Doc) doc.Doc {
		return doc.Doc{"status": status, "error": failure, "replies": store.MoveReplies(doc.List(state, "replies"), "sent", repliesTo)}
	})
	if err != nil {
		r.warnf("Cannot save the end of the run of %s: %v", taskDir, err)
		return
	}
	hasNewReplies := slices.ContainsFunc(doc.Objects(doc.List(state, "replies")), func(reply doc.Doc) bool {
		return reply["status"] == "queued"
	})
	switch {
	case (clean && hasNewReplies) || state["stopReason"] == "restart":
		if err := r.start(taskDir); err != nil {
			r.warnf("Cannot restart %s: %v", taskDir, err)
		}
	case clean:
		if err := r.finishTask(taskDir); err != nil {
			r.warnf("Cannot finish the task branch of %s: %v", taskDir, err)
		}
	}
}

// ClarifyProject writes the project spec, or refreshes it from the tasks finished since the last run. Tasks that finish
// meanwhile wait for the next run.
func (r *Runner) ClarifyProject(projectDir string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.clarifyProject(key(projectDir))
}

func (r *Runner) clarifyProject(projectDir string) error {
	if r.runs[projectDir] != nil {
		return nil
	}
	project, err := store.ReadProject(projectDir)
	if err != nil {
		return err
	}
	if err := r.acquire(projectDir); err != nil {
		return err
	}
	state, err := store.SetState(projectDir, doc.Doc{"specStatus": "running", "specError": nil})
	if err != nil {
		r.releaseUnlessRunning(projectDir)
		return err
	}
	sourceDir := doc.Str(state, "path")
	tasksToFold := project["tasksToFold"].([]store.SpecToFold)
	message := clarifyProjectMessage(projectDir, sourceDir)
	if spec := doc.Str(project, "spec"); spec != "" {
		message = refreshProjectMessage(projectDir, sourceDir, spec, tasksToFold)
	}
	r.spawn(projectDir, spawnOptions{
		args:    baseArguments(projectDir),
		cwd:     sourceDir,
		message: message,
		onClose: func(stopped bool, failure any, _ doc.Doc) { r.closeProject(projectDir, tasksToFold, stopped, failure) },
	})
	return nil
}

func (r *Runner) closeProject(projectDir string, tasksToFold []store.SpecToFold, stopped bool, failure any) {
	status := "idle"
	if stopped {
		status = "interrupted"
	} else if failure != nil {
		status = "failed"
	}
	if _, err := store.SetState(projectDir, doc.Doc{"specStatus": status, "specError": failure}); err != nil {
		r.warnf("Cannot save the end of the spec run of %s: %v", projectDir, err)
		return
	}
	if stopped || failure != nil {
		return
	}
	ids := make([]string, len(tasksToFold))
	for i, task := range tasksToFold {
		ids[i] = task.ID
	}
	if _, err := store.RecordFoldedTasks(projectDir, ids); err != nil {
		r.warnf("Cannot record the folded tasks of %s: %v", projectDir, err)
	}
	if err := r.startNewProject(projectDir); err != nil {
		if _, stateErr := store.SetState(projectDir, doc.Doc{"specError": "Cannot create the task of the new project: " + err.Error()}); stateErr != nil {
			r.warnf("%v", stateErr)
		}
	}
}

func (r *Runner) startNewProject(projectDir string) error {
	taskDir, err := store.CreateNewProjectTask(filepath.Dir(projectDir), projectDir, time.Now())
	if err != nil || taskDir == "" {
		return err
	}
	return r.start(taskDir)
}

func (r *Runner) stopAgent(dir, reason string) {
	current := r.runs[dir]
	if current == nil {
		return
	}
	current.stopped = true
	if current.onStop != nil {
		current.onStop(reason)
	}
	if current.cmd != nil && current.cmd.Process != nil {
		current.cmd.Process.Signal(syscall.SIGTERM)
	}
}

// Stop interrupts the agent without marking its sub-tasks as stopped.
func (r *Runner) Stop(dir, reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopAgent(key(dir), reason)
}

func (r *Runner) StopTask(taskDir string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stopTask(key(taskDir))
}

func (r *Runner) stopTask(taskDir string) error {
	if r.runs[taskDir] == nil {
		return nil
	}
	if _, err := store.MarkAllStopped(taskDir); err != nil {
		return err
	}
	r.stopAgent(taskDir, "user")
	return nil
}

// StopSubTask holds one sub-task and resumes the session for the others, or stops the task if none can move.
func (r *Runner) StopSubTask(taskDir, subTaskID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stopSubTask(key(taskDir), subTaskID)
}

func (r *Runner) stopSubTask(taskDir, subTaskID string) error {
	task, err := store.ReadTask(taskDir)
	if err != nil {
		return err
	}
	if r.runs[taskDir] == nil || task["status"] != "running" || doc.Truthy(task["stopReason"]) {
		return errors.New("Task is not running")
	}
	var subTask doc.Doc
	for _, other := range store.TaskSubTasks(task) {
		if other["id"] == subTaskID {
			subTask = other
		}
	}
	if subTask == nil {
		return fmt.Errorf("Unknown sub-task: %s", subTaskID)
	}
	if subTask["state"] != "in_progress" || subTask["stopped"] == true {
		return errors.New("Sub-task is not in progress")
	}
	if _, err := store.MarkStopped(taskDir, []string{subTaskID}); err != nil {
		return err
	}
	event := doc.Doc{"kind": "sub-task-stopped", "subTaskId": subTaskID}
	if title, ok := subTask["title"]; ok {
		event["title"] = title
	}
	r.recordEvent(taskDir, event)
	workLeft, err := store.HasWorkLeft(taskDir)
	if err != nil {
		return err
	}
	reason := "user"
	if workLeft {
		reason = "restart"
	}
	r.stopAgent(taskDir, reason)
	return nil
}

func (r *Runner) Resume(taskDir string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.resume(key(taskDir))
}

func (r *Runner) resume(taskDir string) error {
	if _, err := store.ResumeAllStopped(taskDir); err != nil {
		return err
	}
	return r.start(taskDir)
}

// StopAll stops every agent and every creation of a pull request as if the app quit: they continue at the next start.
func (r *Runner) StopAll() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for dir := range r.runs {
		r.stopAgent(dir, "app-quit")
	}
	for dir, workers := range r.workers {
		for id := range workers {
			r.stopWorker(dir, id)
		}
	}
	r.cancelPullRequests(func(string) bool { return true })
}

// stopAgentsAndWait repeats until no affected agent runs: an agent writes state files when it exits and may be started
// again right then.
func (r *Runner) stopAgentsAndWait(isAffected func(string) bool, reason string) {
	for {
		r.mu.Lock()
		var waiting []chan struct{}
		for dir, current := range r.runs {
			if isAffected(dir) {
				waiting = append(waiting, current.done)
				r.stopAgent(dir, reason)
			}
		}
		r.mu.Unlock()
		if len(waiting) == 0 {
			return
		}
		for _, done := range waiting {
			<-done
		}
	}
}
