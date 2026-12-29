package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/fixture"
	"github.com/elevenetc/clarity/cli/internal/lock"
	"github.com/elevenetc/clarity/cli/internal/runner"
)

var fakeBin string

func TestMain(m *testing.M) {
	bin, err := os.MkdirTemp("", "clarity-cli-fake-")
	if err != nil {
		panic(err)
	}
	fakeBin = bin
	build := exec.Command("go", "build", "-o", filepath.Join(bin, "claude"), "../../internal/fakeclaude")
	build.Stdout, build.Stderr = os.Stderr, os.Stderr
	if err := build.Run(); err != nil {
		panic(err)
	}
	runner.RequestInterval = 50 * time.Millisecond
	code := m.Run()
	os.RemoveAll(bin)
	os.Exit(code)
}

var resultEvent = doc.Doc{"emit": doc.Doc{"type": "result", "subtype": "success", "is_error": false, "result": "ok"}}

type agentHome struct {
	fixture.Home
	fake string
}

func newAgentHome(t *testing.T) agentHome {
	home := agentHome{Home: fixture.NewHome(t)}
	home.fake = filepath.Join(home.Root, "fake")
	fixture.Must(t, os.MkdirAll(home.fake, 0o755))
	t.Setenv("FAKE_CLAUDE_DIR", home.fake)
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return home
}

func (h agentHome) script(t *testing.T, steps ...doc.Doc) {
	fixture.WriteJSON(t, filepath.Join(h.fake, "script.json"), doc.Doc{"steps": steps})
}

func (h agentHome) repository(t *testing.T) {
	fixture.InitRepository(t, h.SourceDir)
	fixture.Git(t, h.SourceDir, "switch", "-qc", "main")
	fixture.Commit(t, h.SourceDir, "Initial", map[string]string{"README.md": "my-service"})
}

func shell(command string) doc.Doc { return doc.Doc{"sh": command} }

// implement commits a file in the task worktree and marks the sub-task as done.
func implement(taskDir, id string) doc.Doc {
	tree := filepath.Join(taskDir, "task-worktree")
	file := filepath.Join(taskDir, "sub-task-"+id+".json")
	return shell("cd '" + tree + "' && echo " + id + " > " + id + ".txt && git add . && git commit -qm 'Add " + id + "' && " +
		`printf '{"title": "Add ` + id + `", "state": "done", "commits": ["%s"]}' "$(git rev-parse HEAD)" > '` + file + "'")
}

func runCode(t *testing.T, home string, args ...string) (int, string) {
	t.Helper()
	code, stdout, stderr := clarity(t, home, args...)
	if code == 1 || code == 2 {
		t.Fatalf("%v: code %d: %s", args, code, stderr)
	}
	return code, strings.TrimSpace(stdout)
}

func TestRunsATaskFromItsCreationToTheMerge(t *testing.T) {
	home := newAgentHome(t)
	home.repository(t)
	taskDir := succeed(t, home.Root, "task", "create", "--project", home.SourceDir, "Add echo")
	home.script(t, implement(taskDir, "echo"), resultEvent)
	code, summary := runCode(t, home.Root, "run", filepath.Base(taskDir))
	if code != 0 || summary != "idle: 1/1 sub-tasks done, merged into main" {
		t.Fatalf("code %d: %s", code, summary)
	}
	if text := fixture.Git(t, home.SourceDir, "show", "HEAD:echo.txt"); text != "echo" {
		t.Fatalf("merged %q", text)
	}
	if lock.Holder(taskDir) != 0 {
		t.Fatal("lock is held")
	}
}

func TestRunEndsWithTheOutcomeOfTheTask(t *testing.T) {
	home := newAgentHome(t)
	taskDir := succeed(t, home.Root, "task", "create", "--project", home.SourceDir, "Add echo")

	home.script(t, doc.Doc{"stderr": "boom"}, doc.Doc{"exit": 3})
	code, summary := runCode(t, home.Root, "run", taskDir)
	if code != exitFailed || !strings.Contains(summary, "boom") {
		t.Fatalf("code %d: %s", code, summary)
	}

	question := filepath.Join(taskDir, "sub-task-port.json")
	home.script(t, shell(`printf '{"title": "Ask for the port", "state": "clarify"}' > '`+question+"'"), resultEvent)
	code, summary = runCode(t, home.Root, "run", taskDir)
	if code != exitNeedsUser || summary != "idle: 0/1 sub-tasks done" {
		t.Fatalf("code %d: %s", code, summary)
	}

	succeed(t, home.Root, "reply", taskDir, "port", "answer", "8080")
	home.script(t, shell(`printf '{"title": "Ask for the port", "state": "done"}' > '`+question+"'"), resultEvent)
	code, summary = runCode(t, home.Root, "run", taskDir, "--json")
	if code != exitDone || !strings.Contains(summary, `"status": "idle"`) {
		t.Fatalf("code %d: %s", code, summary)
	}
	calls, err := os.ReadFile(filepath.Join(home.fake, "calls.jsonl"))
	fixture.Must(t, err)
	if !strings.Contains(string(calls), `kind=\"answer\"\u003e8080`) && !strings.Contains(string(calls), `kind=\"answer\">8080`) {
		t.Fatalf("calls %s", calls)
	}
}

func TestStopReachesTheProcessThatRunsTheTask(t *testing.T) {
	home := newAgentHome(t)
	taskDir := succeed(t, home.Root, "task", "create", "--project", home.SourceDir, "Add echo")
	fail(t, home.Root, "No clarity process runs", "stop", taskDir)
	home.script(t, doc.Doc{"hang": true})
	result := make(chan int)
	go func() {
		code, _, _ := clarity(t, home.Root, "run", taskDir)
		result <- code
	}()
	deadline := time.Now().Add(10 * time.Second)
	for lock.Holder(taskDir) == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	code, _, _ := clarity(t, home.Root, "run", taskDir)
	if code != 1 {
		t.Fatalf("second run: code %d", code)
	}
	succeed(t, home.Root, "stop", taskDir, "--wait")
	if code := <-result; code != exitInterrupted {
		t.Fatalf("code %d", code)
	}
	if state(t, taskDir)["stopReason"] != "user" {
		t.Fatalf("state %v", state(t, taskDir))
	}
}

func TestRunRefusesADraft(t *testing.T) {
	home := newAgentHome(t)
	taskDir := succeed(t, home.Root, "task", "create", "--project", home.SourceDir, "--draft", "Add echo")
	fail(t, home.Root, "is a draft", "run", taskDir)
}

func TestRunRefusesATaskThatAnotherAppMayRunUntilItIsRecovered(t *testing.T) {
	home := newAgentHome(t)
	taskDir := succeed(t, home.Root, "task", "create", "--project", home.SourceDir, "Add echo")
	fixture.UpdateState(t, taskDir, doc.Doc{"status": "running"})
	fail(t, home.Root, "clarity recover", "run", taskDir)
	if resumable := succeed(t, home.Root, "recover"); resumable != taskDir {
		t.Fatalf("recover %q", resumable)
	}
	if state(t, taskDir)["status"] != "interrupted" {
		t.Fatalf("state %v", state(t, taskDir))
	}
	home.script(t, resultEvent)
	runCode(t, home.Root, "run", taskDir)
}

func TestReviewedTaskIsApprovedFromTheTerminal(t *testing.T) {
	home := newAgentHome(t)
	home.repository(t)
	taskDir := succeed(t, home.Root, "task", "create", "--project", home.SourceDir, "--review", "Add echo")
	home.script(t, implement(taskDir, "echo"), resultEvent)
	code, summary := runCode(t, home.Root, "run", taskDir)
	if code != exitDone || !strings.HasSuffix(summary, "awaiting review") {
		t.Fatalf("code %d: %s", code, summary)
	}
	if changes := succeed(t, home.Root, "diff", taskDir); !strings.Contains(changes, "+echo") {
		t.Fatalf("diff %s", changes)
	}
	fail(t, home.Root, "Branches changed", "approve", taskDir, "--tip", strings.Repeat("a", 40), "--initial", strings.Repeat("b", 40))
	if summary := succeed(t, home.Root, "approve", taskDir); !strings.HasSuffix(summary, "merged into main") {
		t.Fatalf("approve %s", summary)
	}
	fail(t, home.Root, "Task does not wait for a merge", "retry-merge", taskDir)
}

func TestDeletesASubTaskOfATaskThatNoProcessRuns(t *testing.T) {
	home := newAgentHome(t)
	taskDir := succeed(t, home.Root, "task", "create", "--project", home.SourceDir, "Add echo")
	for _, id := range []string{"a", "b"} {
		fixture.WriteSubTask(t, taskDir, id, doc.Doc{"state": "todo"})
	}
	succeed(t, home.Root, "sub-task", "delete", taskDir, "a")
	if _, err := os.Stat(filepath.Join(taskDir, "sub-task-a.json")); err == nil {
		t.Fatal("sub-task is kept")
	}
	if deleted := state(t, taskDir)["deletedSubTasks"]; len(deleted.([]any)) != 1 {
		t.Fatalf("deleted %v", deleted)
	}
}

func TestClarifiesAProjectInTheForeground(t *testing.T) {
	home := newAgentHome(t)
	projectDir := succeed(t, home.Root, "project", "create", home.SourceDir)
	home.script(t, shell("echo '{}' > '"+filepath.Join(projectDir, "spec.json")+"'"), resultEvent)
	if summary := succeed(t, home.Root, "project", "clarify", projectDir); summary != "idle" {
		t.Fatalf("summary %s", summary)
	}
	home.script(t, doc.Doc{"stderr": "boom"}, doc.Doc{"exit": 3})
	code, summary := runCode(t, home.Root, "project", "clarify", projectDir)
	if code != exitFailed || summary != "failed\nboom" {
		t.Fatalf("code %d: %s", code, summary)
	}
}

func TestRunAndCreatePRPrintTheOutcomeOfThePullRequest(t *testing.T) {
	home := newAgentHome(t)
	github := fixture.NewGitHub(t)
	home.repository(t)
	fixture.AddRemote(t, home.SourceDir, "origin")
	taskDir := succeed(t, home.Root, "task", "create", "--project", home.SourceDir, "--feature-branch", "--create-pr", "Add echo")
	fail(t, home.Root, "no finished feature branch", "create-pr", taskDir)
	home.script(t, implement(taskDir, "echo"), resultEvent)
	github.Fail("Run gh auth login")
	for _, command := range []string{"run", "create-pr"} {
		code, summary := runCode(t, home.Root, command, taskDir)
		if code != exitFailed || !strings.Contains(summary, "pull request failed\n") || !strings.HasSuffix(summary, "Run gh auth login") {
			t.Fatalf("%s: code %d: %s", command, code, summary)
		}
	}
	github.Fail("")
	if summary := succeed(t, home.Root, "create-pr", taskDir); !strings.HasSuffix(summary, "pull request "+fixture.PullRequestURL) {
		t.Fatalf("summary %s", summary)
	}
}

func TestApproveWaitsForThePullRequest(t *testing.T) {
	home := newAgentHome(t)
	fixture.NewGitHub(t)
	home.repository(t)
	fixture.AddRemote(t, home.SourceDir, "origin")
	taskDir := succeed(t, home.Root, "task", "create", "--project", home.SourceDir, "--review", "--feature-branch", "--create-pr", "Add echo")
	home.script(t, implement(taskDir, "echo"), resultEvent)
	if code, summary := runCode(t, home.Root, "run", taskDir); code != exitDone || !strings.HasSuffix(summary, "awaiting review") {
		t.Fatalf("code %d: %s", code, summary)
	}
	if summary := succeed(t, home.Root, "approve", taskDir); !strings.HasSuffix(summary, "pull request "+fixture.PullRequestURL) {
		t.Fatalf("summary %s", summary)
	}
}
