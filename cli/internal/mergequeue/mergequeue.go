// Package mergequeue retries the automatic merges of tasks that wait for a clean checkout of their initial branch.
package mergequeue

import (
	"fmt"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/git"
	"github.com/elevenetc/clarity/cli/internal/store"
	"github.com/elevenetc/clarity/cli/internal/taskbranch"
)

// Interval between checks of the waiting targets. A retry checks at once.
var Interval = 2 * time.Second

type Queue struct {
	projectsDir string
	// locker serializes merges with the runner, which finishes task branches too.
	locker  sync.Locker
	mu      sync.Mutex
	targets map[string][]string
	wake    chan struct{}
	stop    chan struct{}
	done    chan struct{}
	warn    func(string)
}

func New(projectsDir string, locker sync.Locker, warn func(string)) *Queue {
	queue := &Queue{
		projectsDir: projectsDir, locker: locker, targets: map[string][]string{},
		wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}), warn: warn,
	}
	go queue.loop()
	return queue
}

func (q *Queue) loop() {
	defer close(q.done)
	ticker := time.NewTicker(Interval)
	defer ticker.Stop()
	for {
		select {
		case <-q.stop:
			return
		case <-ticker.C:
		case <-q.wake:
		}
		q.check()
	}
}

func (q *Queue) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *Queue) enqueue(source, dir string) bool {
	if slices.Contains(q.targets[source], dir) {
		return false
	}
	q.targets[source] = append(q.targets[source], dir)
	return true
}

// Sync waits for exactly the tasks of the board that wait for their target, oldest first.
func (q *Queue) Sync(projects []doc.Doc) {
	q.mu.Lock()
	defer q.mu.Unlock()
	next := map[string][]string{}
	added := false
	for _, project := range projects {
		tasks := store.ProjectTasks(project)
		for i := len(tasks) - 1; i >= 0; i-- {
			if tasks[i]["waitingForTarget"] != true {
				continue
			}
			source, dir := doc.Str(project, "path"), doc.Str(tasks[i], "dir")
			added = added || !slices.Contains(q.targets[source], dir)
			next[source] = append(next[source], dir)
		}
	}
	q.targets = next
	if added {
		q.signal()
	}
}

// Retry checks the target of a waiting task right away.
func (q *Queue) Retry(dir string) error {
	checked, err := store.CheckedTaskDir(q.projectsDir, dir)
	if err != nil {
		return err
	}
	task, err := store.ReadTask(checked)
	if err != nil {
		return err
	}
	if task["waitingForTarget"] != true {
		return nil
	}
	source, err := store.SourceDirOf(checked)
	if err != nil {
		return err
	}
	q.mu.Lock()
	q.enqueue(source, checked)
	q.mu.Unlock()
	q.signal()
	return nil
}

func (q *Queue) Waiting() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	count := 0
	for _, dirs := range q.targets {
		count += len(dirs)
	}
	return count
}

func (q *Queue) Close() {
	close(q.stop)
	<-q.done
}

func (q *Queue) check() {
	q.mu.Lock()
	targets := map[string][]string{}
	for source, dirs := range q.targets {
		targets[source] = slices.Clone(dirs)
	}
	q.mu.Unlock()
	for source, dirs := range targets {
		status, err := git.Run(source, "--no-optional-locks", "status", "--porcelain", "--untracked-files=normal")
		if err != nil {
			q.warn(fmt.Sprintf("Cannot check queued merges for %s: %v", source, err))
			continue
		}
		if status != "" {
			continue
		}
		// Finalization rechecks the checkout before each merge.
		for _, dir := range dirs {
			if !q.finish(dir) {
				q.remove(source, dir)
			}
		}
	}
}

// finish is false for a task that does not wait anymore.
func (q *Queue) finish(dir string) bool {
	q.locker.Lock()
	defer q.locker.Unlock()
	if _, err := os.Stat(dir); err != nil {
		return false
	}
	task, err := store.ReadTask(dir)
	if err != nil || task["waitingForTarget"] != true {
		return false
	}
	if err := taskbranch.Finish(dir); err != nil {
		q.warn(fmt.Sprintf("Cannot merge %s: %v", dir, err))
	}
	return true
}

func (q *Queue) remove(source, dir string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.targets[source] = slices.DeleteFunc(q.targets[source], func(other string) bool { return other == dir })
	if len(q.targets[source]) == 0 {
		delete(q.targets, source)
	}
}
