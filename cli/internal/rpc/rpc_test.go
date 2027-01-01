package rpc_test

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/fixture"
	"github.com/elevenetc/clarity/cli/internal/rpc"
	"github.com/elevenetc/clarity/cli/internal/store"
)

var fakeBin string

func TestMain(m *testing.M) {
	bin, err := os.MkdirTemp("", "clarity-rpc-fake-")
	if err != nil {
		panic(err)
	}
	fakeBin = bin
	build := exec.Command("go", "build", "-o", filepath.Join(bin, "claude"), "../fakeclaude")
	build.Stdout, build.Stderr = os.Stderr, os.Stderr
	if err := build.Run(); err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(bin)
	os.Exit(code)
}

type client struct {
	t        *testing.T
	input    *io.PipeWriter
	output   *bufio.Scanner
	finished chan error
	nextID   int
}

func serve(t *testing.T, home fixture.Home) *client {
	inputReader, inputWriter := io.Pipe()
	outputReader, outputWriter := io.Pipe()
	server := rpc.New(home.Root, func(message string) { t.Log(message) })
	c := &client{t: t, input: inputWriter, output: bufio.NewScanner(outputReader), finished: make(chan error, 1)}
	c.output.Buffer(make([]byte, 1<<20), 1<<24)
	server.Recover()
	go func() {
		c.finished <- server.Serve(inputReader, outputWriter)
		outputWriter.Close()
	}()
	t.Cleanup(c.close)
	return c
}

func (c *client) close() {
	if c.input == nil {
		return
	}
	c.input.Close()
	go func() {
		for c.output.Scan() {
		}
	}()
	fixture.Must(c.t, <-c.finished)
	c.input = nil
}

func (c *client) send(line string) doc.Doc {
	c.t.Helper()
	_, err := io.WriteString(c.input, line+"\n")
	fixture.Must(c.t, err)
	if !c.output.Scan() {
		c.t.Fatal("no response")
	}
	var response doc.Doc
	fixture.Must(c.t, json.Unmarshal(c.output.Bytes(), &response))
	return response
}

func (c *client) call(method string, params ...any) (any, string) {
	c.t.Helper()
	c.nextID++
	data, err := json.Marshal(doc.Doc{"id": c.nextID, "method": method, "params": params})
	fixture.Must(c.t, err)
	response := c.send(string(data))
	if response["id"] != float64(c.nextID) {
		c.t.Fatalf("response %v", response)
	}
	message, _ := response["error"].(string)
	return response["result"], message
}

func (c *client) must(method string, params ...any) any {
	c.t.Helper()
	value, message := c.call(method, params...)
	if message != "" {
		c.t.Fatalf("%s: %s", method, message)
	}
	return value
}

func TestAnswersWithTheValueOrTheErrorOfTheCore(t *testing.T) {
	home := fixture.NewHome(t)
	c := serve(t, home)
	if projects := c.must("board"); len(projects.([]any)) != 0 {
		t.Fatalf("board %v", projects)
	}
	c.must("update-settings", doc.Doc{"hideCompleted": true})
	if settings := c.must("settings").(doc.Doc); settings["hideCompleted"] != true {
		t.Fatalf("settings %v", settings)
	}
	if _, message := c.call("create-task", doc.Doc{"description": " ", "sourceDir": home.SourceDir}); message != "Description is empty" {
		t.Fatalf("error %q", message)
	}
	if _, message := c.call("open-the-pod-bay-doors"); message != "Unknown method: open-the-pod-bay-doors" {
		t.Fatalf("error %q", message)
	}
	if response := c.send("{"); !strings.HasPrefix(response["error"].(string), "Invalid request") {
		t.Fatalf("response %v", response)
	}
	if branch, message := c.call("read-current-branch", home.SourceDir); branch != nil || message != "" {
		t.Fatalf("branch %v %q", branch, message)
	}
	if branches := c.must("read-branches", home.SourceDir).(doc.Doc); len(branches) != 1 || branches["repository"] != false {
		t.Fatalf("branches %v", branches)
	}
}

func TestDraftsGetPastedDataAsBase64(t *testing.T) {
	home := fixture.NewHome(t)
	c := serve(t, home)
	pasted := doc.Doc{"name": "notes.txt", "data": base64.StdEncoding.EncodeToString([]byte("notes"))}
	taskDir := c.must("create-task", doc.Doc{
		"description": "Echo service", "sourceDir": home.SourceDir, "draft": true, "auto": false, "attachments": []any{pasted},
	}).(string)
	file := c.must("attachment-path", taskDir, "notes.txt").(string)
	if data, _ := os.ReadFile(file); string(data) != "notes" {
		t.Fatalf("attachment %q", data)
	}
	c.must("describe-draft", taskDir, "Ping service")
	state, err := store.ReadState(taskDir)
	fixture.Must(t, err)
	if state["status"] != "draft" || state["title"] != "Ping service" || state["auto"] != false {
		t.Fatalf("state %v", state)
	}
	copied := c.must("unsaved-attachment-path", pasted).(string)
	defer os.RemoveAll(filepath.Dir(copied))
	if data, _ := os.ReadFile(copied); string(data) != "notes" {
		t.Fatalf("copy %q", data)
	}
}

func TestTraceOfATaskIsBuiltAndKept(t *testing.T) {
	home := fixture.NewHome(t)
	taskDir := home.Task(t, "Echo service", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), nil)
	fixture.WriteSubTask(t, taskDir, "echo", doc.Doc{"title": "Add echo", "state": "done"})
	c := serve(t, home)
	value := c.must("read-trace", taskDir).(doc.Doc)
	spans := doc.Objects(doc.List(value, "spans"))
	if len(spans) != 3 || spans[2]["id"] != "worker:echo" {
		t.Fatalf("trace %v", value)
	}
	if _, err := os.Stat(filepath.Join(taskDir, "trace.json")); err != nil {
		t.Fatal(err)
	}
}

func useFakeClaude(t *testing.T, home fixture.Home, steps ...doc.Doc) {
	fake := filepath.Join(home.Root, "fake")
	fixture.WriteJSON(t, filepath.Join(fake, "script.json"), doc.Doc{"steps": steps})
	t.Setenv("FAKE_CLAUDE_DIR", fake)
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

var success = doc.Doc{"emit": doc.Doc{"type": "result", "subtype": "success", "is_error": false, "result": "ok"}}

func waitFor(t *testing.T, condition func() bool) {
	deadline := time.Now().Add(10 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("Timed out")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func status(t *testing.T, taskDir string) any {
	state, err := store.ReadState(taskDir)
	fixture.Must(t, err)
	return state["status"]
}

func TestNewTaskStartsItsAgent(t *testing.T) {
	home := fixture.NewHome(t)
	useFakeClaude(t, home, success)
	c := serve(t, home)
	taskDir := c.must("create-task", doc.Doc{"description": "Echo service", "sourceDir": home.SourceDir}).(string)
	waitFor(t, func() bool { return status(t, taskDir) == "idle" })
	events := c.must("read-task-events", taskDir).([]any)
	if kind := events[len(events)-1].(doc.Doc)["kind"]; kind != "run-finished" {
		t.Fatalf("events %v", events)
	}
}

func TestTheEndOfTheInputStopsTheAgentsSoThatTheyResumeAtTheNextStart(t *testing.T) {
	home := fixture.NewHome(t)
	useFakeClaude(t, home, doc.Doc{"hang": true})
	c := serve(t, home)
	taskDir := c.must("create-task", doc.Doc{"description": "Echo service", "sourceDir": home.SourceDir}).(string)
	waitFor(t, func() bool {
		state, _ := store.ReadState(taskDir)
		return doc.Truthy(state["sessionId"])
	})
	c.close()
	state, err := store.ReadState(taskDir)
	fixture.Must(t, err)
	if state["status"] != "interrupted" || state["stopReason"] != "app-quit" {
		t.Fatalf("state %v", state)
	}

	useFakeClaude(t, home, success)
	serve(t, home)
	waitFor(t, func() bool { return status(t, taskDir) == "idle" })
}

func finishedFeature(t *testing.T, home fixture.Home, change doc.Doc) string {
	fixture.InitRepository(t, home.SourceDir)
	fixture.Git(t, home.SourceDir, "switch", "-qc", "main")
	fixture.Commit(t, home.SourceDir, "Initial", map[string]string{"README.md": "my-service"})
	fixture.Git(t, home.SourceDir, "branch", "feature/echo")
	fixture.AddRemote(t, home.SourceDir, "origin")
	taskDir := home.Task(t, "Add echo", time.Now(), doc.Doc{
		"featureBranch": true, "createPullRequest": true, "branchFinalized": true,
		"featureCommit": fixture.Git(t, home.SourceDir, "rev-parse", "HEAD"),
		"taskBranch":    doc.Doc{"name": "feature/echo", "target": "main"},
	})
	fixture.UpdateState(t, taskDir, change)
	return taskDir
}

func TestAPullRequestIsRetriedInTheBackground(t *testing.T) {
	home := fixture.NewHome(t)
	github := fixture.NewGitHub(t)
	taskDir := finishedFeature(t, home, doc.Doc{"pullRequestError": "Run gh auth login"})
	c := serve(t, home)
	github.Hang()
	c.must("create-pull-request", taskDir)
	if state, _ := store.ReadState(taskDir); state["pullRequestError"] != nil || state["pullRequestUrl"] != nil {
		t.Fatalf("state %v", state)
	}
	github.Release()
	waitFor(t, func() bool {
		state, _ := store.ReadState(taskDir)
		return state["pullRequestUrl"] == fixture.PullRequestURL
	})
	if _, message := c.call("create-pull-request", home.SourceDir); !strings.HasPrefix(message, "Not a task directory") {
		t.Fatalf("error %q", message)
	}
}

func TestQuittingDoesNotWaitForAPullRequestAndTheNextStartContinuesIt(t *testing.T) {
	home := fixture.NewHome(t)
	github := fixture.NewGitHub(t)
	taskDir := finishedFeature(t, home, nil)
	github.Hang()
	c := serve(t, home)
	waitFor(t, func() bool { return len(github.Calls()) == 1 })
	started := time.Now()
	c.close()
	if spent := time.Since(started); spent >= rpc.ShutdownTimeout {
		t.Fatalf("quit after %s", spent)
	}
	if state, _ := store.ReadState(taskDir); state["pullRequestError"] != nil || state["pullRequestUrl"] != nil {
		t.Fatalf("state %v", state)
	}
	github.Release()
	serve(t, home)
	waitFor(t, func() bool {
		state, _ := store.ReadState(taskDir)
		return state["pullRequestUrl"] == fixture.PullRequestURL
	})
}
