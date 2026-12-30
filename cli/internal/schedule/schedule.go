// Package schedule decides which sub-tasks of a task get a worker next. It reads no files and changes nothing: the
// caller passes the sub-tasks, the sub-tasks that have a worker and the number of workers it may still start.
package schedule

import (
	"fmt"
	"slices"

	"github.com/elevenetc/clarity/cli/internal/doc"
)

type SubTask struct {
	ID    string
	State string
	// DependsOn holds sub-tasks that must be done, merged into the task branch, before this one starts.
	DependsOn []string
	// ExclusiveWith holds sub-tasks that must not have a worker at the same time as this one, in either direction.
	ExclusiveWith []string
	// Started is the decision of the mode: auto starts all sub-tasks the user did not postpone, manual only those started.
	Started bool
	// Stopped is a sub-task in progress that the user stopped and did not resume.
	Stopped bool
}

type ProblemKind string

const (
	MissingDependency ProblemKind = "missing-dependency"
	DependencyCycle   ProblemKind = "dependency-cycle"
	UnknownExclusive  ProblemKind = "unknown-exclusive"
)

type Problem struct {
	SubTask string
	Kind    ProblemKind
	Other   string
}

func (p Problem) String() string {
	switch p.Kind {
	case MissingDependency:
		return fmt.Sprintf("%s depends on %s, which does not exist", p.SubTask, p.Other)
	case DependencyCycle:
		return p.SubTask + " depends on itself through its dependencies"
	default:
		return fmt.Sprintf("%s is exclusive with %s, which does not exist", p.SubTask, p.Other)
	}
}

// Problems lists broken references between the sub-tasks. A missing dependency or a cycle blocks the sub-task, an
// unknown exclusive sub-task is ignored.
func Problems(subTasks []SubTask) []Problem {
	byID := index(subTasks)
	var problems []Problem
	for _, subTask := range subTasks {
		for _, dependency := range subTask.DependsOn {
			if _, ok := byID[dependency]; !ok {
				problems = append(problems, Problem{SubTask: subTask.ID, Kind: MissingDependency, Other: dependency})
			}
		}
		if reaches(byID, subTask.DependsOn, subTask.ID) {
			problems = append(problems, Problem{SubTask: subTask.ID, Kind: DependencyCycle})
		}
		for _, other := range subTask.ExclusiveWith {
			if _, ok := byID[other]; !ok {
				problems = append(problems, Problem{SubTask: subTask.ID, Kind: UnknownExclusive, Other: other})
			}
		}
	}
	return problems
}

// Ready lists the sub-tasks to start a worker for, at most slots of them: first sub-tasks in progress without a
// worker, which continue their work, then sub-tasks in todo. Within each group the order of the sub-tasks wins, pass
// them by priority as store.ReadTask sorts them. running holds the sub-tasks that have a worker.
func Ready(subTasks []SubTask, running []string, slots int) []string {
	byID := index(subTasks)
	blocked := map[string]bool{}
	for _, problem := range Problems(subTasks) {
		if problem.Kind != UnknownExclusive {
			blocked[problem.SubTask] = true
		}
	}
	active := slices.Clone(running)
	var ready []string
	for _, state := range []string{"in_progress", "todo"} {
		for _, subTask := range subTasks {
			if len(ready) >= slots {
				return ready
			}
			if subTask.State != state || blocked[subTask.ID] || !canStart(subTask, byID, active) {
				continue
			}
			ready = append(ready, subTask.ID)
			active = append(active, subTask.ID)
		}
	}
	return ready
}

func canStart(subTask SubTask, byID map[string]SubTask, active []string) bool {
	if slices.Contains(active, subTask.ID) || !subTask.Started || subTask.Stopped {
		return false
	}
	for _, dependency := range subTask.DependsOn {
		if byID[dependency].State != "done" {
			return false
		}
	}
	return !slices.ContainsFunc(active, func(other string) bool { return exclusive(subTask, byID[other]) })
}

func exclusive(subTask, other SubTask) bool {
	return slices.Contains(subTask.ExclusiveWith, other.ID) || slices.Contains(other.ExclusiveWith, subTask.ID)
}

func index(subTasks []SubTask) map[string]SubTask {
	byID := make(map[string]SubTask, len(subTasks))
	for _, subTask := range subTasks {
		byID[subTask.ID] = subTask
	}
	return byID
}

func reaches(byID map[string]SubTask, from []string, target string) bool {
	seen := map[string]bool{}
	queue := slices.Clone(from)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if id == target {
			return true
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		queue = append(queue, byID[id].DependsOn...)
	}
	return false
}

// SubTasksOf takes the sub-tasks of a task read by store.ReadTask, in its order.
func SubTasksOf(task doc.Doc) []SubTask {
	stopped := doc.List(task, "stoppedSubTasks")
	read, _ := task["subTasks"].([]doc.Doc)
	subTasks := make([]SubTask, len(read))
	for i, subTask := range read {
		id := doc.Str(subTask, "id")
		state := doc.Str(subTask, "state")
		subTasks[i] = SubTask{
			ID:            id,
			State:         state,
			DependsOn:     doc.Strings(doc.List(subTask, "dependsOn")),
			ExclusiveWith: doc.Strings(doc.List(subTask, "exclusiveWith")),
			Started:       doc.Truthy(subTask["started"]),
			Stopped:       state == "in_progress" && doc.Contains(stopped, id) && subTask["replyPending"] != true,
		}
	}
	return subTasks
}
