package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/fixture"
	"github.com/elevenetc/clarity/cli/internal/store"
)

func succeed(t *testing.T, home string, args ...string) string {
	t.Helper()
	return succeedWithInput(t, home, "", args...)
}

func succeedWithInput(t *testing.T, home, input string, args ...string) string {
	t.Helper()
	code, stdout, stderr := clarityWithInput(t, home, input, args...)
	if code != 0 {
		t.Fatalf("%v: code %d: %s", args, code, stderr)
	}
	return strings.TrimSpace(stdout)
}

func fail(t *testing.T, home, message string, args ...string) {
	t.Helper()
	code, _, stderr := clarity(t, home, args...)
	if code != 1 || !strings.Contains(stderr, message) {
		t.Fatalf("%v: code %d: %s", args, code, stderr)
	}
}

func state(t *testing.T, directory string) doc.Doc {
	t.Helper()
	value, err := store.ReadState(directory)
	fixture.Must(t, err)
	return value
}

func TestCreatesAndChangesADraftUntilItIsImplemented(t *testing.T) {
	home := fixture.NewHome(t)
	notes := filepath.Join(home.SourceDir, "notes.txt")
	fixture.WriteFile(t, notes, "notes")
	succeed(t, home.Root, "settings", "set", "requireReview=true")

	taskDir := succeed(t, home.Root, "task", "create", "--project", home.SourceDir, "--draft", "--attach", notes, "Echo", "service")
	created := state(t, taskDir)
	if created["status"] != "draft" || created["description"] != "Echo service" || created["requireReview"] != true || created["auto"] != true {
		t.Fatalf("state %v", created)
	}
	succeedWithInput(t, home.Root, "Ping service\nIn Go\n", "draft", "describe", filepath.Base(taskDir), "-")
	succeed(t, home.Root, "draft", "attach", taskDir, notes)
	succeed(t, home.Root, "draft", "detach", taskDir, "notes.txt")
	succeed(t, home.Root, "draft", "implement", taskDir, "Ping service")

	implemented := state(t, taskDir)
	if implemented["status"] != "idle" || implemented["title"] != "Ping service" || !reflect.DeepEqual(implemented["attachments"], []any{"notes-2.txt"}) {
		t.Fatalf("state %v", implemented)
	}
	fail(t, home.Root, "Task is not a draft", "draft", "describe", taskDir, "Again")
}

func TestTaskCreationFlagsOverrideTheSettings(t *testing.T) {
	home := fixture.NewHome(t)
	taskDir := succeed(t, home.Root, "task", "create", "Echo service", "--project", home.SourceDir, "--auto=false", "--feature-branch")
	created := state(t, taskDir)
	if created["auto"] != false || created["featureBranch"] != true || created["requireReview"] != false {
		t.Fatalf("state %v", created)
	}
}

func TestCreatePRNeedsAFeatureBranchOnlyIfItIsAskedForExplicitly(t *testing.T) {
	home := fixture.NewHome(t)
	succeed(t, home.Root, "settings", "set", "createPullRequest=true")
	create := func(text string, options ...string) []string {
		return append([]string{"task", "create", "--project", home.SourceDir, text}, options...)
	}
	for _, test := range []struct {
		args     []string
		expected bool
	}{
		{create("Setting without a feature branch"), false},
		{create("Setting with a feature branch", "--feature-branch"), true},
		{create("Turned off", "--feature-branch", "--create-pr=false"), false},
		{create("Turned on", "--create-pr", "--feature-branch"), true},
	} {
		if created := state(t, succeed(t, home.Root, test.args...)); created["createPullRequest"] != test.expected {
			t.Fatalf("%v: %v", test.args, created)
		}
	}
	code, _, stderr := clarity(t, home.Root, create("No feature branch", "--create-pr")...)
	if code != 2 || !strings.Contains(stderr, "--create-pr needs --feature-branch") {
		t.Fatalf("code %d: %s", code, stderr)
	}
}

func TestRepliesStartsAndClarifiesSubTasks(t *testing.T) {
	home, taskDir := newHome(t)
	fixture.WriteSubTask(t, taskDir, "port", doc.Doc{"title": "Ask for the port", "state": "clarify"})
	fixture.WriteSubTask(t, taskDir, "health", doc.Doc{"title": "Add health", "state": "todo", "description": "Old"})

	fail(t, home.Root, "started already", "sub-task", "describe", taskDir, "health", "New", "brief")
	fixture.Must(t, os.Remove(filepath.Join(taskDir, "sub-task-echo.json")))
	succeed(t, home.Root, "sub-task", "describe", taskDir, "health", "New", "brief")
	succeed(t, home.Root, "reply", taskDir, "port", "answer", "Use", "8080")
	fail(t, home.Root, "Previous reply is not processed yet", "reply", taskDir, "port", "answer", "Again")
	succeed(t, home.Root, "clarify", taskDir)
	succeed(t, home.Root, "start-all", taskDir)

	health := fixture.ReadJSON(t, filepath.Join(taskDir, "sub-task-health.json"))
	if health["description"] != "New brief" {
		t.Fatalf("sub-task %v", health)
	}
	kinds := []any{}
	for _, reply := range doc.Objects(doc.List(state(t, taskDir), "replies")) {
		kinds = append(kinds, []any{reply["subTaskId"], reply["kind"], reply["text"]})
	}
	expected := []any{[]any{"port", "answer", "Use 8080"}, []any{nil, "clarify-again", nil}, []any{"health", "start", ""}}
	if !reflect.DeepEqual(kinds, expected) {
		t.Fatalf("replies %v", kinds)
	}
}

func TestDeletesOnlyTasksAndProjectsThatAreNotRunning(t *testing.T) {
	home, taskDir := newHome(t)
	projectDir := store.ProjectDirOf(taskDir)
	fixture.UpdateState(t, taskDir, doc.Doc{"status": "running"})
	fail(t, home.Root, "Task is running", "task", "delete", taskDir)
	fail(t, home.Root, "Task is running", "project", "delete", projectDir)

	fixture.UpdateState(t, taskDir, doc.Doc{"status": "idle"})
	succeed(t, home.Root, "task", "delete", taskDir)
	if _, err := os.Stat(taskDir); err == nil {
		t.Fatal("task is kept")
	}
	succeed(t, home.Root, "project", "delete", projectDir)
	if _, err := os.Stat(projectDir); err == nil {
		t.Fatal("project is kept")
	}
	if _, err := os.Stat(home.SourceDir); err != nil {
		t.Fatal("sources are deleted")
	}
}

func TestCreatesAProjectOncePerSourceDirectory(t *testing.T) {
	home := fixture.NewHome(t)
	projectDir := succeed(t, home.Root, "project", "create", home.SourceDir)
	if again := succeed(t, home.Root, "project", "create", home.SourceDir+"/"); again != projectDir {
		t.Fatalf("%s != %s", again, projectDir)
	}
	if state(t, projectDir)["path"] != home.SourceDir {
		t.Fatalf("state %v", state(t, projectDir))
	}
}

func TestChangesSettingsWithJSONOrTextValues(t *testing.T) {
	home := fixture.NewHome(t)
	succeed(t, home.Root, "settings", "set", "auto=false", "logHeight=300", "theme=dark")
	settings, err := store.ReadSettings(home.Root)
	fixture.Must(t, err)
	if settings["auto"] != false || settings["logHeight"] != float64(300) || settings["theme"] != "dark" {
		t.Fatalf("settings %v", settings)
	}
	code, _, _ := clarity(t, home.Root, "settings", "set", "auto")
	if code != 2 {
		t.Fatalf("code %d", code)
	}
}
