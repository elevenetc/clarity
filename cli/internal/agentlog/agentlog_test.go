package agentlog

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/fixture"
)

func writeLog(t *testing.T, taskDir string, lines ...any) {
	t.Helper()
	var text strings.Builder
	for _, line := range lines {
		if typed, ok := line.(string); ok {
			text.WriteString(typed)
		} else {
			data, err := json.Marshal(line)
			fixture.Must(t, err)
			text.Write(data)
		}
		text.WriteString("\n")
	}
	fixture.WriteFile(t, filepath.Join(taskDir, "agent.log"), text.String())
}

func message(kind string, parent any, content ...doc.Doc) doc.Doc {
	blocks := make([]any, len(content))
	for i, block := range content {
		blocks[i] = block
	}
	return doc.Doc{"type": kind, "parent_tool_use_id": parent, "message": doc.Doc{"content": blocks}}
}

func assistant(parent any, content ...doc.Doc) doc.Doc {
	return message("assistant", parent, content...)
}
func user(parent any, content ...doc.Doc) doc.Doc { return message("user", parent, content...) }
func text(value string) doc.Doc                   { return doc.Doc{"type": "text", "text": value} }
func tool(id, name string, input doc.Doc) doc.Doc {
	return doc.Doc{"type": "tool_use", "id": id, "name": name, "input": input}
}

func spawnAgent(taskDir, id, slug string) doc.Doc {
	return tool(id, "Agent", doc.Doc{
		"description": "Implement " + slug,
		"prompt":      fmt.Sprintf("Work only in %s/worktrees/%s and commit.", taskDir, slug),
	})
}

var initEvent = doc.Doc{"type": "system", "subtype": "init", "session_id": "session-1"}

func readLog(t *testing.T, taskDir, subTaskID string) SubTaskLog {
	t.Helper()
	log, err := ReadSubTask(taskDir, subTaskID)
	fixture.Must(t, err)
	return log
}

func assertLog(t *testing.T, actual SubTaskLog, source string, entries ...Entry) {
	t.Helper()
	if entries == nil {
		entries = []Entry{}
	}
	if !reflect.DeepEqual(actual, SubTaskLog{source, entries}) {
		t.Fatalf("got %+v", actual)
	}
}

func TestNoLogYetIsEmpty(t *testing.T) {
	assertLog(t, readLog(t, t.TempDir(), "echo"), "task")
}

func TestShowsOnlyTheSubagentsWorkingInTheWorktreeOfTheSubTask(t *testing.T) {
	taskDir := t.TempDir()
	writeLog(t, taskDir,
		initEvent,
		assistant(nil, text("Starting both"), spawnAgent(taskDir, "agent-1", "echo"), spawnAgent(taskDir, "agent-2", "echo-tests")),
		assistant("agent-1", text("Reading code"), tool("t1", "Read", doc.Doc{"file_path": "/src/a.js"})),
		assistant("agent-2", tool("t2", "Bash", doc.Doc{"command": "npm test", "description": "Run tests"})),
		"stderr noise",
		user("agent-1", doc.Doc{"type": "tool_result", "tool_use_id": "t1", "is_error": true, "content": []any{text("File missing")}}),
		user("agent-1", doc.Doc{"type": "tool_result", "tool_use_id": "t3", "content": "fine"}),
		assistant(nil, text("Echo merged")),
		assistant(nil, spawnAgent(taskDir, "agent-3", "echo")),
		assistant("agent-3", tool("t4", "Bash", doc.Doc{"command": "git commit"})),
		doc.Doc{"type": "result", "subtype": "success", "is_error": false},
	)
	assertLog(t, readLog(t, taskDir, "echo"), "sub-task",
		Entry{"text", "Reading code"},
		Entry{"tool", "Read: /src/a.js"},
		Entry{"error", "File missing"},
		Entry{"tool", "Bash: git commit"},
	)
	assertLog(t, readLog(t, taskDir, "echo-tests"), "sub-task", Entry{"tool", "Bash: Run tests"})
}

func TestFallsBackToTheMainAgentBeforeASubagentStarts(t *testing.T) {
	taskDir := t.TempDir()
	writeLog(t, taskDir,
		assistant(nil, text("  Clarifying  "), tool("t1", "Skill", doc.Doc{})),
		assistant("other", text("Subagent of another sub-task")),
		doc.Doc{"type": "result", "subtype": "error_max_turns", "is_error": true},
	)
	assertLog(t, readLog(t, taskDir, "echo"), "task",
		Entry{"text", "Clarifying"}, Entry{"tool", "Skill"}, Entry{"error", "error_max_turns"})
}

func TestFallsBackToTheMainAgentWhenNoSubagentWorkedOnTheSubTaskSinceTheLastResume(t *testing.T) {
	taskDir := t.TempDir()
	writeLog(t, taskDir,
		initEvent,
		assistant(nil, spawnAgent(taskDir, "agent-1", "echo")),
		assistant("agent-1", text("Interrupted work")),
		initEvent,
		assistant(nil, text("Finishing echo myself")),
	)
	assertLog(t, readLog(t, taskDir, "echo"), "task",
		Entry{"tool", "Agent: Implement echo"}, Entry{"text", "Finishing echo myself"})
	writeLog(t, taskDir,
		initEvent,
		assistant(nil, spawnAgent(taskDir, "agent-1", "echo")),
		assistant("agent-1", text("Interrupted work")),
		initEvent,
		assistant(nil, spawnAgent(taskDir, "agent-2", "echo")),
		assistant("agent-2", text("Continuing work")),
	)
	assertLog(t, readLog(t, taskDir, "echo"), "sub-task", Entry{"text", "Continuing work"})
}

func TestKeepsTheLatestEntriesOfALongLog(t *testing.T) {
	taskDir := t.TempDir()
	lines := make([]any, 600)
	for i := range lines {
		lines[i] = assistant(nil, text(fmt.Sprintf("step %d", i)))
	}
	writeLog(t, taskDir, lines...)
	entries := readLog(t, taskDir, "echo").Entries
	if len(entries) != 500 || entries[499] != (Entry{"text", "step 599"}) {
		t.Fatalf("%d entries, last %v", len(entries), entries[len(entries)-1])
	}
}

func TestWorktreeOfTheSubTaskMatchesOnlyAsAWholeSegment(t *testing.T) {
	cases := map[string]bool{
		"/tmp/task/worktrees/echo":                        true,
		"in /tmp/task/worktrees/echo/ now":                true,
		`C:\task\worktrees\echo and commit`:               true,
		"/tmp/task/worktrees/echo-tests":                  false,
		"/tmp/task/worktrees/echo.old":                    false,
		"/tmp/task/worktrees/echo_2 and /x":               false,
		"/tmp/worktrees/echo-tests /worktrees/echo, done": true,
		"worktrees/echo":                                  false,
	}
	for prompt, expected := range cases {
		if mentionsWorktree(prompt, "echo") != expected {
			t.Fatalf("%q: expected %v", prompt, expected)
		}
	}
}

func TestWithoutASubTaskTheLogIsTheMainAgent(t *testing.T) {
	taskDir := t.TempDir()
	writeLog(t, taskDir, initEvent, assistant(nil, text("Main"), spawnAgent(taskDir, "agent-1", "echo")), assistant("agent-1", text("Sub")))
	assertLog(t, readLog(t, taskDir, ""), "task", Entry{"text", "Main"}, Entry{"tool", "Agent: Implement echo"})
}

func readCost(t *testing.T, taskDir string) *float64 {
	t.Helper()
	cost, err := ReadCost(taskDir)
	fixture.Must(t, err)
	return cost
}

func TestTaskCostCountsOnlyTheLastReportedTotalPerSession(t *testing.T) {
	taskDir := t.TempDir()
	result := func(session string, cost any) doc.Doc {
		return doc.Doc{"type": "result", "session_id": session, "total_cost_usd": cost}
	}
	child := result("child", 1)
	child["parent_tool_use_id"] = "agent"
	writeLog(t, taskDir, result("first", 1), result("first", 2.25), result("second", 0.5), child, result("second", "invalid"),
		`{"total_cost_usd":`)
	if cost := readCost(t, taskDir); cost == nil || *cost != 2.75 {
		t.Fatalf("cost %v", cost)
	}
}

func TestTaskCostDistinguishesMissingReportsFromZeroCost(t *testing.T) {
	taskDir := t.TempDir()
	if readCost(t, taskDir) != nil {
		t.Fatal("cost without log")
	}
	writeLog(t, taskDir, doc.Doc{"type": "result"})
	if readCost(t, taskDir) != nil {
		t.Fatal("cost without report")
	}
	writeLog(t, taskDir, doc.Doc{"type": "result", "total_cost_usd": 0})
	if cost := readCost(t, taskDir); cost == nil || *cost != 0 {
		t.Fatalf("cost %v", cost)
	}
}

func TestUnreadableLogIsAnError(t *testing.T) {
	taskDir := t.TempDir()
	fixture.Must(t, os.Mkdir(filepath.Join(taskDir, "agent.log"), 0o755))
	if _, err := ReadCost(taskDir); err == nil {
		t.Fatal("no error")
	}
}

func writeWorkerLog(t *testing.T, taskDir, subTaskID string, lines ...doc.Doc) {
	t.Helper()
	var text strings.Builder
	for _, line := range lines {
		data, err := json.Marshal(line)
		fixture.Must(t, err)
		text.Write(append(data, '\n'))
	}
	fixture.WriteFile(t, WorkerFile(taskDir, subTaskID), text.String())
}

func TestTheLogOfASubTaskWithAWorkerIsTheWorkerLog(t *testing.T) {
	taskDir := t.TempDir()
	writeLog(t, taskDir, initEvent, assistant(nil, text("Planning")))
	writeWorkerLog(t, taskDir, "api", initEvent, assistant(nil, text("Adding the route")), assistant("inner", text("Hidden")))

	assertLog(t, readLog(t, taskDir, "api"), "sub-task", Entry{"text", "Adding the route"})
	assertLog(t, readLog(t, taskDir, "docs"), "task", Entry{"text", "Planning"})
}

func TestTaskCostAddsTheWorkers(t *testing.T) {
	taskDir := t.TempDir()
	writeLog(t, taskDir, doc.Doc{"type": "result", "session_id": "planner", "total_cost_usd": 1})
	writeWorkerLog(t, taskDir, "api", doc.Doc{"type": "result", "session_id": "worker-api", "total_cost_usd": 0.5})
	writeWorkerLog(t, taskDir, "docs", doc.Doc{"type": "result", "session_id": "worker-docs", "total_cost_usd": 0.25})
	if cost := readCost(t, taskDir); cost == nil || *cost != 1.75 {
		t.Fatalf("cost %v", cost)
	}
}
