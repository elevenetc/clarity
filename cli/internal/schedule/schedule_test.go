package schedule_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/fixture"
	"github.com/elevenetc/clarity/cli/internal/schedule"
	"github.com/elevenetc/clarity/cli/internal/store"
)

func todo(id string, dependsOn ...string) schedule.SubTask {
	return schedule.SubTask{ID: id, State: "todo", DependsOn: dependsOn, Started: true}
}

func with(subTask schedule.SubTask, change func(*schedule.SubTask)) schedule.SubTask {
	change(&subTask)
	return subTask
}

func state(subTask schedule.SubTask, value string) schedule.SubTask {
	return with(subTask, func(c *schedule.SubTask) { c.State = value })
}

func exclusiveWith(subTask schedule.SubTask, others ...string) schedule.SubTask {
	return with(subTask, func(c *schedule.SubTask) { c.ExclusiveWith = others })
}

func TestReady(t *testing.T) {
	cases := []struct {
		name     string
		subTasks []schedule.SubTask
		running  []string
		slots    int
		want     []string
	}{
		{"keeps the order of the subTasks", []schedule.SubTask{todo("b"), todo("a"), todo("c")}, nil, 3, []string{"b", "a", "c"}},
		{"stops at the slots", []schedule.SubTask{todo("a"), todo("b"), todo("c")}, nil, 2, []string{"a", "b"}},
		{"no slots", []schedule.SubTask{todo("a")}, nil, 0, nil},
		{"continues work in progress before todo", []schedule.SubTask{todo("a"), state(todo("b"), "in_progress")}, nil, 1, []string{"b"}},
		{"skips subTasks with a worker", []schedule.SubTask{state(todo("a"), "in_progress"), todo("b")}, []string{"a"}, 2, []string{"b"}},
		{"skips other states", []schedule.SubTask{state(todo("a"), "clarify"), state(todo("b"), "review"), state(todo("c"), "done")}, nil, 3, nil},
		{"skips subTasks not started", []schedule.SubTask{with(todo("a"), func(c *schedule.SubTask) { c.Started = false }), todo("b")}, nil, 2, []string{"b"}},
		{"skips stopped subTasks", []schedule.SubTask{with(state(todo("a"), "in_progress"), func(c *schedule.SubTask) { c.Stopped = true })}, nil, 1, nil},
		{"waits for dependencies", []schedule.SubTask{todo("a"), todo("b", "a")}, nil, 2, []string{"a"}},
		{"starts after dependencies are done", []schedule.SubTask{state(todo("a"), "done"), todo("b", "a")}, nil, 1, []string{"b"}},
		{"a dependency in review is not done", []schedule.SubTask{state(todo("a"), "review"), todo("b", "a")}, nil, 1, nil},
		{"waits for a stopped dependency", []schedule.SubTask{with(state(todo("a"), "in_progress"), func(c *schedule.SubTask) { c.Stopped = true }), todo("b", "a")}, nil, 1, nil},
		{"missing dependency blocks", []schedule.SubTask{todo("a", "gone"), todo("b")}, nil, 2, []string{"b"}},
		{"self dependency blocks", []schedule.SubTask{todo("a", "a")}, nil, 1, nil},
		{"cycle blocks its subTasks and their dependents", []schedule.SubTask{todo("a", "b"), todo("b", "a"), todo("c", "a"), todo("d")}, nil, 4, []string{"d"}},
		{"exclusive with a running subTask", []schedule.SubTask{state(todo("a"), "in_progress"), exclusiveWith(todo("b"), "a"), todo("c")}, []string{"a"}, 2, []string{"c"}},
		{"exclusive in the other direction", []schedule.SubTask{exclusiveWith(state(todo("a"), "in_progress"), "b"), todo("b")}, []string{"a"}, 1, nil},
		{"exclusive with a subTask started in the same round", []schedule.SubTask{todo("a"), exclusiveWith(todo("b"), "a"), todo("c")}, nil, 3, []string{"a", "c"}},
		{"exclusive with a stopped subTask", []schedule.SubTask{with(state(todo("a"), "in_progress"), func(c *schedule.SubTask) { c.Stopped = true }), exclusiveWith(todo("b"), "a")}, nil, 1, []string{"b"}},
		{"unknown exclusive subTask is ignored", []schedule.SubTask{exclusiveWith(todo("a"), "gone")}, nil, 1, []string{"a"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := schedule.Ready(c.subTasks, c.running, c.slots); !reflect.DeepEqual(got, c.want) {
				t.Errorf("Ready = %v, want %v", got, c.want)
			}
		})
	}
}

func TestProblems(t *testing.T) {
	subTasks := []schedule.SubTask{
		todo("a", "gone"),
		todo("b", "c"),
		todo("c", "b"),
		todo("d", "b"),
		exclusiveWith(todo("e"), "missing"),
	}
	want := []schedule.Problem{
		{SubTask: "a", Kind: schedule.MissingDependency, Other: "gone"},
		{SubTask: "b", Kind: schedule.DependencyCycle},
		{SubTask: "c", Kind: schedule.DependencyCycle},
		{SubTask: "e", Kind: schedule.UnknownExclusive, Other: "missing"},
	}
	if got := schedule.Problems(subTasks); !reflect.DeepEqual(got, want) {
		t.Errorf("Problems = %v, want %v", got, want)
	}
	if text := want[0].String(); text != "a depends on gone, which does not exist" {
		t.Errorf("String = %q", text)
	}
}

func TestSubTasksOf(t *testing.T) {
	home := fixture.NewHome(t)
	taskDir := home.Task(t, "Echo service", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), doc.Doc{
		"auto":            false,
		"status":          "running",
		"stoppedSubTasks": []any{"held", "resumed"},
		"replies": []any{
			doc.Doc{"subTaskId": "api", "kind": "start", "status": "handled", "at": 1.0},
			doc.Doc{"subTaskId": "resumed", "kind": "resume", "status": "queued", "at": 2.0},
		},
	})
	fixture.WriteSubTask(t, taskDir, "api", doc.Doc{"state": "todo", "priority": 2, "dependsOn": []any{"skeleton"}, "exclusiveWith": []any{"docs"}})
	fixture.WriteSubTask(t, taskDir, "skeleton", doc.Doc{"state": "done", "priority": 1})
	fixture.WriteSubTask(t, taskDir, "docs", doc.Doc{"state": "todo", "priority": 3})
	fixture.WriteSubTask(t, taskDir, "held", doc.Doc{"state": "in_progress", "priority": 4})
	fixture.WriteSubTask(t, taskDir, "resumed", doc.Doc{"state": "in_progress", "priority": 5})
	task, err := store.ReadTask(taskDir)
	fixture.Must(t, err)

	want := []schedule.SubTask{
		{ID: "skeleton", State: "done"},
		{ID: "api", State: "todo", DependsOn: []string{"skeleton"}, ExclusiveWith: []string{"docs"}, Started: true},
		{ID: "docs", State: "todo"},
		{ID: "held", State: "in_progress", Stopped: true},
		{ID: "resumed", State: "in_progress"},
	}
	if got := schedule.SubTasksOf(task); !reflect.DeepEqual(got, want) {
		t.Errorf("SubTasksOf =\n%+v\nwant\n%+v", got, want)
	}
}
