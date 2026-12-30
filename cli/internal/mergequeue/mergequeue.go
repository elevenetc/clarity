// Package mergequeue retries the automatic merges of tasks that wait for a clean checkout of their initial branch.
//
// A checkout turns clean only when a dirty path or the repository changes: committing, stashing, checking out or
// resetting writes the index and logs/HEAD, discarding an edit writes the file. So the queue watches the git directory
// and the dirty paths of each waiting checkout, checks again shortly after a change, and polls slowly in case it missed
// one, for example a file deep in an untracked directory.
package mergequeue

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/git"
	"github.com/elevenetc/clarity/cli/internal/store"
	"github.com/elevenetc/clarity/cli/internal/taskbranch"
)

var (
	// Interval between checks of the waiting targets without any change seen.
	Interval = 5 * time.Second
	// Debounce groups the changes of one git command or one save into a single check.
	Debounce = 300 * time.Millisecond
	// MaxWatchedPaths bounds the dirty paths watched per checkout, the poll covers the rest.
	MaxWatchedPaths = 200
)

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

	// Only the loop goroutine touches the watches.
	watcher *fsnotify.Watcher
	watched map[string][]string
	counts  map[string]int
}

func New(projectsDir string, locker sync.Locker, warn func(string)) *Queue {
	queue := &Queue{
		projectsDir: projectsDir, locker: locker, targets: map[string][]string{},
		wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}), warn: warn,
		watched: map[string][]string{}, counts: map[string]int{},
	}
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		warn(fmt.Sprintf("Cannot watch checkouts, checking every %s: %v", Interval, err))
	} else {
		queue.watcher = watcher
	}
	go queue.loop()
	return queue
}

func (q *Queue) loop() {
	defer close(q.done)
	ticker := time.NewTicker(Interval)
	defer ticker.Stop()
	debounce := time.NewTimer(time.Hour)
	debounce.Stop()
	var changes <-chan fsnotify.Event
	var failures <-chan error
	if q.watcher != nil {
		defer q.watcher.Close()
		changes, failures = q.watcher.Events, q.watcher.Errors
	}
	for {
		select {
		case <-q.stop:
			return
		case <-changes:
			debounce.Reset(Debounce)
			continue
		case err := <-failures:
			q.warn(fmt.Sprintf("Cannot watch a checkout: %v", err))
			continue
		case <-ticker.C:
		case <-q.wake:
		case <-debounce.C:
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

// Trigger merges a waiting task right away for the user and reports whether it merged. Otherwise the task stays queued.
func (q *Queue) Trigger(dir string) (bool, error) {
	checked, err := store.CheckedTaskDir(q.projectsDir, dir)
	if err != nil {
		return false, err
	}
	source, err := store.SourceDirOf(checked)
	if err != nil {
		return false, err
	}
	q.locker.Lock()
	merged, err := taskbranch.Trigger(checked)
	q.locker.Unlock()
	if err != nil || merged {
		return merged, err
	}
	q.mu.Lock()
	q.enqueue(source, checked)
	q.mu.Unlock()
	q.signal()
	return false, nil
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

// Watched lists the paths watched for the checkout.
func (q *Queue) Watched(source string) []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return slices.Clone(q.watched[source])
}

func (q *Queue) hasTarget(source string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.targets[source]) > 0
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
	for source := range q.snapshotWatched() {
		if _, waiting := targets[source]; !waiting {
			q.watch(source, nil)
		}
	}
	for source, dirs := range targets {
		status, err := git.Run(source, "--no-optional-locks", "status", "--porcelain", "-z", "--untracked-files=normal")
		if err != nil {
			q.warn(fmt.Sprintf("Cannot check queued merges for %s: %v", source, err))
			continue
		}
		if status != "" {
			q.watch(source, q.pathsToWatch(source, DirtyPaths(status)))
			continue
		}
		// Finalization rechecks the checkout before each merge.
		for _, dir := range dirs {
			if !q.finish(dir) {
				q.remove(source, dir)
			}
		}
		// A busy repository, such as one in the middle of a merge, is clean but waits for its git directory.
		if q.hasTarget(source) {
			q.watch(source, q.pathsToWatch(source, nil))
		} else {
			q.watch(source, nil)
		}
	}
}

func (q *Queue) snapshotWatched() map[string][]string {
	q.mu.Lock()
	defer q.mu.Unlock()
	copied := map[string][]string{}
	for source, paths := range q.watched {
		copied[source] = paths
	}
	return copied
}

// DirtyPaths reads `git status --porcelain -z`: the path of each entry, without the original path of a rename.
func DirtyPaths(status string) []string {
	var paths []string
	fields := strings.Split(strings.TrimSuffix(status, "\x00"), "\x00")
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

// existing is the path itself, or the closest directory above it that exists, for a deleted file.
func existing(path, root string) string {
	for current := path; ; current = filepath.Dir(current) {
		if _, err := os.Lstat(current); err == nil {
			return current
		}
		if current == root || filepath.Dir(current) == current {
			return root
		}
	}
}

func (q *Queue) pathsToWatch(source string, dirty []string) []string {
	output, err := git.Run(source, "rev-parse", "--absolute-git-dir", "--show-toplevel")
	lines := strings.Split(output, "\n")
	if err != nil || len(lines) != 2 {
		return nil
	}
	gitDir, top := lines[0], lines[1]
	paths := []string{gitDir}
	for _, file := range []string{filepath.Join(gitDir, "index"), filepath.Join(gitDir, "logs", "HEAD")} {
		if _, err := os.Stat(file); err == nil {
			paths = append(paths, file)
		}
	}
	for _, path := range dirty {
		if len(paths) >= MaxWatchedPaths {
			break
		}
		watched := existing(filepath.Join(top, filepath.FromSlash(strings.TrimSuffix(path, "/"))), top)
		if !slices.Contains(paths, watched) {
			paths = append(paths, watched)
		}
	}
	return paths
}

// watch replaces the watched paths of the checkout. Paths shared with another checkout stay watched for it.
func (q *Queue) watch(source string, paths []string) {
	if q.watcher == nil {
		return
	}
	q.mu.Lock()
	previous := q.watched[source]
	q.mu.Unlock()
	watched := []string{}
	for _, path := range paths {
		if slices.Contains(previous, path) {
			watched = append(watched, path)
			continue
		}
		if q.counts[path] == 0 {
			if err := q.watcher.Add(path); err != nil {
				continue
			}
		}
		q.counts[path]++
		watched = append(watched, path)
	}
	for _, path := range previous {
		if slices.Contains(watched, path) {
			continue
		}
		if q.counts[path]--; q.counts[path] <= 0 {
			delete(q.counts, path)
			q.watcher.Remove(path)
		}
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(watched) == 0 {
		delete(q.watched, source)
	} else {
		q.watched[source] = watched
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
