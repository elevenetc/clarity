package runner_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/fixture"
	"github.com/elevenetc/clarity/cli/internal/store"
	"github.com/elevenetc/clarity/cli/internal/trace"
)

var committed = doc.Doc{
	"outcome": "committed", "summary": "Added the endpoint", "commits": []any{"abc123"},
	"checks": []any{doc.Doc{"command": "go test ./...", "passed": true}}, "needsReview": false,
}

func workerDone(result doc.Doc) step {
	return step{"emit": doc.Doc{"type": "result", "subtype": "success", "is_error": false, "result": "", "structured_output": result}}
}

// withWorktree writes a sub-task with its worktree directory, the place its worker runs.
func (e *env) withWorktree(id string) string {
	e.writeSubTask(id, doc.Doc{"state": "in_progress", "description": "Build " + id, "branch": "clarity/task/" + id})
	worktree := store.WorktreeOf(e.taskDir, id)
	fixture.Must(e.t, os.MkdirAll(worktree, 0o755))
	return worktree
}

func (e *env) workerScript(id string, steps ...step) {
	fixture.WriteJSON(e.t, filepath.Join(e.fake, "script-"+id+".json"), doc.Doc{"sessionId": "worker-" + id, "steps": steps})
}

func (e *env) worker(id string) doc.Doc { return store.Worker(e.state(), id) }

func (e *env) runWorker(id, instruction string) {
	e.t.Helper()
	fixture.Must(e.t, e.runner.StartWorker(e.taskDir, id, instruction))
	e.finished()
}

func (e *env) callIn(dir string) []call {
	var calls []call
	for _, current := range e.calls() {
		if current.Cwd == dir {
			calls = append(calls, current)
		}
	}
	return calls
}

func TestWorkerRunsInItsWorktreeAndSavesItsResult(t *testing.T) {
	e := newEnv(t)
	worktree := e.withWorktree("api")
	e.workerScript("api", workerDone(committed))

	e.runWorker("api", "")

	equal(t, e.worker("api")["pid"].(float64) > 0, true)
	jsonEqual(t, withoutPid(e.worker("api")), `{"sessionId": "worker-api", "status": "finished", "result": `+string(must(doc.MarshalLine(committed)))+`, "error": null, "instruction": null}`)
	calls := e.callIn(worktree)
	equal(t, len(calls), 1)
	worker := calls[0]
	matches(t, worker.arg("--json-schema"), `"outcome"`)
	matches(t, worker.systemPrompt(), regexp.QuoteMeta(worktree))
	matches(t, worker.systemPrompt(), `clarity/task/api`)
	matches(t, worker.systemPrompt(), `run the project's full suite once`)
	notMatches(t, worker.systemPrompt(), `{{`)
	matches(t, worker.Input, `(?s)^Implement the sub-task api: API\n\n<description>\nBuild api\n</description>$`)
	equal(t, worker.has("--resume"), false)
	matches(t, string(must(os.ReadFile(store.WorkerLogOf(e.taskDir, "api")))), `structured_output`)
	equal(t, exists(filepath.Join(e.taskDir, "agent.log")), false)
	equal(t, e.runner.IsRunning(e.taskDir), false)
}

func TestWorkerDecisionsReachTheTrace(t *testing.T) {
	e := newEnv(t)
	e.withWorktree("api")
	result := doc.Copy(committed)
	result["decisions"] = []any{doc.Doc{"what": "Plain net/http", "why": "No router in the project", "alternatives": []any{"chi"}}}
	e.workerScript("api", workerDone(result))

	e.runWorker("api", "")

	equal(t, e.worker("api")["status"], store.WorkerFinished)
	matches(t, e.callIn(store.WorktreeOf(e.taskDir, "api"))[0].arg("--json-schema"), `"decisions"`)
	built, err := trace.Build(e.taskDir)
	fixture.Must(t, err)
	for _, span := range built.Spans {
		if span.ID == "worker:api" {
			jsonEqual(t, span.Attrs["decisions"], `[{"what": "Plain net/http", "why": "No router in the project", "alternatives": ["chi"]}]`)
			return
		}
	}
	t.Fatal("no lane for the worker")
}

func toolUse(id, name string, input doc.Doc) step {
	return step{"emit": doc.Doc{"type": "assistant", "message": doc.Doc{"content": []any{doc.Doc{"type": "tool_use", "id": id, "name": name, "input": input}}}}}
}

func toolError(id, text string) step {
	return step{"emit": doc.Doc{"type": "user", "message": doc.Doc{"content": []any{doc.Doc{"type": "tool_result", "tool_use_id": id, "is_error": true, "content": text}}}}}
}

func (e *env) eventsOf(kinds ...string) []doc.Doc {
	found := []doc.Doc{}
	for _, event := range e.taskEvents() {
		if slices.Contains(kinds, doc.Str(event, "kind")) {
			found = append(found, event)
		}
	}
	return found
}

func TestWorkerRecordsItsFailedToolCallsAndDecisions(t *testing.T) {
	e := newEnv(t)
	e.withWorktree("api")
	result := doc.Copy(committed)
	result["decisions"] = []any{doc.Doc{"what": "Plain net/http", "why": "No router in the project", "alternatives": []any{"chi"}}}
	e.workerScript("api",
		toolUse("t1", "Bash", doc.Doc{"command": "go test ./..."}), toolError("t1", "Exit code 1\n--- FAIL: TestEcho"),
		toolUse("t2", "Bash", doc.Doc{"command": "grep -q x f"}), toolError("t2", "Exit code 1"),
		toolUse("t3", "Read", doc.Doc{"file_path": "main.go"}), toolResult,
		workerDone(result),
	)

	e.runWorker("api", "")

	jsonEqual(t, e.eventsOf("tool-failed", "decision"), `[
		{"kind": "tool-failed", "subTaskId": "api", "title": "API", "tool": "Bash", "input": "go test ./...", "error": "Exit code 1\n--- FAIL: TestEcho", "minor": false},
		{"kind": "tool-failed", "subTaskId": "api", "title": "API", "tool": "Bash", "input": "grep -q x f", "error": "Exit code 1", "minor": true},
		{"kind": "decision", "subTaskId": "api", "title": "API", "what": "Plain net/http", "why": "No router in the project", "alternatives": ["chi"]}
	]`)
}

func TestWorkerResumesItsSession(t *testing.T) {
	e := newEnv(t)
	worktree := e.withWorktree("api")
	e.workerScript("api", workerDone(committed))
	e.runWorker("api", "")

	e.runWorker("api", "Resolve the merge conflict with the task branch.")
	e.runWorker("api", "")

	calls := e.callIn(worktree)
	equal(t, len(calls), 3)
	equal(t, calls[1].arg("--resume"), "worker-api")
	equal(t, calls[1].Input, "Resolve the merge conflict with the task branch.")
	matches(t, calls[2].Input, `^Continue the sub-task`)
}

func TestWorkerInstructionFollowsTheBrief(t *testing.T) {
	e := newEnv(t)
	worktree := e.withWorktree("api")
	e.workerScript("api", workerDone(committed))

	e.runWorker("api", "The user asked for changes: rename the route.")

	matches(t, e.callIn(worktree)[0].Input, `(?s)</description>\n\nThe user asked for changes: rename the route\.$`)
}

func TestWorkerFailures(t *testing.T) {
	cases := []struct {
		name  string
		steps []step
		error string
	}{
		{"no result", []step{success}, `^The worker returned no result$`},
		{"exit", failing("boom"), `^boom$`},
		{"commit without hash", []step{workerDone(doc.Doc{"outcome": "committed", "summary": "", "commits": []any{}, "checks": []any{}, "needsReview": false})}, `without its hash`},
		{"question without text", []step{workerDone(doc.Doc{"outcome": "question", "summary": "", "commits": []any{}, "checks": []any{}, "needsReview": false})}, `without its text`},
		{"waiting for nobody", []step{workerDone(doc.Doc{"outcome": "waiting", "summary": "", "commits": []any{}, "checks": []any{}, "needsReview": false})}, `without naming`},
		{"unknown outcome", []step{workerDone(doc.Doc{"outcome": "merged"})}, `Unknown worker outcome "merged"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.withWorktree("api")
			e.workerScript("api", c.steps...)

			e.runWorker("api", "")

			worker := e.worker("api")
			equal(t, worker["status"], store.WorkerFailed)
			equal(t, worker["result"], nil)
			matches(t, worker["error"], c.error)
		})
	}
}

func TestWorkerOutcomes(t *testing.T) {
	for _, result := range []doc.Doc{
		{"outcome": "nothing-to-build", "summary": "Already there", "commits": []any{}, "checks": []any{}, "needsReview": false},
		{"outcome": "question", "summary": "Tried both", "commits": []any{}, "checks": []any{}, "needsReview": false,
			"question": doc.Doc{"text": "Which port?", "options": []any{"8080", "9090"}}},
		{"outcome": "waiting", "summary": "Needs the store", "commits": []any{}, "checks": []any{}, "needsReview": false,
			"waitsFor": []any{"store"}},
	} {
		t.Run(doc.Str(result, "outcome"), func(t *testing.T) {
			e := newEnv(t)
			e.withWorktree("api")
			e.workerScript("api", workerDone(result))

			e.runWorker("api", "")

			equal(t, e.worker("api")["status"], store.WorkerFinished)
		})
	}
}

func TestStopWorkerKeepsItsSession(t *testing.T) {
	e := newEnv(t)
	e.withWorktree("api")
	e.workerScript("api", hang)
	fixture.Must(t, e.runner.StartWorker(e.taskDir, "api", ""))
	e.until(func() bool { return e.worker("api")["sessionId"] == "worker-api" })
	equal(t, e.runner.IsRunning(e.taskDir), true)
	equal(t, e.worker("api")["status"], store.WorkerRunning)

	e.runner.StopWorker(e.taskDir, "api")
	e.finished()

	jsonEqual(t, withoutPid(e.worker("api")), `{"sessionId": "worker-api", "status": "stopped", "result": null, "error": null, "instruction": null}`)
	equal(t, e.runner.IsRunning(e.taskDir), false)
}

func TestWorkersRunInParallel(t *testing.T) {
	e := newEnv(t)
	e.withWorktree("api")
	e.withWorktree("docs")
	release := filepath.Join(e.fake, "release")
	e.workerScript("api", step{"waitFile": release}, workerDone(committed))
	e.workerScript("docs", step{"waitFile": release}, workerDone(committed))

	fixture.Must(t, e.runner.StartWorker(e.taskDir, "api", ""))
	fixture.Must(t, e.runner.StartWorker(e.taskDir, "docs", ""))
	e.until(func() bool { return e.worker("api")["sessionId"] != nil && e.worker("docs")["sessionId"] != nil })
	fixture.WriteFile(t, release, "")
	e.finished()

	equal(t, e.worker("api")["sessionId"], "worker-api")
	equal(t, e.worker("docs")["sessionId"], "worker-docs")
	equal(t, e.worker("api")["status"], store.WorkerFinished)
	equal(t, e.worker("docs")["status"], store.WorkerFinished)
}

func TestStartWorkerRefuses(t *testing.T) {
	e := newEnv(t)
	e.writeSubTask("plain", doc.Doc{"state": "todo"})
	matches(t, e.runner.StartWorker(e.taskDir, "plain", ""), `^Sub-task plain has no worktree$`)
	matches(t, e.runner.StartWorker(e.taskDir, "gone", ""), `^Unknown sub-task: gone$`)

	e.withWorktree("api")
	e.workerScript("api", hang)
	fixture.Must(t, e.runner.StartWorker(e.taskDir, "api", ""))
	matches(t, e.runner.StartWorker(e.taskDir, "api", ""), `^Sub-task api already has a worker$`)
}

func TestDeleteTaskStopsItsWorkers(t *testing.T) {
	e := newEnv(t)
	e.withWorktree("api")
	e.workerScript("api", hang)
	fixture.Must(t, e.runner.StartWorker(e.taskDir, "api", ""))
	e.until(func() bool { return e.worker("api")["sessionId"] != nil })

	fixture.Must(t, e.runner.DeleteTask(e.taskDir))

	equal(t, exists(e.taskDir), false)
	equal(t, e.runner.IsRunning(e.taskDir), false)
}

func must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}

func withoutPid(worker doc.Doc) doc.Doc {
	copied := doc.Copy(worker)
	delete(copied, "pid")
	return copied
}
