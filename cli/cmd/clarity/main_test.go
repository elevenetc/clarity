package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/fixture"
)

func clarity(t *testing.T, home string, args ...string) (int, string, string) {
	t.Helper()
	return clarityWithInput(t, home, "", args...)
}

func clarityWithInput(t *testing.T, home, input string, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(append([]string{"--home", home}, args...), strings.NewReader(input), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func newHome(t *testing.T) (fixture.Home, string) {
	home := fixture.NewHome(t)
	taskDir := home.Task(t, "Echo service", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), nil)
	fixture.WriteSubTask(t, taskDir, "echo", doc.Doc{"title": "Add echo", "state": "done"})
	return home, taskDir
}

func TestBoardListsProjectsWithTheirTasks(t *testing.T) {
	home, taskDir := newHome(t)
	code, stdout, stderr := clarity(t, home.Root, "board")
	if code != 0 {
		t.Fatalf("code %d: %s", code, stderr)
	}
	var projects []doc.Doc
	fixture.Must(t, json.Unmarshal([]byte(stdout), &projects))
	tasks := projects[0]["tasks"].([]any)
	if len(projects) != 1 || tasks[0].(doc.Doc)["dir"] != taskDir {
		t.Fatalf("board %s", stdout)
	}
}

func TestTaskIsFoundByItsIDOrItsDirectory(t *testing.T) {
	home, taskDir := newHome(t)
	for _, task := range []string{filepath.Base(taskDir), taskDir} {
		code, stdout, stderr := clarity(t, home.Root, "task", "show", task)
		if code != 0 || !strings.Contains(stdout, `"title": "Add echo"`) {
			t.Fatalf("%s: code %d, %s%s", task, code, stdout, stderr)
		}
	}
	code, _, stderr := clarity(t, home.Root, "task", "show", "missing")
	if code != 1 || !strings.Contains(stderr, "Unknown task: missing") {
		t.Fatalf("code %d: %s", code, stderr)
	}
	code, _, stderr = clarity(t, home.Root, "task", "show", home.SourceDir)
	if code != 1 || !strings.Contains(stderr, "Not a task directory") {
		t.Fatalf("code %d: %s", code, stderr)
	}
}

func TestResultsListTheDoneSubTasks(t *testing.T) {
	home, taskDir := newHome(t)
	code, stdout, stderr := clarity(t, home.Root, "results", filepath.Base(taskDir))
	if code != 0 || !strings.Contains(stdout, `"id": "echo"`) || !strings.Contains(stdout, `"cost": null`) {
		t.Fatalf("code %d: %s%s", code, stdout, stderr)
	}
}

func TestTraceHasALaneForEachSubTask(t *testing.T) {
	home, taskDir := newHome(t)
	code, stdout, stderr := clarity(t, home.Root, "trace", filepath.Base(taskDir))
	if code != 0 || !strings.Contains(stdout, `"id": "worker:echo"`) || !strings.Contains(stdout, `"id": "planner"`) {
		t.Fatalf("code %d: %s%s", code, stdout, stderr)
	}
}

func TestLogFlagMayFollowTheTask(t *testing.T) {
	home, taskDir := newHome(t)
	code, stdout, stderr := clarity(t, home.Root, "task", "log", filepath.Base(taskDir), "--sub-task", "echo")
	if code != 0 || !strings.Contains(stdout, `"source": "task"`) {
		t.Fatalf("code %d: %s%s", code, stdout, stderr)
	}
}

func TestWrongUsageExitsWithTwo(t *testing.T) {
	home, _ := newHome(t)
	for _, args := range [][]string{{}, {"unknown"}, {"board", "extra"}, {"task"}, {"task", "show"}, {"results"}, {"trace"}} {
		if code, _, stderr := clarity(t, home.Root, args...); code != 2 || !strings.Contains(stderr, "Usage:") {
			t.Fatalf("%v: code %d, %s", args, code, stderr)
		}
	}
}
