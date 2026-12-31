package runner_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/events"
	"github.com/elevenetc/clarity/cli/internal/fixture"
	"github.com/elevenetc/clarity/cli/internal/runner"
	"github.com/elevenetc/clarity/cli/internal/store"
)

var fakeClaude string

func TestMain(m *testing.M) {
	bin, err := os.MkdirTemp("", "clarity-fake-claude-")
	if err != nil {
		panic(err)
	}
	fakeClaude = filepath.Join(bin, "claude")
	build := exec.Command("go", "build", "-o", fakeClaude, "../fakeclaude")
	build.Stdout, build.Stderr = os.Stderr, os.Stderr
	if err := build.Run(); err != nil {
		panic(err)
	}
	runner.RequestInterval = 50 * time.Millisecond
	code := m.Run()
	os.RemoveAll(bin)
	os.Exit(code)
}

type step = map[string]any

var (
	success    = step{"emit": doc.Doc{"type": "result", "subtype": "success", "is_error": false, "result": "ok"}}
	toolResult = step{"emit": doc.Doc{"type": "user", "message": doc.Doc{"content": []any{doc.Doc{"type": "tool_result", "content": "ok"}}}}}
	hang       = step{"hang": true}
	userEvent  = step{"emit": doc.Doc{"type": "user"}}
)

func sleep(ms int) step      { return step{"sleepMs": ms} }
func sh(command string) step { return step{"sh": command} }
func failing(text string) []step {
	return []step{{"stderr": text}, {"exit": 3}}
}

func quote(text string) string { return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'" }

// write replaces the file at once, like agents do.
func write(file, text string) step {
	return sh(fmt.Sprintf("printf '%%s' %s > %s.new && mv %s.new %s", quote(text), quote(file), quote(file), quote(file)))
}

type env struct {
	t        *testing.T
	home     fixture.Home
	fake     string
	taskDir  string
	runner   *runner.Runner
	mu       sync.Mutex
	warnings []string
}

func newEnv(t *testing.T) *env {
	home := fixture.NewHome(t)
	e := &env{t: t, home: home, fake: filepath.Join(home.Root, "fake")}
	fixture.Must(t, os.MkdirAll(e.fake, 0o755))
	t.Setenv("FAKE_CLAUDE_DIR", e.fake)
	e.reviewerScript(workerDone(reviewed()))
	e.taskDir = e.createTask(store.TaskInput{Description: "Echo service"})
	e.runner = e.newRunner()
	return e
}

func (e *env) newRunner() *runner.Runner {
	r := runner.New(e.home.ProjectsDir)
	r.Claude = fakeClaude
	r.Warn = func(message string) {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.warnings = append(e.warnings, message)
	}
	e.t.Cleanup(func() {
		r.StopAll()
		r.WaitIdle()
		r.Close()
	})
	return r
}

func (e *env) createTask(input store.TaskInput) string {
	if input.SourceDir == "" {
		input.SourceDir = e.home.SourceDir
	}
	dir, err := store.CreateTask(e.home.ProjectsDir, input, time.Now())
	fixture.Must(e.t, err)
	return dir
}

func (e *env) script(steps ...step) { e.scriptWith(nil, steps...) }

func (e *env) scriptWith(onTerm doc.Doc, steps ...step) {
	plan := doc.Doc{"steps": steps}
	if onTerm != nil {
		plan["onTerm"] = onTerm
	}
	fixture.WriteJSON(e.t, filepath.Join(e.fake, "script.json"), plan)
}

type call struct {
	Args  []string `json:"args"`
	Cwd   string   `json:"cwd"`
	Input string   `json:"input"`
}

func (c call) arg(name string) string {
	for i, arg := range c.Args {
		if arg == name && i+1 < len(c.Args) {
			return c.Args[i+1]
		}
	}
	return ""
}

func (c call) has(name string) bool {
	for _, arg := range c.Args {
		if arg == name {
			return true
		}
	}
	return false
}

func (c call) systemPrompt() string { return c.arg("--append-system-prompt") }

func (e *env) calls() []call {
	data, err := os.ReadFile(filepath.Join(e.fake, "calls.jsonl"))
	if os.IsNotExist(err) {
		return nil
	}
	fixture.Must(e.t, err)
	var calls []call
	// The fake may be writing its line right now: only complete lines count.
	complete := string(data[:strings.LastIndex(string(data), "\n")+1])
	for _, line := range strings.Split(strings.TrimSuffix(complete, "\n"), "\n") {
		if line == "" {
			continue
		}
		var parsed call
		fixture.Must(e.t, json.Unmarshal([]byte(line), &parsed))
		calls = append(calls, parsed)
	}
	return calls
}

func (e *env) lastCall() call {
	calls := e.calls()
	return calls[len(calls)-1]
}

func (e *env) until(condition func() bool) {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			e.t.Fatal("Timed out")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func pause(ms int) { time.Sleep(time.Duration(ms) * time.Millisecond) }

func (e *env) start() { fixture.Must(e.t, e.runner.Start(e.taskDir)) }

func (e *env) finished() { e.runner.Wait(e.taskDir) }

func (e *env) run() call {
	e.start()
	e.finished()
	return e.lastCall()
}

// again makes the next run start the planner, as if its last session had been interrupted.
func (e *env) again() call {
	fixture.UpdateState(e.t, e.taskDir, doc.Doc{"plannerPending": true})
	return e.run()
}

func (e *env) state() doc.Doc {
	state, err := store.ReadState(e.taskDir)
	fixture.Must(e.t, err)
	return state
}

func (e *env) projectState() doc.Doc {
	state, err := store.ReadState(e.projectDir())
	fixture.Must(e.t, err)
	return state
}

func (e *env) projectDir() string { return store.ProjectDirOf(e.taskDir) }

func (e *env) task() doc.Doc {
	task, err := store.ReadTask(e.taskDir)
	fixture.Must(e.t, err)
	return task
}

func (e *env) subTask(id string) doc.Doc {
	for _, subTask := range store.TaskSubTasks(e.task()) {
		if subTask["id"] == id {
			return subTask
		}
	}
	return nil
}

func (e *env) replies() []doc.Doc { return doc.Objects(doc.List(e.state(), "replies")) }

func (e *env) writeSubTask(id string, content doc.Doc) {
	file := doc.Copy(content)
	if _, ok := file["title"]; !ok {
		file["title"] = strings.ToUpper(id)
	}
	fixture.WriteSubTask(e.t, e.taskDir, id, file)
}

func (e *env) addAnswer(text string) {
	if _, err := os.Stat(filepath.Join(e.taskDir, "sub-task-a.json")); err != nil {
		fixture.WriteSubTask(e.t, e.taskDir, "a", doc.Doc{"state": "clarify"})
	}
	e.reply("a", "answer", text)
}

func (e *env) reply(id, kind, text string) {
	_, err := store.AddReply(e.taskDir, store.Reply{SubTaskID: id, Kind: kind, Text: text}, store.NowMs())
	fixture.Must(e.t, err)
}

func (e *env) callCount() int { return len(e.calls()) }

func (e *env) startRun(onTerm doc.Doc, steps ...step) {
	before := e.callCount()
	e.scriptWith(onTerm, steps...)
	e.start()
	e.until(func() bool { return e.callCount() > before && doc.Truthy(e.state()["sessionId"]) })
}

var slowToStop = doc.Doc{"delayMs": 400}

func (e *env) stopRun() {
	e.runner.Stop(e.taskDir, "user")
	e.finished()
}

// taskEvents drops the times, like the JS tests.
func (e *env) taskEvents() []doc.Doc {
	all, err := events.ReadTask(e.taskDir)
	fixture.Must(e.t, err)
	result := []doc.Doc{}
	for _, event := range all {
		copied := doc.Copy(event)
		delete(copied, "at")
		result = append(result, copied)
	}
	return result
}

func (e *env) kinds() []any {
	kinds := []any{}
	for _, event := range e.taskEvents() {
		kinds = append(kinds, event["kind"])
	}
	return kinds
}

func (e *env) last(count int) []doc.Doc {
	all := e.taskEvents()
	return all[max(0, len(all)-count):]
}

func jsonEqual(t *testing.T, actual any, expected string) {
	t.Helper()
	data, _ := json.Marshal(actual)
	var a, b any
	json.Unmarshal(data, &a)
	if err := json.Unmarshal([]byte(expected), &b); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(a) != fmt.Sprint(b) {
		t.Fatalf("got %s, want %s", data, expected)
	}
}

func equal(t *testing.T, actual, expected any) {
	t.Helper()
	if fmt.Sprintf("%#v", actual) != fmt.Sprintf("%#v", expected) {
		t.Fatalf("got %#v, want %#v", actual, expected)
	}
}

func matches(t *testing.T, value any, pattern string) {
	t.Helper()
	text := fmt.Sprint(value)
	if err, ok := value.(error); ok {
		text = err.Error()
	}
	if !regexp.MustCompile(pattern).MatchString(text) {
		t.Fatalf("%q does not match %s", text, pattern)
	}
}

func notMatches(t *testing.T, value string, pattern string) {
	t.Helper()
	if regexp.MustCompile(pattern).MatchString(value) {
		t.Fatalf("%q matches %s", value, pattern)
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
