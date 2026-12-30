package runner

import (
	"context"
	"errors"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/lock"
	"github.com/elevenetc/clarity/cli/internal/store"
	"github.com/elevenetc/clarity/cli/internal/taskbranch"
)

// PullRequestTimeout bounds the push of a feature branch and the calls of gh together.
var PullRequestTimeout = 5 * time.Minute

type pullRequest struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// Approve finishes a reviewed task. Its pull request is created in the background.
func (r *Runner) Approve(taskDir string, approval *taskbranch.Approval) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := taskbranch.Approve(r.projectsDir, taskDir, approval); err != nil {
		return err
	}
	r.createPullRequest(key(taskDir))
	return nil
}

// CreatePullRequest creates the pull request of a finished task in the background, again if it failed before.
func (r *Runner) CreatePullRequest(taskDir string) error {
	directory, err := store.CheckedTaskDir(r.projectsDir, taskDir)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.acquire(directory); err != nil {
		return err
	}
	defer r.releaseUnlessRunning(directory)
	state, err := store.ReadState(directory)
	if err != nil {
		return err
	}
	if !taskbranch.HasPullRequest(state) {
		return errors.New("Task has no finished feature branch to create a pull request from")
	}
	if doc.Truthy(state["pullRequestError"]) {
		if _, err := store.SetState(directory, doc.Doc{"pullRequestError": nil}); err != nil {
			return err
		}
	}
	return r.startPullRequest(directory)
}

// ContinuePullRequests creates the pull requests whose creation was interrupted, except those of other processes.
func (r *Runner) ContinuePullRequests() error {
	projects, err := store.ListProjects(r.projectsDir)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, project := range projects {
		for _, task := range store.ProjectTasks(project) {
			dir := key(doc.Str(task, "dir"))
			var held *lock.HeldError
			if err := r.startPullRequest(dir); err != nil && !errors.As(err, &held) {
				r.warnf("Cannot continue the pull request of %s: %v", dir, err)
			}
		}
	}
	return nil
}

// finishTask finishes the task branch and creates its pull request in the background.
func (r *Runner) finishTask(taskDir string) error {
	if err := taskbranch.Finish(taskDir); err != nil {
		return err
	}
	r.createPullRequest(taskDir)
	return nil
}

func (r *Runner) createPullRequest(taskDir string) {
	if err := r.startPullRequest(taskDir); err != nil {
		r.savePullRequest(taskDir, doc.Doc{"pullRequestError": err.Error()})
	}
}

func (r *Runner) savePullRequest(taskDir string, outcome doc.Doc) {
	if _, err := store.SetState(taskDir, outcome); err != nil {
		r.warnf("Cannot save the pull request of %s: %v", taskDir, err)
	}
}

// startPullRequest does nothing unless the pull request is pending. It checks that again with the lock of the task,
// because another process may have created the pull request until then.
func (r *Runner) startPullRequest(taskDir string) error {
	if r.pullRequests[taskDir] != nil {
		return nil
	}
	if pending, err := isPullRequestPending(taskDir); err != nil || !pending {
		return err
	}
	if err := r.acquire(taskDir); err != nil {
		return err
	}
	if pending, err := isPullRequestPending(taskDir); err != nil || !pending {
		r.releaseUnlessRunning(taskDir)
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), PullRequestTimeout)
	current := &pullRequest{cancel: cancel, done: make(chan struct{})}
	r.pullRequests[taskDir] = current
	go func() {
		defer close(current.done)
		defer cancel()
		url, err := taskbranch.CreatePullRequest(ctx, taskDir)
		r.mu.Lock()
		defer r.mu.Unlock()
		switch {
		case err == nil:
			r.savePullRequest(taskDir, doc.Doc{"pullRequestUrl": url, "pullRequestError": nil})
			r.recordEvent(taskDir, doc.Doc{"kind": "git", "action": "pull-request", "url": url})
		case !errors.Is(ctx.Err(), context.Canceled):
			r.savePullRequest(taskDir, doc.Doc{"pullRequestError": err.Error()})
			r.recordEvent(taskDir, doc.Doc{"kind": "git", "action": "pull-request-failed", "error": err.Error()})
		}
		delete(r.pullRequests, taskDir)
		r.releaseUnlessRunning(taskDir)
	}()
	return nil
}

func isPullRequestPending(taskDir string) (bool, error) {
	state, err := store.ReadState(taskDir)
	return err == nil && taskbranch.IsPullRequestPending(state), err
}

// cancelPullRequests leaves the affected pull requests pending.
func (r *Runner) cancelPullRequests(isAffected func(string) bool) []chan struct{} {
	var waiting []chan struct{}
	for dir, current := range r.pullRequests {
		if isAffected(dir) {
			current.cancel()
			waiting = append(waiting, current.done)
		}
	}
	return waiting
}

func (r *Runner) cancelPullRequestsAndWait(isAffected func(string) bool) {
	r.mu.Lock()
	waiting := r.cancelPullRequests(isAffected)
	r.mu.Unlock()
	for _, done := range waiting {
		<-done
	}
}
