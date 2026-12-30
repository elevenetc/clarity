// Package result reads what the done sub-tasks of a task accomplished: commits from git, time from the events.
package result

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/elevenetc/clarity/cli/internal/agentlog"
	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/events"
	"github.com/elevenetc/clarity/cli/internal/git"
	"github.com/elevenetc/clarity/cli/internal/store"
)

var (
	commitHash = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
	runEnds    = []string{"run-finished", "run-failed", "run-stopped"}
	// The options undo user settings that would change the output or the counts.
	logArguments = []string{
		"log", "--no-walk=unsorted", "--ignore-missing", "--numstat", "--format=%x00%H %s",
		"--root", "--no-relative", "--no-ext-diff", "--no-show-signature",
	}
)

type Commit struct {
	Hash    string `json:"hash"`
	Subject any    `json:"subject"`
	Added   any    `json:"added"`
	Removed any    `json:"removed"`
}

type Entry struct {
	ID        string   `json:"id"`
	Title     any      `json:"title"`
	Commits   []Commit `json:"commits"`
	SpentMs   any      `json:"spentMs"`
	StartedAt any      `json:"startedAt"`
	EndedAt   any      `json:"endedAt"`
}

type TaskResults struct {
	Dir     string   `json:"dir"`
	Entries []Entry  `json:"entries"`
	Cost    *float64 `json:"cost"`
	SpentMs any      `json:"spentMs"`
}

func commitHashes(subTask doc.Doc) []string {
	hashes := []string{}
	for _, hash := range doc.Strings(doc.List(subTask, "commits")) {
		if commitHash.MatchString(hash) {
			hashes = append(hashes, hash)
		}
	}
	return hashes
}

func count(text string) float64 {
	number, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	if err != nil {
		return 0
	}
	return number
}

func parseCommit(record string) Commit {
	header, rest, _ := strings.Cut(record, "\n")
	hash, subject, _ := strings.Cut(header, " ")
	added, removed := 0.0, 0.0
	for _, line := range strings.Split(rest, "\n") {
		if line == "" {
			continue
		}
		counts := strings.Split(line, "\t")
		added += count(counts[0])
		if len(counts) > 1 {
			removed += count(counts[1])
		}
	}
	return Commit{Hash: hash, Subject: subject, Added: added, Removed: removed}
}

// readCommits needs hashes: without them git would describe HEAD.
func readCommits(sourceDir string, hashes []string) []Commit {
	if len(hashes) == 0 {
		return nil
	}
	output, err := git.Command(sourceDir, append(slices.Clone(logArguments), hashes...)...).Output()
	if err != nil {
		return nil
	}
	records := strings.Split(string(output), "\x00")
	commits := make([]Commit, 0, len(records))
	for _, record := range records[1:] {
		commits = append(commits, parseCommit(record))
	}
	return commits
}

// endsUnknownInterval: a crash is recorded at the next start, so nobody knows how long the agent worked before it.
func endsUnknownInterval(event doc.Doc) bool {
	return event["kind"] == "run-stopped" && event["reason"] == "crash"
}

// SpentMs is nil for a sub-task that was never in progress. An open period counts up to now, by default the last
// event.
func SpentMs(taskEvents []doc.Doc, subTaskID string, now *float64) any {
	end := 0.0
	if now != nil {
		end = *now
	} else if len(taskEvents) > 0 {
		end = doc.Num(taskEvents[len(taskEvents)-1], "at")
	}
	var spent *float64
	running, inProgress, stopped := false, false, false
	previousAt := 0.0
	for _, event := range append(slices.Clone(taskEvents), doc.Doc{"at": end}) {
		at := doc.Num(event, "at")
		if running && inProgress && !stopped && !endsUnknownInterval(event) {
			total := at - previousAt
			if spent != nil {
				total += *spent
			}
			spent = &total
		}
		previousAt = at
		kind := doc.Str(event, "kind")
		if kind == "run-started" {
			running = true
			stopped = doc.Contains(doc.List(event, "stoppedSubTasks"), subTaskID)
		}
		if slices.Contains(runEnds, kind) {
			running = false
		}
		if event["subTaskId"] != subTaskID {
			continue
		}
		if kind == "sub-task-stopped" {
			stopped = true
		}
		if kind == "sub-task" {
			inProgress = event["to"] == "in_progress"
		}
		if inProgress && spent == nil {
			zero := 0.0
			spent = &zero
		}
	}
	if spent == nil {
		return nil
	}
	return *spent
}

// TaskSpentMs is the time the planner or a worker ran, nil before the first run. A run still open counts up to the
// last event.
func TaskSpentMs(taskEvents []doc.Doc) any {
	var spent any
	total, startedAt, running := 0.0, 0.0, false
	for _, event := range taskEvents {
		at, kind := doc.Num(event, "at"), doc.Str(event, "kind")
		if running && (kind == "run-started" || slices.Contains(runEnds, kind)) {
			running = false
			if !endsUnknownInterval(event) {
				total += at - startedAt
			}
		}
		if kind == "run-started" {
			running, startedAt, spent = true, at, total
		}
	}
	if running {
		total += doc.Num(taskEvents[len(taskEvents)-1], "at") - startedAt
	}
	if spent == nil {
		return nil
	}
	return total
}

func ReadTaskSpentMs(taskDir string) (any, error) {
	taskEvents, err := events.ReadTask(taskDir)
	if err != nil {
		return nil, err
	}
	return TaskSpentMs(taskEvents), nil
}

func ReadSubTaskDuration(taskDir, subTaskID string, now time.Time) (any, error) {
	taskEvents, err := events.ReadTask(taskDir)
	if err != nil {
		return nil, err
	}
	at := float64(now.UnixMilli())
	return SpentMs(taskEvents, subTaskID, &at), nil
}

func periodOf(taskEvents []doc.Doc, subTaskID string) (startedAt, endedAt any) {
	for _, event := range taskEvents {
		if event["kind"] != "sub-task" || event["subTaskId"] != subTaskID {
			continue
		}
		if event["to"] == "in_progress" && startedAt == nil {
			startedAt = event["at"]
		}
		if event["to"] == "done" {
			endedAt = event["at"]
		}
	}
	if startedAt == nil {
		return nil, nil
	}
	return startedAt, endedAt
}

func Read(taskDir string) ([]Entry, error) {
	task, err := store.ReadTask(taskDir)
	if err != nil {
		return nil, err
	}
	var done []doc.Doc
	var hashes []string
	for _, subTask := range store.TaskSubTasks(task) {
		if subTask["state"] == "done" {
			done = append(done, subTask)
			hashes = append(hashes, commitHashes(subTask)...)
		}
	}
	taskEvents, err := events.ReadTask(taskDir)
	if err != nil {
		return nil, err
	}
	sourceDir, err := store.SourceDirOf(taskDir)
	if err != nil {
		return nil, err
	}
	known := readCommits(sourceDir, hashes)
	findCommit := func(hash string) Commit {
		for _, commit := range known {
			if strings.HasPrefix(commit.Hash, hash) {
				return commit
			}
		}
		return Commit{Hash: hash}
	}
	entries := []Entry{}
	for _, subTask := range done {
		id := doc.Str(subTask, "id")
		commits := []Commit{}
		for _, hash := range commitHashes(subTask) {
			commits = append(commits, findCommit(hash))
		}
		startedAt, endedAt := periodOf(taskEvents, id)
		entries = append(entries, Entry{
			ID:        id,
			Title:     subTask["title"],
			Commits:   commits,
			SpentMs:   SpentMs(taskEvents, id, nil),
			StartedAt: startedAt,
			EndedAt:   endedAt,
		})
	}
	return entries, nil
}

// ReadTasks reads one task at a time, the logs are large. Whatever cannot be read is unknown and does not hide the rest.
func ReadTasks(taskDirs []string) []TaskResults {
	results := []TaskResults{}
	for _, dir := range taskDirs {
		entries, err := Read(dir)
		if err != nil {
			entries = []Entry{}
		}
		cost, _ := agentlog.ReadCost(dir)
		spent, _ := ReadTaskSpentMs(dir)
		results = append(results, TaskResults{Dir: dir, Entries: entries, Cost: cost, SpentMs: spent})
	}
	return results
}
