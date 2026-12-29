package events_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/events"
	"github.com/elevenetc/clarity/cli/internal/fixture"
)

var createdAt = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
var createdMs = float64(createdAt.UnixMilli())

func newTask(t *testing.T, change doc.Doc) string {
	t.Helper()
	return fixture.NewHome(t).Task(t, "Echo service", createdAt, change)
}

func readTask(t *testing.T, taskDir string) []doc.Doc {
	t.Helper()
	taskEvents, err := events.ReadTask(taskDir)
	fixture.Must(t, err)
	return taskEvents
}

func kinds(taskEvents []doc.Doc) []any {
	values := []any{}
	for _, event := range taskEvents {
		values = append(values, event["kind"])
	}
	return values
}

func TestTaskWithoutRecordedEventsHasItsCreationAndReplies(t *testing.T) {
	at, later := createdMs+2000, createdMs+3000
	taskDir := newTask(t, doc.Doc{"replies": []any{
		doc.Doc{"subTaskId": "echo", "kind": "answer", "text": "Use port 8080", "start": false, "at": at, "status": "queued"},
		doc.Doc{"kind": "clarify-again", "at": later, "status": "queued"},
	}})
	expected := `[
		{"at": 1767323045000, "kind": "created"},
		{"at": 1767323047000, "kind": "reply", "reply": "answer", "subTaskId": "echo", "text": "Use port 8080"},
		{"at": 1767323048000, "kind": "reply", "reply": "clarify-again"}
	]`
	data, _ := json.Marshal(readTask(t, taskDir))
	var actual, wanted any
	_ = json.Unmarshal(data, &actual)
	_ = json.Unmarshal([]byte(expected), &wanted)
	if !reflect.DeepEqual(actual, wanted) {
		t.Fatalf("got %s", data)
	}
	if _, err := os.Stat(events.File(taskDir)); err == nil {
		t.Fatal("events file written")
	}
}

func TestEventsAreSortedByTimeEventsOfTheSameTimeKeepTheirOrder(t *testing.T) {
	taskDir := newTask(t, nil)
	fixture.AppendEvents(t, taskDir,
		doc.Doc{"at": createdMs + 2000, "kind": "run-finished"},
		doc.Doc{"at": createdMs + 1000, "kind": "run-started", "resumed": false},
		doc.Doc{"at": createdMs + 2000, "kind": "run-started", "resumed": true},
	)
	if got := kinds(readTask(t, taskDir)); !reflect.DeepEqual(got, []any{"created", "run-started", "run-finished", "run-started"}) {
		t.Fatalf("kinds %v", got)
	}
}

func TestBrokenLinesAreSkipped(t *testing.T) {
	taskDir := newTask(t, nil)
	fixture.AppendEvents(t, taskDir, doc.Doc{"at": createdMs + 1, "kind": "run-started", "resumed": false})
	file, err := os.OpenFile(filepath.Join(taskDir, "events.jsonl"), os.O_APPEND|os.O_WRONLY, 0o644)
	fixture.Must(t, err)
	_, err = file.WriteString("{\"at\": 1, \"ki\nnull\n{}\n[]\n{\"kind\": \"no-time\"}\n{\"at\": 5}\n\n")
	fixture.Must(t, err)
	fixture.Must(t, file.Close())
	fixture.AppendEvents(t, taskDir, doc.Doc{"at": createdMs + 2, "kind": "run-finished"})
	if got := kinds(readTask(t, taskDir)); !reflect.DeepEqual(got, []any{"created", "run-started", "run-finished"}) {
		t.Fatalf("kinds %v", got)
	}
}
