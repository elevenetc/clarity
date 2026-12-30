package runner_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/fixture"
	"github.com/elevenetc/clarity/cli/internal/store"
	"github.com/elevenetc/clarity/cli/internal/taskbranch"
)

// crashedWith plans one sub-task "a", puts it in progress with one commit in its worktree, records its worker as
// given and leaves the task as a core that died would: still running. It returns the commit.
func (e *env) crashedWith(worker doc.Doc) string {
	e.t.Helper()
	fixture.UpdateState(e.t, e.taskDir, doc.Doc{"auto": false})
	e.plan(todo("a", 1))
	e.run()
	branch, worktree, err := taskbranch.PrepareSubTask(e.taskDir, "a")
	fixture.Must(e.t, err)
	fixture.Must(e.t, store.UpdateSubTask(e.taskDir, "a", doc.Doc{"state": "in_progress", "branch": branch, "worktree": worktree}))
	commit := fixture.Commit(e.t, worktree, "Add a", map[string]string{"a.txt": "a"})
	worker["sessionId"] = "worker-a"
	_, err = store.UpdateWorker(e.taskDir, "a", worker)
	fixture.Must(e.t, err)
	fixture.UpdateState(e.t, e.taskDir, doc.Doc{"auto": true, "status": "running"})
	resumed, err := store.RecoverInterrupted(e.home.ProjectsDir)
	fixture.Must(e.t, err)
	equal(e.t, resumed, []string{e.taskDir})
	return commit
}

func (e *env) taskTip() string { return e.git("rev-parse", e.taskBranch()) }

func TestStoppingOneOfThreeWorkersKeepsTheOthersInTheirSessions(t *testing.T) {
	e := newGitEnv(t)
	e.plan(todo("a", 1), todo("b", 2), todo("c", 3))
	for _, id := range []string{"a", "b", "c"} {
		e.workerScript(id, hang)
	}
	e.start()
	e.until(func() bool {
		return e.worker("a")["sessionId"] != nil && e.worker("b")["sessionId"] != nil && e.worker("c")["sessionId"] != nil
	})
	calls := e.callCount()

	fixture.Must(t, e.runner.StopSubTask(e.taskDir, "b"))
	e.until(func() bool { return e.worker("b")["status"] == store.WorkerStopped })
	pause(300)

	equal(t, []any{e.worker("a")["status"], e.worker("c")["status"]}, []any{store.WorkerRunning, store.WorkerRunning})
	equal(t, e.callCount(), calls)
	equal(t, e.runner.IsRunning(e.taskDir), true)
	e.stopRun()
}

func TestWorkerCutOffByACrashContinuesItsSessionAndItsLeftoverProcessIsStopped(t *testing.T) {
	e := newGitEnv(t)
	worktree := store.WorktreeOf(e.taskDir, "a")
	commit := e.crashedWith(doc.Doc{"status": store.WorkerRunning})
	e.workerScript("a", hang)
	orphan := exec.Command(fakeClaude, "--append-system-prompt", "Worktree: "+worktree)
	orphan.Dir = worktree
	orphan.Stdin = strings.NewReader("")
	fixture.Must(t, orphan.Start())
	exited := make(chan struct{})
	go func() { orphan.Wait(); close(exited) }()
	_, err := store.UpdateWorker(e.taskDir, "a", doc.Doc{"pid": float64(orphan.Process.Pid)})
	fixture.Must(t, err)
	e.workerScript("a", workerDone(committed))

	e.run()

	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		orphan.Process.Kill()
		t.Fatal("leftover worker still runs")
	}
	resumed := e.workerCalls("a")[1]
	equal(t, resumed.arg("--resume"), "worker-a")
	matches(t, resumed.Input, `^Continue the sub-task\. The previous run`)
	equal(t, e.subTask("a")["state"], "done")
	equal(t, e.subTask("a")["commits"], []any{commit})
}

func TestUnrelatedProcessWithTheRecordedPidIsLeftAlone(t *testing.T) {
	e := newGitEnv(t)
	e.crashedWith(doc.Doc{"status": store.WorkerRunning})
	other := exec.Command("sleep", "30")
	fixture.Must(t, other.Start())
	defer other.Process.Kill()
	_, err := store.UpdateWorker(e.taskDir, "a", doc.Doc{"pid": float64(other.Process.Pid)})
	fixture.Must(t, err)
	e.workerScript("a", workerDone(committed))

	e.run()

	equal(t, other.Process.Signal(syscall.Signal(0)), nil)
	equal(t, e.subTask("a")["state"], "done")
}

func TestResultSavedBeforeACrashIsAppliedWithoutRunningTheWorkerAgain(t *testing.T) {
	e := newGitEnv(t)
	commit := e.crashedWith(doc.Doc{"status": store.WorkerFinished, "result": committed})

	e.run()

	equal(t, len(e.workerCalls("a")), 0)
	equal(t, e.subTask("a")["state"], "done")
	equal(t, e.subTask("a")["commits"], []any{commit})
	equal(t, e.worker("a")["status"], store.WorkerApplied)
}

func TestMergeCutOffByACrashIsFinishedOnce(t *testing.T) {
	for _, branchRemoved := range []bool{false, true} {
		e := newGitEnv(t)
		commit := e.crashedWith(doc.Doc{"status": store.WorkerFinished, "result": committed})
		_, err := store.UpdateWorker(e.taskDir, "a", doc.Doc{"mergedCommits": []any{commit}})
		fixture.Must(t, err)
		tree := doc.Str(e.task(), "taskWorktreeDir")
		branch := doc.Str(e.subTask("a"), "branch")
		fixture.Git(t, tree, "merge", "--no-edit", "-m", "Merge sub-task a", branch)
		if branchRemoved {
			fixture.Git(t, tree, "worktree", "remove", "--force", store.WorktreeOf(e.taskDir, "a"))
			fixture.Git(t, tree, "branch", "-D", branch)
		}
		fixture.UpdateState(t, e.taskDir, doc.Doc{"requireReview": true})
		tip := e.taskTip()

		e.run()

		equal(t, e.subTask("a")["state"], "done")
		equal(t, e.subTask("a")["commits"], []any{commit})
		equal(t, e.taskTip(), tip)
		equal(t, exists(store.WorktreeOf(e.taskDir, "a")), false)
		equal(t, e.git("branch", "--list", "clarity/*"), "")
	}
}

func TestReplyThatACrashLeftInTheQueueActsOnlyOnce(t *testing.T) {
	e := newGitEnv(t)
	commit := e.crashedWith(doc.Doc{"status": store.WorkerApplied})
	fixture.UpdateState(t, e.taskDir, doc.Doc{"requireReview": true})
	fixture.Must(t, store.UpdateSubTask(e.taskDir, "a", doc.Doc{"state": "review"}))
	e.reply("a", "approve", "")
	e.run()
	equal(t, e.subTask("a")["state"], "done")
	equal(t, e.subTask("a")["commits"], []any{commit})
	tip := e.taskTip()

	state := e.state()
	replies := doc.List(state, "replies")
	last, _ := doc.Object(replies[len(replies)-1])
	last = doc.Copy(last)
	last["status"] = "queued"
	fixture.UpdateState(t, e.taskDir, doc.Doc{"replies": append(replies[:len(replies)-1:len(replies)-1], last)})
	e.run()

	equal(t, e.replies()[len(e.replies())-1]["status"], "handled")
	equal(t, e.subTask("a")["state"], "done")
	equal(t, e.taskTip(), tip)
	equal(t, e.state()["error"], nil)
}

func TestQuestionAddedAgainAfterACrashIsNotDuplicated(t *testing.T) {
	e := newGitEnv(t)
	fixture.WriteFile(t, store.SpecOf(e.taskDir), `{"questions": []}`)
	first, err := store.AddSpecQuestion(e.taskDir, "Which port?", []string{"8080"})
	fixture.Must(t, err)
	again, err := store.AddSpecQuestion(e.taskDir, "Which port?", []string{"8080"})
	fixture.Must(t, err)
	other, err := store.AddSpecQuestion(e.taskDir, "Which host?", nil)
	fixture.Must(t, err)
	equal(t, []string{first, again, other}, []string{"Q1", "Q1", "Q2"})
	data, err := os.ReadFile(filepath.Join(e.taskDir, "spec.json"))
	fixture.Must(t, err)
	equal(t, strings.Count(string(data), "Which port?"), 1)
}
