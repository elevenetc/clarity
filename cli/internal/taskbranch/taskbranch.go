// Package taskbranch prepares the task branch and its worktree, reviews a finished task and merges it into its initial
// branch or keeps it as a feature branch.
package taskbranch

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/events"
	"github.com/elevenetc/clarity/cli/internal/git"
	"github.com/elevenetc/clarity/cli/internal/store"
)

var commitHash = regexp.MustCompile(`^(?:[a-f0-9]{40}|[a-f0-9]{64})$`)

func exists(file string) bool {
	_, err := os.Stat(file)
	return err == nil
}

func branchAt(dir string) (string, error) { return git.Run(dir, "branch", "--show-current") }

func head(dir, branch string) (string, error) {
	return git.Run(dir, "rev-parse", "--verify", "refs/heads/"+branch)
}

// Prepare pins the initial branch and creates the task branch with its worktree at the first start. Tasks from before
// task branches have no requireReview and keep working in the source directory.
func Prepare(dir string) error {
	state, err := store.ReadState(dir)
	if err != nil {
		return err
	}
	if _, ok := state["requireReview"]; !ok || doc.Truthy(state["taskBranch"]) {
		return nil
	}
	source, err := store.SourceDirOf(dir)
	if err != nil {
		return err
	}
	target, err := branchAt(source)
	if err != nil {
		if !exists(source) {
			return nil
		}
		if !strings.Contains(err.Error(), "not a git repository") {
			return err
		}
		target = "main"
	}
	if target == "" {
		return errors.New("Check out a branch before starting this task.")
	}
	branch := "clarity-task/" + doc.Str(state, "id")
	if branch == target {
		return errors.New("The task branch must differ from the initial branch.")
	}
	base, err := head(source, target)
	if err != nil {
		// The orchestrator bootstraps a repository without a first commit.
		if exists(filepath.Join(source, ".git")) {
			found, listErr := git.Run(source, "rev-list", "--all", "--max-count=1")
			if listErr != nil {
				return listErr
			}
			if found != "" {
				return err
			}
		}
	}
	taskBranch := doc.Doc{"target": target, "name": branch}
	if base != "" {
		if _, err := git.Run(source, "worktree", "add", "-b", branch, store.TaskWorktreeOf(dir, nil), base); err != nil {
			return err
		}
		taskBranch["base"] = base
		record(dir, "task-branch", doc.Doc{"branch": branch, "from": target, "commit": base})
	}
	_, err = store.SetState(dir, doc.Doc{"taskBranch": taskBranch})
	return err
}

type snapshot struct{ source, tree, tip, initial string }

func taskBranchOf(task doc.Doc) doc.Doc {
	branch, _ := doc.Object(task["taskBranch"])
	return branch
}

func takeSnapshot(task doc.Doc) (snapshot, error) {
	dir := doc.Str(task, "dir")
	branch := taskBranchOf(task)
	source, err := store.SourceDirOf(dir)
	if err != nil {
		return snapshot{}, err
	}
	tree := store.TaskWorktreeOf(dir, task["taskBranch"])
	name := doc.Str(branch, "name")
	tip, err := head(source, name)
	if err != nil {
		return snapshot{}, err
	}
	initial, err := head(source, doc.Str(branch, "target"))
	if err != nil {
		return snapshot{}, err
	}
	current, branchErr := branchAt(tree)
	treeHead, headErr := git.Run(tree, "rev-parse", "HEAD")
	if branchErr != nil {
		return snapshot{}, branchErr
	}
	if current != name || headErr != nil || treeHead != tip {
		if current == name && headErr != nil {
			return snapshot{}, headErr
		}
		return snapshot{}, errors.New("Restore the task worktree on " + name + " before finishing the task.")
	}
	var commits []any
	for _, subTask := range store.TaskSubTasks(task) {
		switch value := subTask["commits"].(type) {
		case nil:
		case []any:
			commits = append(commits, value...)
		default:
			commits = append(commits, value)
		}
	}
	if base, ok := branch["base"]; ok && doc.Truthy(base) {
		commits = append(commits, base)
	}
	hashes := []string{}
	for _, value := range commits {
		hash, ok := value.(string)
		if !ok || !commitHash.MatchString(hash) {
			return snapshot{}, errors.New("Invalid sub-task commit")
		}
		hashes = append(hashes, hash)
	}
	if len(hashes) > 0 {
		missing, err := git.Run(source, append(append([]string{"rev-list", "--max-count=1"}, hashes...), "^"+tip)...)
		if err != nil {
			return snapshot{}, err
		}
		if missing != "" {
			return snapshot{}, errors.New("The task branch is missing the initial commit or a completed sub-task. Check its history before finishing the task.")
		}
	}
	return snapshot{source: source, tree: tree, tip: tip, initial: initial}, nil
}

func reviewTask(projectsDir, dir string) (doc.Doc, error) {
	checked, err := store.CheckedTaskDir(projectsDir, dir)
	if err != nil {
		return nil, err
	}
	task, err := store.ReadTask(checked)
	if err != nil {
		return nil, err
	}
	if task["awaitingReview"] != true {
		return nil, errors.New("Task is not ready for review.")
	}
	return task, nil
}

// Approval pins the reviewed state of both branches.
type Approval struct {
	Tip     string `json:"tip"`
	Initial string `json:"initial"`
	// CreatePullRequest, when set, replaces the choice made at the creation of a task with a feature branch.
	CreatePullRequest *bool `json:"createPullRequest,omitempty"`
}

type Diff struct {
	Approval
	Diff string `json:"diff"`
}

func TaskDiff(projectsDir, dir string) (Diff, error) {
	task, err := reviewTask(projectsDir, dir)
	if err != nil {
		return Diff{}, err
	}
	current, err := takeSnapshot(task)
	if err != nil {
		return Diff{}, err
	}
	diff, err := git.Run(current.source, "diff", "--no-ext-diff", "--no-textconv", "--no-color", current.initial+"..."+current.tip, "--")
	if err != nil {
		return Diff{}, err
	}
	return Diff{Approval: Approval{Tip: current.tip, Initial: current.initial}, Diff: diff}, nil
}

func isDirty(directory string) (bool, error) {
	status, err := git.Run(directory, "--no-optional-locks", "status", "--porcelain", "--untracked-files=normal")
	return status != "", err
}

// isBlocked checks the source directory only for what is in the way of the merge, the task worktree for any change.
func isBlocked(directory string, current snapshot) (bool, error) {
	if directory != current.source {
		return isDirty(directory)
	}
	paths, err := blockingPaths(directory, current.initial, current.tip)
	return len(paths) > 0, err
}

var busyFiles = []string{"index.lock", "MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply", "sequencer"}

func finalize(task doc.Doc, current snapshot, approval *Approval) error {
	dir := doc.Str(task, "dir")
	branch := taskBranchOf(task)
	target, name := doc.Str(branch, "target"), doc.Str(branch, "name")
	featureBranch := doc.Truthy(task["featureBranch"])
	waiting := task["waitingForTarget"] == true
	if approval != nil && (approval.Tip != current.tip || approval.Initial != current.initial) {
		return errors.New("Branches changed. Reopen the review before approving.")
	}
	pending := false
	if !featureBranch {
		count, err := git.Run(current.source, "rev-list", "--count", current.initial+".."+current.tip)
		if err != nil {
			return err
		}
		pending = count != "0"
	}
	if pending {
		checkedOut, err := branchAt(current.source)
		if err != nil {
			return err
		}
		if checkedOut != target {
			if waiting {
				return nil
			}
			return errors.New("Check out " + target + " in the source directory to merge.")
		}
	}
	directories := []string{current.tree}
	if pending {
		directories = []string{current.source, current.tree}
	}
	for _, directory := range directories {
		dirty, err := isBlocked(directory, current)
		if err != nil {
			return err
		}
		if !dirty {
			continue
		}
		if directory == current.source && approval == nil && task["requireReview"] == false {
			if task["queuedMergeTip"] != current.tip {
				if _, err := store.SetState(dir, doc.Doc{"queuedMergeTip": current.tip, "mergeError": nil}); err != nil {
					return err
				}
				record(dir, "merge-queued", doc.Doc{"branch": name, "into": target})
			}
			return nil
		}
		return errors.New("Resolve uncommitted changes in " + directory + " before finishing the task.")
	}
	if pending {
		if waiting {
			if busy, err := isBusy(current.source); err != nil || busy {
				return err
			}
		}
		if _, err := git.Run(current.source, "merge-tree", "--write-tree", current.initial, current.tip); err != nil {
			return errors.New("Cannot merge cleanly. Merge " + target + " into " + name + " in the task worktree and review again.")
		}
		checkedOut, _ := branchAt(current.source)
		initial, _ := head(current.source, target)
		tip, _ := head(current.source, name)
		if checkedOut != target || initial != current.initial || tip != current.tip {
			return errors.New("Branches changed. Review the task again.")
		}
		if _, err := git.Run(current.source, "merge", "--no-edit", "--no-autostash", "--no-overwrite-ignore", "-m", "Merge "+name, current.tip); err != nil {
			return err
		}
	}
	if featureBranch {
		if tip, _ := head(current.source, name); tip != current.tip {
			return errors.New("Feature branch changed. Review the task again.")
		}
	} else if _, err := git.Run(current.source, "merge-base", "--is-ancestor", current.tip, "refs/heads/"+target); err != nil {
		return err
	}
	commitKey := "mergedCommit"
	if featureBranch {
		commitKey = "featureCommit"
	}
	var commit any = current.tip
	if current.tip == doc.Str(branch, "base") {
		commit = nil
	}
	if _, err := store.SetState(dir, doc.Doc{"branchFinalized": true, "queuedMergeTip": nil, commitKey: commit, "mergeError": nil}); err != nil {
		return err
	}
	switch {
	case featureBranch:
		record(dir, "feature-branch", doc.Doc{"branch": name, "commit": commit})
	case pending:
		record(dir, "merged", doc.Doc{"branch": name, "into": target, "commit": commit})
	default:
		record(dir, "no-changes", doc.Doc{"branch": name, "into": target})
	}
	if err := cleanUp(dir, current, name, featureBranch); err != nil {
		message := "Task finished, but cleanup failed. " + err.Error()
		record(dir, "merge-failed", doc.Doc{"error": message})
		_, stateErr := store.SetState(dir, doc.Doc{"mergeError": message})
		return stateErr
	}
	return nil
}

func cleanUp(dir string, current snapshot, name string, featureBranch bool) error {
	if err := store.CheckContainsNoSources(filepath.Dir(store.ProjectDirOf(dir)), current.tree, "task worktree"); err != nil {
		return err
	}
	if _, err := git.Run(current.source, "worktree", "remove", current.tree); err != nil {
		return err
	}
	if featureBranch {
		return nil
	}
	_, err := git.Run(current.source, "branch", "-d", name)
	return err
}

func Approve(projectsDir, dir string, approval *Approval) error {
	task, err := reviewTask(projectsDir, dir)
	if err != nil {
		return err
	}
	if approval == nil {
		return errors.New("Review the task before approving.")
	}
	current, err := takeSnapshot(task)
	if err != nil {
		return err
	}
	if approval.CreatePullRequest != nil && doc.Truthy(task["featureBranch"]) {
		task["createPullRequest"] = *approval.CreatePullRequest
		if _, err := store.SetState(dir, doc.Doc{"createPullRequest": *approval.CreatePullRequest}); err != nil {
			return err
		}
	}
	return finalize(task, current, approval)
}

// nameFeatureBranch applies the name the agent suggested. A conflicting name leaves the original task branch available
// for pushing.
func nameFeatureBranch(task doc.Doc, tree string) error {
	dir := doc.Str(task, "dir")
	branch := taskBranchOf(task)
	name := store.ReadFeatureBranchName(dir)
	if name == "" || name == doc.Str(branch, "name") {
		return nil
	}
	if _, err := git.Run(tree, "branch", "-m", doc.Str(branch, "name"), name); err != nil {
		return nil
	}
	renamed := doc.Copy(branch)
	renamed["name"] = name
	task["taskBranch"] = renamed
	_, err := store.SetState(dir, doc.Doc{"taskBranch": renamed})
	if err == nil {
		record(dir, "branch-renamed", doc.Doc{"from": doc.Str(branch, "name"), "to": name})
	}
	return err
}

// Finish merges a task whose sub-tasks are all done, keeps its feature branch, or leaves it for review. Problems end up
// in mergeError of the task.
func Finish(dir string) error {
	task, err := store.ReadTask(dir)
	if err != nil {
		return err
	}
	branch := taskBranchOf(task)
	if branch == nil || doc.Truthy(task["branchFinalized"]) || !store.AllDone(store.TaskSubTasks(task), store.TaskProblems(task)) {
		return nil
	}
	if !doc.Truthy(branch["base"]) && !exists(store.TaskWorktreeOf(dir, task["taskBranch"])) && withoutCommits(task) {
		_, err := store.SetState(dir, doc.Doc{"branchFinalized": true})
		return err
	}
	if err := finish(task); err != nil {
		// The merge queue retries a failed merge: log each error once.
		if err.Error() != task["mergeError"] {
			record(dir, "merge-failed", doc.Doc{"error": err.Error()})
		}
		_, stateErr := store.SetState(dir, doc.Doc{"queuedMergeTip": nil, "mergeError": err.Error()})
		return stateErr
	}
	return nil
}

// Trigger tries the queued merge of a task right away for the user and reports whether the task branch is finalized.
// The log shows the attempt and, if the target is still not ready, that the merge keeps waiting.
func Trigger(dir string) (bool, error) {
	task, err := store.ReadTask(dir)
	if err != nil {
		return false, err
	}
	if task["waitingForTarget"] != true {
		return false, errors.New("Task does not wait for a merge")
	}
	_ = events.Record(dir, doc.Doc{"kind": "merge-triggered"})
	if err := Finish(dir); err != nil {
		return false, err
	}
	after, err := store.ReadTask(dir)
	if err != nil {
		return false, err
	}
	if after["waitingForTarget"] == true {
		branch := taskBranchOf(after)
		record(dir, "merge-queued", doc.Doc{"branch": doc.Str(branch, "name"), "into": doc.Str(branch, "target")})
	}
	return doc.Truthy(after["branchFinalized"]), nil
}

func withoutCommits(task doc.Doc) bool {
	for _, subTask := range store.TaskSubTasks(task) {
		if commits, ok := subTask["commits"].([]any); ok && len(commits) > 0 {
			return false
		}
		if text, ok := subTask["commits"].(string); ok && text != "" {
			return false
		}
	}
	return true
}

func finish(task doc.Doc) error {
	current, err := takeSnapshot(task)
	if err != nil {
		return err
	}
	if queued := task["queuedMergeTip"]; doc.Truthy(queued) && current.tip != queued {
		return errors.New("Task branch changed while waiting to merge. Review the task again.")
	}
	if doc.Truthy(task["featureBranch"]) {
		if err := nameFeatureBranch(task, current.tree); err != nil {
			return err
		}
	}
	branch := taskBranchOf(task)
	if !doc.Truthy(task["requireReview"]) || current.tip == doc.Str(branch, "base") || current.initial == current.tip {
		return finalize(task, current, nil)
	}
	return nil
}

// ReviewRange is the change of a task branch to review: from its base, or from where it left its target in a
// repository that had no commit yet, to its tip. Both are empty for tasks without a task branch or without commits.
func ReviewRange(task doc.Doc) (from, tip string, err error) {
	branch := taskBranchOf(task)
	if branch == nil || withoutCommits(task) {
		return "", "", nil
	}
	source, err := store.SourceDirOf(doc.Str(task, "dir"))
	if err != nil {
		return "", "", err
	}
	if tip, err = head(source, doc.Str(branch, "name")); err != nil {
		return "", "", err
	}
	from = doc.Str(branch, "base")
	if from == "" {
		if from, err = git.Run(source, "merge-base", doc.Str(branch, "target"), tip); err != nil {
			return "", "", err
		}
	}
	if from == tip {
		return "", "", nil
	}
	return from, tip, nil
}
