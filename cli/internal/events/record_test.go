package events_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/events"
	"github.com/elevenetc/clarity/cli/internal/fixture"
	"github.com/elevenetc/clarity/cli/internal/store"
)

func writeAt(t *testing.T, file, text string, at float64) {
	t.Helper()
	fixture.WriteFile(t, file, text)
	fixture.SetModified(t, file, fixture.Millis(at))
}

func writeSubTask(t *testing.T, taskDir, id, state string, at float64) {
	t.Helper()
	writeAt(t, filepath.Join(taskDir, "sub-task-"+id+".json"), `{"title": "Add `+id+`", "state": "`+state+`"}`, at)
}

func writeSpec(t *testing.T, taskDir string, at float64) {
	t.Helper()
	writeAt(t, store.SpecOf(taskDir), `{"title": "Echo service"}`, at)
}

func record(t *testing.T, taskDir string) {
	t.Helper()
	fixture.Must(t, events.RecordChanges(taskDir))
}

func recordEvent(t *testing.T, taskDir string, event doc.Doc) {
	t.Helper()
	fixture.Must(t, events.Record(taskDir, event))
}

func eventsOf(t *testing.T, taskDir, kind string) []doc.Doc {
	t.Helper()
	matching := []doc.Doc{}
	for _, event := range readTask(t, taskDir) {
		if event["kind"] == kind {
			matching = append(matching, event)
		}
	}
	return matching
}

func transitions(t *testing.T, taskDir string) [][]any {
	result := [][]any{}
	for _, event := range eventsOf(t, taskDir, "sub-task") {
		result = append(result, []any{event["subTaskId"], event["from"], event["to"]})
	}
	return result
}

func specChanges(t *testing.T, taskDir string) []any {
	result := []any{}
	for _, event := range eventsOf(t, taskDir, "spec") {
		result = append(result, event["change"])
	}
	return result
}

func equal(t *testing.T, actual, expected any) {
	t.Helper()
	if !reflect.DeepEqual(actual, expected) {
		t.Fatalf("got %#v, want %#v", actual, expected)
	}
}

func removeSubTask(t *testing.T, taskDir, id string) {
	fixture.Must(t, os.Remove(filepath.Join(taskDir, "sub-task-"+id+".json")))
}

func TestRecordedEventGetsTheCurrentTimeUnlessItHasOne(t *testing.T) {
	taskDir := newTask(t, nil)
	before := store.NowMs()
	recordEvent(t, taskDir, doc.Doc{"kind": "run-started", "resumed": false})
	recordEvent(t, taskDir, doc.Doc{"kind": "run-finished", "at": createdMs + 1})
	recorded, err := events.ReadRecorded(taskDir)
	fixture.Must(t, err)
	if at := doc.Num(recorded[0], "at"); at < before || at > store.NowMs() {
		t.Fatalf("at %v", at)
	}
	equal(t, recorded[1], doc.Doc{"kind": "run-finished", "at": createdMs + 1})
}

func TestSubTaskIsRecordedWhenAddedMovedAndRemovedWithTheTimeOfItsFile(t *testing.T) {
	taskDir := newTask(t, nil)
	writeSubTask(t, taskDir, "echo", "todo", createdMs+1000)
	record(t, taskDir)
	writeSubTask(t, taskDir, "echo", "in_progress", createdMs+2000)
	record(t, taskDir)
	writeSubTask(t, taskDir, "echo", "in_progress", createdMs+3000)
	record(t, taskDir)
	removeSubTask(t, taskDir, "echo")
	record(t, taskDir)
	record(t, taskDir)

	changes := eventsOf(t, taskDir, "sub-task")
	equal(t, len(changes), 3)
	common := func(at any, from, to any) doc.Doc {
		return doc.Doc{"at": at, "kind": "sub-task", "subTaskId": "echo", "title": "Add echo", "from": from, "to": to}
	}
	equal(t, changes[0], common(createdMs+1000, nil, "todo"))
	equal(t, changes[1], common(createdMs+2000, "todo", "in_progress"))
	changes[2]["at"] = nil
	equal(t, changes[2], common(nil, "in_progress", nil))
}

func TestLastKnownStateFollowsTheOrderOfRecordingNotTheTimeOfTheFile(t *testing.T) {
	taskDir := newTask(t, nil)
	writeSubTask(t, taskDir, "echo", "todo", createdMs+2000)
	record(t, taskDir)
	writeSubTask(t, taskDir, "echo", "done", createdMs+1000)
	record(t, taskDir)
	record(t, taskDir)
	equal(t, len(eventsOf(t, taskDir, "sub-task")), 2)
}

func TestInvalidSubTaskFileIsIgnoredUntilItIsValid(t *testing.T) {
	taskDir := newTask(t, nil)
	writeSubTask(t, taskDir, "echo", "todo", createdMs+1000)
	record(t, taskDir)
	fixture.WriteFile(t, filepath.Join(taskDir, "sub-task-echo.json"), `{"state": "do`)
	record(t, taskDir)
	equal(t, transitions(t, taskDir), [][]any{{"echo", nil, "todo"}})
	writeSubTask(t, taskDir, "echo", "done", createdMs+2000)
	record(t, taskDir)
	equal(t, transitions(t, taskDir), [][]any{{"echo", nil, "todo"}, {"echo", "todo", "done"}})
}

func TestAllDoneIsRecordedOnceAfterTheLastSubTaskAndAgainAfterNewWork(t *testing.T) {
	taskDir := newTask(t, nil)
	record(t, taskDir)
	writeSubTask(t, taskDir, "echo", "done", createdMs+1000)
	writeSubTask(t, taskDir, "health", "todo", createdMs+1000)
	record(t, taskDir)
	equal(t, len(eventsOf(t, taskDir, "all-done")), 0)

	writeSubTask(t, taskDir, "health", "done", createdMs+2000)
	record(t, taskDir)
	record(t, taskDir)
	all := readTask(t, taskDir)
	equal(t, all[len(all)-1], doc.Doc{"at": createdMs + 2000, "kind": "all-done"})
	equal(t, len(eventsOf(t, taskDir, "all-done")), 1)

	removeSubTask(t, taskDir, "health")
	record(t, taskDir)
	equal(t, len(eventsOf(t, taskDir, "all-done")), 1)

	writeSubTask(t, taskDir, "metrics", "todo", createdMs+3000)
	record(t, taskDir)
	writeSubTask(t, taskDir, "metrics", "done", createdMs+4000)
	record(t, taskDir)
	equal(t, len(eventsOf(t, taskDir, "all-done")), 2)
}

func TestAllDoneWaitsForInvalidSubTaskFiles(t *testing.T) {
	taskDir := newTask(t, nil)
	writeSubTask(t, taskDir, "echo", "done", createdMs+1000)
	fixture.WriteFile(t, filepath.Join(taskDir, "sub-task-health.json"), "{")
	record(t, taskDir)
	equal(t, len(eventsOf(t, taskDir, "all-done")), 0)
	writeSubTask(t, taskDir, "health", "done", createdMs+1000)
	record(t, taskDir)
	equal(t, len(eventsOf(t, taskDir, "all-done")), 1)
}

func TestRemovingTheLastUnfinishedSubTaskMakesAllDone(t *testing.T) {
	taskDir := newTask(t, nil)
	writeSubTask(t, taskDir, "echo", "done", createdMs+1000)
	writeSubTask(t, taskDir, "health", "todo", createdMs+1000)
	record(t, taskDir)
	removeSubTask(t, taskDir, "health")
	record(t, taskDir)
	all := readTask(t, taskDir)
	equal(t, all[len(all)-1]["kind"], "all-done")
}

func TestSpecIsRecordedAtFirstSightThenAtMostOncePerRun(t *testing.T) {
	taskDir := newTask(t, nil)
	start := func(at float64) { recordEvent(t, taskDir, doc.Doc{"at": at, "kind": "run-started", "resumed": true}) }
	writeSpec(t, taskDir, createdMs+1000)
	record(t, taskDir)
	equal(t, eventsOf(t, taskDir, "spec"), []doc.Doc{{"at": createdMs + 1000, "kind": "spec", "change": "written"}})

	start(createdMs + 2000)
	record(t, taskDir)
	equal(t, specChanges(t, taskDir), []any{"written"})
	for _, at := range []float64{createdMs + 3000, createdMs + 4000} {
		writeSpec(t, taskDir, at)
		record(t, taskDir)
	}
	equal(t, eventsOf(t, taskDir, "spec")[1:], []doc.Doc{{"at": createdMs + 3000, "kind": "spec", "change": "updated"}})

	start(createdMs + 5000)
	record(t, taskDir)
	writeSpec(t, taskDir, createdMs+6000)
	record(t, taskDir)
	equal(t, specChanges(t, taskDir), []any{"written", "updated", "updated"})
}

func TestSpecWrittenInTheCurrentRunIsNotReportedAsUpdatedInIt(t *testing.T) {
	taskDir := newTask(t, nil)
	recordEvent(t, taskDir, doc.Doc{"at": createdMs + 1000, "kind": "run-started", "resumed": false})
	for _, at := range []float64{createdMs + 2000, createdMs + 3000} {
		writeSpec(t, taskDir, at)
		record(t, taskDir)
	}
	equal(t, specChanges(t, taskDir), []any{"written"})
}

func TestSpecIsRecheckedOnlyWhileARequestToClarifyAgainIsBeingProcessed(t *testing.T) {
	taskDir := newTask(t, nil)
	runWith := func(status string, at float64) {
		fixture.UpdateState(t, taskDir, doc.Doc{"replies": []any{doc.Doc{"kind": "clarify-again", "at": at, "status": status}}})
		recordEvent(t, taskDir, doc.Doc{"at": at, "kind": "run-started", "resumed": true})
		writeSpec(t, taskDir, at+1000)
		record(t, taskDir)
	}
	writeSpec(t, taskDir, createdMs+1000)
	record(t, taskDir)
	runWith("sent", createdMs+2000)
	runWith("handled", createdMs+4000)
	runWith("queued", createdMs+6000)
	equal(t, specChanges(t, taskDir), []any{"written", "rechecked", "updated", "updated"})
}

func TestSpecWritingDoesNotChangeHowTheSpecFileIsRecorded(t *testing.T) {
	taskDir := newTask(t, nil)
	recordEvent(t, taskDir, doc.Doc{"at": createdMs + 1000, "kind": "run-started", "resumed": false})
	recordEvent(t, taskDir, doc.Doc{"at": createdMs + 1000, "kind": "spec", "change": events.SpecWriting})
	writeSpec(t, taskDir, createdMs+2000)
	record(t, taskDir)
	recordEvent(t, taskDir, doc.Doc{"at": createdMs + 3000, "kind": "run-started", "resumed": true})
	recordEvent(t, taskDir, doc.Doc{"at": createdMs + 3000, "kind": "spec", "change": events.SpecWriting})
	writeSpec(t, taskDir, createdMs+4000)
	record(t, taskDir)
	equal(t, specChanges(t, taskDir), []any{"writing", "written", "writing", "updated"})
}

func TestMarkdownSpecOfATaskFromBeforeSpecJSONIsRecordedToo(t *testing.T) {
	taskDir := newTask(t, nil)
	writeAt(t, filepath.Join(taskDir, "spec.md"), "# Echo service", createdMs+1000)
	record(t, taskDir)
	equal(t, specChanges(t, taskDir), []any{"written"})
}
