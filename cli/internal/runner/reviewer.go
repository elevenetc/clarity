package runner

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"strings"

	"github.com/elevenetc/clarity/cli/internal/agentlog"
	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/store"
	"github.com/elevenetc/clarity/cli/internal/taskbranch"
)

//go:embed reviewer.md
var reviewerPrompt string

//go:embed review-result.schema.json
var reviewResultSchema []byte

const laterRoundNote = "An earlier round reviewed the task and the user asked for the changes below: the change to " +
	"review is only what a worker did for them. Check that the request is met and that nothing broke."

// reviewDue is the round of review that a task with all sub-tasks done needs before the user reviews it, with the
// range of commits to review: the whole task branch first, then the changes the user requested. Round 0 needs none,
// the task was reviewed at its tip.
func reviewDue(taskDir string) (round int, from, tip string, err error) {
	task, err := store.ReadTask(taskDir)
	if err != nil {
		return 0, "", "", err
	}
	if task["requireReview"] != true || doc.Truthy(task["branchFinalized"]) || !store.AllDone(store.TaskSubTasks(task), store.TaskProblems(task)) {
		return 0, "", "", nil
	}
	start, tip, err := taskbranch.ReviewRange(task)
	if err != nil || tip == "" {
		return 0, "", "", err
	}
	reviews := store.Reviews(task)
	if len(reviews) == 0 {
		return 1, start, tip, nil
	}
	last := reviews[len(reviews)-1]
	lastRound := int(doc.Num(last, "round"))
	switch {
	case !store.IsReviewOver(last):
		return lastRound, doc.Str(last, "from"), tip, nil
	case doc.Str(last, "tip") == tip:
		return 0, "", "", nil
	}
	return lastRound + 1, doc.Str(last, "tip"), tip, nil
}

// review starts the reviewer if the task needs it. A review that cannot start does not hold the task.
func (r *Runner) review(taskDir string) error {
	round, from, tip, err := reviewDue(taskDir)
	if err != nil {
		r.warnf("Cannot review %s: %v", taskDir, err)
		return nil
	}
	if round == 0 {
		return nil
	}
	return r.startReviewer(taskDir, round, from, tip)
}

func (r *Runner) startReviewer(taskDir string, round int, from, tip string) error {
	task, err := store.ReadTask(taskDir)
	if err != nil {
		return err
	}
	args, err := reviewerArguments(taskDir, task, round, from, tip)
	if err != nil {
		return err
	}
	if _, err := store.UpdateReview(taskDir, round, doc.Doc{"status": store.ReviewRunning, "from": from, "tip": tip, "result": nil, "error": nil}); err != nil {
		return err
	}
	r.recordEvent(taskDir, doc.Doc{"kind": "review-started", "round": float64(round)})
	current := &run{onStop: func(reason string) { r.recordStop(taskDir, reason) }, done: make(chan struct{})}
	r.runs[taskDir] = current
	r.launch(current, taskDir, store.ReviewLogOf(taskDir), spawnOptions{
		args:         args,
		cwd:          store.TaskWorktreeOf(taskDir, task["taskBranch"]),
		message:      reviewerMessage(task, round),
		onToolFailed: func(call agentlog.ToolCall) { r.recordEvent(taskDir, toolFailedEvent(call)) },
		onClose: func(stopped bool, failure any, event doc.Doc) {
			r.closeReviewer(taskDir, round, stopped, failure, event)
		},
	}, func() { delete(r.runs, taskDir) })
	return nil
}

func reviewerArguments(taskDir string, task doc.Doc, round int, from, tip string) ([]string, error) {
	var schema bytes.Buffer
	if err := json.Compact(&schema, reviewResultSchema); err != nil {
		return nil, err
	}
	spec := store.ExistingSpecOf(taskDir)
	if spec == "" {
		spec = store.SpecOf(taskDir)
	}
	note := ""
	if round > 1 {
		note = laterRoundNote
	}
	prompt := fill(reviewerPrompt, map[string]string{
		"WORKTREE": store.TaskWorktreeOf(taskDir, task["taskBranch"]),
		"SPEC":     spec,
		"FROM":     from,
		"TIP":      tip,
		"ROUND":    note,
	})
	return append(baseArguments(taskDir), "--append-system-prompt", prompt, "--json-schema", schema.String(),
		"--disallowedTools", "Edit Write NotebookEdit"), nil
}

// reviewerMessage hands over what the workers said about their sub-tasks, and the changes the user requested after the
// last round.
func reviewerMessage(task doc.Doc, round int) string {
	parts := []string{"Review the change of the task: " + jsText(task["title"])}
	lines := []string{}
	for _, subTask := range store.TaskSubTasks(task) {
		result, _ := doc.Object(store.Worker(task, doc.Str(subTask, "id"))["result"])
		if summary := doc.Str(result, "summary"); summary != "" {
			lines = append(lines, "- "+jsText(subTask["title"])+": "+summary)
		}
		if reason := doc.Str(result, "reviewReason"); result["needsReview"] == true && reason != "" {
			lines = append(lines, "  - Asked for a human review: "+reason)
		}
		for _, decision := range doc.Objects(doc.List(result, "decisions")) {
			lines = append(lines, "  - Decision: "+doc.Str(decision, "what")+". "+doc.Str(decision, "why"))
		}
	}
	if len(lines) > 0 {
		parts = append(parts, "What the workers reported, unverified:\n"+strings.Join(lines, "\n"))
	}
	for _, review := range store.Reviews(task) {
		changes := findSubTask(task, doc.Str(review, "changes"))
		if int(doc.Num(review, "round")) == round-1 && changes != nil {
			parts = append(parts, "Requested changes:\n<request>\n"+jsText(changes["description"])+"\n</request>")
		}
	}
	return strings.Join(parts, "\n\n")
}

func (r *Runner) closeReviewer(taskDir string, round int, stopped bool, failure any, event doc.Doc) {
	change, finished := doc.Doc{"status": store.ReviewStopped}, doc.Doc{"kind": "review-finished", "round": float64(round), "status": store.ReviewStopped}
	if !stopped {
		result, err := reviewResult(failure, event)
		if err != nil {
			change = doc.Doc{"status": store.ReviewFailed, "error": err.Error()}
			finished["status"], finished["error"] = store.ReviewFailed, err.Error()
		} else {
			change = doc.Doc{"status": store.ReviewFinished, "result": result}
			finished["status"], finished["concerns"] = store.ReviewFinished, float64(len(doc.List(result, "concerns")))
		}
	}
	if _, err := store.UpdateReview(taskDir, round, change); err != nil {
		r.warnf("Cannot save the review of %s: %v", taskDir, err)
	}
	r.recordEvent(taskDir, finished)
	r.recordChanges(taskDir)
	r.advance(taskDir)
}

func reviewResult(failure any, event doc.Doc) (doc.Doc, error) {
	if failure != nil {
		return nil, errors.New(jsText(failure))
	}
	result, ok := doc.Object(event["structured_output"])
	if !ok {
		return nil, errors.New("The reviewer returned no result")
	}
	return result, nil
}
