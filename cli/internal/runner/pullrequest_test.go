package runner_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/fixture"
	"github.com/elevenetc/clarity/cli/internal/lock"
	"github.com/elevenetc/clarity/cli/internal/runner"
	"github.com/elevenetc/clarity/cli/internal/store"
	"github.com/elevenetc/clarity/cli/internal/taskbranch"
)

func newPullRequestEnv(t *testing.T, input store.TaskInput) (*env, fixture.GitHub) {
	github := fixture.NewGitHub(t)
	e := newEnv(t)
	source := filepath.Join(e.home.Root, "service")
	fixture.Must(t, os.MkdirAll(source, 0o755))
	fixture.InitRepository(t, source)
	fixture.Git(t, source, "switch", "-qc", "main")
	fixture.Commit(t, source, "Initial", map[string]string{"README.md": "my-service"})
	fixture.AddRemote(t, source, "origin")
	input.Description, input.SourceDir, input.FeatureBranch, input.CreatePullRequest = "Add echo", source, true, true
	e.taskDir = e.createTask(input)
	e.script(
		sh("cd "+quote(filepath.Join(e.taskDir, "task-worktree"))+" && git commit -qm 'Add echo' --allow-empty && "+
			`printf '{"state": "done", "commits": ["%s"]}' "$(git rev-parse HEAD)" > `+quote(filepath.Join(e.taskDir, "sub-task-echo.json"))),
		success,
	)
	return e, github
}

func (e *env) isPending() bool { return taskbranch.IsPullRequestPending(e.state()) }

func (e *env) untilCreating(github fixture.GitHub) {
	e.t.Helper()
	calls := len(github.Calls())
	e.until(func() bool { return len(github.Calls()) > calls })
}

func TestAFinishedTaskGetsItsPullRequestWithoutBlockingOthers(t *testing.T) {
	e, github := newPullRequestEnv(t, store.TaskInput{})
	github.Hang()
	e.start()
	e.untilCreating(github)
	equal(t, e.isPending(), true)
	equal(t, e.runner.IsRunning(e.taskDir), false)
	equal(t, lock.Holder(e.taskDir), os.Getpid())
	fixture.Must(t, e.runner.CreatePullRequest(e.taskDir))

	first := e.taskDir
	e.taskDir = e.createTask(store.TaskInput{Description: "Other task"})
	e.script(success)
	e.run()
	equal(t, e.state()["status"], "idle")

	e.taskDir = first
	github.Release()
	e.finished()
	equal(t, e.state()["pullRequestUrl"], fixture.PullRequestURL)
	equal(t, github.Calls(), []string{"pr list", "pr create"})
	equal(t, lock.Holder(e.taskDir), 0)
}

func TestAFailedPullRequestIsRetried(t *testing.T) {
	e, github := newPullRequestEnv(t, store.TaskInput{})
	github.Fail("Run gh auth login")
	e.run()
	matches(t, e.state()["pullRequestError"], "Run gh auth login")
	equal(t, e.state()["branchFinalized"], true)
	fixture.Must(t, e.runner.ContinuePullRequests())
	e.finished()
	equal(t, len(github.Calls()), 1)

	github.Fail("")
	github.Hang()
	fixture.Must(t, e.runner.CreatePullRequest(e.taskDir))
	equal(t, e.state()["pullRequestError"], nil)
	github.Release()
	e.finished()
	equal(t, e.state()["pullRequestUrl"], fixture.PullRequestURL)
	equal(t, e.state()["pullRequestError"], nil)
	pullRequests := []doc.Doc{}
	for _, event := range e.taskEvents() {
		if action := doc.Str(event, "action"); action == "pull-request" || action == "pull-request-failed" {
			pullRequests = append(pullRequests, event)
		}
	}
	equal(t, len(pullRequests), 2)
	matches(t, pullRequests[0]["error"], "Run gh auth login")
	equal(t, pullRequests[1]["url"], fixture.PullRequestURL)

	calls := len(github.Calls())
	fixture.Must(t, e.runner.CreatePullRequest(e.taskDir))
	e.finished()
	equal(t, len(github.Calls()), calls)
}

func TestAPullRequestWaitsForTheApproval(t *testing.T) {
	e, github := newPullRequestEnv(t, store.TaskInput{RequireReview: true})
	e.run()
	equal(t, e.task()["awaitingReview"], true)
	matches(t, e.runner.CreatePullRequest(e.taskDir), "no finished feature branch")
	equal(t, len(github.Calls()), 0)
	diff, err := taskbranch.TaskDiff(e.home.ProjectsDir, e.taskDir)
	fixture.Must(t, err)
	github.Hang()
	fixture.Must(t, e.runner.Approve(e.taskDir, &diff.Approval))
	equal(t, e.isPending(), true)
	github.Release()
	e.finished()
	equal(t, e.state()["pullRequestUrl"], fixture.PullRequestURL)
}

func TestAnInterruptedPullRequestIsContinuedAtTheNextStart(t *testing.T) {
	e, github := newPullRequestEnv(t, store.TaskInput{})
	github.Hang()
	e.start()
	e.untilCreating(github)
	other := e.newRunner()
	calls := len(github.Calls())
	fixture.Must(t, other.ContinuePullRequests())
	other.Wait(e.taskDir)
	equal(t, len(github.Calls()), calls)

	e.runner.StopAll()
	e.finished()
	equal(t, e.isPending(), true)
	equal(t, lock.Holder(e.taskDir), 0)
	github.Release()
	fixture.Must(t, other.ContinuePullRequests())
	other.Wait(e.taskDir)
	equal(t, e.state()["pullRequestUrl"], fixture.PullRequestURL)
}

func TestASlowPullRequestFailsAfterTheTimeout(t *testing.T) {
	e, github := newPullRequestEnv(t, store.TaskInput{RequireReview: true})
	e.run()
	diff, err := taskbranch.TaskDiff(e.home.ProjectsDir, e.taskDir)
	fixture.Must(t, err)
	timeout := runner.PullRequestTimeout
	runner.PullRequestTimeout = 500 * time.Millisecond
	defer func() { runner.PullRequestTimeout = timeout }()
	github.Hang()
	fixture.Must(t, e.runner.Approve(e.taskDir, &diff.Approval))
	e.finished()
	matches(t, e.state()["pullRequestError"], "It took too long")
}

func TestDeletingATaskCancelsItsPullRequest(t *testing.T) {
	e, github := newPullRequestEnv(t, store.TaskInput{})
	github.Hang()
	e.start()
	e.untilCreating(github)
	fixture.Must(t, e.runner.DeleteTask(e.taskDir))
	equal(t, exists(e.taskDir), false)
	equal(t, len(e.warnings), 0)
}

func TestTheApprovalDecidesOnThePullRequest(t *testing.T) {
	for _, create := range []bool{false, true} {
		e, github := newPullRequestEnv(t, store.TaskInput{RequireReview: true})
		fixture.UpdateState(t, e.taskDir, doc.Doc{"createPullRequest": !create})
		e.run()
		diff, err := taskbranch.TaskDiff(e.home.ProjectsDir, e.taskDir)
		fixture.Must(t, err)
		diff.Approval.CreatePullRequest = &create
		fixture.Must(t, e.runner.Approve(e.taskDir, &diff.Approval))
		e.finished()
		equal(t, e.state()["branchFinalized"], true)
		equal(t, e.state()["createPullRequest"], create)
		equal(t, len(github.Calls()) > 0, create)
	}
}

func TestTheOptionOffCreatesNoPullRequest(t *testing.T) {
	e, github := newPullRequestEnv(t, store.TaskInput{})
	fixture.UpdateState(t, e.taskDir, doc.Doc{"createPullRequest": false})
	e.run()
	equal(t, e.state()["branchFinalized"], true)
	equal(t, len(github.Calls()), 0)
}
