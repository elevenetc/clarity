package taskbranch_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/events"
	"github.com/elevenetc/clarity/cli/internal/fixture"
	"github.com/elevenetc/clarity/cli/internal/store"
	"github.com/elevenetc/clarity/cli/internal/taskbranch"
)

func (s *setup) gitEvents() []doc.Doc {
	recorded, err := events.ReadRecorded(s.dir)
	fixture.Must(s.t, err)
	return slices.DeleteFunc(recorded, func(event doc.Doc) bool { return event["kind"] != "git" })
}

func (s *setup) gitActions() []string {
	actions := []string{}
	for _, event := range s.gitEvents() {
		actions = append(actions, doc.Str(event, "action"))
	}
	return actions
}

func equalActions(t *testing.T, s *setup, expected ...string) {
	t.Helper()
	if actions := s.gitActions(); !slices.Equal(actions, expected) {
		t.Fatalf("got %v, want %v", actions, expected)
	}
}

func TestLogsTheTaskBranchAndItsMerge(t *testing.T) {
	s := newSetup(t)
	s.implement("one")
	s.finish()

	equalActions(t, s, "task-branch", "merged")
	created, merged := s.gitEvents()[0], s.gitEvents()[1]
	name := doc.Str(s.branch(), "name")
	equal(t, created["branch"], name)
	equal(t, created["from"], "feature/PROJ-123")
	equal(t, created["commit"], doc.Str(s.branch(), "base"))
	equal(t, merged["branch"], name)
	equal(t, merged["into"], "feature/PROJ-123")
	equal(t, merged["commit"], s.task()["mergedCommit"])
}

func TestLogsTheBranchesOfSubTasks(t *testing.T) {
	s := newSetup(t)
	api := s.prepareSubTask("api")
	s.commit(api, "api", "one")
	_, err := taskbranch.MergeSubTask(s.dir, "api", nil, ignore)
	fixture.Must(t, err)
	docs := s.prepareSubTask("docs")
	s.commit(docs, "api", "conflicting")
	s.commit(s.tree, "api", "meanwhile")
	_, err = taskbranch.MergeSubTask(s.dir, "docs", nil, ignore)
	equal(t, err, taskbranch.ErrConflict)
	fixture.WriteFile(t, filepath.Join(docs, "scratch"), "unsaved")
	_, err = taskbranch.MergeSubTask(s.dir, "docs", nil, ignore)
	equal(t, err, taskbranch.ErrConflict)
	fixture.Must(t, taskbranch.DropSubTask(s.dir, "docs"))

	equalActions(t, s, "task-branch", "sub-task-branch", "sub-task-merged", "sub-task-branch", "sub-task-conflict", "sub-task-conflict", "sub-task-dropped")
	logged := s.gitEvents()
	branch := "clarity/" + doc.Str(s.task(), "id") + "/api"
	taskBranch := doc.Str(s.branch(), "name")
	equal(t, logged[1]["subTaskId"], "api")
	equal(t, logged[1]["branch"], branch)
	equal(t, logged[1]["from"], taskBranch)
	equal(t, logged[1]["reused"], false)
	equal(t, logged[2]["into"], taskBranch)
	equal(t, logged[2]["commits"], float64(1))
	equal(t, logged[4]["uncommitted"], false)
	equal(t, logged[5]["uncommitted"], true)
	equal(t, logged[6]["subTaskId"], "docs")
}

func TestLogsARecreatedWorktreeOfAnExistingBranch(t *testing.T) {
	s := newSetup(t)
	worktree := s.prepareSubTask("api")
	s.git(s.tree, "worktree", "remove", "--force", worktree)
	s.prepareSubTask("api")
	s.prepareSubTask("api")

	equalActions(t, s, "task-branch", "sub-task-branch", "sub-task-branch")
	equal(t, s.gitEvents()[2]["reused"], true)
}

func TestLogsEachMergeErrorOnce(t *testing.T) {
	s := newSetup(t)
	s.implement("one")
	s.commit(s.source, "one", "conflicting")
	s.finish()
	s.finish()

	equalActions(t, s, "task-branch", "merge-failed")
	matches(t, s.gitEvents()[1]["error"], "Cannot merge cleanly")
}

func TestLogsAQueuedMergeOnce(t *testing.T) {
	s := newSetup(t)
	s.implement("one")
	fixture.WriteFile(t, filepath.Join(s.source, "other"), "local")
	s.finish()
	s.finish()

	equalActions(t, s, "task-branch", "merge-queued")
	equal(t, s.gitEvents()[1]["into"], "feature/PROJ-123")
}

func TestTriggeredMergeLogsTheUserAndATargetThatIsStillDirty(t *testing.T) {
	s := newSetup(t)
	s.implement("one")
	fixture.WriteFile(t, filepath.Join(s.source, "other"), "local")
	s.finish()
	queue := s.mergeQueue()

	merged, err := queue.Trigger(s.dir)
	fixture.Must(t, err)
	equal(t, merged, false)
	equal(t, s.task()["waitingForTarget"], true)
	equalActions(t, s, "task-branch", "merge-queued", "merge-queued")
	recorded := must(events.ReadRecorded(s.dir))
	kinds := []string{}
	for _, event := range recorded[len(recorded)-2:] {
		kinds = append(kinds, doc.Str(event, "kind"))
	}
	equal(t, strings.Join(kinds, ","), "merge-triggered,git")

	s.commit(s.source, "other", "independent")
	merged, err = queue.Trigger(s.dir)
	fixture.Must(t, err)
	equal(t, merged, true)
	equal(t, s.task()["branchFinalized"], true)
	equalActions(t, s, "task-branch", "merge-queued", "merge-queued", "merged")

	_, err = queue.Trigger(s.dir)
	matches(t, err.Error(), "does not wait")
}

func TestLogsARenamedFeatureBranchThatIsKept(t *testing.T) {
	s := newSetup(t)
	s.startTask(store.TaskInput{Description: "Add echo", FeatureBranch: true})
	generated := doc.Str(s.branch(), "name")
	fixture.WriteFile(t, store.BranchNameFile(s.dir), "feature/echo")
	s.implement("one")
	s.finish()

	equalActions(t, s, "task-branch", "branch-renamed", "feature-branch")
	logged := s.gitEvents()
	equal(t, logged[1]["from"], generated)
	equal(t, logged[1]["to"], "feature/echo")
	equal(t, logged[2]["branch"], "feature/echo")
	equal(t, logged[2]["commit"], s.task()["featureCommit"])
}

func TestLogsATaskWithoutChanges(t *testing.T) {
	s := newSetup(t)
	fixture.WriteSubTask(t, s.dir, "one", doc.Doc{"state": "done", "commits": []any{}})
	s.finish()

	equalActions(t, s, "task-branch", "no-changes")
}
