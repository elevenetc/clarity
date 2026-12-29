// Package events records the events of a task in events.jsonl and reads them.
package events

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/store"
)

func File(taskDir string) string { return filepath.Join(taskDir, "events.jsonl") }

// ReadRecorded skips broken lines and events without a kind or a time.
func ReadRecorded(taskDir string) ([]doc.Doc, error) {
	data, err := os.ReadFile(File(taskDir))
	if errors.Is(err, os.ErrNotExist) {
		return []doc.Doc{}, nil
	}
	if err != nil {
		return nil, err
	}
	events := []doc.Doc{}
	for _, line := range strings.Split(string(data), "\n") {
		value, err := doc.Parse([]byte(line))
		if err != nil {
			continue
		}
		event, ok := doc.Object(value)
		if ok && doc.Truthy(event["kind"]) && doc.IsFinite(event["at"]) {
			events = append(events, event)
		}
	}
	return events, nil
}

// parseTime is nil for an invalid time, which JSON.stringify writes for NaN.
func parseTime(text string) any {
	at, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		return nil
	}
	return float64(at.UnixMilli())
}

// ReadTask has the creation of the task, the replies of the user and the recorded events, sorted by time.
func ReadTask(taskDir string) ([]doc.Doc, error) {
	state, err := store.ReadState(taskDir)
	if err != nil {
		return nil, err
	}
	recorded, err := ReadRecorded(taskDir)
	if err != nil {
		return nil, err
	}
	events := []doc.Doc{{"at": parseTime(doc.Str(state, "createdAt")), "kind": "created"}}
	for _, reply := range doc.Objects(doc.List(state, "replies")) {
		event := doc.Doc{"at": reply["at"], "kind": "reply", "reply": reply["kind"]}
		for _, key := range []string{"subTaskId", "text"} {
			if value, ok := reply[key]; ok {
				event[key] = value
			}
		}
		events = append(events, event)
	}
	events = append(events, recorded...)
	sort.SliceStable(events, func(i, j int) bool { return doc.Num(events[i], "at") < doc.Num(events[j], "at") })
	return events, nil
}

// Record appends the event, at the current time unless it has one.
func Record(taskDir string, event doc.Doc) error {
	line := doc.Copy(event)
	if _, ok := line["at"]; !ok {
		line["at"] = store.NowMs()
	}
	data, err := doc.MarshalLine(line)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(File(taskDir), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o666)
	if err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

// modifiedAt drops the fractions: an unrounded mtime would sort after an event recorded later in the same millisecond.
func modifiedAt(info os.FileInfo) float64 {
	return math.Floor(float64(info.ModTime().UnixNano()) / 1e6)
}

func lastIndex(events []doc.Doc, kind string) int {
	for i := len(events) - 1; i >= 0; i-- {
		if events[i]["kind"] == kind {
			return i
		}
	}
	return -1
}

func subTaskChanges(taskDir string, recorded []doc.Doc, subTasks []doc.Doc) []doc.Doc {
	known := map[string]doc.Doc{}
	var order []string
	for _, event := range recorded {
		if event["kind"] != "sub-task" {
			continue
		}
		id := doc.Str(event, "subTaskId")
		if _, seen := known[id]; !seen {
			order = append(order, id)
		}
		known[id] = event
	}
	lastState := func(id string) any {
		if event, ok := known[id]; ok && event["to"] != nil {
			return event["to"]
		}
		return nil
	}
	changes := []doc.Doc{}
	for _, subTask := range subTasks {
		id := doc.Str(subTask, "id")
		if subTask["state"] == lastState(id) {
			continue
		}
		change := doc.Doc{
			"at": math.Floor(doc.Num(subTask, "updatedAt")), "kind": "sub-task", "subTaskId": id,
			"from": lastState(id), "to": subTask["state"],
		}
		if title, ok := subTask["title"]; ok {
			change["title"] = title
		}
		changes = append(changes, change)
	}
	for _, id := range order {
		event := known[id]
		if !doc.Truthy(event["to"]) || exists(filepath.Join(taskDir, "sub-task-"+id+".json")) {
			continue
		}
		removed := doc.Doc{"at": store.NowMs(), "kind": "sub-task", "subTaskId": event["subTaskId"], "from": event["to"], "to": nil}
		if title, ok := event["title"]; ok {
			removed["title"] = title
		}
		changes = append(changes, removed)
	}
	return changes
}

func exists(file string) bool {
	_, err := os.Stat(file)
	return err == nil
}

func allDoneEvents(recorded, changes []doc.Doc, task doc.Doc) []doc.Doc {
	if len(changes) == 0 || !store.AllDone(store.TaskSubTasks(task), store.TaskProblems(task)) {
		return nil
	}
	lastAllDone := lastIndex(recorded, "all-done")
	reopened := false
	for _, event := range append(slices.Clone(recorded[lastAllDone+1:]), changes...) {
		if doc.Truthy(event["to"]) && event["to"] != "done" {
			reopened = true
		}
	}
	if lastAllDone >= 0 && !reopened {
		return nil
	}
	at := math.Inf(-1)
	for _, change := range changes {
		at = math.Max(at, doc.Num(change, "at"))
	}
	return []doc.Doc{{"at": at, "kind": "all-done"}}
}

// SpecWriting is recorded when a run starts in the spec phase. It says nothing about the spec file, which the other
// spec changes describe.
const SpecWriting = "writing"

func withoutSpecWriting(events []doc.Doc) []doc.Doc {
	return slices.DeleteFunc(slices.Clone(events), func(event doc.Doc) bool {
		return event["kind"] == "spec" && event["change"] == SpecWriting
	})
}

func specEvents(taskDir string, recorded []doc.Doc, task doc.Doc) []doc.Doc {
	recorded = withoutSpecWriting(recorded)
	file := store.ExistingSpecOf(taskDir)
	if file == "" {
		return nil
	}
	info, err := os.Stat(file)
	if err != nil {
		return nil
	}
	at := modifiedAt(info)
	if lastIndex(recorded, "spec") < 0 {
		return []doc.Doc{{"at": at, "kind": "spec", "change": "written"}}
	}
	lastStart := lastIndex(recorded, "run-started")
	if lastStart < 0 || at < doc.Num(recorded[lastStart], "at") || lastIndex(recorded[lastStart:], "spec") >= 0 {
		return nil
	}
	change := "updated"
	for _, reply := range doc.Objects(doc.List(task, "replies")) {
		if reply["kind"] == "clarify-again" && reply["status"] == "sent" {
			change = "rechecked"
		}
	}
	return []doc.Doc{{"at": at, "kind": "spec", "change": change}}
}

// RecordChanges records the spec, the moves of sub-tasks and the completion of the task since the last call.
func RecordChanges(taskDir string) error {
	recorded, err := ReadRecorded(taskDir)
	if err != nil {
		return err
	}
	task, err := store.ReadTask(taskDir)
	if err != nil {
		return err
	}
	changes := subTaskChanges(taskDir, recorded, store.TaskSubTasks(task))
	all := append(append(specEvents(taskDir, recorded, task), changes...), allDoneEvents(recorded, changes, task)...)
	for _, event := range all {
		if err := Record(taskDir, event); err != nil {
			return err
		}
	}
	return nil
}
