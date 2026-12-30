package runner

import "github.com/elevenetc/clarity/cli/internal/store"

// DeleteProject stops the agents of the project spec and of its tasks and the creation of their pull requests first.
func (r *Runner) DeleteProject(projectDir string) error {
	directory, err := r.locked(func() (string, error) { return store.DeletableProjectDir(r.projectsDir, projectDir) })
	if err != nil {
		return err
	}
	isAffected := func(dir string) bool { return dir == directory || store.ProjectDirOf(dir) == directory }
	r.stopAgentsAndWait(isAffected, "user")
	r.stopWorkersAndWait(func(dir, _ string) bool { return isAffected(dir) })
	r.cancelPullRequestsAndWait(isAffected)
	r.mu.Lock()
	defer r.mu.Unlock()
	return store.RemoveProject(r.projectsDir, directory)
}

func (r *Runner) DeleteTask(taskDir string) error {
	directory, err := r.locked(func() (string, error) { return store.DeletableTaskDir(r.projectsDir, taskDir) })
	if err != nil {
		return err
	}
	isAffected := func(dir string) bool { return dir == directory }
	r.stopAgentsAndWait(isAffected, "user")
	r.stopWorkersAndWait(func(dir, _ string) bool { return isAffected(dir) })
	r.cancelPullRequestsAndWait(isAffected)
	r.mu.Lock()
	defer r.mu.Unlock()
	return store.RemoveTask(r.projectsDir, directory)
}

// DeleteSubTask stops the worker of the sub-task and interrupts the planner, removes the files after their exit and
// continues with the other sub-tasks. The stop reason changes if the user stops the task or quits meanwhile, then the
// planner must not continue.
func (r *Runner) DeleteSubTask(taskDir, subTaskID string) error {
	directory := key(taskDir)
	if _, err := r.locked(func() (string, error) {
		_, err := store.DeletableSubTask(r.projectsDir, directory, subTaskID)
		return "", err
	}); err != nil {
		return err
	}
	r.stopWorkersAndWait(func(dir, id string) bool { return dir == directory && id == subTaskID })
	r.stopAgentsAndWait(func(dir string) bool { return dir == directory }, "sub-task-deletion")
	r.mu.Lock()
	defer r.mu.Unlock()
	err := r.removeSubTask(directory, subTaskID)
	state, stateErr := store.ReadState(directory)
	if stateErr != nil {
		return stateErr
	}
	switch {
	case state["stopReason"] == "sub-task-deletion":
		if startErr := r.start(directory); err == nil {
			err = startErr
		}
	case r.isDriving(directory):
		r.advance(directory)
	}
	return err
}

func (r *Runner) removeSubTask(taskDir, subTaskID string) error {
	r.recordChanges(taskDir)
	if err := store.RemoveSubTask(r.projectsDir, taskDir, subTaskID); err != nil {
		return err
	}
	r.recordChanges(taskDir)
	state, err := store.ReadState(taskDir)
	if err != nil {
		return err
	}
	if state["status"] == "idle" {
		return r.finishTask(taskDir)
	}
	return nil
}

func (r *Runner) locked(action func() (string, error)) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return action()
}
