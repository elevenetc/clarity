package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/elevenetc/clarity/cli/internal/doc"
)

var (
	kindsWithoutText = []string{"start", "approve", "resume"}
	// ResumableStopReasons resume a task at the next start of its owner.
	ResumableStopReasons = []string{"app-quit", "crash", "restart", "sub-task-deletion"}
)

type Reply struct {
	SubTaskID string `json:"subTaskId"`
	Kind      string `json:"kind"`
	Text      string `json:"text"`
}

func findSubTask(taskDir, subTaskID string) (doc.Doc, error) {
	task, err := ReadTask(taskDir)
	if err != nil {
		return nil, err
	}
	for _, subTask := range TaskSubTasks(task) {
		if subTask["id"] == subTaskID {
			return subTask, nil
		}
	}
	return nil, fmt.Errorf("Unknown sub-task: %s", subTaskID)
}

func readJSON(file string) (doc.Doc, error) { return doc.ReadObject(file) }

// DescribeSubTask changes only the description of a todo sub-task without a pending reply.
func DescribeSubTask(taskDir, subTaskID, description string) error {
	text, err := ParseDescription(description)
	if err != nil {
		return err
	}
	subTask, err := findSubTask(taskDir, subTaskID)
	if err != nil {
		return err
	}
	if subTask["state"] != "todo" {
		return errors.New("Sub-task is not in To do anymore")
	}
	if subTask["replyPending"] == true {
		return errors.New("Previous reply is not processed yet")
	}
	file := doc.Str(subTask, "file")
	content, err := readJSON(file)
	if err != nil {
		return err
	}
	content["description"] = text
	return writeJSON(file, content)
}

func AddReply(taskDir string, reply Reply, now float64) (doc.Doc, error) {
	subTask, err := findSubTask(taskDir, reply.SubTaskID)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(ReplyKinds[doc.Str(subTask, "state")], reply.Kind) {
		return nil, errors.New("Sub-task does not need this reply anymore")
	}
	if subTask["replyPending"] == true {
		return nil, errors.New("Previous reply is not processed yet")
	}
	if reply.Kind == "resume" && subTask["stopped"] != true {
		return nil, errors.New("Sub-task is not stopped")
	}
	message := strings.TrimSpace(reply.Text)
	if !slices.Contains(kindsWithoutText, reply.Kind) && message == "" {
		return nil, errors.New("Reply is empty")
	}
	entry := doc.Doc{"subTaskId": reply.SubTaskID, "kind": reply.Kind, "text": message, "at": now, "status": "queued"}
	if reply.Kind == "answer" {
		entry["start"] = false
	}
	return UpdateState(taskDir, func(state doc.Doc) doc.Doc {
		stopped := stoppedSubTasks(state)
		if reply.Kind == "resume" {
			stopped = without(stopped, reply.SubTaskID)
		}
		return doc.Doc{"replies": append(slices.Clone(doc.List(state, "replies")), entry), "stoppedSubTasks": stopped}
	})
}

func stoppedSubTasks(state doc.Doc) []any {
	if list := doc.List(state, "stoppedSubTasks"); list != nil {
		return list
	}
	return []any{}
}

func without(list []any, ids ...string) []any {
	result := []any{}
	for _, value := range list {
		if id, ok := value.(string); !ok || !slices.Contains(ids, id) {
			result = append(result, value)
		}
	}
	return result
}

func withHandledReplies(replies []any, ids []string) []any {
	result := []any{}
	for _, value := range replies {
		reply, ok := doc.Object(value)
		if id, isText := reply["subTaskId"].(string); ok && isText && slices.Contains(ids, id) {
			handled := doc.Copy(reply)
			handled["status"] = "handled"
			value = handled
		}
		result = append(result, value)
	}
	return result
}

func MoveReplies(replies []any, from, to string) []any {
	result := []any{}
	for _, value := range replies {
		if reply, ok := doc.Object(value); ok && reply["status"] == from {
			moved := doc.Copy(reply)
			moved["status"] = to
			value = moved
		}
		result = append(result, value)
	}
	return result
}

// MarkStopped settles the replies of the sub-tasks: delivering them again would contradict the stop.
func MarkStopped(taskDir string, ids []string) (doc.Doc, error) {
	return UpdateState(taskDir, func(state doc.Doc) doc.Doc {
		return doc.Doc{
			"stoppedSubTasks": union(stoppedSubTasks(state), ids),
			"replies":         withHandledReplies(doc.List(state, "replies"), ids),
		}
	})
}

func idsOf(subTasks []doc.Doc, keep func(doc.Doc) bool) []string {
	ids := []string{}
	for _, subTask := range subTasks {
		if keep(subTask) {
			ids = append(ids, doc.Str(subTask, "id"))
		}
	}
	return ids
}

func inProgress(subTask doc.Doc) bool { return subTask["state"] == "in_progress" }

func MarkAllStopped(taskDir string) (doc.Doc, error) {
	task, err := ReadTask(taskDir)
	if err != nil {
		return nil, err
	}
	return MarkStopped(taskDir, idsOf(TaskSubTasks(task), inProgress))
}

func ResumeAllStopped(taskDir string) (doc.Doc, error) {
	return SetState(taskDir, doc.Doc{"stoppedSubTasks": []any{}})
}

// StillStopped drops the marks of sub-tasks that left in progress.
func StillStopped(taskDir string) ([]string, error) {
	task, err := ReadTask(taskDir)
	if err != nil {
		return nil, err
	}
	moved := idsOf(TaskSubTasks(task), func(subTask doc.Doc) bool { return !inProgress(subTask) })
	return doc.Strings(without(stoppedSubTasks(task), moved...)), nil
}

func withDependents(subTasks []doc.Doc, ids []string) []string {
	dependents := idsOf(subTasks, func(subTask doc.Doc) bool {
		dependsOn, _ := subTask["dependsOn"].([]any)
		return !slices.Contains(ids, doc.Str(subTask, "id")) &&
			slices.ContainsFunc(ids, func(other string) bool { return doc.Contains(dependsOn, other) })
	})
	if len(dependents) == 0 {
		return ids
	}
	return withDependents(subTasks, append(slices.Clone(ids), dependents...))
}

// HasWorkLeft is true if a sub-task can move without the stopped ones and without the user.
func HasWorkLeft(taskDir string) (bool, error) {
	task, err := ReadTask(taskDir)
	if err != nil {
		return false, err
	}
	subTasks := TaskSubTasks(task)
	if task["rechecking"] == true || slices.ContainsFunc(subTasks, func(subTask doc.Doc) bool { return subTask["replyPending"] == true }) {
		return true, nil
	}
	held := idsOf(subTasks, func(subTask doc.Doc) bool {
		return subTask["stopped"] == true || slices.Contains([]any{"clarify", "review"}, subTask["state"])
	})
	blocked := withDependents(subTasks, held)
	return slices.ContainsFunc(subTasks, func(subTask doc.Doc) bool {
		return !slices.Contains(blocked, doc.Str(subTask, "id")) &&
			(inProgress(subTask) || (subTask["state"] == "todo" && doc.Truthy(subTask["started"])))
	}), nil
}

func StartAll(taskDir string) (doc.Doc, error) {
	task, err := ReadTask(taskDir)
	if err != nil {
		return nil, err
	}
	startable := idsOf(TaskSubTasks(task), func(subTask doc.Doc) bool {
		return subTask["state"] == "todo" && subTask["replyPending"] != true
	})
	for _, id := range startable {
		if _, err := AddReply(taskDir, Reply{SubTaskID: id, Kind: "start"}, NowMs()); err != nil {
			return nil, err
		}
	}
	return SetState(taskDir, doc.Doc{"auto": true})
}

// RequestClarification queues one request to clarify the task again.
func RequestClarification(taskDir string, now float64) (doc.Doc, error) {
	task, err := ReadTask(taskDir)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(TaskSubTasks(task), func(subTask doc.Doc) bool {
		return slices.Contains(recheckedStates, doc.Str(subTask, "state"))
	}) {
		return nil, errors.New("No sub-task to clarify again")
	}
	return UpdateState(taskDir, func(state doc.Doc) doc.Doc {
		for _, reply := range replies(state) {
			if reply["kind"] == "clarify-again" && reply["status"] == "queued" {
				return doc.Doc{}
			}
		}
		request := doc.Doc{"kind": "clarify-again", "at": now, "status": "queued"}
		return doc.Doc{"replies": append(slices.Clone(doc.List(state, "replies")), request)}
	})
}

// RecordNewSubTasks records the first seen modification time of new sub-task files. The birth time of the file is
// useless, agents replace files. Unlike the current time, it is never later than `updatedAt`.
func RecordNewSubTasks(taskDir string, knownIDs []string) error {
	state, err := ReadState(taskDir)
	if err != nil {
		return err
	}
	times, _ := doc.Object(state["subTaskCreatedAt"])
	names, err := subTaskFiles(taskDir)
	if err != nil {
		return err
	}
	next := doc.Copy(times)
	added := false
	for _, name := range names {
		id := subTaskIDOf(name)
		if _, known := times[id]; known || slices.Contains(knownIDs, id) {
			continue
		}
		info, err := os.Stat(filepath.Join(taskDir, name))
		if err != nil {
			return err
		}
		next[id] = mtimeMs(info)
		added = true
	}
	if !added {
		return nil
	}
	_, err = SetState(taskDir, doc.Doc{"subTaskCreatedAt": next})
	return err
}

// RecoverInterrupted marks the projects and tasks that were running when their owner died, and returns the tasks to
// resume: those stopped by quitting or crashing, not by the user.
func RecoverInterrupted(projectsDir string) ([]string, error) {
	return RecoverInterruptedExcept(projectsDir, func(string) bool { return false })
}

// RecoverInterruptedExcept leaves the projects and tasks alone that a living process still runs.
func RecoverInterruptedExcept(projectsDir string, isRunning func(dir string) bool) ([]string, error) {
	projects, err := ListProjects(projectsDir)
	if err != nil {
		return nil, err
	}
	var tasks []doc.Doc
	for _, project := range projects {
		if project["specStatus"] == "running" && !isRunning(doc.Str(project, "dir")) {
			if _, err := SetState(doc.Str(project, "dir"), doc.Doc{"specStatus": "interrupted"}); err != nil {
				return nil, err
			}
		}
		tasks = append(tasks, ProjectTasks(project)...)
	}
	for _, task := range tasks {
		if task["status"] != "running" || isRunning(doc.Str(task, "dir")) {
			continue
		}
		_, err := UpdateState(doc.Str(task, "dir"), func(state doc.Doc) doc.Doc {
			reason := state["stopReason"]
			if reason == nil {
				reason = "crash"
			}
			return doc.Doc{"status": "interrupted", "stopReason": reason, "replies": MoveReplies(doc.List(state, "replies"), "sent", "queued")}
		})
		if err != nil {
			return nil, err
		}
	}
	resumed := []string{}
	for _, task := range tasks {
		dir := doc.Str(task, "dir")
		if isRunning(dir) {
			continue
		}
		state, err := ReadState(dir)
		if err != nil {
			return nil, err
		}
		if reason, _ := state["stopReason"].(string); state["status"] == "interrupted" && slices.Contains(ResumableStopReasons, reason) {
			resumed = append(resumed, dir)
		}
	}
	return resumed, nil
}
