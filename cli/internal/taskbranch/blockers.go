package taskbranch

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/git"
	"github.com/elevenetc/clarity/cli/internal/store"
)

// Blockers is what keeps a queued task from merging into its target checkout.
type Blockers struct {
	// Paths are uncommitted changes of tracked files and files in the way of the merge.
	Paths []string `json:"paths"`
	// Branch is checked out in the source directory instead of the target, empty when the target is checked out.
	Branch string `json:"branch"`
	// Busy is a merge, rebase or other git operation in progress in the source directory.
	Busy bool `json:"busy"`
}

// MergeBlockers reads what keeps a queued task from merging right now.
func MergeBlockers(dir string) (Blockers, error) {
	task, err := store.ReadTask(dir)
	if err != nil || task["waitingForTarget"] != true {
		return Blockers{}, err
	}
	current, err := takeSnapshot(task)
	if err != nil {
		return Blockers{}, err
	}
	checkedOut, err := branchAt(current.source)
	if err != nil {
		return Blockers{}, err
	}
	if target := doc.Str(taskBranchOf(task), "target"); checkedOut != target {
		return Blockers{Branch: checkedOut}, nil
	}
	paths, err := blockingPaths(current.source, current.initial, current.tip)
	if err != nil {
		return Blockers{}, err
	}
	busy, err := isBusy(current.source)
	return Blockers{Paths: paths, Busy: busy}, err
}

func isBusy(source string) (bool, error) {
	gitDir, err := git.Run(source, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(busyFiles, func(file string) bool { return exists(filepath.Join(gitDir, file)) }), nil
}

// blockingPaths lists the paths of the checkout that keep the merge of tip from starting: uncommitted changes of tracked
// files, and untracked or ignored files where the merge adds a file. Other untracked files stay out of the way.
func blockingPaths(directory, initial, tip string) ([]string, error) {
	status, err := git.Run(directory, "--no-optional-locks", "status", "--porcelain", "-z", "--untracked-files=no")
	if err != nil {
		return nil, err
	}
	paths := DirtyPaths(status)
	added, err := git.Run(directory, "diff", "--name-only", "-z", "--no-renames", "--diff-filter=A", initial, tip, "--")
	if err != nil {
		return nil, err
	}
	top, err := git.Run(directory, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, err
	}
	for _, path := range splitNul(added) {
		if inTheWay(top, path) && !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	return paths, nil
}

// inTheWay reports whether anything exists at the path, or a file where the path needs a directory.
func inTheWay(top, path string) bool {
	current := top
	parts := strings.Split(path, "/")
	for i, part := range parts {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil {
			return false
		}
		if i == len(parts)-1 || !info.IsDir() {
			return true
		}
	}
	return false
}

func splitNul(output string) []string {
	if output == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(output, "\x00"), "\x00")
}

// DirtyPaths reads `git status --porcelain -z`: the path of each entry, without the original path of a rename.
func DirtyPaths(status string) []string {
	var paths []string
	fields := splitNul(status)
	for i := 0; i < len(fields); i++ {
		entry := fields[i]
		if len(entry) < 4 {
			continue
		}
		paths = append(paths, entry[3:])
		if strings.ContainsAny(entry[:2], "RC") {
			i++
		}
	}
	return paths
}

// HasTrackedChanges reports whether a `git status --porcelain -z` lists more than untracked files.
func HasTrackedChanges(status string) bool {
	return slices.ContainsFunc(splitNul(status), func(entry string) bool {
		return len(entry) >= 4 && !strings.HasPrefix(entry, "??")
	})
}
