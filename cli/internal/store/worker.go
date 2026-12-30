package store

import (
	"path/filepath"

	"github.com/elevenetc/clarity/cli/internal/doc"
)

// Worker statuses in `workers.<sub-task id>.status` of state.json.
const (
	WorkerRunning  = "running"
	WorkerFinished = "finished"
	WorkerFailed   = "failed"
	WorkerStopped  = "stopped"
	// WorkerApplied is a finished or failed worker whose outcome the core applied to its sub-task.
	WorkerApplied = "applied"
)

func WorktreeOf(taskDir, subTaskID string) string { return worktreeOf(taskDir, subTaskID) }

func WorkerLogOf(taskDir, subTaskID string) string {
	return filepath.Join(taskDir, "workers", subTaskID+".log")
}

func SubTaskFileOf(taskDir, subTaskID string) string {
	return filepath.Join(taskDir, "sub-task-"+subTaskID+".json")
}

// Worker is the record of the worker of a sub-task in state.json, nil without one.
func Worker(state doc.Doc, subTaskID string) doc.Doc {
	workers, _ := doc.Object(state["workers"])
	worker, _ := doc.Object(workers[subTaskID])
	return worker
}

// UpdateWorker merges the change into the record of the worker of a sub-task.
func UpdateWorker(taskDir, subTaskID string, change doc.Doc) (doc.Doc, error) {
	return UpdateState(taskDir, func(state doc.Doc) doc.Doc {
		workers, _ := doc.Object(state["workers"])
		next := doc.Doc{}
		for id, worker := range workers {
			next[id] = worker
		}
		worker := doc.Copy(Worker(state, subTaskID))
		for key, value := range change {
			worker[key] = value
		}
		next[subTaskID] = worker
		return doc.Doc{"workers": next}
	})
}
