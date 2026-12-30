package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
)

func CheckContainsNoSources(projectsDir, directory, kind string) error {
	realDirectory, err := filepath.EvalSymlinks(directory)
	if err != nil {
		return err
	}
	projectDirs, err := listStateDirs(projectsDir)
	if err != nil {
		return err
	}
	for _, other := range projectDirs {
		state, err := ReadState(other)
		if err != nil {
			return err
		}
		if source := doc.Str(state, "path"); source != "" && isInside(realDirectory, source) {
			return fmt.Errorf("Cannot delete the %s, its directory contains the sources of a project: %s", kind, source)
		}
	}
	return nil
}

func DeletableProjectDir(projectsDir, projectDir string) (string, error) {
	directory, _ := filepath.Abs(projectDir)
	projects, _ := filepath.Abs(projectsDir)
	if filepath.Dir(directory) != projects || !exists(StateFile(directory)) {
		return "", fmt.Errorf("Not a project directory: %s", directory)
	}
	return directory, CheckContainsNoSources(projectsDir, directory, "project")
}

func DeletableTaskDir(projectsDir, taskDir string) (string, error) {
	directory, err := CheckedTaskDir(projectsDir, taskDir)
	if err != nil {
		return "", err
	}
	return directory, CheckContainsNoSources(projectsDir, directory, "task")
}

// removeDirectory retries, because processes started by a stopped agent may still write to its worktrees.
func removeDirectory(directory string) error {
	var err error
	for attempt := 0; attempt <= 3; attempt++ {
		if err = os.RemoveAll(directory); err == nil {
			return nil
		}
		time.Sleep(time.Duration(attempt+1) * 100 * time.Millisecond)
	}
	return err
}

func RemoveProject(projectsDir, projectDir string) error {
	directory, err := DeletableProjectDir(projectsDir, projectDir)
	if err != nil {
		return err
	}
	return removeDirectory(directory)
}

func RemoveTask(projectsDir, taskDir string) error {
	directory, err := DeletableTaskDir(projectsDir, taskDir)
	if err != nil {
		return err
	}
	return removeDirectory(directory)
}

func DeletableSubTask(projectsDir, taskDir, subTaskID string) (doc.Doc, error) {
	directory, err := CheckedTaskDir(projectsDir, taskDir)
	if err != nil {
		return nil, err
	}
	task, err := ReadTask(directory)
	if err != nil {
		return nil, err
	}
	subTask, err := findSubTask(directory, subTaskID)
	if err != nil {
		return nil, err
	}
	if len(TaskSubTasks(task)) == 1 {
		return nil, errors.New("Cannot delete the only sub-task of a task, delete the task instead")
	}
	if worktree, ok := subTask["worktreeDir"].(string); ok {
		if err := CheckContainsNoSources(projectsDir, worktree, "sub-task"); err != nil {
			return nil, err
		}
	}
	return subTask, nil
}

// dropDependency keeps the modification time: a newer one would mean that the agent processed the pending reply.
func dropDependency(subTask doc.Doc, subTaskID string) error {
	file := doc.Str(subTask, "file")
	content, err := readJSON(file)
	if err != nil {
		return err
	}
	for _, key := range []string{"dependsOn", "exclusiveWith"} {
		if list, ok := content[key].([]any); ok && doc.Contains(list, subTaskID) {
			content[key] = without(list, subTaskID)
		}
	}
	if err := writeJSON(file, content); err != nil {
		return err
	}
	modified := time.Unix(0, int64(doc.Num(subTask, "updatedAt")*1e6))
	return os.Chtimes(file, modified, modified)
}

// RemoveSubTask relies on the worktree path worktrees/<id>, never on the worktree field of the sub-task. It also removes
// the log and the record of its worker, and its id from dependsOn and exclusiveWith of the others.
func RemoveSubTask(projectsDir, taskDir, subTaskID string) error {
	subTask, err := DeletableSubTask(projectsDir, taskDir, subTaskID)
	if err != nil {
		return err
	}
	if worktree, ok := subTask["worktreeDir"].(string); ok {
		if err := removeDirectory(worktree); err != nil {
			return err
		}
	}
	task, err := ReadTask(taskDir)
	if err != nil {
		return err
	}
	for _, other := range TaskSubTasks(task) {
		dependsOn, _ := other["dependsOn"].([]any)
		exclusiveWith, _ := other["exclusiveWith"].([]any)
		if doc.Contains(dependsOn, subTaskID) || doc.Contains(exclusiveWith, subTaskID) {
			if err := dropDependency(other, subTaskID); err != nil {
				return err
			}
		}
	}
	_, err = UpdateState(taskDir, func(state doc.Doc) doc.Doc {
		deleted := doc.List(state, "deletedSubTasks")
		change := doc.Doc{
			"replies":         withHandledReplies(doc.List(state, "replies"), []string{subTaskID}),
			"stoppedSubTasks": without(stoppedSubTasks(state), subTaskID),
			"deletedSubTasks": union(deleted, []string{subTaskID}),
		}
		if workers, ok := doc.Object(state["workers"]); ok {
			kept := doc.Copy(workers)
			delete(kept, subTaskID)
			change["workers"] = kept
		}
		return change
	})
	if err != nil {
		return err
	}
	if err := os.Remove(WorkerLogOf(taskDir, subTaskID)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.Remove(doc.Str(subTask, "file"))
}
