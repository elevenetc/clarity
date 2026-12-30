package store_test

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
	"github.com/elevenetc/clarity/cli/internal/store"
)

var createdAt = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func newTask(t *testing.T, change doc.Doc) (fixture.Home, string) {
	t.Helper()
	home := fixture.NewHome(t)
	return home, home.Task(t, "Echo service!\nIn Go", createdAt, change)
}

func readTask(t *testing.T, taskDir string) doc.Doc {
	t.Helper()
	task, err := store.ReadTask(taskDir)
	fixture.Must(t, err)
	return task
}

func subTasks(t *testing.T, taskDir string) []doc.Doc {
	return store.TaskSubTasks(readTask(t, taskDir))
}

func field(subTasks []doc.Doc, key string) []any {
	values := []any{}
	for _, subTask := range subTasks {
		values = append(values, subTask[key])
	}
	return values
}

func idsWhere(subTasks []doc.Doc, key string) []any {
	ids := []any{}
	for _, subTask := range subTasks {
		if subTask[key] == true {
			ids = append(ids, subTask["id"])
		}
	}
	return ids
}

func listProjects(t *testing.T, projectsDir string) []doc.Doc {
	t.Helper()
	projects, err := store.ListProjects(projectsDir)
	fixture.Must(t, err)
	return projects
}

// assertJSON compares through JSON, so that numbers and nested values compare like in the JS tests.
func assertJSON(t *testing.T, actual any, expected string) {
	t.Helper()
	data, _ := json.Marshal(actual)
	var a, e any
	_ = json.Unmarshal(data, &a)
	if err := json.Unmarshal([]byte(expected), &e); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, e) {
		t.Fatalf("got %s, want %s", data, expected)
	}
}

func nowMs() float64 { return float64(time.Now().UnixMilli()) }

func TestNoProjectsDirectoryMeansNoProjects(t *testing.T) {
	home := fixture.NewHome(t)
	assertJSON(t, listProjects(t, home.ProjectsDir), `[]`)
}

func TestReadsATaskInTheProjectOfItsPath(t *testing.T) {
	home, taskDir := newTask(t, nil)
	projects := listProjects(t, home.ProjectsDir)
	project := projects[0]
	if project["path"] != home.SourceDir {
		t.Fatalf("path %v", project["path"])
	}
	task := store.ProjectTasks(project)[0]
	if task["dir"] != taskDir || task["title"] != "Echo service!" || task["description"] != "Echo service!\nIn Go" || task["status"] != "idle" {
		t.Fatalf("task %v", task)
	}
	if source, _ := store.SourceDirOf(taskDir); source != home.SourceDir {
		t.Fatalf("source %s", source)
	}
}

func TestShortNameSavedByTheAgentReplacesTheTitleButNotTheState(t *testing.T) {
	home, taskDir := newTask(t, nil)
	titleWith := func(content string) any {
		fixture.WriteFile(t, filepath.Join(taskDir, "title.txt"), content)
		return readTask(t, taskDir)["title"]
	}
	if readTask(t, taskDir)["title"] != "Echo service!" {
		t.Fatal("initial title")
	}
	cases := map[string]string{
		"Add echo service\n":                   "Add echo service",
		"":                                     "Echo service!",
		" \n\n":                                "Echo service!",
		"\n  Add echo service \r\nMore text\n": "Add echo service",
		strings.Repeat("x", 100):               strings.Repeat("x", 80),
	}
	for content, expected := range cases {
		if title := titleWith(content); title != expected {
			t.Fatalf("%q: %v", content, title)
		}
	}
	titleWith("Add echo service")
	if store.ProjectTasks(listProjects(t, home.ProjectsDir)[0])[0]["title"] != "Add echo service" {
		t.Fatal("board title")
	}
	state, _ := store.ReadState(taskDir)
	if state["title"] != "Echo service!" {
		t.Fatal("state changed")
	}
}

func TestProjectsAreSortedByTheirLastTaskFirst(t *testing.T) {
	home := fixture.NewHome(t)
	other := filepath.Join(home.Root, "nested", "my-service")
	fixture.Must(t, os.MkdirAll(other, 0o755))
	paths := func() []any { return field(listProjects(t, home.ProjectsDir), "path") }
	home.Task(t, "x", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), nil)
	otherHome := home
	otherHome.SourceDir = other
	otherHome.Task(t, "x", time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), nil)
	if !reflect.DeepEqual(paths(), []any{other, home.SourceDir}) {
		t.Fatalf("paths %v", paths())
	}
	home.Task(t, "y", time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC), nil)
	if !reflect.DeepEqual(paths(), []any{home.SourceDir, other}) {
		t.Fatalf("paths %v", paths())
	}
}

func TestSettingsHaveDefaults(t *testing.T) {
	home := fixture.NewHome(t)
	settings, err := store.ReadSettings(filepath.Join(home.Root, "home"))
	fixture.Must(t, err)
	assertJSON(t, settings, `{
		"auto": true, "requireReview": false, "featureBranch": false, "createPullRequest": false, "hideCompleted": false,
		"hideSubTaskDetails": false, "hideEmptyColumns": true, "logOpen": true, "logHeight": 220
	}`)
	fixture.WriteJSON(t, store.StateFile(home.Root), doc.Doc{"auto": false, "logHeight": 300})
	settings, err = store.ReadSettings(home.Root)
	fixture.Must(t, err)
	if settings["auto"] != false || settings["logHeight"] != float64(300) || settings["logOpen"] != true {
		t.Fatalf("settings %v", settings)
	}
}

func TestConvertsTheSavedShowSubTaskDetailsToHideSubTaskDetails(t *testing.T) {
	home := fixture.NewHome(t)
	for _, show := range []bool{true, false} {
		fixture.WriteJSON(t, store.StateFile(home.Root), doc.Doc{"showSubTaskDetails": show})
		settings, err := store.ReadSettings(home.Root)
		fixture.Must(t, err)
		if settings["hideSubTaskDetails"] != !show {
			t.Fatalf("show %v: %v", show, settings["hideSubTaskDetails"])
		}
		if _, ok := settings["showSubTaskDetails"]; ok {
			t.Fatal("showSubTaskDetails kept")
		}
	}
}

func TestLegacyAutoMergeSettingsAndSavedTasksPreserveTheirReviewBehavior(t *testing.T) {
	home := fixture.NewHome(t)
	fixture.WriteJSON(t, store.StateFile(home.Root), doc.Doc{"autoMerge": false})
	settings, _ := store.ReadSettings(home.Root)
	if settings["requireReview"] != true {
		t.Fatal("settings")
	}
	for _, autoMerge := range []bool{true, false} {
		dir := home.Task(t, fmt.Sprintf("Review %v", autoMerge), createdAt, nil)
		fixture.UpdateState(t, dir, doc.Doc{"requireReview": nil, "autoMerge": autoMerge, "mergeComplete": true})
		task := readTask(t, dir)
		if task["requireReview"] != !autoMerge || task["branchFinalized"] != true {
			t.Fatalf("autoMerge %v: %v %v", autoMerge, task["requireReview"], task["branchFinalized"])
		}
	}
}

func TestLegacyIntegrationBecomesTheTaskBranch(t *testing.T) {
	_, taskDir := newTask(t, doc.Doc{
		"integration": doc.Doc{"branch": "clarity-task/a", "target": "main", "base": "abc"}, "integrated": false,
	})
	state, err := store.ReadState(taskDir)
	fixture.Must(t, err)
	assertJSON(t, state["taskBranch"], `{"name": "clarity-task/a", "target": "main", "base": "abc", "legacyWorktree": true}`)
	if state["branchFinalized"] != false || state["integration"] != nil || state["integrated"] != nil {
		t.Fatalf("state %v", state)
	}
	if store.TaskWorktreeOf(taskDir, state["taskBranch"]) != filepath.Join(taskDir, "integration") {
		t.Fatal("legacy worktree")
	}
}

func TestSortsSubTasksByPriorityAndReportsBrokenFiles(t *testing.T) {
	_, taskDir := newTask(t, nil)
	fixture.WriteSubTask(t, taskDir, "second", doc.Doc{"state": "todo", "priority": 2})
	fixture.WriteSubTask(t, taskDir, "first", doc.Doc{"state": "done", "priority": 1})
	fixture.WriteSubTask(t, taskDir, "broken", "{")
	fixture.WriteSubTask(t, taskDir, "odd", doc.Doc{"state": "paused"})
	task := readTask(t, taskDir)
	assertJSON(t, field(store.TaskSubTasks(task), "id"), `["first", "second"]`)
	problems := store.TaskProblems(task)
	if len(problems) != 2 || !strings.Contains(strings.Join(problems, ","), `sub-task-odd.json: unknown state "paused"`) {
		t.Fatalf("problems %v", problems)
	}
}

func TestSubTasksWithoutPrioritySortAfterOthersByID(t *testing.T) {
	_, taskDir := newTask(t, nil)
	fixture.WriteSubTask(t, taskDir, "b", doc.Doc{"state": "todo"})
	fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "todo"})
	fixture.WriteSubTask(t, taskDir, "c", doc.Doc{"state": "todo", "priority": 5})
	assertJSON(t, field(subTasks(t, taskDir), "id"), `["c", "a", "b"]`)
}

func TestReadsTheRemovedStateWaitingAsTodo(t *testing.T) {
	_, taskDir := newTask(t, nil)
	fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "waiting", "dependsOn": []any{"b"}})
	fixture.WriteSubTask(t, taskDir, "b", doc.Doc{"state": "todo"})
	task := readTask(t, taskDir)
	if store.TaskSubTasks(task)[0]["state"] != "todo" || len(store.TaskProblems(task)) != 0 {
		t.Fatal("waiting")
	}
}

func TestKeepsOnlyWellFormedQuestionsAndDefaults(t *testing.T) {
	_, taskDir := newTask(t, nil)
	fixture.WriteSubTask(t, taskDir, "a", `{"state": "clarify", "priority": 1, "questions": [
		{"id": "Q1", "text": "Which stack?", "options": ["Kotlin", "", "Go", 7], "default": 1},
		{"text": "Which port?", "default": 0},
		{"text": "Which store?", "options": ["SQLite"], "default": 3},
		{"id": "Q4", "text": " ", "options": ["x"]},
		null,
		"Which language?"
	]}`)
	fixture.WriteSubTask(t, taskDir, "b", doc.Doc{"state": "clarify", "priority": 2, "questions": "Which stack?"})
	fixture.WriteSubTask(t, taskDir, "c", doc.Doc{"state": "todo", "priority": 3})
	task := readTask(t, taskDir)
	assertJSON(t, field(store.TaskSubTasks(task), "questions"), `[
		[
			{"id": "Q1", "text": "Which stack?", "options": ["Kotlin", "Go"], "default": 1},
			{"id": null, "text": "Which port?", "options": [], "default": null},
			{"id": null, "text": "Which store?", "options": ["SQLite"], "default": null}
		],
		[],
		[]
	]`)
	if len(store.TaskProblems(task)) != 0 {
		t.Fatal("problems")
	}
}

func TestQuestionIDsOfASubTaskAreReadFromTheSpecOfTheTask(t *testing.T) {
	_, taskDir := newTask(t, nil)
	fixture.WriteFile(t, store.SpecOf(taskDir), `{"questions": [
		{"id": "Q1", "blocking": true, "text": "Which stack?", "options": [{"text": "Kotlin"}, {"text": "Go", "default": true}], "status": "open"},
		{"id": "Q2", "blocking": true, "text": "Which port?", "options": [], "status": "open"}
	]}`)
	fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "clarify", "questions": []any{"Q1", "Q2", "Q9", "q1"}})
	assertJSON(t, subTasks(t, taskDir)[0]["questions"], `[
		{"id": "Q1", "text": "Which stack?", "options": ["Kotlin", "Go"], "default": 1},
		{"id": "Q2", "text": "Which port?", "options": [], "default": null},
		{"id": "Q9", "text": "Not in the spec", "options": [], "default": null}
	]`)
}

func TestQuestionIDsOfATaskWithAMarkdownOrBrokenSpecAreKept(t *testing.T) {
	_, taskDir := newTask(t, nil)
	fixture.WriteFile(t, filepath.Join(taskDir, "spec.md"), "# Echo")
	fixture.WriteSubTask(t, taskDir, "a", `{"state": "clarify", "questions": ["Q1", {"id": "Q2", "text": "Which port?"}]}`)
	assertJSON(t, subTasks(t, taskDir)[0]["questions"], `[
		{"id": "Q1", "text": "Not in the spec", "options": [], "default": null},
		{"id": "Q2", "text": "Which port?", "options": [], "default": null}
	]`)
	fixture.WriteFile(t, store.SpecOf(taskDir), "{")
	assertJSON(t, subTasks(t, taskDir)[0]["questions"].([]any)[0].(doc.Doc)["text"], `"Not in the spec"`)
}

func TestKeepsOnlyKnownComplexityLevels(t *testing.T) {
	_, taskDir := newTask(t, nil)
	fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "todo", "priority": 1, "complexity": "hard"})
	fixture.WriteSubTask(t, taskDir, "b", doc.Doc{"state": "todo", "priority": 2, "complexity": "extreme"})
	fixture.WriteSubTask(t, taskDir, "c", doc.Doc{"state": "todo", "priority": 3})
	assertJSON(t, field(subTasks(t, taskDir), "complexity"), `["hard", null, null]`)
}

func TestLastDecisionOfTheUserOverridesTheTaskMode(t *testing.T) {
	started := func(auto bool, replies ...doc.Doc) any {
		var list []any
		for _, reply := range replies {
			list = append(list, doc.Doc{"subTaskId": "a", "status": "handled", "kind": reply["kind"], "start": reply["start"]})
			if _, ok := reply["start"]; !ok {
				delete(list[len(list)-1].(doc.Doc), "start")
			}
		}
		if list == nil {
			list = []any{}
		}
		_, taskDir := newTask(t, doc.Doc{"auto": auto, "replies": list})
		fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "todo"})
		return subTasks(t, taskDir)[0]["started"]
	}
	doIt := doc.Doc{"kind": "answer", "start": true}
	later := doc.Doc{"kind": "answer", "start": false}
	cases := []struct {
		got, want any
	}{
		{started(true), true},
		{started(false), false},
		{started(false, doc.Doc{"kind": "answer"}), false},
		{started(false, doIt), true},
		{started(true, later), false},
		{started(true, later, doc.Doc{"kind": "start"}), true},
		{started(false, doc.Doc{"kind": "start"}, later), false},
		{started(false, doc.Doc{"kind": "start"}, doc.Doc{"kind": "changes"}), true},
	}
	for i, c := range cases {
		if c.got != c.want {
			t.Fatalf("case %d: got %v", i, c.got)
		}
	}
}

func TestSentReplyIsPendingUntilTheAgentUpdatesTheSubTask(t *testing.T) {
	_, taskDir := newTask(t, nil)
	fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "clarify"})
	pendingWith := func(status string, at float64) any {
		fixture.UpdateState(t, taskDir, doc.Doc{"replies": []any{doc.Doc{"subTaskId": "a", "kind": "answer", "text": "x", "at": at, "status": status}}})
		return subTasks(t, taskDir)[0]["replyPending"]
	}
	if pendingWith("sent", nowMs()+1000) != true || pendingWith("sent", nowMs()-60000) != false ||
		pendingWith("handled", nowMs()+1000) != false || pendingWith("queued", nowMs()-60000) != true {
		t.Fatal("pending")
	}
}

func TestReplyOfAKindTheStateDoesNotAcceptIsNotPending(t *testing.T) {
	_, taskDir := newTask(t, doc.Doc{"replies": []any{doc.Doc{"subTaskId": "a", "kind": "start", "at": nowMs(), "status": "queued"}}})
	fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "in_progress"})
	if subTasks(t, taskDir)[0]["replyPending"] != false {
		t.Fatal("pending")
	}
}

func TestReplySentInTheSameMillisecondAsTheLastChangeOfTheSubTaskIsPending(t *testing.T) {
	_, taskDir := newTask(t, nil)
	file := fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "todo"})
	at := nowMs()
	fixture.SetModified(t, file, fixture.Millis(at+0.5))
	if subTasks(t, taskDir)[0]["updatedAt"].(float64) <= at {
		t.Fatal("updatedAt has no fraction")
	}
	pendingWhenSentAt := func(time float64) any {
		fixture.UpdateState(t, taskDir, doc.Doc{"replies": []any{doc.Doc{"subTaskId": "a", "kind": "start", "text": "", "at": time, "status": "sent"}}})
		return subTasks(t, taskDir)[0]["replyPending"]
	}
	if pendingWhenSentAt(at) != true || pendingWhenSentAt(at-1) != false {
		t.Fatal("pending")
	}
}

func TestResumeIsPendingOnlyWhileQueuedInARunningTask(t *testing.T) {
	_, taskDir := newTask(t, doc.Doc{"replies": []any{doc.Doc{"subTaskId": "a", "kind": "resume", "at": nowMs(), "status": "queued"}}})
	fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "in_progress"})
	if subTasks(t, taskDir)[0]["replyPending"] != false {
		t.Fatal("pending while idle")
	}
	fixture.UpdateState(t, taskDir, doc.Doc{"status": "running"})
	if subTasks(t, taskDir)[0]["replyPending"] != true {
		t.Fatal("not pending while running")
	}
}

func TestSubTaskInProgressIsStoppedWhileTheTaskDoesNotRunOrIfTheUserStoppedIt(t *testing.T) {
	_, taskDir := newTask(t, nil)
	fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "in_progress"})
	fixture.WriteSubTask(t, taskDir, "b", doc.Doc{"state": "in_progress"})
	fixture.WriteSubTask(t, taskDir, "c", doc.Doc{"state": "todo"})
	stopped := func() []any { return idsWhere(subTasks(t, taskDir), "stopped") }
	assertJSON(t, stopped(), `["a", "b"]`)
	fixture.UpdateState(t, taskDir, doc.Doc{"status": "running"})
	assertJSON(t, stopped(), `[]`)
	fixture.UpdateState(t, taskDir, doc.Doc{"stoppedSubTasks": []any{"a"}})
	assertJSON(t, stopped(), `["a"]`)
}

func TestTaskIsRecheckedUntilASubTaskMovesOnAfterTheRequest(t *testing.T) {
	_, taskDir := newTask(t, nil)
	fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "todo"})
	if readTask(t, taskDir)["rechecking"] != false {
		t.Fatal("rechecking without request")
	}
	fixture.UpdateState(t, taskDir, doc.Doc{"replies": []any{doc.Doc{"kind": "clarify-again", "at": nowMs() - 60000, "status": "queued"}}})
	if readTask(t, taskDir)["rechecking"] != true {
		t.Fatal("not rechecking")
	}
	fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "in_progress"})
	if readTask(t, taskDir)["rechecking"] != false {
		t.Fatal("still rechecking")
	}
}

func TestSubTaskHasItsRecordedCreationTimeOnly(t *testing.T) {
	_, taskDir := newTask(t, doc.Doc{"subTaskCreatedAt": doc.Doc{"a": 1000}})
	fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "todo", "createdAt": 1})
	fixture.WriteSubTask(t, taskDir, "constructor", doc.Doc{"state": "todo", "createdAt": 1})
	assertJSON(t, field(subTasks(t, taskDir), "createdAt"), `[1000, null]`)
}

func TestSubTaskHasAWorktreeDirectoryOnlyWhileItExists(t *testing.T) {
	_, taskDir := newTask(t, nil)
	file := fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "in_progress", "worktree": "/elsewhere", "worktreeDir": "/elsewhere", "file": "/elsewhere"})
	read := func() doc.Doc { return subTasks(t, taskDir)[0] }
	if read()["worktreeDir"] != nil || read()["file"] != file || read()["worktree"] != "/elsewhere" {
		t.Fatalf("sub-task %v", read())
	}
	worktree := filepath.Join(taskDir, "worktrees", "a")
	fixture.Must(t, os.MkdirAll(worktree, 0o755))
	if read()["worktreeDir"] != worktree {
		t.Fatal("worktree")
	}
}

func TestReadsAMarkdownSpecOfATaskFromBeforeSpecJSONTheJSONOneWins(t *testing.T) {
	_, taskDir := newTask(t, nil)
	fixture.WriteFile(t, filepath.Join(taskDir, "spec.md"), "# Old")
	if store.ExistingSpecOf(taskDir) != filepath.Join(taskDir, "spec.md") {
		t.Fatal("legacy spec")
	}
	content, _ := store.ReadSpec(taskDir)
	assertJSON(t, content, `{"format": "md", "text": "# Old"}`)
	fixture.WriteFile(t, store.SpecOf(taskDir), `{"title": "New"}`)
	content, _ = store.ReadSpec(taskDir)
	if store.ExistingSpecOf(taskDir) != store.SpecOf(taskDir) || content.Spec.Title != "New" {
		t.Fatal("json spec")
	}
}

func TestABrokenJSONSpecIsReturnedAsTextWithTheError(t *testing.T) {
	_, taskDir := newTask(t, nil)
	content, _ := store.ReadSpec(taskDir)
	if content != nil {
		t.Fatal("spec without file")
	}
	fixture.WriteFile(t, store.SpecOf(taskDir), `{"title": `)
	content, _ = store.ReadSpec(taskDir)
	if content.Format != "json" || !strings.HasPrefix(content.Error, "Cannot read the spec") || *content.Text != `{"title": ` {
		t.Fatalf("content %v", content)
	}
}

func TestFinishedTasksWithASpecAreFoldedOnceOldestFirst(t *testing.T) {
	home := fixture.NewHome(t)
	at := func(minute int) time.Time { return time.Date(2026, 1, 2, 3, minute, 0, 0, time.UTC) }
	finishedTask := func(minute int, spec bool) string {
		taskDir := home.Task(t, "Task "+string(rune('0'+minute)), at(minute), nil)
		fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "done"})
		if spec {
			fixture.WriteFile(t, store.SpecOf(taskDir), "{}")
		}
		return taskDir
	}
	first := finishedTask(1, true)
	second := finishedTask(2, true)
	finishedTask(3, false)
	unfinished := home.Task(t, "Task 4", at(4), nil)
	fixture.WriteSubTask(t, unfinished, "a", doc.Doc{"state": "done"})
	fixture.WriteSubTask(t, unfinished, "b", doc.Doc{"state": "todo"})
	feature := finishedTask(5, true)
	fixture.UpdateState(t, feature, doc.Doc{"featureBranch": true})
	unmerged := finishedTask(6, true)
	fixture.UpdateState(t, unmerged, doc.Doc{"taskBranch": doc.Doc{"name": "b", "target": "main"}})
	projectDir := store.ProjectDirOf(first)
	toFold := func() any {
		project, err := store.ReadProject(projectDir)
		fixture.Must(t, err)
		return project["tasksToFold"]
	}
	expected, _ := json.Marshal([]store.SpecToFold{
		{ID: filepath.Base(first), Spec: store.SpecOf(first)},
		{ID: filepath.Base(second), Spec: store.SpecOf(second)},
	})
	assertJSON(t, toFold(), string(expected))
	fixture.UpdateState(t, projectDir, doc.Doc{"specTasks": []any{filepath.Base(first)}})
	expected, _ = json.Marshal([]store.SpecToFold{{ID: filepath.Base(second), Spec: store.SpecOf(second)}})
	assertJSON(t, toFold(), string(expected))
}

func TestDoneTaskOnATaskBranchWaitsForReviewOrForACleanTarget(t *testing.T) {
	home, taskDir := newTask(t, doc.Doc{"taskBranch": doc.Doc{"name": "clarity-task/a", "target": "main"}})
	fixture.WriteSubTask(t, taskDir, "a", doc.Doc{"state": "done"})
	flags := func() [3]any {
		task := readTask(t, taskDir)
		return [3]any{task["awaitingReview"], task["waitingForTarget"], task["mergeError"]}
	}
	if flags() != [3]any{true, false, nil} {
		t.Fatalf("review %v", flags())
	}
	fixture.UpdateState(t, taskDir, doc.Doc{"queuedMergeTip": "abc"})
	if flags() != [3]any{false, true, nil} {
		t.Fatalf("queued %v", flags())
	}
	dirty := "Resolve uncommitted changes in " + home.SourceDir + " before finishing the task."
	fixture.UpdateState(t, taskDir, doc.Doc{"queuedMergeTip": nil, "mergeError": dirty})
	if flags() != [3]any{false, true, nil} {
		t.Fatalf("legacy dirty target %v", flags())
	}
	fixture.UpdateState(t, taskDir, doc.Doc{"mergeError": "Conflict"})
	if flags() != [3]any{true, false, "Conflict"} {
		t.Fatalf("conflict %v", flags())
	}
	fixture.UpdateState(t, taskDir, doc.Doc{"mergeError": nil, "requireReview": true, "queuedMergeTip": "abc"})
	if flags() != [3]any{true, false, nil} {
		t.Fatalf("require review %v", flags())
	}
	fixture.UpdateState(t, taskDir, doc.Doc{"branchFinalized": true})
	if flags() != [3]any{false, false, nil} {
		t.Fatalf("finalized %v", flags())
	}
}

func TestOnlyAcceptsASingleSafeFeatureBranchNameFromTheAgent(t *testing.T) {
	_, dir := newTask(t, nil)
	if store.ReadFeatureBranchName(dir) != "" {
		t.Fatal("name without file")
	}
	for _, value := range []string{"-option", "feature/../echo", "feature/a\nfeature/b", "main", "feature/with space"} {
		fixture.WriteFile(t, store.BranchNameFile(dir), value)
		if store.ReadFeatureBranchName(dir) != "" {
			t.Fatalf("accepted %q", value)
		}
	}
	fixture.WriteFile(t, store.BranchNameFile(dir), "feature/add-echo\n")
	if store.ReadFeatureBranchName(dir) != "feature/add-echo" {
		t.Fatal("rejected a valid name")
	}
}

func TestChecksTaskDirectories(t *testing.T) {
	home, taskDir := newTask(t, nil)
	if dir, err := store.CheckedTaskDir(home.ProjectsDir, taskDir+"/"); err != nil || dir != taskDir {
		t.Fatalf("task %s %v", dir, err)
	}
	for _, dir := range []string{store.ProjectDirOf(taskDir), home.SourceDir, filepath.Join(filepath.Dir(taskDir), "missing")} {
		if _, err := store.CheckedTaskDir(home.ProjectsDir, dir); err == nil || !strings.Contains(err.Error(), "Not a task directory") {
			t.Fatalf("%s: %v", dir, err)
		}
	}
}
