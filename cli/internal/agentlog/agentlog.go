// Package agentlog reads the claude event streams of a task: agent.log of the planner and workers/<id>.log of the worker
// of each sub-task. Tasks from before workers have subagents in agent.log, matched to sub-tasks by the worktree path in
// their prompt.
package agentlog

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/elevenetc/clarity/cli/internal/doc"
)

const maxEntries = 500

var agentTools = []string{"Agent", "Task"}

type Entry struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

type SubTaskLog struct {
	Source  string  `json:"source"`
	Entries []Entry `json:"entries"`
}

func File(taskDir string) string { return filepath.Join(taskDir, "agent.log") }

func WorkerFile(taskDir, subTaskID string) string {
	return filepath.Join(taskDir, "workers", subTaskID+".log")
}

// files lists agent.log and the logs of the workers.
func files(taskDir string) []string {
	workers, _ := filepath.Glob(filepath.Join(taskDir, "workers", "*.log"))
	return append([]string{File(taskDir)}, workers...)
}

func readEvents(taskDir, contains string) ([]doc.Doc, error) {
	return readFile(File(taskDir), contains)
}

func readFile(file, contains string) ([]doc.Doc, error) {
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return []doc.Doc{}, nil
	}
	if err != nil {
		return nil, err
	}
	events := []doc.Doc{}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.Contains(line, contains) {
			continue
		}
		value, err := doc.Parse([]byte(line))
		if err != nil {
			continue
		}
		if event, ok := doc.Object(value); ok && doc.Truthy(event["type"]) {
			events = append(events, event)
		}
	}
	return events, nil
}

func stringOf(value any) string {
	if typed, ok := value.(string); ok {
		return typed
	}
	return fmt.Sprint(value)
}

func toolSummary(block doc.Doc) string {
	input, _ := doc.Object(block["input"])
	parts := []string{}
	if doc.Truthy(block["name"]) {
		parts = append(parts, stringOf(block["name"]))
	}
	for _, key := range []string{"description", "command", "file_path", "pattern"} {
		if value := input[key]; value != nil {
			if doc.Truthy(value) {
				parts = append(parts, stringOf(value))
			}
			break
		}
	}
	return strings.Join(parts, ": ")
}

func resultText(block doc.Doc) string {
	if content, ok := block["content"].(string); ok {
		return content
	}
	var lines []string
	for _, part := range doc.Objects(doc.List(block, "content")) {
		lines = append(lines, doc.Str(part, "text"))
	}
	return strings.Join(lines, "\n")
}

func contentOf(event doc.Doc) []doc.Doc {
	message, _ := doc.Object(event["message"])
	return doc.Objects(doc.List(message, "content"))
}

func entriesOf(event doc.Doc) []Entry {
	var entries []Entry
	switch event["type"] {
	case "assistant":
		for _, block := range contentOf(event) {
			if trimmed := strings.TrimSpace(doc.Str(block, "text")); block["type"] == "text" && trimmed != "" {
				entries = append(entries, Entry{"text", trimmed})
			}
			if block["type"] == "tool_use" {
				entries = append(entries, Entry{"tool", toolSummary(block)})
			}
		}
	case "user":
		for _, block := range contentOf(event) {
			if block["type"] == "tool_result" && doc.Truthy(block["is_error"]) {
				entries = append(entries, Entry{"error", strings.TrimSpace(resultText(block))})
			}
		}
	case "result":
		if !doc.Truthy(event["is_error"]) {
			return []Entry{{"result", "Finished"}}
		}
		message := "Failed"
		for _, key := range []string{"result", "subtype"} {
			if doc.Truthy(event[key]) {
				message = stringOf(event[key])
				break
			}
		}
		return []Entry{{"error", message}}
	}
	return entries
}

// keyOf makes any JSON value usable as a map key.
func keyOf(value any) string {
	data, _ := json.Marshal(value)
	return string(data)
}

func isWordChar(char byte) bool {
	return char == '_' || char == '.' || char == '-' ||
		(char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9')
}

// mentionsWorktree finds the worktree of the sub-task as a whole path segment, with either kind of separator.
func mentionsWorktree(prompt, subTaskID string) bool {
	for _, separator := range []string{"/", "\\"} {
		for _, other := range []string{"/", "\\"} {
			needle := separator + "worktrees" + other + subTaskID
			for rest := prompt; ; {
				index := strings.Index(rest, needle)
				if index < 0 {
					break
				}
				end := index + len(needle)
				if end == len(rest) || !isWordChar(rest[end]) {
					return true
				}
				rest = rest[index+1:]
			}
		}
	}
	return false
}

func subAgentIDs(events []doc.Doc, subTaskID string) map[string]bool {
	ids := map[string]bool{}
	for _, event := range events {
		if event["type"] != "assistant" || doc.Truthy(event["parent_tool_use_id"]) {
			continue
		}
		for _, block := range contentOf(event) {
			input, _ := doc.Object(block["input"])
			if block["type"] == "tool_use" && slices.Contains(agentTools, doc.Str(block, "name")) &&
				mentionsWorktree(doc.Str(input, "prompt"), subTaskID) {
				ids[keyOf(block["id"])] = true
			}
		}
	}
	return ids
}

func isRunStart(event doc.Doc) bool {
	return event["type"] == "system" && event["subtype"] == "init" && !doc.Truthy(event["parent_tool_use_id"])
}

func currentRun(events []doc.Doc) []doc.Doc {
	for i := len(events) - 1; i >= 0; i-- {
		if isRunStart(events[i]) {
			return events[i:]
		}
	}
	return events
}

// ReadSubTask falls back to the main agent while no subagent worked on the sub-task since the last resume. Without a
// sub-task it reads the main agent.
func ReadSubTask(taskDir, subTaskID string) (SubTaskLog, error) {
	if subTaskID != "" {
		if _, err := os.Stat(WorkerFile(taskDir, subTaskID)); err == nil {
			return readWorker(taskDir, subTaskID)
		}
	}
	events, err := readEvents(taskDir, "")
	if err != nil {
		return SubTaskLog{}, err
	}
	ids := map[string]bool{}
	if subTaskID != "" {
		ids = subAgentIDs(currentRun(events), subTaskID)
	}
	source := "task"
	if len(ids) > 0 {
		source = "sub-task"
	}
	entries := []Entry{}
	for _, event := range events {
		parent := event["parent_tool_use_id"]
		if (len(ids) > 0 && ids[keyOf(parent)]) || (len(ids) == 0 && !doc.Truthy(parent)) {
			entries = append(entries, entriesOf(event)...)
		}
	}
	if len(entries) > maxEntries {
		entries = entries[len(entries)-maxEntries:]
	}
	return SubTaskLog{Source: source, Entries: entries}, nil
}

func readWorker(taskDir, subTaskID string) (SubTaskLog, error) {
	events, err := readFile(WorkerFile(taskDir, subTaskID), "")
	if err != nil {
		return SubTaskLog{}, err
	}
	entries := []Entry{}
	for _, event := range events {
		if !doc.Truthy(event["parent_tool_use_id"]) {
			entries = append(entries, entriesOf(event)...)
		}
	}
	if len(entries) > maxEntries {
		entries = entries[len(entries)-maxEntries:]
	}
	return SubTaskLog{Source: "sub-task", Entries: entries}, nil
}

// ReadCost sums the planner and the workers, nil without any report. Each result includes earlier runs of the same
// session, so only the last one of each session counts.
func ReadCost(taskDir string) (*float64, error) {
	events := []doc.Doc{}
	for _, file := range files(taskDir) {
		read, err := readFile(file, `"total_cost_usd"`)
		if err != nil {
			return nil, err
		}
		events = append(events, read...)
	}
	var sessions []string
	costs := map[string]float64{}
	for _, event := range events {
		if event["type"] != "result" || doc.Truthy(event["parent_tool_use_id"]) {
			continue
		}
		cost, ok := event["total_cost_usd"].(float64)
		if !ok || !doc.IsFinite(cost) || cost < 0 {
			continue
		}
		session := keyOf(event["session_id"])
		if _, known := costs[session]; !known {
			sessions = append(sessions, session)
		}
		costs[session] = cost
	}
	if len(sessions) == 0 {
		return nil, nil
	}
	total := 0.0
	for _, session := range sessions {
		total += costs[session]
	}
	return &total, nil
}
