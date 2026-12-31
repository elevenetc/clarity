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

const (
	ReviewRunning  = "running"
	ReviewStopped  = "stopped"
	ReviewFinished = "finished"
	ReviewFailed   = "failed"
)

func ReviewLogOf(taskDir string) string { return filepath.Join(taskDir, "reviewer.log") }

// Reviews are the review rounds of a task in `reviews` of state.json, oldest first.
func Reviews(state doc.Doc) []doc.Doc { return doc.Objects(doc.List(state, "reviews")) }

// IsReviewOver is a round that ended with a result or an error. A stopped or interrupted round runs again.
func IsReviewOver(review doc.Doc) bool {
	return review["status"] == ReviewFinished || review["status"] == ReviewFailed
}

// UpdateReview merges the change into the round, which it adds if it is new.
func UpdateReview(taskDir string, round int, change doc.Doc) (doc.Doc, error) {
	return UpdateState(taskDir, func(state doc.Doc) doc.Doc {
		reviews := []any{}
		found := false
		for _, review := range Reviews(state) {
			if int(doc.Num(review, "round")) == round {
				review = doc.Copy(review)
				for key, value := range change {
					review[key] = value
				}
				found = true
			}
			reviews = append(reviews, review)
		}
		if !found {
			added := doc.Doc{"round": float64(round)}
			for key, value := range change {
				added[key] = value
			}
			reviews = append(reviews, added)
		}
		return doc.Doc{"reviews": reviews}
	})
}

// AddSubTask writes the file of a new sub-task of the core in todo, after the others. It does nothing if the sub-task
// exists or the user deleted it.
func AddSubTask(taskDir, subTaskID string, content doc.Doc) error {
	state, err := ReadState(taskDir)
	if err != nil {
		return err
	}
	if doc.Contains(doc.List(state, "deletedSubTasks"), subTaskID) {
		return nil
	}
	file := SubTaskFileOf(taskDir, subTaskID)
	if _, err := os.Stat(file); err == nil || !errors.Is(err, os.ErrNotExist) {
		return err
	}
	subTasks, _, err := readSubTasks(taskDir)
	if err != nil {
		return err
	}
	priority := 0.0
	for _, subTask := range subTasks {
		if value, ok := subTask["priority"].(float64); ok {
			priority = max(priority, value)
		}
	}
	written := doc.Copy(content)
	written["state"] = "todo"
	written["priority"] = priority + 1
	for _, key := range []string{"dependsOn", "exclusiveWith", "questions"} {
		if _, ok := written[key]; !ok {
			written[key] = []any{}
		}
	}
	if err := writeJSON(file, written); err != nil {
		return err
	}
	known := []string{}
	for _, subTask := range subTasks {
		known = append(known, doc.Str(subTask, "id"))
	}
	return RecordNewSubTasks(taskDir, known)
}

// ConcernRef names a concern of a review round by its position.
type ConcernRef struct {
	Round int `json:"round"`
	Index int `json:"index"`
}

type ChangeRequest struct {
	Concerns []ConcernRef `json:"concerns"`
	Text     string       `json:"text"`
}

// Label names a concern the way the app shows it: R<round>-<position in the list>.
func (ref ConcernRef) Label() string {
	return fmt.Sprintf("R%d-%d", ref.Round, ref.Index+1)
}

func ConcernList(refs []ConcernRef, concerns []doc.Doc) string {
	items := make([]string, len(concerns))
	for i, concern := range concerns {
		items[i] = fmt.Sprintf("%s. %s (%s:%v)\n%s\nFix: %s", refs[i].Label(), doc.Str(concern, "title"), doc.Str(concern, "file"),
			concern["line"], doc.Str(concern, "problem"), doc.Str(concern, "fix"))
	}
	return strings.Join(items, "\n\n")
}

// RequestChanges turns the concerns the user picked in the final review and their own text into a started sub-task.
// The last round records its id in `changes`, so that the next round reviews the fix with the request in mind, and
// each round records the concerns sent in `requested`.
func RequestChanges(taskDir string, request ChangeRequest, now float64) (string, error) {
	task, err := ReadTask(taskDir)
	if err != nil {
		return "", err
	}
	if task["awaitingReview"] != true {
		return "", errors.New("Task is not ready for review.")
	}
	reviews := Reviews(task)
	if len(reviews) == 0 {
		return "", errors.New("Task has no review")
	}
	text := strings.TrimSpace(request.Text)
	concerns := []doc.Doc{}
	requested := map[int][]any{}
	for _, ref := range request.Concerns {
		concern := concernOf(reviews, ref)
		if concern == nil {
			return "", fmt.Errorf("Unknown concern %d of round %d", ref.Index, ref.Round)
		}
		concerns = append(concerns, concern)
		requested[ref.Round] = append(requested[ref.Round], float64(ref.Index))
	}
	if len(concerns) == 0 && text == "" {
		return "", errors.New("Pick a concern or describe the change")
	}
	parts := []string{"The user reviewed the whole task and asks for changes. Make them in one commit."}
	if text != "" {
		parts = append(parts, "<request>\n"+text+"\n</request>")
	}
	if len(concerns) > 0 {
		parts = append(parts, "Problems a review found, which the user wants fixed. Check each one first and say in the "+
			"summary which ones you left and why:\n\n"+ConcernList(request.Concerns, concerns))
	}
	id := freeSubTaskID(taskDir, task, "changes")
	if err := AddSubTask(taskDir, id, doc.Doc{"title": "Requested changes", "description": strings.Join(parts, "\n\n"), "complexity": "mid", "note": nil}); err != nil {
		return "", err
	}
	if _, err := AddReply(taskDir, Reply{SubTaskID: id, Kind: "start"}, now); err != nil {
		return "", err
	}
	for round, indices := range requested {
		review := reviewOf(reviews, round)
		if _, err := UpdateReview(taskDir, round, doc.Doc{"requested": append(slices.Clone(doc.List(review, "requested")), indices...)}); err != nil {
			return "", err
		}
	}
	_, err = UpdateReview(taskDir, int(doc.Num(reviews[len(reviews)-1], "round")), doc.Doc{"changes": id})
	return id, err
}

func reviewOf(reviews []doc.Doc, round int) doc.Doc {
	for _, review := range reviews {
		if int(doc.Num(review, "round")) == round {
			return review
		}
	}
	return nil
}

func concernOf(reviews []doc.Doc, ref ConcernRef) doc.Doc {
	result, _ := doc.Object(reviewOf(reviews, ref.Round)["result"])
	concerns := doc.Objects(doc.List(result, "concerns"))
	if ref.Index < 0 || ref.Index >= len(concerns) {
		return nil
	}
	return concerns[ref.Index]
}

func freeSubTaskID(taskDir string, task doc.Doc, prefix string) string {
	deleted := doc.List(task, "deletedSubTasks")
	for number := 1; ; number++ {
		id := fmt.Sprintf("%s-%d", prefix, number)
		if !exists(SubTaskFileOf(taskDir, id)) && !doc.Contains(deleted, id) {
			return id
		}
	}
}
