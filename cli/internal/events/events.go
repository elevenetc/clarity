// Package events reads the events of a task recorded in events.jsonl.
package events

import (
	"errors"
	"os"
	"path/filepath"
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
