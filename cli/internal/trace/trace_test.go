package trace

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/fixture"
)

// start is the time of the first event of a test, the others are seconds after it.
var start = time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)

func at(seconds float64) float64 {
	return float64(start.UnixMilli()) + seconds*1000
}

func stamp(seconds float64) string {
	return fixture.Millis(at(seconds)).UTC().Format("2006-01-02T15:04:05.000Z")
}

func initAt(seconds float64, session string) doc.Doc {
	return doc.Doc{"type": "system", "subtype": "init", "session_id": session, "written_at": stamp(seconds)}
}

func hookAt(seconds float64) doc.Doc {
	return doc.Doc{"type": "system", "subtype": "hook_started", "written_at": stamp(seconds)}
}

func toolUseAt(seconds float64, parent any, id, name string, input doc.Doc) doc.Doc {
	return doc.Doc{"type": "assistant", "timestamp": stamp(seconds), "parent_tool_use_id": parent, "message": doc.Doc{
		"content": []any{doc.Doc{"type": "tool_use", "id": id, "name": name, "input": input}},
	}}
}

func toolResultAt(seconds float64, parent any, id string, failed bool) doc.Doc {
	return doc.Doc{"type": "user", "timestamp": stamp(seconds), "parent_tool_use_id": parent, "message": doc.Doc{
		"content": []any{doc.Doc{"type": "tool_result", "tool_use_id": id, "is_error": failed, "content": "output"}},
	}}
}

func resultAt(seconds float64, session string, cost float64, output doc.Doc) doc.Doc {
	event := doc.Doc{
		"type": "result", "subtype": "success", "is_error": false, "session_id": session, "num_turns": 3.0,
		"total_cost_usd": cost, "written_at": stamp(seconds),
		"usage": doc.Doc{"input_tokens": 10.0, "output_tokens": 100.0, "cache_read_input_tokens": 1000.0, "cache_creation_input_tokens": 50.0},
	}
	if output != nil {
		event["structured_output"] = output
	}
	return event
}

func writeLog(t *testing.T, file string, lines ...doc.Doc) {
	t.Helper()
	var text strings.Builder
	for _, line := range lines {
		data, err := json.Marshal(line)
		fixture.Must(t, err)
		text.Write(append(data, '\n'))
	}
	text.WriteString("stderr noise\n")
	fixture.WriteFile(t, file, text.String())
}

func event(seconds float64, kind string, fields doc.Doc) doc.Doc {
	result := doc.Doc{"at": at(seconds), "kind": kind}
	for key, value := range fields {
		result[key] = value
	}
	return result
}

func newTask(t *testing.T) string {
	t.Helper()
	home := fixture.NewHome(t)
	return home.Task(t, "Echo service", start, nil)
}

func spanOf(t *testing.T, trace Trace, id string) Span {
	t.Helper()
	for _, span := range trace.Spans {
		if span.ID == id {
			return span
		}
	}
	t.Fatalf("no span %s in %v", id, ids(trace))
	return Span{}
}

func ids(trace Trace) []string {
	var result []string
	for _, span := range trace.Spans {
		result = append(result, span.ID)
	}
	return result
}

func assertPeriod(t *testing.T, span Span, from, to float64) {
	t.Helper()
	if span.Start == nil || span.End == nil || *span.Start != at(from) || *span.End != at(to) {
		t.Fatalf("%s spans %v to %v, want %v to %v", span.ID, span.Start, span.End, at(from), at(to))
	}
}

func assertAttrs(t *testing.T, span Span, expected doc.Doc) {
	t.Helper()
	data, err := json.Marshal(span.Attrs)
	fixture.Must(t, err)
	var actual doc.Doc
	fixture.Must(t, json.Unmarshal(data, &actual))
	for key, value := range expected {
		if !reflect.DeepEqual(actual[key], value) {
			t.Fatalf("%s: %s is %#v, want %#v", span.ID, key, actual[key], value)
		}
	}
}

func build(t *testing.T, taskDir string) Trace {
	t.Helper()
	trace, err := Build(taskDir)
	fixture.Must(t, err)
	return trace
}

func TestWorkersGetALaneWithTheirRunsAndToolCalls(t *testing.T) {
	taskDir := newTask(t)
	fixture.WriteSubTask(t, taskDir, "echo", doc.Doc{"title": "Add echo", "state": "done"})
	fixture.UpdateState(t, taskDir, doc.Doc{"workers": doc.Doc{"echo": doc.Doc{
		"status": "applied", "conflicts": 1.0,
		"result": doc.Doc{"outcome": "committed", "checks": []any{doc.Doc{"command": "go test ./...", "passed": true}}},
	}}})
	writeLog(t, filepath.Join(taskDir, "agent.log"),
		hookAt(1), initAt(2, "planner"),
		toolUseAt(3, nil, "p1", "Read", doc.Doc{"file_path": "/src/a.go"}),
		toolResultAt(4, nil, "p1", false),
		resultAt(10, "planner", 0.5, nil),
	)
	writeLog(t, filepath.Join(taskDir, "workers", "echo.log"),
		initAt(20, "worker"),
		toolUseAt(21, nil, "w1", "Bash", doc.Doc{"command": "go test ./..."}),
		toolResultAt(25, nil, "w1", true),
		toolUseAt(26, nil, "w2", "Agent", doc.Doc{"prompt": "Explore"}),
		toolUseAt(27, "w2", "w3", "Grep", doc.Doc{"pattern": "echo"}),
		toolResultAt(28, "w2", "w3", false),
		toolResultAt(29, nil, "w2", false),
		toolUseAt(30, nil, "w4", "Bash", doc.Doc{"command": "go test ./..."}),
		toolResultAt(33, nil, "w4", false),
		resultAt(35, "worker", 0.25, doc.Doc{"outcome": "question", "decisions": []any{
			doc.Doc{"what": "Plain net/http", "why": "No router in the project", "alternatives": []any{"chi"}},
			doc.Doc{"what": " ", "why": "Blank choice"},
		}}),
		initAt(60, "worker"),
		resultAt(70, "worker", 0.75, doc.Doc{"outcome": "committed", "decisions": []any{doc.Doc{"what": "Port from env"}}}),
	)
	fixture.AppendEvents(t, taskDir,
		event(1, "run-started", doc.Doc{"resumed": false, "stoppedSubTasks": []any{}}),
		event(19, "sub-task", doc.Doc{"subTaskId": "echo", "from": "todo", "to": "in_progress"}),
		event(19, "worker-started", doc.Doc{"subTaskId": "echo", "resumed": false}),
		event(60, "worker-started", doc.Doc{"subTaskId": "echo", "resumed": true}),
		event(71, "sub-task", doc.Doc{"subTaskId": "echo", "from": "in_progress", "to": "done"}),
		event(72, "run-finished", nil),
	)

	trace := build(t, taskDir)
	expected := []string{
		"task", "planner", "planner/run-1", "planner/run-1/tool:Read",
		"worker:echo", "worker:echo/run-1", "worker:echo/run-1/tool:Bash", "worker:echo/run-1/tool:Agent",
		"worker:echo/run-1/tool:Grep", "worker:echo/run-2",
	}
	if !reflect.DeepEqual(ids(trace), expected) {
		t.Fatalf("spans %v", ids(trace))
	}
	assertPeriod(t, spanOf(t, trace, "planner/run-1"), 1, 10)
	assertPeriod(t, spanOf(t, trace, "worker:echo"), 20, 70)
	assertPeriod(t, spanOf(t, trace, "worker:echo/run-1/tool:Bash"), 21, 33)
	assertAttrs(t, spanOf(t, trace, "worker:echo/run-1/tool:Bash"), doc.Doc{"calls": 2.0, "failed": 1.0, "ms": 7000.0})
	netHTTP := map[string]any{"what": "Plain net/http", "why": "No router in the project", "alternatives": []any{"chi"}}
	portFromEnv := map[string]any{"what": "Port from env", "why": "", "alternatives": []any{}}
	assertAttrs(t, spanOf(t, trace, "worker:echo/run-1"), doc.Doc{"decisions": []any{netHTTP}})
	assertAttrs(t, spanOf(t, trace, "worker:echo/run-2"), doc.Doc{
		"cost": 0.5, "outcome": "committed", "sessionId": "worker", "decisions": []any{portFromEnv},
	})
	assertAttrs(t, spanOf(t, trace, "worker:echo"), doc.Doc{
		"subTaskId": "echo", "title": "Add echo", "state": "done", "outcome": "committed", "restarts": 1.0, "conflicts": 1.0,
		"cost": 0.75, "agentMs": 25000.0, "turns": 6.0, "failedToolCalls": 1.0, "minorFailedToolCalls": 0.0,
		"failedTools": []any{map[string]any{"tool": "Bash", "input": "go test ./...", "error": "output", "minor": false, "at": at(25)}},
		"toolCalls":   map[string]any{"Bash": 2.0, "Agent": 1.0, "Grep": 1.0},
		"tokens":      map[string]any{"input": 20.0, "output": 200.0, "cacheRead": 2000.0, "cacheCreation": 100.0},
		"checks":      []any{map[string]any{"command": "go test ./...", "passed": true}},
		"decisions":   []any{netHTTP, portFromEnv},
	})
	assertAttrs(t, spanOf(t, trace, "planner"), doc.Doc{"cost": 0.5, "toolCalls": map[string]any{"Read": 1.0}})
	assertAttrs(t, spanOf(t, trace, "task"), doc.Doc{"cost": 1.25, "agentMs": 34000.0})
	assertPeriod(t, spanOf(t, trace, "task"), 1, 72)
}

func TestTraceStartsAtTheFirstRun(t *testing.T) {
	taskDir := newTask(t)
	fixture.AppendEvents(t, taskDir,
		event(600, "run-started", nil),
		event(700, "run-finished", nil),
	)

	assertPeriod(t, spanOf(t, build(t, taskDir), "task"), 600, 700)
}

func TestSubagentsOfOlderTasksBecomeWorkerLanes(t *testing.T) {
	taskDir := newTask(t)
	fixture.WriteSubTask(t, taskDir, "echo", doc.Doc{"title": "Add echo", "state": "done"})
	prompt := fmt.Sprintf("Work only in %s/worktrees/echo and commit.", taskDir)
	writeLog(t, filepath.Join(taskDir, "agent.log"),
		initAt(1, "planner"),
		toolUseAt(2, nil, "p1", "Read", doc.Doc{"file_path": "/src/a.go"}),
		toolResultAt(3, nil, "p1", false),
		toolUseAt(5, nil, "a1", "Agent", doc.Doc{"prompt": prompt}),
		toolUseAt(6, "a1", "s1", "Edit", doc.Doc{"file_path": "/src/echo.go"}),
		toolResultAt(7, "a1", "s1", true),
		toolResultAt(20, nil, "a1", false),
		resultAt(21, "planner", 1, nil),
	)

	trace := build(t, taskDir)
	assertAttrs(t, spanOf(t, trace, "planner"), doc.Doc{
		"toolCalls": map[string]any{"Read": 1.0, "Agent": 1.0}, "failedToolCalls": 0.0, "failedTools": []any{},
	})
	assertPeriod(t, spanOf(t, trace, "worker:echo/run-1"), 5, 20)
	assertAttrs(t, spanOf(t, trace, "worker:echo"), doc.Doc{
		"toolCalls": map[string]any{"Edit": 1.0}, "failedToolCalls": 1.0, "agentMs": 15000.0, "cost": nil,
		"failedTools": []any{map[string]any{"tool": "Edit", "input": "/src/echo.go", "error": "output", "minor": false, "at": at(7)}},
	})
}

func TestWaitsLastUntilTheReplyOfTheUser(t *testing.T) {
	taskDir := newTask(t)
	fixture.WriteSubTask(t, taskDir, "echo", doc.Doc{"title": "Add echo", "state": "done"})
	fixture.UpdateState(t, taskDir, doc.Doc{"replies": []any{
		doc.Doc{"kind": "answer", "text": "Use JSON", "at": at(20), "status": "handled"},
		doc.Doc{"kind": "answer", "subTaskId": "echo", "text": "Port 8080", "at": at(50), "status": "handled"},
	}})
	fixture.AppendEvents(t, taskDir,
		event(1, "run-started", nil),
		event(10, "run-finished", nil),
		event(21, "run-started", nil),
		event(25, "sub-task", doc.Doc{"subTaskId": "echo", "from": "todo", "to": "in_progress"}),
		event(30, "worker-finished", doc.Doc{"subTaskId": "echo", "status": "finished", "outcome": "question"}),
		event(31, "sub-task", doc.Doc{"subTaskId": "echo", "from": "in_progress", "to": "clarify"}),
		event(51, "sub-task", doc.Doc{"subTaskId": "echo", "from": "clarify", "to": "in_progress"}),
		event(60, "sub-task", doc.Doc{"subTaskId": "echo", "from": "in_progress", "to": "done"}),
		event(61, "run-finished", nil),
	)

	trace := build(t, taskDir)
	assertPeriod(t, spanOf(t, trace, "wait-1"), 10, 20)
	assertAttrs(t, spanOf(t, trace, "wait-1"), doc.Doc{"reason": "planner", "reply": "answer"})
	assertPeriod(t, spanOf(t, trace, "wait-2"), 30, 50)
	assertAttrs(t, spanOf(t, trace, "wait-2"), doc.Doc{"reason": "question", "subTaskId": "echo"})
	assertAttrs(t, spanOf(t, trace, "task"), doc.Doc{"waitMs": 30000.0})
	if len(trace.Spans) != 5 {
		t.Fatalf("the end of the last run is no wait: %v", ids(trace))
	}
}

func TestStartingSubTasksEndsTheWaitAfterThePlanner(t *testing.T) {
	taskDir := newTask(t)
	fixture.WriteSubTask(t, taskDir, "echo", doc.Doc{"title": "Add echo", "state": "done"})
	fixture.WriteSubTask(t, taskDir, "ping", doc.Doc{"title": "Add ping", "state": "done"})
	fixture.UpdateState(t, taskDir, doc.Doc{"replies": []any{
		doc.Doc{"kind": "start", "subTaskId": "echo", "at": at(100), "status": "handled"},
		doc.Doc{"kind": "start", "subTaskId": "ping", "at": at(100.1), "status": "handled"},
	}})
	fixture.AppendEvents(t, taskDir,
		event(1, "run-started", nil),
		event(10, "run-finished", nil),
		event(101, "run-started", nil),
		event(120, "run-finished", nil),
	)

	trace := build(t, taskDir)
	assertPeriod(t, spanOf(t, trace, "wait-1"), 10, 100)
	assertAttrs(t, spanOf(t, trace, "wait-1"), doc.Doc{"reason": "planner", "reply": "start"})
	assertAttrs(t, spanOf(t, trace, "task"), doc.Doc{"waitMs": 90000.0})
}

func TestOverlappingWaitsCountOnce(t *testing.T) {
	taskDir := newTask(t)
	fixture.WriteSubTask(t, taskDir, "echo", doc.Doc{"title": "Add echo", "state": "todo"})
	fixture.UpdateState(t, taskDir, doc.Doc{"replies": []any{
		doc.Doc{"kind": "answer", "subTaskId": "echo", "text": "Port 8080", "at": at(40), "status": "handled"},
	}})
	fixture.AppendEvents(t, taskDir,
		event(1, "run-started", nil),
		event(9, "sub-task", doc.Doc{"subTaskId": "echo", "to": "clarify"}),
		event(10, "run-finished", nil),
		event(41, "run-started", nil),
		event(42, "sub-task", doc.Doc{"subTaskId": "echo", "from": "clarify", "to": "todo"}),
		event(50, "run-finished", nil),
	)

	trace := build(t, taskDir)
	assertPeriod(t, spanOf(t, trace, "wait-1"), 9, 40)
	assertPeriod(t, spanOf(t, trace, "wait-2"), 10, 40)
	assertAttrs(t, spanOf(t, trace, "task"), doc.Doc{"waitMs": 31000.0})
}

func TestQueuedMergeIsAWaitAndIdleTimeBecomesGaps(t *testing.T) {
	taskDir := newTask(t)
	fixture.WriteSubTask(t, taskDir, "echo", doc.Doc{"title": "Add echo", "state": "done"})
	fixture.UpdateState(t, taskDir, doc.Doc{"replies": []any{
		doc.Doc{"kind": "start", "subTaskId": "echo", "at": at(300), "status": "handled"},
	}})
	writeLog(t, filepath.Join(taskDir, "agent.log"), initAt(1, "planner"), resultAt(10, "planner", 0.5, nil))
	writeLog(t, filepath.Join(taskDir, "workers", "echo.log"),
		initAt(301, "worker"), resultAt(320, "worker", 0.5, nil),
		initAt(330, "worker"), resultAt(400, "worker", 0.5, nil),
	)
	fixture.AppendEvents(t, taskDir,
		event(1, "run-started", nil),
		event(11, "run-finished", nil),
		event(300.5, "run-started", nil),
		event(300.5, "sub-task", doc.Doc{"subTaskId": "echo", "from": "todo", "to": "in_progress"}),
		event(401, "sub-task", doc.Doc{"subTaskId": "echo", "from": "in_progress", "to": "done"}),
		event(401, "all-done", nil),
		event(401, "run-finished", nil),
		event(402, "git", doc.Doc{"action": "merge-queued", "branch": "clarity-task/echo", "into": "main"}),
		event(5000, "merge-triggered", nil),
		event(5001, "git", doc.Doc{"action": "merged", "branch": "clarity-task/echo", "into": "main"}),
	)

	trace := build(t, taskDir)
	assertPeriod(t, spanOf(t, trace, "wait-2"), 402, 5001)
	assertAttrs(t, spanOf(t, trace, "wait-2"), doc.Doc{"reason": "merge", "action": "merged"})
	assertPeriod(t, spanOf(t, trace, "task"), 1, 5001)
	assertAttrs(t, spanOf(t, trace, "task"), doc.Doc{"gaps": []any{
		map[string]any{"start": at(10), "end": at(301), "reason": "planner", "reply": "start"},
		map[string]any{"start": at(400), "end": at(5001), "reason": "merge", "reply": nil},
	}})
}

func TestReadKeepsTheTraceUntilASourceChanges(t *testing.T) {
	taskDir := newTask(t)
	fixture.WriteSubTask(t, taskDir, "echo", doc.Doc{"title": "Add echo", "state": "done"})
	past := time.Now().Add(-time.Hour)
	for _, file := range sources(taskDir) {
		if _, err := os.Stat(file); err == nil {
			fixture.SetModified(t, file, past)
		}
	}
	first, err := Read(taskDir)
	fixture.Must(t, err)
	if spanOf(t, first, "worker:echo").Attrs["title"] != "Add echo" {
		t.Fatalf("trace %v", first)
	}

	fixture.WriteFile(t, File(taskDir), strings.Replace(mustRead(t, File(taskDir)), "Add echo", "Cached echo", 1))
	cached, err := Read(taskDir)
	fixture.Must(t, err)
	if spanOf(t, cached, "worker:echo").Attrs["title"] != "Cached echo" {
		t.Fatal("the trace was built again although no source changed")
	}

	fixture.WriteSubTask(t, taskDir, "echo", doc.Doc{"title": "Add echo", "state": "done"})
	rebuilt, err := Read(taskDir)
	fixture.Must(t, err)
	if spanOf(t, rebuilt, "worker:echo").Attrs["title"] != "Add echo" {
		t.Fatal("the trace was not built again after a sub-task changed")
	}
}

func TestReadBuildsAgainAfterTheBuilderChanged(t *testing.T) {
	taskDir := newTask(t)
	fixture.WriteJSON(t, File(taskDir), doc.Doc{"version": Version - 1, "taskId": "stale", "spans": []any{}})
	trace, err := Read(taskDir)
	fixture.Must(t, err)
	if trace.TaskID != filepath.Base(taskDir) || len(trace.Spans) == 0 {
		t.Fatalf("trace %v", trace)
	}
}

func mustRead(t *testing.T, file string) string {
	t.Helper()
	data, err := os.ReadFile(file)
	fixture.Must(t, err)
	return string(data)
}
