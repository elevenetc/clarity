package runner_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/fixture"
	"github.com/elevenetc/clarity/cli/internal/store"
)

var concern = doc.Doc{"title": "Empty echo crashes", "severity": "high", "file": "api.txt", "line": 1, "problem": "An empty body panics", "fix": "Return 400"}

func reviewed(concerns ...any) doc.Doc {
	return doc.Doc{
		"summary":  "Adds the echo endpoint",
		"surface":  []any{doc.Doc{"kind": "endpoint", "file": "api.txt", "line": 1, "what": "POST /echo returns the body"}},
		"hotspots": []any{doc.Doc{"file": "api.txt", "line": 1, "category": "business-logic", "why": "Check the size limit"}},
		"skipped":  []any{doc.Doc{"what": "tests", "files": 2, "reason": "Cover the endpoint only"}},
		"concerns": append([]any{}, concerns...),
	}
}

func (e *env) reviewerFile() string { return filepath.Join(e.fake, "script-task-worktree.json") }

func (e *env) reviewerScript(steps ...step) {
	fixture.WriteJSON(e.t, e.reviewerFile(), doc.Doc{"sessionId": "reviewer", "steps": steps})
}

func (e *env) reviewerCalls() []call {
	return e.callIn(store.TaskWorktreeOf(e.taskDir, e.state()["taskBranch"]))
}

func (e *env) reviewEvents() []doc.Doc {
	result := []doc.Doc{}
	for _, event := range e.taskEvents() {
		if strings.HasPrefix(doc.Str(event, "kind"), "review-") {
			result = append(result, event)
		}
	}
	return result
}

func (e *env) reviewedTask(fields ...any) {
	input := store.TaskInput{Description: "Echo endpoint", RequireReview: true}
	if len(fields) > 0 {
		input.Auto = fields[0].(*bool)
	}
	e.taskDir = e.createTask(input)
	e.plan(todo("api", 1))
	e.commits("api")
}

func TestTheReviewerPreparesTheFinalReviewOfATaskThatRequiresIt(t *testing.T) {
	e := newGitEnv(t)
	e.reviewedTask()
	e.reviewerScript(workerDone(reviewed(concern)))

	e.run()

	equal(t, e.task()["awaitingReview"], true)
	equal(t, len(store.TaskSubTasks(e.task())), 1)
	reviews := store.Reviews(e.state())
	equal(t, len(reviews), 1)
	equal(t, reviews[0]["status"], store.ReviewFinished)
	equal(t, reviews[0]["tip"], e.git("rev-parse", e.taskBranch()))
	jsonEqual(t, doc.List(reviews[0]["result"].(doc.Doc), "concerns"), `[{"title": "Empty echo crashes", "severity": "high", "file": "api.txt", "line": 1, "problem": "An empty body panics", "fix": "Return 400"}]`)
	calls := e.reviewerCalls()
	equal(t, len(calls), 1)
	equal(t, calls[0].arg("--disallowedTools"), "Edit Write NotebookEdit")
	notMatches(t, calls[0].systemPrompt(), `{{|undefined|earlier round`)
	matches(t, calls[0].systemPrompt(), "git diff "+doc.Str(reviews[0], "from")+"\\.\\.\\."+doc.Str(reviews[0], "tip"))
	matches(t, calls[0].Input, "API: Added the endpoint")
	jsonEqual(t, e.reviewEvents(), `[
		{"kind": "review-started", "round": 1},
		{"kind": "review-finished", "round": 1, "status": "finished", "concerns": 1}
	]`)
}

func TestRequestedChangesGoToAWorkerAndTheirFixIsReviewed(t *testing.T) {
	e := newGitEnv(t)
	manual := false
	e.reviewedTask(&manual)
	e.run()
	e.reply("api", "start", "")
	e.reviewerScript(workerDone(reviewed(concern)))
	e.run()
	e.commits("changes-1")
	e.reviewerScript(workerDone(reviewed()))

	id, err := store.RequestChanges(e.taskDir, store.ChangeRequest{Concerns: []store.ConcernRef{{Round: 1, Index: 0}}, Text: "Also log it"}, store.NowMs())
	fixture.Must(t, err)
	e.run()

	equal(t, id, "changes-1")
	fix := e.subTask("changes-1")
	equal(t, fix["state"], "done")
	matches(t, fix["description"], `(?s)<request>\nAlso log it\n</request>.*R1-1\. Empty echo crashes \(api\.txt:1\)\nAn empty body panics\nFix: Return 400`)
	reviews := store.Reviews(e.state())
	equal(t, len(reviews), 2)
	equal(t, reviews[0]["changes"], "changes-1")
	equal(t, reviews[0]["requested"], []any{float64(0)})
	equal(t, reviews[1]["from"], reviews[0]["tip"])
	equal(t, reviews[1]["status"], store.ReviewFinished)
	second := e.reviewerCalls()[1]
	matches(t, second.systemPrompt(), "earlier round")
	matches(t, second.Input, "(?s)Requested changes:\n<request>\n.*Also log it")
	equal(t, e.task()["awaitingReview"], true)
}

func TestRequestingChangesNeedsATaskInReviewAndSomethingToChange(t *testing.T) {
	e := newGitEnv(t)
	e.reviewedTask()
	_, err := store.RequestChanges(e.taskDir, store.ChangeRequest{Text: "x"}, store.NowMs())
	matches(t, err, "not ready for review")
	e.run()

	_, err = store.RequestChanges(e.taskDir, store.ChangeRequest{Text: " "}, store.NowMs())
	matches(t, err, "Pick a concern")
	_, err = store.RequestChanges(e.taskDir, store.ChangeRequest{Concerns: []store.ConcernRef{{Round: 1, Index: 0}}}, store.NowMs())
	matches(t, err, "Unknown concern 0 of round 1")
}

func TestAWorkerThatAsksForReviewLeavesItToTheFinalReview(t *testing.T) {
	e := newGitEnv(t)
	e.taskDir = e.createTask(store.TaskInput{Description: "Echo endpoint", RequireReview: true})
	e.plan(todo("api", 1))
	result := doc.Copy(committed)
	result["needsReview"], result["reviewReason"] = true, "Drops the old table."
	e.workerScript("api", commitStep("api", "api"), workerDone(result))

	e.run()

	equal(t, e.subTask("api")["state"], "done")
	equal(t, e.subTask("api")["note"], "Added the endpoint Drops the old table.")
	matches(t, e.reviewerCalls()[0].Input, "Asked for a human review: Drops the old table.")
	equal(t, e.task()["awaitingReview"], true)
}

func TestAFailedReviewStillLeavesTheTaskToTheUser(t *testing.T) {
	e := newGitEnv(t)
	e.reviewedTask()
	e.reviewerScript(failing("boom")...)

	e.run()

	reviews := store.Reviews(e.state())
	equal(t, len(reviews), 1)
	equal(t, reviews[0]["status"], store.ReviewFailed)
	equal(t, reviews[0]["error"], "boom")
	equal(t, e.task()["awaitingReview"], true)
}

func TestAStoppedReviewRunsAgainAtTheNextStart(t *testing.T) {
	e := newGitEnv(t)
	e.reviewedTask()
	e.reviewerScript(hang)
	e.start()
	e.until(func() bool { return len(e.reviewerCalls()) == 1 })

	e.stopRun()

	equal(t, store.Reviews(e.state())[0]["status"], store.ReviewStopped)
	equal(t, e.state()["status"], "interrupted")
	equal(t, e.task()["awaitingReview"], false)

	e.reviewerScript(workerDone(reviewed()))
	e.run()

	reviews := store.Reviews(e.state())
	equal(t, len(reviews), 1)
	equal(t, reviews[0]["status"], store.ReviewFinished)
	equal(t, len(e.reviewerCalls()), 2)
	equal(t, e.task()["awaitingReview"], true)
}

func TestATaskWithoutReviewStartsNoReviewer(t *testing.T) {
	e := newGitEnv(t)
	e.taskDir = e.createTask(store.TaskInput{Description: "Echo endpoint"})
	e.plan(todo("api", 1))
	e.commits("api")

	e.run()

	equal(t, len(e.reviewerCalls()), 0)
	equal(t, e.state()["reviews"], nil)
	equal(t, e.state()["branchFinalized"], true)
}
