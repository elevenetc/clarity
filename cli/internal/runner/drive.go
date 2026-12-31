package runner

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/schedule"
	"github.com/elevenetc/clarity/cli/internal/store"
	"github.com/elevenetc/clarity/cli/internal/taskbranch"
)

const (
	defaultMaxWorkers = 3
	maxConflicts      = 3
)

// coreReplyKinds are the replies the core handles without the planner.
var coreReplyKinds = []string{"start", "resume", "approve", "changes"}

// advance moves a running task on after anything changed: it applies the results of finished workers and the replies
// of the user, starts the planner if it has something to do, starts workers within the free slots, and ends the run
// once nothing runs anymore. Results of a task that does not run wait for its next start. Call it with the runner
// locked.
func (r *Runner) advance(taskDir string) {
	if err := r.step(taskDir); err != nil {
		r.warnf("Cannot continue %s: %v", taskDir, err)
	}
}

func (r *Runner) step(taskDir string) error {
	state, err := store.ReadState(taskDir)
	if err != nil {
		return err
	}
	if state["status"] == "running" && !isStopping(state) {
		if err := r.applyWorkerResults(taskDir); err != nil {
			return err
		}
		if err := r.applyReplies(taskDir); err != nil {
			return err
		}
		if err := r.stopWorkersOutOfProgress(taskDir); err != nil {
			return err
		}
		if state, err = store.ReadState(taskDir); err != nil {
			return err
		}
		if r.runs[taskDir] == nil && state["stopReason"] == nil && needsPlanner(state) {
			if err := r.startPlanner(taskDir); err != nil {
				return err
			}
		}
		if err := r.schedule(taskDir); err != nil {
			return err
		}
		if !r.isDriving(taskDir) && state["stopReason"] == nil {
			if err := r.review(taskDir); err != nil {
				return err
			}
		}
	}
	r.recordChanges(taskDir)
	if !r.isDriving(taskDir) {
		return r.end(taskDir)
	}
	return nil
}

// end closes the run of a task once neither the planner nor a worker runs.
func (r *Runner) end(taskDir string) error {
	defer r.releaseUnlessRunning(taskDir)
	state, err := store.ReadState(taskDir)
	if err != nil {
		return err
	}
	switch {
	case state["stopReason"] != nil && state["status"] == "running":
		_, err = store.UpdateState(taskDir, func(state doc.Doc) doc.Doc {
			return doc.Doc{"status": "interrupted", "replies": store.MoveReplies(doc.List(state, "replies"), "sent", "queued")}
		})
		return err
	case state["status"] == "running":
		r.recordEvent(taskDir, doc.Doc{"kind": "run-finished"})
		if _, err := store.SetState(taskDir, doc.Doc{"status": "idle"}); err != nil {
			return err
		}
		return r.finishTask(taskDir)
	}
	return nil
}

// advanceOthers gives free slots to the other running tasks of this runner.
func (r *Runner) advanceOthers(taskDir string) {
	dirs := []string{}
	for dir := range r.locks {
		if dir != taskDir {
			dirs = append(dirs, dir)
		}
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		if state, err := store.ReadState(dir); err == nil && state["status"] == "running" && !isStopping(state) {
			r.advance(dir)
		}
	}
}

func (r *Runner) maxWorkers() int {
	settings, err := store.ReadSettings(filepath.Dir(r.projectsDir))
	if count, ok := settings["maxWorkers"].(float64); err == nil && ok && count >= 1 {
		return int(count)
	}
	return defaultMaxWorkers
}

func (r *Runner) workerCount() int {
	count := 0
	for _, workers := range r.workers {
		count += len(workers)
	}
	return count
}

// schedule starts workers for the ready sub-tasks. While the planner runs it may still rewrite sub-tasks in todo, so
// only sub-tasks in progress continue then.
func (r *Runner) schedule(taskDir string) error {
	task, err := store.ReadTask(taskDir)
	if err != nil {
		return err
	}
	subTasks := schedule.SubTasksOf(task)
	if r.runs[taskDir] != nil {
		for i := range subTasks {
			if subTasks[i].State == "todo" {
				subTasks[i].Started = false
			}
		}
	}
	running := []string{}
	for id := range r.workers[taskDir] {
		running = append(running, id)
	}
	for _, id := range schedule.Ready(subTasks, running, r.maxWorkers()-r.workerCount()) {
		if err := r.launchSubTask(taskDir, task, id); err != nil {
			r.recordEvent(taskDir, doc.Doc{"kind": "run-failed", "error": "Cannot start " + id + ": " + err.Error()})
			_, stateErr := store.SetState(taskDir, doc.Doc{"status": "failed", "error": "Cannot start " + id + ": " + err.Error()})
			return stateErr
		}
	}
	return nil
}

func (r *Runner) launchSubTask(taskDir string, task doc.Doc, subTaskID string) error {
	subTask := findSubTask(task, subTaskID)
	worker := store.Worker(task, subTaskID)
	instruction := doc.Str(worker, "instruction")
	if subTask["state"] == "todo" {
		branch, worktree, err := taskbranch.PrepareSubTask(taskDir, subTaskID)
		if err != nil {
			return err
		}
		if err := store.UpdateSubTask(taskDir, subTaskID, doc.Doc{"state": "in_progress", "branch": branch, "worktree": worktree, "note": nil}); err != nil {
			return err
		}
		r.recordChanges(taskDir)
		if instruction == "" && doc.Truthy(worker["sessionId"]) {
			instruction = "Continue the sub-task. Its description may have changed and now reads:\n\n" + jsText(subTask["description"]) +
				"\n\nCheck the worktree first."
		}
	}
	return r.startWorker(taskDir, subTaskID, instruction)
}

func (r *Runner) stopWorkersOutOfProgress(taskDir string) error {
	task, err := store.ReadTask(taskDir)
	if err != nil {
		return err
	}
	for id := range r.workers[taskDir] {
		if subTask := findSubTask(task, id); subTask == nil || subTask["state"] != "in_progress" {
			r.stopWorker(taskDir, id)
		}
	}
	return nil
}

// applyReplies acts on the replies of the core, then marks each handled. Each action checks the state of its sub-task
// first, so a reply that an interruption left in the queue never acts twice.
func (r *Runner) applyReplies(taskDir string) error {
	state, err := store.ReadState(taskDir)
	if err != nil {
		return err
	}
	for _, reply := range store.QueuedReplies(state, coreReplyKinds) {
		task, err := store.ReadTask(taskDir)
		if err != nil {
			return err
		}
		id := doc.Str(reply, "subTaskId")
		inReview := findSubTask(task, id)["state"] == "review"
		switch {
		case reply["kind"] == "approve" && inReview:
			if err := r.merge(taskDir, id, nil); err != nil {
				return err
			}
		case reply["kind"] == "changes" && inReview:
			instruction := "The user reviewed your change and asks for changes:\n\n" + doc.Str(reply, "text") +
				"\n\nMake them in a new commit and return the result again."
			if _, err := store.UpdateWorker(taskDir, id, doc.Doc{"instruction": instruction}); err != nil {
				return err
			}
			if err := store.UpdateSubTask(taskDir, id, doc.Doc{"state": "in_progress", "note": nil}); err != nil {
				return err
			}
		}
		if err := store.HandleReply(taskDir, reply); err != nil {
			return err
		}
	}
	return nil
}

// applyWorkerResults turns the outcome of each worker that exited into the state of its sub-task, once. A result of a
// sub-task that left in progress meanwhile, or was stopped or deleted, is dropped.
func (r *Runner) applyWorkerResults(taskDir string) error {
	task, err := store.ReadTask(taskDir)
	if err != nil {
		return err
	}
	workers, _ := doc.Object(task["workers"])
	ids := []string{}
	for id := range workers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	stopped := doc.List(task, "stoppedSubTasks")
	for _, id := range ids {
		worker := store.Worker(task, id)
		status := worker["status"]
		if r.workers[taskDir][id] != nil || (status != store.WorkerFinished && status != store.WorkerFailed) {
			continue
		}
		subTask := findSubTask(task, id)
		if subTask != nil && subTask["state"] == "in_progress" && !doc.Contains(stopped, id) {
			var err error
			if status == store.WorkerFailed {
				err = r.holdFailedWorker(taskDir, id, doc.Str(worker, "error"))
			} else {
				result, _ := doc.Object(worker["result"])
				err = r.applyResult(taskDir, id, result)
			}
			if err != nil {
				return err
			}
		}
		if _, err := store.UpdateWorker(taskDir, id, doc.Doc{"status": store.WorkerApplied}); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runner) holdFailedWorker(taskDir, subTaskID, failure string) error {
	if _, err := store.MarkStopped(taskDir, []string{subTaskID}); err != nil {
		return err
	}
	return store.UpdateSubTask(taskDir, subTaskID, doc.Doc{"note": "The worker failed: " + failure + " Resume it to try again."})
}

func (r *Runner) applyResult(taskDir, subTaskID string, result doc.Doc) error {
	summary := doc.Str(result, "summary")
	switch result["outcome"] {
	case "committed":
		note := summary
		if reason := doc.Str(result, "reviewReason"); result["needsReview"] == true && reason != "" {
			note += " " + reason
		}
		if result["needsReview"] == true && !reviewsAtTheEnd(taskDir) {
			return store.UpdateSubTask(taskDir, subTaskID, doc.Doc{"state": "review", "note": note})
		}
		return r.merge(taskDir, subTaskID, note)
	case "nothing-to-build":
		if err := taskbranch.DropSubTask(taskDir, subTaskID); err != nil {
			return err
		}
		return store.UpdateSubTask(taskDir, subTaskID, doc.Doc{"state": "done", "commits": []any{}, "note": summary, "branch": nil, "worktree": nil})
	case "question":
		question, _ := doc.Object(result["question"])
		id, err := store.AddSpecQuestion(taskDir, doc.Str(question, "text"), doc.Strings(doc.List(question, "options")))
		if err != nil {
			return err
		}
		return store.UpdateSubTask(taskDir, subTaskID, doc.Doc{"state": "clarify", "questions": []any{id}, "note": summary})
	case "waiting":
		task, err := store.ReadTask(taskDir)
		if err != nil {
			return err
		}
		dependsOn := doc.Strings(doc.List(findSubTask(task, subTaskID), "dependsOn"))
		for _, other := range doc.Strings(doc.List(result, "waitsFor")) {
			if !slices.Contains(dependsOn, other) && other != subTaskID {
				dependsOn = append(dependsOn, other)
			}
		}
		return store.UpdateSubTask(taskDir, subTaskID, doc.Doc{"state": "todo", "dependsOn": dependsOn, "note": summary})
	}
	return fmt.Errorf("Unknown worker outcome %v", result["outcome"])
}

// merge brings a sub-task into the task branch. A conflict goes back to its worker, at most maxConflicts times, other
// problems to the user in review. A nil note keeps the note of the sub-task.
func (r *Runner) merge(taskDir, subTaskID string, note any) error {
	state, err := store.ReadState(taskDir)
	if err != nil {
		return err
	}
	merged := doc.Strings(doc.List(store.Worker(state, subTaskID), "mergedCommits"))
	commits, err := taskbranch.MergeSubTask(taskDir, subTaskID, merged, func(commits []string) error {
		_, err := store.UpdateWorker(taskDir, subTaskID, doc.Doc{"mergedCommits": commits})
		return err
	})
	switch {
	case errors.Is(err, taskbranch.ErrConflict):
		state, stateErr := store.ReadState(taskDir)
		if stateErr != nil {
			return stateErr
		}
		attempts := int(doc.Num(store.Worker(state, subTaskID), "conflicts"))
		if attempts >= maxConflicts {
			return store.UpdateSubTask(taskDir, subTaskID, doc.Doc{"state": "review",
				"note": fmt.Sprintf("Merging into the task branch still conflicts after %d attempts. Resolve it in the worktree, then approve.", attempts)})
		}
		instruction := "Your branch conflicts with the task branch " + taskBranchName(state) + ", or the worktree has uncommitted " +
			"changes. Merge the task branch into your branch, resolve the conflicts, verify, commit and return the result again."
		if _, err := store.UpdateWorker(taskDir, subTaskID, doc.Doc{"instruction": instruction, "conflicts": float64(attempts + 1)}); err != nil {
			return err
		}
		return store.UpdateSubTask(taskDir, subTaskID, doc.Doc{"state": "in_progress"})
	case err != nil:
		return store.UpdateSubTask(taskDir, subTaskID, doc.Doc{"state": "review", "note": "Cannot merge: " + err.Error()})
	}
	change := doc.Doc{"state": "done", "commits": commits, "branch": nil, "worktree": nil}
	if note != nil {
		change["note"] = note
	}
	return store.UpdateSubTask(taskDir, subTaskID, change)
}

// reviewsAtTheEnd: a task that requires review gets one review of the whole task branch, with the reasons of the
// workers that asked for one, instead of a stop at each such sub-task.
func reviewsAtTheEnd(taskDir string) bool {
	state, err := store.ReadState(taskDir)
	return err == nil && state["requireReview"] == true && doc.Truthy(state["taskBranch"])
}

func taskBranchName(state doc.Doc) string {
	branch, _ := doc.Object(state["taskBranch"])
	return doc.Str(branch, "name")
}
