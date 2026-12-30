package result

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/fixture"
)

var unknownHash = strings.Repeat("1", 40)

type setup struct {
	home    fixture.Home
	taskDir string
}

func newSetup(t *testing.T) setup {
	home := fixture.NewHome(t)
	return setup{home, home.Task(t, "Echo service", time.UnixMilli(0), nil)}
}

func (s setup) otherTask(t *testing.T) string {
	return s.home.Task(t, "Add docs", time.UnixMilli(1000), nil)
}

func read(t *testing.T, taskDir string) []Entry {
	t.Helper()
	entries, err := Read(taskDir)
	fixture.Must(t, err)
	return entries
}

func (s setup) commitsOf(t *testing.T, commits any) []Commit {
	t.Helper()
	fixture.WriteSubTask(t, s.taskDir, "echo", doc.Doc{"state": "done", "commits": commits})
	return read(t, s.taskDir)[0].Commits
}

func notFound(hash string) Commit { return Commit{Hash: hash} }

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

func TestOnlyDoneSubTasksHaveResultsInTheOrderOfTheBoard(t *testing.T) {
	s := newSetup(t)
	fixture.WriteSubTask(t, s.taskDir, "echo", doc.Doc{"title": "Add echo", "state": "done", "priority": 2})
	fixture.WriteSubTask(t, s.taskDir, "init", doc.Doc{"state": "done", "priority": 1, "commits": "none"})
	fixture.WriteSubTask(t, s.taskDir, "docs", doc.Doc{"title": "Add docs", "state": "in_progress", "priority": 3})
	assertJSON(t, read(t, s.taskDir), `[
		{"id": "init", "title": null, "commits": [], "spentMs": null, "startedAt": null, "endedAt": null},
		{"id": "echo", "title": "Add echo", "commits": [], "spentMs": null, "startedAt": null, "endedAt": null}
	]`)
}

func TestCommitsHaveTheirSubjectAndChangedLinesInTheRecordedOrder(t *testing.T) {
	s := newSetup(t)
	fixture.InitRepository(t, s.home.SourceDir)
	first := fixture.Commit(t, s.home.SourceDir, `Add echo: "a | b"`, map[string]string{"echo.txt": "one\ntwo\n", "my notes.txt": "three\n"})
	second := fixture.Commit(t, s.home.SourceDir, "Change echo", map[string]string{"echo.txt": "one\n2\n3\n"})
	got := s.commitsOf(t, []any{first, second})
	want := []Commit{
		{Hash: first, Subject: `Add echo: "a | b"`, Added: 3.0, Removed: 0.0},
		{Hash: second, Subject: "Change echo", Added: 2.0, Removed: 1.0},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestEachSubTaskGetsItsOwnCommits(t *testing.T) {
	s := newSetup(t)
	fixture.InitRepository(t, s.home.SourceDir)
	fixture.WriteSubTask(t, s.taskDir, "a", doc.Doc{"state": "done", "commits": []any{fixture.Commit(t, s.home.SourceDir, "Add a", map[string]string{"a": "a\n"})}})
	fixture.WriteSubTask(t, s.taskDir, "b", doc.Doc{"state": "done", "commits": []any{fixture.Commit(t, s.home.SourceDir, "Add b", map[string]string{"b": "b\n"})}})
	var subjects [][]any
	for _, entry := range read(t, s.taskDir) {
		var values []any
		for _, commit := range entry.Commits {
			values = append(values, commit.Subject)
		}
		subjects = append(subjects, values)
	}
	if !reflect.DeepEqual(subjects, [][]any{{"Add a"}, {"Add b"}}) {
		t.Fatalf("subjects %v", subjects)
	}
}

func TestBinaryFilesAndEmptyCommitsCountNoLines(t *testing.T) {
	s := newSetup(t)
	fixture.InitRepository(t, s.home.SourceDir)
	binary := fixture.Commit(t, s.home.SourceDir, "Add image", map[string]string{"image.png": "\x00\x01\x02\x00", "image.txt": "image\n"})
	fixture.Git(t, s.home.SourceDir, "commit", "--quiet", "--allow-empty", "-m", "Trigger build")
	empty := fixture.Git(t, s.home.SourceDir, "rev-parse", "HEAD")
	var counts [][2]any
	for _, commit := range s.commitsOf(t, []any{binary, empty}) {
		counts = append(counts, [2]any{commit.Added, commit.Removed})
	}
	if !reflect.DeepEqual(counts, [][2]any{{1.0, 0.0}, {0.0, 0.0}}) {
		t.Fatalf("counts %v", counts)
	}
}

func TestUnknownCommitDoesNotHideTheKnownOnes(t *testing.T) {
	s := newSetup(t)
	fixture.InitRepository(t, s.home.SourceDir)
	known := fixture.Commit(t, s.home.SourceDir, "Add echo", map[string]string{"echo.txt": "one\n"})
	got := s.commitsOf(t, []any{unknownHash, known})
	if !reflect.DeepEqual(got, []Commit{notFound(unknownHash), {Hash: known, Subject: "Add echo", Added: 1.0, Removed: 0.0}}) {
		t.Fatalf("got %+v", got)
	}
	if got := s.commitsOf(t, []any{unknownHash}); !reflect.DeepEqual(got, []Commit{notFound(unknownHash)}) {
		t.Fatalf("got %+v", got)
	}
}

func TestAnythingButAHashIsIgnored(t *testing.T) {
	s := newSetup(t)
	fixture.InitRepository(t, s.home.SourceDir)
	fixture.Commit(t, s.home.SourceDir, "Add echo", map[string]string{"echo.txt": "one\n"})
	output := filepath.Join(s.home.SourceDir, "output")
	got := s.commitsOf(t, []any{"--output=" + output, "HEAD", "", unknownHash + "\n--all", nil, 7})
	if len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
	if _, err := os.Stat(output); err == nil {
		t.Fatal("git wrote the output file")
	}
}

func TestGitSettingsOfTheUserDoNotChangeTheResult(t *testing.T) {
	s := newSetup(t)
	fixture.InitRepository(t, s.home.SourceDir)
	hash := fixture.Commit(t, s.home.SourceDir, "Add echo", map[string]string{"echo.txt": "one\n"})
	for name, value := range map[string]string{"log.showSignature": "true", "log.showRoot": "false", "diff.external": "false", "color.ui": "always"} {
		fixture.Git(t, s.home.SourceDir, "config", name, value)
	}
	if got := s.commitsOf(t, []any{hash}); !reflect.DeepEqual(got, []Commit{{Hash: hash, Subject: "Add echo", Added: 1.0, Removed: 0.0}}) {
		t.Fatalf("got %+v", got)
	}
}

func TestSourceDirectoryWithoutGitOrWithoutExistenceKeepsTheHashes(t *testing.T) {
	s := newSetup(t)
	if got := s.commitsOf(t, []any{unknownHash}); !reflect.DeepEqual(got, []Commit{notFound(unknownHash)}) {
		t.Fatalf("got %+v", got)
	}
	fixture.Must(t, os.RemoveAll(s.home.SourceDir))
	if got := s.commitsOf(t, []any{unknownHash}); !reflect.DeepEqual(got, []Commit{notFound(unknownHash)}) {
		t.Fatalf("got %+v", got)
	}
}

func started(at float64, stopped ...string) doc.Doc {
	event := doc.Doc{"at": at, "kind": "run-started"}
	if stopped != nil {
		ids := []any{}
		for _, id := range stopped {
			if id != "" {
				ids = append(ids, id)
			}
		}
		event["stoppedSubTasks"] = ids
	}
	return event
}

func finished(at float64) doc.Doc { return doc.Doc{"at": at, "kind": "run-finished"} }
func failed(at float64) doc.Doc   { return doc.Doc{"at": at, "kind": "run-failed"} }
func stopped(at float64, reason string) doc.Doc {
	return doc.Doc{"at": at, "kind": "run-stopped", "reason": reason}
}
func moved(at float64, to string, id ...string) doc.Doc {
	subTaskID := "echo"
	if len(id) > 0 {
		subTaskID = id[0]
	}
	return doc.Doc{"at": at, "kind": "sub-task", "subTaskId": subTaskID, "to": to}
}
func subTaskStopped(at float64, id ...string) doc.Doc {
	subTaskID := "echo"
	if len(id) > 0 {
		subTaskID = id[0]
	}
	return doc.Doc{"at": at, "kind": "sub-task-stopped", "subTaskId": subTaskID}
}

func list(events ...doc.Doc) []doc.Doc { return events }

func TestSpentTime(t *testing.T) {
	cases := []struct {
		name     string
		events   []doc.Doc
		expected any
	}{
		{"never in progress", list(started(0), moved(10, "todo"), moved(20, "done"), finished(30)), nil},
		{"one round, with events of others in between", list(started(0), moved(10, "in_progress"), moved(15, "in_progress", "docs"), moved(20, "done", "docs"), moved(40, "done"), finished(99)), 30.0},
		{"several rounds", list(started(0), moved(10, "in_progress"), moved(20, "review"), finished(30), started(100), moved(110, "in_progress"), moved(115, "done")), 15.0},
		{"idle time between runs", list(started(0), moved(10, "in_progress"), finished(20), started(100), failed(105), started(200), moved(201, "done")), 16.0},
		{"stopped by the user or by closing the app", list(started(0), moved(10, "in_progress"), stopped(20, "user"), started(100), stopped(107, "app-quit"), started(200), moved(201, "done")), 18.0},
		{"stopped sub-task while others continue", list(started(0), moved(10, "in_progress"), subTaskStopped(20), started(25, "echo"), finished(80), started(100, ""), moved(103, "done")), 13.0},
		{"another sub-task stopped", list(started(0), moved(10, "in_progress"), subTaskStopped(20, "docs"), started(25, "docs"), moved(40, "done")), 30.0},
		{"crash", list(started(0), moved(10, "in_progress"), moved(15, "todo", "docs"), stopped(1000, "crash"), started(1000), moved(1003, "done")), 8.0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := SpentMs(c.events, "echo", nil); got != c.expected {
				t.Fatalf("got %v, want %v", got, c.expected)
			}
		})
	}
}

func TestTaskSpentTime(t *testing.T) {
	cases := []struct {
		name     string
		events   []doc.Doc
		expected any
	}{
		{"never started", list(moved(10, "todo")), nil},
		{"one run with the planner before the sub-tasks", list(started(100), moved(150, "in_progress"), moved(180, "done"), finished(200)), 100.0},
		{"idle time between runs", list(started(0), finished(20), started(100), failed(105), started(200), stopped(207, "user")), 32.0},
		{"crash", list(started(0), stopped(1000, "crash"), started(1000), finished(1003)), 3.0},
		{"open run counts up to the last event", list(started(0), finished(10), started(50), moved(80, "in_progress")), 40.0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := TaskSpentMs(c.events); got != c.expected {
				t.Fatalf("got %v, want %v", got, c.expected)
			}
		})
	}
}

func TestDurationUpToNow(t *testing.T) {
	now := 1000.0
	cases := []struct {
		name     string
		events   []doc.Doc
		expected any
	}{
		{"never in progress", list(started(0), moved(10, "todo")), nil},
		{"running", list(started(0), moved(10, "in_progress"), moved(15, "in_progress", "docs")), 990.0},
		{"in review", list(started(0), moved(10, "in_progress"), moved(40, "review")), 30.0},
		{"resumed after review", list(started(0), moved(10, "in_progress"), moved(40, "review"), finished(50), started(100), moved(200, "in_progress")), 830.0},
		{"sub-task stopped", list(started(0), moved(10, "in_progress"), subTaskStopped(20), started(25, "echo")), 10.0},
		{"resumed after a stop", list(started(0), moved(10, "in_progress"), subTaskStopped(20), started(25, "echo"), finished(80), started(900, "")), 110.0},
		{"agent not running", list(started(0), moved(10, "in_progress"), finished(30)), 20.0},
		{"done", list(started(0), moved(10, "in_progress"), moved(40, "done")), 30.0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := SpentMs(c.events, "echo", &now); got != c.expected {
				t.Fatalf("got %v, want %v", got, c.expected)
			}
		})
	}
}

func TestDurationOfASubTaskTicksUntilItIsDoneThenEqualsItsSpentTime(t *testing.T) {
	s := newSetup(t)
	duration := func(now int64) any {
		value, err := ReadSubTaskDuration(s.taskDir, "echo", time.UnixMilli(now))
		fixture.Must(t, err)
		return value
	}
	if duration(1000) != nil {
		t.Fatal("duration before start")
	}
	fixture.AppendEvents(t, s.taskDir, started(1000, ""), moved(2000, "in_progress"))
	if duration(3000) != 1000.0 || duration(4000) != 2000.0 {
		t.Fatal("ticking")
	}
	fixture.AppendEvents(t, s.taskDir, moved(6500, "done"))
	fixture.WriteSubTask(t, s.taskDir, "echo", doc.Doc{"state": "done"})
	if duration(9000) != 4500.0 || read(t, s.taskDir)[0].SpentMs != 4500.0 {
		t.Fatal("done")
	}
}

func TestStartAndEnd(t *testing.T) {
	cases := []struct {
		name     string
		events   []doc.Doc
		expected [2]any
	}{
		{"never in progress", list(moved(10, "todo"), moved(20, "done")), [2]any{nil, nil}},
		{"end not recorded", list(moved(10, "in_progress")), [2]any{10.0, nil}},
		{"one round, with events of others around", list(moved(5, "in_progress", "docs"), moved(10, "in_progress"), moved(40, "done"), moved(50, "done", "docs")), [2]any{10.0, 40.0}},
		{"done twice, with idle time in between", list(moved(10, "in_progress"), moved(20, "done"), finished(30), started(100), moved(110, "in_progress"), moved(115, "done")), [2]any{10.0, 115.0}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newSetup(t)
			fixture.WriteSubTask(t, s.taskDir, "echo", doc.Doc{"state": "done"})
			fixture.AppendEvents(t, s.taskDir, c.events...)
			entry := read(t, s.taskDir)[0]
			if got := [2]any{entry.StartedAt, entry.EndedAt}; got != c.expected {
				t.Fatalf("got %v", got)
			}
		})
	}
}

func writeCost(t *testing.T, dir string, cost float64) {
	data, _ := json.Marshal(doc.Doc{"type": "result", "session_id": "session-1", "total_cost_usd": cost})
	fixture.WriteFile(t, filepath.Join(dir, "agent.log"), string(data)+"\n")
}

func TestResultsOfSeveralTasksHaveTheEntriesAndTheCostOfEachInTheGivenOrder(t *testing.T) {
	s := newSetup(t)
	fixture.InitRepository(t, s.home.SourceDir)
	otherDir := s.otherTask(t)
	shared := fixture.Commit(t, s.home.SourceDir, "Add echo", map[string]string{"echo.txt": "one\n"})
	fixture.WriteSubTask(t, s.taskDir, "echo", doc.Doc{"title": "Add echo", "state": "done", "commits": []any{shared}})
	docs := fixture.Commit(t, s.home.SourceDir, "Add docs", map[string]string{"docs": "docs\n"})
	fixture.WriteSubTask(t, otherDir, "docs", doc.Doc{"title": "Add docs", "state": "done", "commits": []any{shared, docs}})
	fixture.AppendEvents(t, s.taskDir, started(1000, ""), moved(2000, "in_progress"), moved(6500, "done"))
	writeCost(t, s.taskDir, 1.5)
	writeCost(t, otherDir, 0.25)
	costOf := func(value float64) *float64 { return &value }
	want := []TaskResults{
		{Dir: otherDir, Entries: read(t, otherDir), Cost: costOf(0.25)},
		{Dir: s.taskDir, Entries: read(t, s.taskDir), Cost: costOf(1.5), SpentMs: 5500.0},
	}
	if got := ReadTasks([]string{otherDir, s.taskDir}); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	if got := ReadTasks(nil); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestWhatCannotBeReadDoesNotHideTheResultsOfOtherTasks(t *testing.T) {
	s := newSetup(t)
	fixture.InitRepository(t, s.home.SourceDir)
	otherDir := s.otherTask(t)
	missingDir := filepath.Join(filepath.Dir(s.taskDir), "missing")
	hash := fixture.Commit(t, s.home.SourceDir, "Add echo", map[string]string{"echo.txt": "one\n"})
	fixture.WriteSubTask(t, s.taskDir, "echo", doc.Doc{"state": "done", "commits": []any{hash}})
	fixture.WriteSubTask(t, otherDir, "docs", doc.Doc{"state": "done", "commits": []any{hash}})
	fixture.Must(t, os.Mkdir(filepath.Join(s.taskDir, "agent.log"), 0o755))
	writeCost(t, otherDir, 0.25)
	var known [][3]any
	for _, results := range ReadTasks([]string{missingDir, s.taskDir, otherDir}) {
		added := []any{}
		for _, entry := range results.Entries {
			for _, commit := range entry.Commits {
				added = append(added, commit.Added)
			}
		}
		var cost any
		if results.Cost != nil {
			cost = *results.Cost
		}
		data, _ := json.Marshal(added)
		known = append(known, [3]any{results.Dir, string(data), cost})
	}
	want := [][3]any{{missingDir, "[]", nil}, {s.taskDir, "[1]", nil}, {otherDir, "[1]", 0.25}}
	if !reflect.DeepEqual(known, want) {
		t.Fatalf("got %v", known)
	}
}
