package taskbranch_test

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/fixture"
	"github.com/elevenetc/clarity/cli/internal/store"
	"github.com/elevenetc/clarity/cli/internal/taskbranch"
)

func newPullRequestSetup(t *testing.T) (*setup, fixture.GitHub) {
	github := fixture.NewGitHub(t)
	s := newSetup(t)
	s.startTask(store.TaskInput{Description: "Add echo; $(exit 1)", FeatureBranch: true, CreatePullRequest: true})
	fixture.WriteFile(t, store.BranchNameFile(s.dir), "feature/echo")
	return s, github
}

func (s *setup) finishEcho() string {
	tip := s.commit(s.tree, "echo", "echo")
	fixture.WriteSubTask(s.t, s.dir, "echo", doc.Doc{"title": "Add\necho", "state": "done", "commits": []any{tip}})
	s.finish()
	return tip
}

func (s *setup) createPullRequest() (string, error) {
	return taskbranch.CreatePullRequest(context.Background(), s.dir)
}

func TestPushesTheFeatureBranchAndCreatesAPullRequest(t *testing.T) {
	s, github := newPullRequestSetup(t)
	remote := fixture.AddRemote(t, s.source, "origin")
	fixture.WriteFile(t, store.SpecOf(s.dir), `{"goal": "Answer **pings**."}`)
	tip := s.finishEcho()
	equal(t, taskbranch.IsPullRequestPending(s.task()), true)
	url, err := s.createPullRequest()
	fixture.Must(t, err)
	equal(t, url, fixture.PullRequestURL)
	equal(t, s.git(remote, "for-each-ref", "--format=%(refname) %(objectname)"), "refs/heads/feature/echo "+tip)
	expected := []string{"pr", "create", "--head", "feature/echo", "--base", "feature/PROJ-123", "--title", "Add echo; $(exit 1)", "--body-file", "-"}
	if args := github.CreateArgs(); !reflect.DeepEqual(args, expected) {
		t.Fatalf("args %q", args)
	}
	equal(t, github.Body(), "Answer **pings**.\n\n## Sub-tasks\n\n- Add echo")
}

func TestABrokenSpecOnlyOmitsTheGoal(t *testing.T) {
	s, github := newPullRequestSetup(t)
	fixture.AddRemote(t, s.source, "origin")
	fixture.WriteFile(t, store.SpecOf(s.dir), "{")
	s.finishEcho()
	_, err := s.createPullRequest()
	fixture.Must(t, err)
	equal(t, github.Body(), "## Sub-tasks\n\n- Add echo")
}

func TestReusesTheOpenPullRequestOfTheBranchButNotOneFromAFork(t *testing.T) {
	s, github := newPullRequestSetup(t)
	fixture.AddRemote(t, s.source, "origin")
	s.finishEcho()
	github.SetOpen(`[{"url": "https://github.com/example/my-service/pull/7", "isCrossRepository": true},
		{"url": "https://github.com/example/my-service/pull/8", "isCrossRepository": false}]`)
	url, err := s.createPullRequest()
	fixture.Must(t, err)
	equal(t, url, "https://github.com/example/my-service/pull/8")
	equal(t, len(github.Calls()), 1)
}

func TestPushesToTheRemoteOfTheInitialBranch(t *testing.T) {
	s, _ := newPullRequestSetup(t)
	origin := fixture.AddRemote(t, s.source, "origin")
	upstream := fixture.AddRemote(t, s.source, "upstream")
	s.git(s.source, "config", "branch.feature/PROJ-123.remote", "upstream")
	tip := s.finishEcho()
	_, err := s.createPullRequest()
	fixture.Must(t, err)
	equal(t, s.git(upstream, "rev-parse", "feature/echo"), tip)
	equal(t, s.git(origin, "for-each-ref"), "")
}

func TestNeverOverwritesTheBranchOfTheRemote(t *testing.T) {
	s, github := newPullRequestSetup(t)
	remote := fixture.AddRemote(t, s.source, "origin")
	s.git(s.source, "switch", "-qc", "other")
	other := s.commit(s.source, "other", "other")
	s.git(s.source, "push", "-q", "origin", "other:refs/heads/feature/echo")
	s.finishEcho()
	_, err := s.createPullRequest()
	matches(t, err, `(?s)^Cannot push feature/echo to origin\..*rejected`)
	equal(t, s.git(remote, "rev-parse", "feature/echo"), other)
	equal(t, len(github.Calls()), 0)
}

func TestReportsAMissingRemoteAndAFailureOfGitHub(t *testing.T) {
	s, github := newPullRequestSetup(t)
	s.finishEcho()
	_, err := s.createPullRequest()
	matches(t, err, `^Cannot push feature/echo to origin\.`)
	fixture.AddRemote(t, s.source, "origin")
	github.Fail("Run gh auth login")
	_, err = s.createPullRequest()
	matches(t, err, `Run gh auth login$`)
}

func TestOnlyAFinishedFeatureBranchWithChangesAndTheOptionNeedsAPullRequest(t *testing.T) {
	s, _ := newPullRequestSetup(t)
	equal(t, taskbranch.IsPullRequestPending(s.task()), false)
	fixture.WriteSubTask(t, s.dir, "echo", doc.Doc{"state": "done"})
	s.finish()
	equal(t, s.task()["branchFinalized"], true)
	equal(t, taskbranch.HasPullRequest(s.task()), false)

	s.startTask(store.TaskInput{Description: "Option off", FeatureBranch: true})
	fixture.WriteFile(t, filepath.Join(s.dir, "branch-name.txt"), "feature/off")
	s.finishEcho()
	equal(t, s.task()["branchFinalized"], true)
	equal(t, taskbranch.HasPullRequest(s.task()), false)
}
