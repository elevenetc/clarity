package taskbranch

import (
	"errors"
	"strings"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/git"
	"github.com/elevenetc/clarity/cli/internal/store"
)

// ErrConflict is a sub-task branch that does not merge with the task branch: its worker has to resolve it.
var ErrConflict = errors.New("The sub-task branch conflicts with the task branch")

type subTaskBranch struct{ tree, taskBranch, branch, worktree string }

func subTaskBranchOf(taskDir, subTaskID string) (subTaskBranch, error) {
	state, err := store.ReadState(taskDir)
	if err != nil {
		return subTaskBranch{}, err
	}
	branch := taskBranchOf(state)
	tree := store.TaskWorktreeOf(taskDir, state["taskBranch"])
	if branch == nil || !exists(tree) {
		return subTaskBranch{}, errors.New("The task worktree does not exist yet")
	}
	return subTaskBranch{
		tree:       tree,
		taskBranch: doc.Str(branch, "name"),
		branch:     "clarity/" + doc.Str(state, "id") + "/" + subTaskID,
		worktree:   store.WorktreeOf(taskDir, subTaskID),
	}, nil
}

// PrepareSubTask creates the branch of a sub-task from the task branch and its worktree, or reuses them.
func PrepareSubTask(taskDir, subTaskID string) (branch, worktree string, err error) {
	current, err := subTaskBranchOf(taskDir, subTaskID)
	if err != nil {
		return "", "", err
	}
	if exists(current.worktree) {
		return current.branch, current.worktree, nil
	}
	args := []string{"worktree", "add", "-b", current.branch, current.worktree, current.taskBranch}
	_, err = head(current.tree, current.branch)
	reused := err == nil
	if reused {
		args = []string{"worktree", "add", current.worktree, current.branch}
	}
	if _, err := git.Run(current.tree, args...); err != nil {
		return "", "", err
	}
	record(taskDir, "sub-task-branch", doc.Doc{"subTaskId": subTaskID, "branch": current.branch, "from": current.taskBranch, "reused": reused})
	return current.branch, current.worktree, nil
}

// MergeSubTask merges the branch of a sub-task into the task branch, checks that the task branch has its commits, and
// removes the worktree and the branch. It returns the commits of the sub-task, oldest first, without merge commits, or
// ErrConflict if the branches do not merge cleanly or the worktree has uncommitted changes. save keeps the commits
// before the merge: passed back as merged after an interruption, they finish a merge that already happened.
func MergeSubTask(taskDir, subTaskID string, merged []string, save func([]string) error) ([]string, error) {
	current, err := subTaskBranchOf(taskDir, subTaskID)
	if err != nil {
		return nil, err
	}
	if len(merged) > 0 && contains(current.tree, current.taskBranch, merged) {
		return merged, removeSubTaskBranch(current)
	}
	if dirty, err := isDirty(current.tree); err != nil || dirty {
		if err != nil {
			return nil, err
		}
		return nil, errors.New("Resolve uncommitted changes in " + current.tree + " before merging.")
	}
	if dirty, err := isDirty(current.worktree); err != nil || dirty {
		if err != nil {
			return nil, err
		}
		return nil, conflict(taskDir, subTaskID, current, true)
	}
	if _, err := git.Run(current.tree, "merge-tree", "--write-tree", current.taskBranch, current.branch); err != nil {
		return nil, conflict(taskDir, subTaskID, current, false)
	}
	listed, err := git.Run(current.tree, "rev-list", "--reverse", "--no-merges", current.taskBranch+".."+current.branch)
	if err != nil {
		return nil, err
	}
	commits := []string{}
	if listed != "" {
		commits = strings.Split(listed, "\n")
	}
	if err := save(commits); err != nil {
		return nil, err
	}
	if _, err := git.Run(current.tree, "merge", "--no-edit", "-m", "Merge sub-task "+subTaskID, current.branch); err != nil {
		git.Run(current.tree, "merge", "--abort")
		return nil, err
	}
	if _, err := git.Run(current.tree, "merge-base", "--is-ancestor", current.branch, "refs/heads/"+current.taskBranch); err != nil {
		return nil, errors.New("The task branch is missing the commits of " + subTaskID)
	}
	record(taskDir, "sub-task-merged", doc.Doc{"subTaskId": subTaskID, "branch": current.branch, "into": current.taskBranch, "commits": len(commits)})
	return commits, removeSubTaskBranch(current)
}

func conflict(taskDir, subTaskID string, current subTaskBranch, uncommitted bool) error {
	record(taskDir, "sub-task-conflict", doc.Doc{"subTaskId": subTaskID, "branch": current.branch, "into": current.taskBranch, "uncommitted": uncommitted})
	return ErrConflict
}

func contains(tree, branch string, commits []string) bool {
	for _, commit := range commits {
		if _, err := git.Run(tree, "merge-base", "--is-ancestor", commit, "refs/heads/"+branch); err != nil {
			return false
		}
	}
	return true
}

// DropSubTask removes the worktree and the branch of a sub-task that has nothing to merge.
func DropSubTask(taskDir, subTaskID string) error {
	current, err := subTaskBranchOf(taskDir, subTaskID)
	if err != nil {
		return err
	}
	if err := removeSubTaskBranch(current); err != nil {
		return err
	}
	record(taskDir, "sub-task-dropped", doc.Doc{"subTaskId": subTaskID, "branch": current.branch})
	return nil
}

func removeSubTaskBranch(current subTaskBranch) error {
	if exists(current.worktree) {
		if _, err := git.Run(current.tree, "worktree", "remove", "--force", current.worktree); err != nil {
			return err
		}
	}
	if _, err := head(current.tree, current.branch); err != nil {
		return nil
	}
	_, err := git.Run(current.tree, "branch", "-D", current.branch)
	return err
}
