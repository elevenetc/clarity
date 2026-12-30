package store

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"sync"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/schedule"
	"github.com/elevenetc/clarity/cli/internal/spec"
)

var (
	SubTaskStates = []string{"todo", "clarify", "in_progress", "review", "done"}
	// No leading dot: the ID is also the name of the worktree directory, `..` would be the task itself.
	subTaskFile     = regexp.MustCompile(`^sub-task-([^.].*)\.json$`)
	complexities    = []string{"easy", "mid", "hard"}
	questionID      = regexp.MustCompile(`^Q\d+$`)
	ReplyKinds      = map[string][]string{"todo": {"start"}, "clarify": {"answer"}, "in_progress": {"resume"}, "review": {"approve", "changes"}}
	recheckedStates = []string{"todo", "clarify"}
)

func subTaskFiles(directory string) ([]string, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if subTaskFile.MatchString(entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

func subTaskIDOf(name string) string { return subTaskFile.FindStringSubmatch(name)[1] }

func ListSubTaskIDs(taskDir string) ([]string, error) {
	names, err := subTaskFiles(taskDir)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(names))
	for i, name := range names {
		ids[i] = subTaskIDOf(name)
	}
	return ids, nil
}

// A broken question must not hide the sub-task: the agent may still have put the questions into `note`.
func parseQuestion(question doc.Doc) doc.Doc {
	choices := []any{}
	if options, ok := question["options"].([]any); ok {
		for _, option := range options {
			if doc.IsText(option) {
				choices = append(choices, option)
			}
		}
	}
	var preset any
	if number, ok := question["default"].(float64); ok && number == math.Trunc(number) && number >= 0 && int(number) < len(choices) {
		preset = number
	}
	return doc.Doc{"id": doc.TextOr(question["id"], nil), "text": question["text"], "options": choices, "default": preset}
}

func specQuestion(id string, content *spec.Spec) doc.Doc {
	question := spec.FindQuestion(content, id)
	if question == nil {
		return doc.Doc{"id": id, "text": "Not in the spec", "options": []any{}, "default": nil}
	}
	options := []any{}
	var preset any
	for i, option := range question.Options {
		options = append(options, option.Text)
		if option.Default && preset == nil {
			preset = float64(i)
		}
	}
	return doc.Doc{"id": id, "text": question.Text, "options": options, "default": preset}
}

// Questions are IDs of spec questions. Objects with the text are from before that.
func parseQuestions(value any, readSpec func() *spec.Spec) []any {
	parsed := []any{}
	questions, ok := value.([]any)
	if !ok {
		return parsed
	}
	for _, question := range questions {
		if id, ok := question.(string); ok {
			if questionID.MatchString(id) {
				parsed = append(parsed, specQuestion(id, readSpec()))
			}
			continue
		}
		if object, ok := doc.Object(question); ok && doc.IsText(object["text"]) {
			parsed = append(parsed, parseQuestion(object))
		}
	}
	return parsed
}

func jsonOf(value any) string {
	if value == nil {
		return "undefined"
	}
	data, _ := json.Marshal(value)
	return string(data)
}

func mtimeMs(info os.FileInfo) float64 { return float64(info.ModTime().UnixNano()) / 1e6 }

func parseSubTask(directory, name string, readSpec func() *spec.Spec) (doc.Doc, error) {
	file := filepath.Join(directory, name)
	id := subTaskIDOf(name)
	value, err := doc.ReadFile(file)
	if err != nil {
		return nil, err
	}
	content, isObject := doc.Object(value)
	var rawState any
	if isObject {
		rawState = content["state"]
	}
	state, _ := rawState.(string)
	if state == "waiting" {
		state = "todo"
	}
	if !slices.Contains(SubTaskStates, state) {
		return nil, fmt.Errorf("unknown state %s", jsonOf(rawState))
	}
	info, err := os.Stat(file)
	if err != nil {
		return nil, err
	}
	subTask := doc.Copy(content)
	subTask["state"] = state
	subTask["complexity"] = nil
	if complexity, ok := content["complexity"].(string); ok && slices.Contains(complexities, complexity) {
		subTask["complexity"] = complexity
	}
	subTask["questions"] = parseQuestions(content["questions"], readSpec)
	subTask["id"] = id
	subTask["file"] = file
	subTask["worktreeDir"] = nil
	if worktree := worktreeOf(directory, id); exists(worktree) {
		subTask["worktreeDir"] = worktree
	}
	subTask["updatedAt"] = mtimeMs(info)
	return subTask, nil
}

// priorityOf mirrors `priority ?? Infinity` with NaN for values that are not numbers.
func priorityOf(subTask doc.Doc) float64 {
	switch value := subTask["priority"].(type) {
	case nil:
		return math.Inf(1)
	case float64:
		return value
	default:
		return math.NaN()
	}
}

func readSubTasks(directory string) ([]doc.Doc, []string, error) {
	names, err := subTaskFiles(directory)
	if err != nil {
		return nil, nil, err
	}
	readSpec := sync.OnceValue(func() *spec.Spec { return readSpecContent(directory) })
	subTasks := []doc.Doc{}
	problems := []string{}
	for _, name := range names {
		subTask, err := parseSubTask(directory, name, readSpec)
		if err != nil {
			problems = append(problems, name+": "+err.Error())
			continue
		}
		subTasks = append(subTasks, subTask)
	}
	sort.SliceStable(subTasks, func(i, j int) bool {
		difference := priorityOf(subTasks[i]) - priorityOf(subTasks[j])
		if difference != 0 && !math.IsNaN(difference) {
			return difference < 0
		}
		return doc.Str(subTasks[i], "id") < doc.Str(subTasks[j], "id")
	})
	return subTasks, problems, nil
}

func replies(state doc.Doc) []doc.Doc { return doc.Objects(doc.List(state, "replies")) }

// A reply of a kind that the current state does not accept is already processed, even if an interrupted run put it back
// into the queue. The agent does not have to change the file of a resumed sub-task. `at` has no fractions: an unrounded
// modification time would sort after a reply sent later in the same millisecond.
func isReplyPending(state doc.Doc, subTask doc.Doc) bool {
	accepted := ReplyKinds[doc.Str(subTask, "state")]
	for _, reply := range replies(state) {
		kind := doc.Str(reply, "kind")
		if reply["subTaskId"] != subTask["id"] || !slices.Contains(accepted, kind) {
			continue
		}
		status := reply["status"]
		if kind == "resume" {
			if status == "queued" && state["status"] == "running" {
				return true
			}
			continue
		}
		if status == "queued" || (status == "sent" && doc.Num(reply, "at") >= math.Floor(doc.Num(subTask, "updatedAt"))) {
			return true
		}
	}
	return false
}

func isStopped(state doc.Doc, subTask doc.Doc) bool {
	return subTask["state"] == "in_progress" &&
		(state["status"] != "running" || doc.Contains(doc.List(state, "stoppedSubTasks"), doc.Str(subTask, "id")))
}

// A recheck ends with the first change of a sub-task that it does not touch itself.
func isRechecking(state doc.Doc, subTasks []doc.Doc) bool {
	var recheck doc.Doc
	for _, reply := range replies(state) {
		if reply["kind"] == "clarify-again" && reply["status"] != "handled" {
			recheck = reply
		}
	}
	if recheck == nil {
		return false
	}
	at := doc.Num(recheck, "at")
	for _, subTask := range subTasks {
		if !slices.Contains(recheckedStates, doc.Str(subTask, "state")) && doc.Num(subTask, "updatedAt") > at {
			return false
		}
	}
	return true
}

// StartDecisions is the user's last word on each sub-task: implement it, or leave it in todo. An answer leaves it in
// todo, because it may change other sub-tasks: the user starts it after checking the board.
func StartDecisions(state doc.Doc) map[string]any {
	decisions := map[string]any{}
	for _, reply := range replies(state) {
		start, ok := reply["start"]
		if reply["kind"] == "start" {
			start, ok = true, true
		}
		if ok {
			decisions[doc.Str(reply, "subTaskId")] = start
		}
	}
	return decisions
}

func isStarted(decisions map[string]any, state doc.Doc, subTaskID string) any {
	if decision := decisions[subTaskID]; decision != nil {
		return decision
	}
	return state["auto"] != false
}

func AllDone(subTasks []doc.Doc, problems []string) bool {
	if len(subTasks) == 0 || len(problems) > 0 {
		return false
	}
	for _, subTask := range subTasks {
		if subTask["state"] != "done" {
			return false
		}
	}
	return true
}

func TaskSubTasks(task doc.Doc) []doc.Doc { return task["subTasks"].([]doc.Doc) }
func TaskProblems(task doc.Doc) []string  { return task["problems"].([]string) }

// IsSpecPhase matches `isSpecPhase` in `renderer/app.js`: the agent writes the spec before the first sub-task and
// while it clarifies again.
func IsSpecPhase(task doc.Doc) bool {
	return len(TaskSubTasks(task)) == 0 || task["rechecking"] == true
}

func ReadTask(taskDir string) (doc.Doc, error) {
	state, err := ReadState(taskDir)
	if err != nil {
		return nil, err
	}
	subTasks, problems, err := readSubTasks(taskDir)
	if err != nil {
		return nil, err
	}
	times, _ := doc.Object(state["subTaskCreatedAt"])
	ready := doc.Truthy(state["taskBranch"]) && !doc.Truthy(state["branchFinalized"]) && state["status"] == "idle" &&
		AllDone(subTasks, problems)
	// Older versions recorded a dirty target only as a merge error.
	waitingForTarget := ready && !doc.Truthy(state["featureBranch"]) && state["requireReview"] == false
	if waitingForTarget && !doc.Truthy(state["queuedMergeTip"]) {
		mergeError := doc.Str(state, "mergeError")
		waitingForTarget = false
		if mergeError != "" {
			sourceDir, err := SourceDirOf(taskDir)
			if err != nil {
				return nil, err
			}
			waitingForTarget = mergeError == "Resolve uncommitted changes in "+sourceDir+" before finishing the task."
		}
	}

	task := doc.Copy(state)
	task["taskWorktreeDir"] = nil
	if worktree := TaskWorktreeOf(taskDir, state["taskBranch"]); doc.Truthy(state["taskBranch"]) && exists(worktree) {
		task["taskWorktreeDir"] = worktree
	}
	task["waitingForTarget"] = waitingForTarget
	task["awaitingReview"] = ready && !waitingForTarget
	if waitingForTarget {
		task["mergeError"] = nil
	}
	if title := readSavedTitle(taskDir); title != "" {
		task["title"] = title
	}
	task["dir"] = taskDir
	task["problems"] = problems
	task["rechecking"] = isRechecking(state, subTasks)
	decisions := StartDecisions(state)
	for _, subTask := range subTasks {
		id := doc.Str(subTask, "id")
		replyPending := isReplyPending(state, subTask)
		createdAt, ok := times[id]
		if !ok {
			createdAt = nil
		}
		subTask["createdAt"] = createdAt
		subTask["replyPending"] = replyPending
		subTask["started"] = isStarted(decisions, state, id)
		subTask["stopped"] = !replyPending && isStopped(state, subTask)
	}
	task["subTasks"] = subTasks
	task["problems"] = append(problems, blockingProblems(task)...)
	return task, nil
}

// blockingProblems are missing dependencies and cycles that keep a sub-task from ever starting.
func blockingProblems(task doc.Doc) []string {
	states := map[string]string{}
	for _, subTask := range TaskSubTasks(task) {
		states[doc.Str(subTask, "id")] = doc.Str(subTask, "state")
	}
	texts := []string{}
	for _, problem := range schedule.Problems(schedule.SubTasksOf(task)) {
		if problem.Kind != schedule.UnknownExclusive && states[problem.SubTask] != "done" {
			texts = append(texts, "Sub-task "+problem.String()+".")
		}
	}
	return texts
}
