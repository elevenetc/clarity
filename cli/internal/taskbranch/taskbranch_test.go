package taskbranch_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/fixture"
	"github.com/elevenetc/clarity/cli/internal/mergequeue"
	"github.com/elevenetc/clarity/cli/internal/store"
	"github.com/elevenetc/clarity/cli/internal/taskbranch"
)

type setup struct {
	t        *testing.T
	source   string
	projects string
	dir      string
	tree     string
}

func (s *setup) git(dir string, args ...string) string { return fixture.Git(s.t, dir, args...) }

func (s *setup) commit(dir, name, text string) string {
	fixture.WriteFile(s.t, filepath.Join(dir, name), text)
	s.git(dir, "add", name)
	s.git(dir, "commit", "-qm", "Update "+name)
	return s.git(dir, "rev-parse", "HEAD")
}

// stage adds a file to the index of the source directory: a change that blocks a merge, unlike an untracked file.
func (s *setup) stage(name, text string) {
	fixture.WriteFile(s.t, filepath.Join(s.source, name), text)
	s.git(s.source, "add", name)
}

func (s *setup) task() doc.Doc {
	task, err := store.ReadTask(s.dir)
	fixture.Must(s.t, err)
	return task
}

func (s *setup) branch() doc.Doc { return s.task()["taskBranch"].(doc.Doc) }

func (s *setup) review() taskbranch.Diff {
	diff, err := taskbranch.TaskDiff(s.projects, s.dir)
	fixture.Must(s.t, err)
	return diff
}

func (s *setup) approve(diff taskbranch.Diff) error {
	return taskbranch.Approve(s.projects, s.dir, &diff.Approval)
}

func (s *setup) finish() { fixture.Must(s.t, taskbranch.Finish(s.dir)) }

func (s *setup) update(change doc.Doc) { fixture.UpdateState(s.t, s.dir, change) }

func (s *setup) startTask(input store.TaskInput) {
	input.SourceDir = s.source
	dir, err := store.CreateTask(s.projects, input, time.Now())
	fixture.Must(s.t, err)
	s.dir = dir
	fixture.WriteFile(s.t, store.SpecOf(dir), "{}")
	fixture.Must(s.t, taskbranch.Prepare(dir))
	s.tree, _ = s.task()["taskWorktreeDir"].(string)
}

func (s *setup) implement(name string) {
	commits := []any{s.commit(s.tree, name, "updated")}
	fixture.WriteSubTask(s.t, s.dir, name, doc.Doc{"state": "done", "commits": commits})
}

func newSetup(t *testing.T) *setup {
	home := fixture.NewHome(t)
	s := &setup{t: t, source: home.SourceDir, projects: home.ProjectsDir}
	s.git(s.source, "init", "-q", "-b", "feature/PROJ-123")
	s.git(s.source, "config", "user.name", "Test")
	s.git(s.source, "config", "user.email", "test@example.com")
	s.git(s.source, "config", "commit.gpgSign", "false")
	s.commit(s.source, "one", "original")
	s.startTask(store.TaskInput{Description: "Change two files"})
	return s
}

func equal(t *testing.T, actual, expected any) {
	t.Helper()
	if actual != expected {
		t.Fatalf("got %#v, want %#v", actual, expected)
	}
}

func matches(t *testing.T, value any, pattern string) {
	t.Helper()
	text, _ := value.(string)
	if err, ok := value.(error); ok && err != nil {
		text = err.Error()
	}
	if !regexp.MustCompile(pattern).MatchString(text) {
		t.Fatalf("%q does not match %s", text, pattern)
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func (s *setup) tasksToFold() int {
	project, err := store.ReadProject(store.ProjectDirOf(s.dir))
	fixture.Must(s.t, err)
	return len(project["tasksToFold"].([]store.SpecToFold))
}

func TestManualReviewCombinesSubTasksAndGatesProjectCompletionUntilApproval(t *testing.T) {
	s := newSetup(t)
	s.update(doc.Doc{"requireReview": true})
	s.implement("one")
	fixture.Must(t, taskbranch.Prepare(s.dir))
	s.implement("two")
	s.finish()
	equal(t, s.tasksToFold(), 0)
	equal(t, s.task()["awaitingReview"], true)
	equal(t, s.git(s.source, "show", "HEAD:one"), "original")
	approval := s.review()
	matches(t, approval.Diff, `a/one`)
	matches(t, approval.Diff, `a/two`)
	fixture.Must(t, s.approve(approval))
	equal(t, s.task()["branchFinalized"], true)
	equal(t, s.task()["awaitingReview"], false)
	equal(t, s.tasksToFold(), 1)
	equal(t, s.git(s.source, "show", "HEAD:two"), "updated")
	equal(t, exists(s.tree), false)
	equal(t, s.git(s.source, "branch", "--list", doc.Str(s.branch(), "name")), "")
	matches(t, s.approve(approval), "not ready")
}

func TestAutoMergeKeepsIndependentChangesOnTheOriginalBranch(t *testing.T) {
	s := newSetup(t)
	s.implement("one")
	s.commit(s.source, "other", "independent")
	s.finish()
	equal(t, s.task()["branchFinalized"], true)
	equal(t, s.git(s.source, "show", "HEAD:one"), "updated")
	equal(t, s.git(s.source, "show", "HEAD:other"), "independent")
	equal(t, s.task()["mergedCommit"], s.git(s.source, "rev-parse", "HEAD^2"))
}

func TestSwitchedDirtyAndChangedBranchesCannotSilentlyReceiveAMerge(t *testing.T) {
	s := newSetup(t)
	s.implement("one")
	s.git(s.source, "switch", "-qc", "unrelated")
	s.finish()
	matches(t, s.task()["mergeError"], "Check out feature")
	approval := s.review()
	s.git(s.source, "switch", "-q", doc.Str(s.branch(), "target"))
	s.stage("other", "working")
	matches(t, s.approve(approval), "uncommitted")
	s.commit(s.source, "other", "updated")
	matches(t, s.approve(approval), "Branches changed")
	next := s.review()
	s.commit(s.tree, "two", "new")
	matches(t, s.approve(next), "Branches changed")
	fixture.Must(t, s.approve(s.review()))
	equal(t, s.task()["branchFinalized"], true)
}

func TestApprovalIsRequired(t *testing.T) {
	s := newSetup(t)
	s.update(doc.Doc{"requireReview": true})
	s.implement("one")
	s.finish()
	matches(t, taskbranch.Approve(s.projects, s.dir, nil), "Review the task before approving")
	matches(t, taskbranch.Approve(s.projects, s.source, nil), "Not a task directory")
}

func TestConflictsLeaveTheSourceCheckoutCleanAndTheTaskAvailableForReview(t *testing.T) {
	s := newSetup(t)
	s.implement("one")
	s.commit(s.source, "one", "conflicting")
	s.finish()
	equal(t, s.task()["awaitingReview"], true)
	matches(t, s.task()["mergeError"], "Cannot merge cleanly")
	equal(t, s.git(s.source, "status", "--porcelain"), "")
	equal(t, s.git(s.source, "show", "HEAD:one"), "conflicting")
}

func TestANoOpTaskCompletesWithoutApprovalEvenWhenTheInitialBranchAdvances(t *testing.T) {
	s := newSetup(t)
	s.update(doc.Doc{"requireReview": true})
	fixture.WriteSubTask(t, s.dir, "one", doc.Doc{"state": "done", "commits": []any{}})
	s.commit(s.source, "other", "independent")
	s.finish()
	equal(t, s.task()["branchFinalized"], true)
	equal(t, s.task()["mergedCommit"], nil)
	equal(t, exists(s.tree), false)
}

func TestCleanupPreservesAWorktreeThatWasAddedAsAProject(t *testing.T) {
	s := newSetup(t)
	s.implement("one")
	_, err := store.CreateProject(s.projects, s.tree)
	fixture.Must(t, err)
	s.finish()
	equal(t, s.task()["branchFinalized"], true)
	matches(t, s.task()["mergeError"], "contains the sources")
	equal(t, exists(s.tree), true)
}

func TestADoneCardWithACommitOutsideTheTaskBranchBlocksAutoMerge(t *testing.T) {
	s := newSetup(t)
	s.implement("one")
	other := s.commit(s.source, "other", "independent")
	fixture.WriteSubTask(t, s.dir, "other", doc.Doc{"state": "done", "commits": []any{other}})
	s.finish()
	equal(t, s.task()["awaitingReview"], true)
	matches(t, s.task()["mergeError"], "missing")
	equal(t, s.git(s.source, "show", "HEAD:one"), "original")
}

func TestInvalidCommitsBlockAutoMerge(t *testing.T) {
	s := newSetup(t)
	s.implement("one")
	fixture.WriteSubTask(t, s.dir, "two", doc.Doc{"state": "done", "commits": "HEAD"})
	s.finish()
	matches(t, s.task()["mergeError"], "Invalid sub-task commit")
}

func TestExistingTasksKeepTheirOriginalWorktreeThroughReviewAndCleanup(t *testing.T) {
	s := newSetup(t)
	s.implement("one")
	branch := s.branch()
	original := filepath.Join(s.dir, "integration")
	s.git(s.source, "worktree", "move", s.tree, original)
	s.update(doc.Doc{"requireReview": true, "taskBranch": nil, "integration": doc.Doc{"branch": branch["name"], "target": branch["target"], "base": branch["base"]}})
	fixture.Must(t, taskbranch.Prepare(s.dir))
	equal(t, s.task()["taskWorktreeDir"], original)
	equal(t, s.branch()["name"], branch["name"])
	fixture.Must(t, s.approve(s.review()))
	equal(t, s.task()["branchFinalized"], true)
	equal(t, exists(original), false)
	equal(t, s.git(s.source, "show", "HEAD:one"), "updated")
}

func TestATaskFromBeforeTaskBranchesKeepsWorkingInTheSourceDirectory(t *testing.T) {
	s := newSetup(t)
	s.startTask(store.TaskInput{Description: "Legacy"})
	s.update(doc.Doc{"requireReview": nil, "taskBranch": nil})
	fixture.Must(t, taskbranch.Prepare(s.dir))
	equal(t, s.task()["taskBranch"], nil)
}

func TestAMissingRepositoryIsLeftToTheAgentOnMain(t *testing.T) {
	home := fixture.NewHome(t)
	dir, err := store.CreateTask(home.ProjectsDir, store.TaskInput{Description: "New service", SourceDir: home.SourceDir}, time.Now())
	fixture.Must(t, err)
	fixture.Must(t, taskbranch.Prepare(dir))
	task, err := store.ReadTask(dir)
	fixture.Must(t, err)
	branch := task["taskBranch"].(doc.Doc)
	equal(t, branch["target"], "main")
	equal(t, branch["base"], nil)
	equal(t, task["taskWorktreeDir"], nil)

	fixture.WriteSubTask(t, dir, "plan", doc.Doc{"state": "done"})
	fixture.Must(t, taskbranch.Finish(dir))
	task, err = store.ReadTask(dir)
	fixture.Must(t, err)
	equal(t, task["branchFinalized"], true)
}

func TestADetachedSourceCannotStartATask(t *testing.T) {
	s := newSetup(t)
	s.git(s.source, "switch", "-q", "--detach")
	s.startTaskExpectingError("Check out a branch")
}

func (s *setup) startTaskExpectingError(pattern string) {
	dir, err := store.CreateTask(s.projects, store.TaskInput{Description: "Detached", SourceDir: s.source}, time.Now())
	fixture.Must(s.t, err)
	matches(s.t, taskbranch.Prepare(dir), pattern)
}

func TestANamedFeatureBranchIsKeptWithoutChangingTheSourceCheckoutOrItsLocalEdits(t *testing.T) {
	s := newSetup(t)
	initial := s.git(s.source, "rev-parse", "HEAD")
	s.startTask(store.TaskInput{Description: "Add echo", FeatureBranch: true})
	fixture.WriteFile(t, store.BranchNameFile(s.dir), "feature/echo")
	s.implement("one")
	tip := s.git(s.tree, "rev-parse", "HEAD")
	fixture.WriteFile(t, filepath.Join(s.source, "one"), "local edits")
	s.finish()
	equal(t, s.task()["branchFinalized"], true)
	equal(t, s.task()["featureCommit"], tip)
	equal(t, s.git(s.source, "rev-parse", "feature/echo"), tip)
	equal(t, s.git(s.source, "rev-parse", "HEAD"), initial)
	equal(t, string(must(os.ReadFile(filepath.Join(s.source, "one")))), "local edits")
	equal(t, exists(s.tree), false)
	equal(t, s.tasksToFold(), 0)
}

func must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}

func TestFeatureReviewRetainsAGeneratedBranchAndWaitsForApprovalOfTheLatestDiff(t *testing.T) {
	s := newSetup(t)
	s.startTask(store.TaskInput{Description: "Add echo", FeatureBranch: true, RequireReview: true})
	branch := doc.Str(s.branch(), "name")
	equal(t, branch, "clarity-task/"+doc.Str(s.task(), "id"))
	s.implement("one")
	s.finish()
	equal(t, s.task()["awaitingReview"], true)
	approval := s.review()
	matches(t, approval.Diff, "updated")
	s.commit(s.tree, "two", "more")
	matches(t, s.approve(approval), "Branches changed")
	equal(t, exists(s.tree), true)
	s.git(s.source, "switch", "-qc", "unrelated")
	fixture.Must(t, s.approve(s.review()))
	equal(t, s.task()["branchFinalized"], true)
	equal(t, s.task()["awaitingReview"], false)
	equal(t, s.git(s.source, "show", branch+":two"), "more")
	equal(t, s.git(s.source, "show", "HEAD:one"), "original")
	equal(t, s.git(s.source, "show", "feature/PROJ-123:one"), "original")
	equal(t, exists(s.tree), false)
}

func TestAConflictingAgentSuggestionPreservesBothTheExistingBranchAndTheGeneratedBranch(t *testing.T) {
	s := newSetup(t)
	s.git(s.source, "branch", "feature/echo")
	before := s.git(s.source, "rev-parse", "feature/echo")
	s.startTask(store.TaskInput{Description: "Add echo", FeatureBranch: true})
	generated := doc.Str(s.branch(), "name")
	s.implement("one")
	fixture.WriteFile(t, store.BranchNameFile(s.dir), "feature/echo")
	s.finish()
	equal(t, s.task()["branchFinalized"], true)
	equal(t, s.branch()["name"], generated)
	equal(t, s.git(s.source, "rev-parse", "feature/echo"), before)
	equal(t, s.git(s.source, "show", generated+":one"), "updated")
}

func (s *setup) mergeQueue() *mergequeue.Queue {
	queue := mergequeue.New(s.projects, &sync.Mutex{}, func(message string) { s.t.Log(message) })
	s.t.Cleanup(queue.Close)
	projects, err := store.ListProjects(s.projects)
	fixture.Must(s.t, err)
	queue.Sync(projects)
	return queue
}

func (s *setup) waitForMerge() {
	deadline := time.Now().Add(10 * time.Second)
	for s.task()["waitingForTarget"] == true && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if s.task()["waitingForTarget"] == true {
		s.t.Fatalf("still waiting: %v", s.task()["mergeError"])
	}
}

func TestDirtyTargetQueuesOneAutomaticMergeForAllDoneCardsAndResumesAfterRestart(t *testing.T) {
	s := newSetup(t)
	s.implement("one")
	s.implement("two")
	other := filepath.Join(s.source, "other")
	s.stage("other", "local")
	s.finish()
	equal(t, s.task()["waitingForTarget"], true)
	equal(t, s.task()["awaitingReview"], false)
	equal(t, s.task()["mergeError"], nil)
	queue := s.mergeQueue()
	fixture.Must(t, queue.Retry(s.dir))
	fixture.Must(t, queue.Retry(s.dir))
	time.Sleep(800 * time.Millisecond)
	equal(t, s.task()["waitingForTarget"], true)
	equal(t, string(must(os.ReadFile(other))), "local")
	s.commit(s.source, "other", "independent")
	s.waitForMerge()
	equal(t, s.task()["branchFinalized"], true)
	equal(t, s.git(s.source, "show", "HEAD:two"), "updated")
	equal(t, s.git(s.source, "show", "HEAD:other"), "independent")
	equal(t, s.git(s.source, "rev-list", "--count", "--merges", "HEAD"), "1")
	fixture.Must(t, queue.Retry(s.dir))
}

func TestMergeRetriesALegacyDirtyTargetWithoutBypassingMergeConflicts(t *testing.T) {
	s := newSetup(t)
	s.implement("one")
	s.update(doc.Doc{"mergeError": "Resolve uncommitted changes in " + s.source + " before finishing the task."})
	equal(t, s.task()["waitingForTarget"], true)
	s.commit(s.source, "one", "conflicting")
	fixture.Must(t, s.mergeQueue().Retry(s.dir))
	s.waitForMerge()
	equal(t, s.task()["awaitingReview"], true)
	matches(t, s.task()["mergeError"], "Cannot merge cleanly")
	equal(t, s.git(s.source, "show", "HEAD:one"), "conflicting")
}

func TestAQueuedTaskWithAChangedTipRequiresReview(t *testing.T) {
	s := newSetup(t)
	s.implement("one")
	s.stage("local", "local")
	s.finish()
	s.commit(s.tree, "two", "not in the queued task")
	s.git(s.source, "rm", "-qf", "local")
	s.mergeQueue()
	s.waitForMerge()
	equal(t, s.task()["awaitingReview"], true)
	matches(t, s.task()["mergeError"], "Task branch changed")
	equal(t, s.git(s.source, "show", "HEAD:one"), "original")
}

func TestManualReviewAndDirtyTaskWorktreesNeverEnterTheAutomaticMergeQueue(t *testing.T) {
	s := newSetup(t)
	s.implement("one")
	s.update(doc.Doc{"requireReview": true})
	s.stage("local", "local")
	s.finish()
	equal(t, s.task()["waitingForTarget"], false)
	equal(t, s.task()["awaitingReview"], true)
	queue := s.mergeQueue()
	fixture.Must(t, queue.Retry(s.dir))
	equal(t, queue.Waiting(), 0)
	matches(t, s.approve(s.review()), "uncommitted")
	s.git(s.source, "rm", "-qf", "local")
	s.update(doc.Doc{"requireReview": false})
	fixture.WriteFile(t, filepath.Join(s.tree, "local"), "local")
	s.finish()
	equal(t, s.task()["waitingForTarget"], false)
	matches(t, s.task()["mergeError"], "uncommitted")
}

func init() { mergequeue.Interval = 200 * time.Millisecond }

// withoutPolling leaves only the watches to notice that the target turned clean.
func withoutPolling(t *testing.T) {
	previous := mergequeue.Interval
	mergequeue.Interval = time.Hour
	t.Cleanup(func() { mergequeue.Interval = previous })
}

func (s *setup) waitForWatch(queue *mergequeue.Queue, path string) {
	deadline := time.Now().Add(10 * time.Second)
	for !slices.Contains(queue.Watched(s.source), path) {
		if time.Now().After(deadline) {
			s.t.Fatalf("%s is not watched: %v", path, queue.Watched(s.source))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (s *setup) waitForQuickMerge() {
	deadline := time.Now().Add(3 * time.Second)
	for s.task()["waitingForTarget"] == true && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	equal(s.t, s.task()["branchFinalized"], true)
}

func TestACommitInTheTargetMergesTheQueuedTaskAtOnce(t *testing.T) {
	withoutPolling(t)
	s := newSetup(t)
	s.implement("one")
	local := filepath.Join(s.source, "src", "local.go")
	s.stage(filepath.Join("src", "local.go"), "local")
	s.finish()
	equal(t, s.task()["waitingForTarget"], true)
	queue := s.mergeQueue()
	s.waitForWatch(queue, local)
	s.git(s.source, "add", ".")
	s.git(s.source, "commit", "-qm", "Add local")
	s.waitForQuickMerge()
	equal(t, s.git(s.source, "show", "HEAD:one"), "updated")
	deadline := time.Now().Add(3 * time.Second)
	for len(queue.Watched(s.source)) > 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	equal(t, len(queue.Watched(s.source)), 0)
}

func TestDiscardingTheChangesOfTheTargetMergesTheQueuedTaskAtOnce(t *testing.T) {
	withoutPolling(t)
	s := newSetup(t)
	s.implement("one")
	untracked := filepath.Join(s.source, "notes.txt")
	fixture.WriteFile(t, untracked, "notes")
	edited := filepath.Join(s.source, "one")
	fixture.WriteFile(t, edited, "edited")
	s.finish()
	queue := s.mergeQueue()
	s.waitForWatch(queue, untracked)
	s.waitForWatch(queue, edited)
	fixture.Must(t, os.Remove(untracked))
	time.Sleep(500 * time.Millisecond)
	equal(t, s.task()["waitingForTarget"], true)
	fixture.WriteFile(t, edited, "original")
	s.waitForQuickMerge()
}
