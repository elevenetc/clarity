package store

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/elevenetc/clarity/cli/internal/doc"
)

// PlannerReplyKinds go to the planner session, the core handles all other replies itself.
var PlannerReplyKinds = []string{"answer", "clarify-again"}

// UpdateSubTask merges the change into the file of a sub-task. The core writes the states in_progress, review and done
// and the fields that go with them.
func UpdateSubTask(taskDir, subTaskID string, change doc.Doc) error {
	file := SubTaskFileOf(taskDir, subTaskID)
	content, err := readJSON(file)
	if err != nil {
		return err
	}
	for key, value := range change {
		content[key] = value
	}
	return writeJSON(file, content)
}

// QueuedReplies lists the queued replies of the kinds, oldest first.
func QueuedReplies(state doc.Doc, kinds []string) []doc.Doc {
	queued := []doc.Doc{}
	for _, reply := range replies(state) {
		if reply["status"] == "queued" && slices.Contains(kinds, doc.Str(reply, "kind")) {
			queued = append(queued, reply)
		}
	}
	return queued
}

// HandleReply marks a reply handled once the core acted on it. Acting first keeps a reply that an interruption cut
// short in the queue.
func HandleReply(taskDir string, handled doc.Doc) error {
	_, err := UpdateState(taskDir, func(state doc.Doc) doc.Doc {
		result := []any{}
		for _, value := range doc.List(state, "replies") {
			if reply, ok := doc.Object(value); ok && reply["subTaskId"] == handled["subTaskId"] && reply["kind"] == handled["kind"] &&
				reply["at"] == handled["at"] {
				copied := doc.Copy(reply)
				copied["status"] = "handled"
				value = copied
			}
			result = append(result, value)
		}
		return doc.Doc{"replies": result}
	})
	return err
}

// MovePlannerReplies moves the replies of the planner from one status to another.
func MovePlannerReplies(replies []any, from, to string) []any {
	result := []any{}
	for _, value := range replies {
		if reply, ok := doc.Object(value); ok && reply["status"] == from && slices.Contains(PlannerReplyKinds, doc.Str(reply, "kind")) {
			moved := doc.Copy(reply)
			moved["status"] = to
			value = moved
		}
		result = append(result, value)
	}
	return result
}

// AddSpecQuestion adds an open blocking question to spec.json of the task and returns its ID. The first option is the
// default. An open question with the same text is reused, so that adding it again after an interruption is harmless.
func AddSpecQuestion(taskDir, text string, options []string) (string, error) {
	file := SpecOf(taskDir)
	spec, err := readJSON(file)
	if err != nil {
		return "", err
	}
	highest := 0
	for _, question := range doc.Objects(doc.List(spec, "questions")) {
		if doc.Str(question, "text") == text && question["status"] == "open" {
			return doc.Str(question, "id"), nil
		}
		if number, err := strconv.Atoi(strings.TrimPrefix(doc.Str(question, "id"), "Q")); err == nil && number > highest {
			highest = number
		}
	}
	id := fmt.Sprintf("Q%d", highest+1)
	choices := []any{}
	for i, option := range options {
		choice := doc.Doc{"text": option}
		if i == 0 {
			choice["default"] = true
		}
		choices = append(choices, choice)
	}
	spec["questions"] = append(slices.Clone(doc.List(spec, "questions")), doc.Doc{
		"id": id, "blocking": true, "text": text, "options": choices, "status": "open", "answer": nil, "source": nil,
	})
	return id, writeJSON(file, spec)
}
