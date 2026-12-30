package runner

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"syscall"

	"github.com/elevenetc/clarity/cli/internal/agentlog"
	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/store"
)

//go:embed worker.md
var workerPrompt string

//go:embed worker-result.schema.json
var workerResultSchema []byte

var workerOutcomes = []string{"committed", "nothing-to-build", "question", "waiting"}

const continueInstruction = "Continue the sub-task. The previous run may have been interrupted: check the worktree first."

// StartWorker runs one claude for a sub-task in its worktree. A worker that ran before resumes its session with the
// instruction, a new one gets the brief of the sub-task and the instruction. The outcome lands in
// `workers.<id>` of state.json.
func (r *Runner) StartWorker(taskDir, subTaskID, instruction string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.startWorker(key(taskDir), subTaskID, instruction)
}

func (r *Runner) startWorker(taskDir, subTaskID, instruction string) error {
	if r.workers[taskDir][subTaskID] != nil {
		return fmt.Errorf("Sub-task %s already has a worker", subTaskID)
	}
	task, err := store.ReadTask(taskDir)
	if err != nil {
		return err
	}
	subTask := findSubTask(task, subTaskID)
	if subTask == nil {
		return fmt.Errorf("Unknown sub-task: %s", subTaskID)
	}
	worktree := store.WorktreeOf(taskDir, subTaskID)
	if !doc.Truthy(subTask["worktreeDir"]) {
		return fmt.Errorf("Sub-task %s has no worktree", subTaskID)
	}
	if err := r.acquire(taskDir); err != nil {
		return err
	}
	stopOrphan(store.Worker(task, subTaskID), worktree)
	sessionID := store.Worker(task, subTaskID)["sessionId"]
	args, message, err := workerCall(taskDir, task, subTask, sessionID, instruction)
	if err != nil {
		r.releaseUnlessRunning(taskDir)
		return err
	}
	if _, err := store.UpdateWorker(taskDir, subTaskID, doc.Doc{"status": store.WorkerRunning, "result": nil, "error": nil, "instruction": nil}); err != nil {
		r.releaseUnlessRunning(taskDir)
		return err
	}
	event := doc.Doc{"kind": "worker-started", "subTaskId": subTaskID, "resumed": doc.Truthy(sessionID)}
	if title, ok := subTask["title"]; ok {
		event["title"] = title
	}
	r.recordEvent(taskDir, event)
	current := &run{done: make(chan struct{})}
	if r.workers[taskDir] == nil {
		r.workers[taskDir] = map[string]*run{}
	}
	r.workers[taskDir][subTaskID] = current
	r.launch(current, taskDir, store.WorkerLogOf(taskDir, subTaskID), spawnOptions{
		args:    args,
		cwd:     worktree,
		message: message,
		onSession: func(sessionID any) {
			if _, err := store.UpdateWorker(taskDir, subTaskID, doc.Doc{"sessionId": sessionID}); err != nil {
				r.warnf("Cannot save the worker session of %s in %s: %v", subTaskID, taskDir, err)
			}
		},
		onToolFailed: func(call agentlog.ToolCall) {
			event := toolFailedEvent(call)
			event["subTaskId"] = subTaskID
			if title, ok := subTask["title"]; ok {
				event["title"] = title
			}
			r.recordEvent(taskDir, event)
		},
		onClose: func(stopped bool, failure any, result doc.Doc) {
			r.closeWorker(taskDir, subTaskID, subTask["title"], stopped, failure, result)
		},
	}, func() {
		delete(r.workers[taskDir], subTaskID)
		if len(r.workers[taskDir]) == 0 {
			delete(r.workers, taskDir)
		}
	})
	if current.cmd.Process != nil {
		if _, err := store.UpdateWorker(taskDir, subTaskID, doc.Doc{"pid": float64(current.cmd.Process.Pid)}); err != nil {
			r.warnf("Cannot save the worker process of %s in %s: %v", subTaskID, taskDir, err)
		}
	}
	return nil
}

func findSubTask(task doc.Doc, subTaskID string) doc.Doc {
	for _, subTask := range store.TaskSubTasks(task) {
		if subTask["id"] == subTaskID {
			return subTask
		}
	}
	return nil
}

func workerCall(taskDir string, task, subTask doc.Doc, sessionID any, instruction string) ([]string, string, error) {
	var schema bytes.Buffer
	if err := json.Compact(&schema, workerResultSchema); err != nil {
		return nil, "", err
	}
	id := doc.Str(subTask, "id")
	spec := store.ExistingSpecOf(taskDir)
	if spec == "" {
		spec = store.SpecOf(taskDir)
	}
	prompt := fill(workerPrompt, map[string]string{
		"WORKTREE":      store.WorktreeOf(taskDir, id),
		"BRANCH":        jsText(subTask["branch"]),
		"SPEC":          spec,
		"SUB_TASK_FILE": store.SubTaskFileOf(taskDir, id),
		"TASK_DIR":      taskDir,
	})
	args := append(baseArguments(taskDir), "--append-system-prompt", prompt, "--json-schema", schema.String())
	if doc.Truthy(sessionID) {
		if instruction == "" {
			instruction = continueInstruction
		}
		return append(args, "--resume", jsText(sessionID)), instruction, nil
	}
	parts := []string{
		"Implement the sub-task " + id + ": " + jsText(subTask["title"]),
		"<description>\n" + jsText(subTask["description"]) + "\n</description>",
	}
	attachments, err := store.AttachmentPaths(taskDir)
	if err != nil {
		return nil, "", err
	}
	if len(attachments) > 0 {
		parts = append(parts, "<attachments>\n"+strings.Join(attachments, "\n")+"\n</attachments>")
	}
	if instruction != "" {
		parts = append(parts, instruction)
	}
	return args, strings.Join(parts, "\n\n"), nil
}

func (r *Runner) closeWorker(taskDir, subTaskID string, title any, stopped bool, failure any, event doc.Doc) {
	change := doc.Doc{"status": store.WorkerStopped}
	finished := doc.Doc{"kind": "worker-finished", "subTaskId": subTaskID, "status": store.WorkerStopped}
	var decisions []doc.Doc
	if title != nil {
		finished["title"] = title
	}
	if !stopped {
		result, err := workerResult(failure, event)
		if err != nil {
			change = doc.Doc{"status": store.WorkerFailed, "error": err.Error()}
			finished["status"], finished["error"] = store.WorkerFailed, err.Error()
		} else {
			change = doc.Doc{"status": store.WorkerFinished, "result": result}
			finished["status"], finished["outcome"] = store.WorkerFinished, result["outcome"]
			decisions = doc.Objects(doc.List(result, "decisions"))
		}
	}
	r.recordEvent(taskDir, finished)
	for _, decision := range decisions {
		event := doc.Doc{"kind": "decision", "subTaskId": subTaskID, "what": decision["what"], "why": decision["why"], "alternatives": decision["alternatives"]}
		if title != nil {
			event["title"] = title
		}
		r.recordEvent(taskDir, event)
	}
	if _, err := store.UpdateWorker(taskDir, subTaskID, change); err != nil {
		r.warnf("Cannot save the worker of %s in %s: %v", subTaskID, taskDir, err)
	}
	r.advance(taskDir)
	r.advanceOthers(taskDir)
}

func workerResult(failure any, event doc.Doc) (doc.Doc, error) {
	if failure != nil {
		return nil, errors.New(jsText(failure))
	}
	result, ok := doc.Object(event["structured_output"])
	if !ok {
		return nil, errors.New("The worker returned no result")
	}
	return result, validateWorkerResult(result)
}

// validateWorkerResult checks what the schema cannot express: the fields each outcome needs.
func validateWorkerResult(result doc.Doc) error {
	outcome := doc.Str(result, "outcome")
	question, _ := doc.Object(result["question"])
	switch {
	case !slices.Contains(workerOutcomes, outcome):
		return fmt.Errorf("Unknown worker outcome %q", outcome)
	case outcome == "committed" && len(doc.Strings(doc.List(result, "commits"))) == 0:
		return errors.New("The worker reported a commit without its hash")
	case outcome == "question" && !doc.IsText(question["text"]):
		return errors.New("The worker reported a question without its text")
	case outcome == "waiting" && len(doc.Strings(doc.List(result, "waitsFor"))) == 0:
		return errors.New("The worker waits without naming the sub-tasks")
	}
	return nil
}

// StopWorker stops the worker of a sub-task. Its session stays for a later StartWorker.
func (r *Runner) StopWorker(taskDir, subTaskID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopWorker(key(taskDir), subTaskID)
}

func (r *Runner) stopWorker(taskDir, subTaskID string) {
	current := r.workers[taskDir][subTaskID]
	if current == nil {
		return
	}
	current.stopped = true
	if current.cmd != nil && current.cmd.Process != nil {
		current.cmd.Process.Signal(syscall.SIGTERM)
	}
}

// stopWorkersAndWait stops the affected workers and returns once they exited.
func (r *Runner) stopWorkersAndWait(isAffected func(taskDir, subTaskID string) bool) {
	r.mu.Lock()
	var waiting []chan struct{}
	for dir, workers := range r.workers {
		for id, current := range workers {
			if isAffected(dir, id) {
				waiting = append(waiting, current.done)
				r.stopWorker(dir, id)
			}
		}
	}
	r.mu.Unlock()
	for _, done := range waiting {
		<-done
	}
}
