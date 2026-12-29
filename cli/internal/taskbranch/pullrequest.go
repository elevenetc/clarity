package taskbranch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/git"
	"github.com/elevenetc/clarity/cli/internal/store"
)

// HasPullRequest is true for a task whose finished feature branch belongs in a pull request, created or not.
func HasPullRequest(state doc.Doc) bool {
	return doc.Truthy(state["createPullRequest"]) && doc.Truthy(state["featureBranch"]) &&
		doc.Truthy(state["branchFinalized"]) && doc.Truthy(state["featureCommit"])
}

// IsPullRequestPending is true until the outcome of the creation is recorded.
func IsPullRequestPending(state doc.Doc) bool {
	return HasPullRequest(state) && !doc.Truthy(state["pullRequestUrl"]) && !doc.Truthy(state["pullRequestError"])
}

// CreatePullRequest pushes the feature branch and returns the URL of its open pull request, a new one if there is none.
// It only reads the task, so it needs no lock.
func CreatePullRequest(ctx context.Context, dir string) (string, error) {
	task, err := store.ReadTask(dir)
	if err != nil {
		return "", err
	}
	source, err := store.SourceDirOf(dir)
	if err != nil {
		return "", err
	}
	branch := taskBranchOf(task)
	name, target := doc.Str(branch, "name"), doc.Str(branch, "target")
	remote := remoteOf(source, target)
	ref := "refs/heads/" + name
	if _, err := runRemote(ctx, source, "", "git", "push", "--quiet", "--", remote, ref+":"+ref); err != nil {
		return "", fmt.Errorf("Cannot push %s to %s. %w", name, remote, err)
	}
	url, err := openPullRequest(ctx, source, name)
	if err != nil {
		return "", fmt.Errorf("Cannot look for a pull request of %s. %w", name, err)
	}
	if url != "" {
		return url, nil
	}
	output, err := runRemote(ctx, source, pullRequestBody(task), "gh", "pr", "create",
		"--head", name, "--base", target, "--title", doc.Str(task, "title"), "--body-file", "-")
	if err != nil {
		return "", fmt.Errorf("Cannot create a pull request of %s. %w", name, err)
	}
	lines := strings.Split(output, "\n")
	if url = strings.TrimSpace(lines[len(lines)-1]); !strings.HasPrefix(url, "https://") {
		return "", errors.New("GitHub CLI did not print the URL of the pull request.")
	}
	return url, nil
}

func remoteOf(source, target string) string {
	remote, err := git.Run(source, "config", "--get", "branch."+target+".remote")
	if err != nil || remote == "" || remote == "." {
		return "origin"
	}
	return remote
}

// openPullRequest skips pull requests from forks, whose branches may have the same name.
func openPullRequest(ctx context.Context, source, name string) (string, error) {
	output, err := runRemote(ctx, source, "", "gh", "pr", "list", "--head", name, "--state", "open", "--json", "url,isCrossRepository")
	if err != nil {
		return "", err
	}
	var found []struct {
		URL               string `json:"url"`
		IsCrossRepository bool   `json:"isCrossRepository"`
	}
	if err := json.Unmarshal([]byte(output), &found); err != nil {
		return "", err
	}
	for _, pullRequest := range found {
		if !pullRequest.IsCrossRepository {
			return pullRequest.URL, nil
		}
	}
	return "", nil
}

func pullRequestBody(task doc.Doc) string {
	parts := []string{}
	if content, err := store.ReadSpec(doc.Str(task, "dir")); err == nil && content != nil && content.Spec != nil && content.Spec.Goal != "" {
		parts = append(parts, content.Spec.Goal)
	}
	titles := []string{}
	for _, subTask := range store.TaskSubTasks(task) {
		title := strings.Join(strings.Fields(doc.Str(subTask, "title")), " ")
		if title == "" {
			title = doc.Str(subTask, "id")
		}
		titles = append(titles, "- "+title)
	}
	return strings.Join(append(parts, "## Sub-tasks", strings.Join(titles, "\n")), "\n\n") + "\n"
}

// runRemote runs a program that talks to a remote. In a session of its own the program and its children, such as ssh,
// have no terminal to ask for a password, do not get the Ctrl-C meant for clarity, and stop together.
func runRemote(ctx context.Context, directory, input, program string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, git.Executable(program), args...)
	command.Dir = directory
	command.Env = append(git.Environment(), "GIT_TERMINAL_PROMPT=0", "GH_PROMPT_DISABLED=1", "SSH_ASKPASS_REQUIRE=never")
	command.Stdin = strings.NewReader(input)
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGTERM) }
	command.WaitDelay = 2 * time.Second
	var stderr strings.Builder
	command.Stderr = &stderr
	output, err := command.Output()
	switch {
	case err == nil || errors.Is(err, exec.ErrWaitDelay):
		return strings.TrimSpace(string(output)), nil
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "", errors.New("It took too long.")
	case errors.Is(err, exec.ErrNotFound):
		return "", fmt.Errorf("Cannot find %s, install it first.", program)
	}
	if text := strings.TrimSpace(stderr.String()); text != "" {
		return "", errors.New(text)
	}
	return "", err
}
