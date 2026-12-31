package runner_test

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/fixture"
	"github.com/elevenetc/clarity/cli/internal/runner"
	"github.com/elevenetc/clarity/cli/internal/store"
)

// newGitEnv runs its task in a git repository, so that the core creates the task branch and the branches and
// worktrees of the sub-tasks.
func newGitEnv(t *testing.T) *env {
	e := newEnv(t)
	fixture.InitRepository(t, e.home.SourceDir)
	fixture.Commit(t, e.home.SourceDir, "Initial", map[string]string{"README": "service"})
	return e
}

type planned struct {
	id      string
	content doc.Doc
}

func todo(id string, priority int, fields ...any) planned {
	content := doc.Doc{"title": strings.ToUpper(id), "description": "Build " + id, "state": "todo", "priority": priority}
	for i := 0; i+1 < len(fields); i += 2 {
		content[fields[i].(string)] = fields[i+1]
	}
	return planned{id, content}
}

// plan makes the planner write the spec and the sub-tasks.
func (e *env) plan(subTasks ...planned) { e.script(e.planSteps(subTasks...)...) }

// commitStep commits a file named after the sub-task in the worktree of its worker.
func commitStep(id, content string) step {
	return sh("printf '%s' " + quote(content) + " > " + id + ".txt && git add -A && git commit -q --allow-empty -m " + quote("Add "+id))
}

func (e *env) commits(id string) { e.workerScript(id, commitStep(id, id), workerDone(committed)) }

func (e *env) git(args ...string) string { return fixture.Git(e.t, e.home.SourceDir, args...) }

func (e *env) taskBranch() string { return e.state()["taskBranch"].(doc.Doc)["name"].(string) }

func (e *env) workerCalls(id string) []call { return e.callIn(store.WorktreeOf(e.taskDir, id)) }

func (e *env) settings(change doc.Doc) {
	fixture.Must(e.t, store.UpdateSettings(filepath.Dir(e.home.ProjectsDir), change))
}

func TestTaskRunsFromThePlanToMergedSubTasks(t *testing.T) {
	e := newGitEnv(t)
	e.taskDir = e.createTask(store.TaskInput{Description: "Echo endpoint", RequireReview: true})
	e.plan(todo("api", 1), todo("docs", 2, "dependsOn", []any{"api"}))
	e.commits("api")
	e.workerScript("docs", sh("git log --format=%s | grep -q 'Add api'"), commitStep("docs", "docs"), workerDone(committed))

	e.run()

	for _, id := range []string{"api", "docs"} {
		subTask := e.subTask(id)
		equal(t, subTask["state"], "done")
		equal(t, subTask["note"], "Added the endpoint")
		equal(t, subTask["branch"], nil)
		equal(t, exists(store.WorktreeOf(e.taskDir, id)), false)
		commits := subTask["commits"].([]any)
		equal(t, len(commits), 1)
		equal(t, e.git("log", "-1", "--format=%s", commits[0].(string)), "Add "+id)
	}
	equal(t, e.git("branch", "--list", "clarity/*"), "")
	equal(t, e.git("show", e.taskBranch()+":docs.txt"), "docs")
	equal(t, e.state()["status"], "idle")
	equal(t, e.task()["awaitingReview"], true)
	equal(t, len(e.callIn(e.home.SourceDir)), 1)
	jsonEqual(t, runEvents(e), `[{"kind": "run-started", "resumed": false, "stoppedSubTasks": []}, {"kind": "run-finished"}]`)
	kinds := e.kinds()
	equal(t, kinds[len(kinds)-2:], []any{"review-finished", "run-finished"})
	equal(t, slices.Contains(kinds, "all-done"), true)
	api := []doc.Doc{}
	for _, event := range e.taskEvents() {
		if event["subTaskId"] == "api" {
			api = append(api, event)
		}
	}
	jsonEqual(t, api, `[
		{"kind": "sub-task", "subTaskId": "api", "title": "API", "from": null, "to": "todo"},
		{"kind": "git", "action": "sub-task-branch", "subTaskId": "api", "branch": "clarity/`+e.state()["id"].(string)+`/api", "from": "`+e.taskBranch()+`", "reused": false},
		{"kind": "sub-task", "subTaskId": "api", "title": "API", "from": "todo", "to": "in_progress"},
		{"kind": "worker-started", "subTaskId": "api", "title": "API", "resumed": false},
		{"kind": "worker-finished", "subTaskId": "api", "title": "API", "status": "finished", "outcome": "committed"},
		{"kind": "git", "action": "sub-task-merged", "subTaskId": "api", "branch": "clarity/`+e.state()["id"].(string)+`/api", "into": "`+e.taskBranch()+`", "commits": 1},
		{"kind": "sub-task", "subTaskId": "api", "title": "API", "from": "in_progress", "to": "done"}
	]`)
}

func TestIndependentSubTasksRunInParallelWithinTheLimit(t *testing.T) {
	e := newGitEnv(t)
	e.settings(doc.Doc{"maxWorkers": 2})
	release := filepath.Join(e.fake, "release")
	e.plan(todo("a", 1), todo("b", 2), todo("c", 3))
	for _, id := range []string{"a", "b", "c"} {
		e.workerScript(id, step{"waitFile": release}, commitStep(id, id), workerDone(committed))
	}
	e.start()
	e.until(func() bool { return e.worker("a")["sessionId"] != nil && e.worker("b")["sessionId"] != nil })
	pause(200)

	equal(t, e.worker("c") == nil, true)
	equal(t, e.subTask("c")["state"], "todo")
	fixture.WriteFile(t, release, "")
	e.finished()
	equal(t, []any{e.subTask("a")["state"], e.subTask("b")["state"], e.subTask("c")["state"]}, []any{"done", "done", "done"})
}

func TestExclusiveSubTasksRunOneAfterTheOther(t *testing.T) {
	e := newGitEnv(t)
	release := filepath.Join(e.fake, "release")
	e.plan(todo("a", 1, "exclusiveWith", []any{"b"}), todo("b", 2))
	e.workerScript("a", step{"waitFile": release}, commitStep("a", "a"), workerDone(committed))
	e.commits("b")
	e.start()
	e.until(func() bool { return e.worker("a")["sessionId"] != nil })
	pause(200)

	equal(t, e.worker("b") == nil, true)
	fixture.WriteFile(t, release, "")
	e.finished()
	equal(t, e.subTask("b")["state"], "done")
}

func TestManualModeStartsOnlyStartedSubTasks(t *testing.T) {
	e := newGitEnv(t)
	fixture.UpdateState(t, e.taskDir, doc.Doc{"auto": false})
	e.plan(todo("a", 1), todo("b", 2))
	e.commits("a")
	e.run()
	equal(t, e.subTask("a")["state"], "todo")

	e.reply("a", "start", "")
	fixture.Must(t, e.runner.Start(e.taskDir))
	e.finished()

	equal(t, []any{e.subTask("a")["state"], e.subTask("b")["state"]}, []any{"done", "todo"})
	equal(t, e.replies()[0]["status"], "handled")
	equal(t, len(e.callIn(e.home.SourceDir)), 1)
}

func TestWorkerQuestionGoesToTheUserAndTheAnswerToThePlanner(t *testing.T) {
	e := newGitEnv(t)
	e.plan(todo("api", 1))
	e.workerScript("api", workerDone(doc.Doc{
		"outcome": "question", "summary": "Two ports are in use", "commits": []any{}, "checks": []any{}, "needsReview": false,
		"question": doc.Doc{"text": "Which port?", "options": []any{"8080", "9090"}},
	}))
	e.run()

	subTask := e.subTask("api")
	equal(t, subTask["state"], "clarify")
	equal(t, subTask["note"], "Two ports are in use")
	jsonEqual(t, subTask["questions"], `[{"id": "Q1", "text": "Which port?", "options": ["8080", "9090"], "default": 0}]`)
	equal(t, e.state()["status"], "idle")

	file := store.SubTaskFileOf(e.taskDir, "api")
	e.script(write(file, `{"title": "API", "description": "Build api on 8080", "state": "todo", "priority": 1, "branch": "`+
		doc.Str(subTask, "branch")+`", "questions": []}`), success)
	e.reply("api", "answer", "Q1: 8080")
	e.run()
	planner := e.callIn(e.home.SourceDir)[1]
	matches(t, planner.Input, `<reply sub-task="api" kind="answer">Q1: 8080</reply>`)
	starts := slices.DeleteFunc(e.taskEvents(), func(event doc.Doc) bool { return event["kind"] != "planner-started" })
	jsonEqual(t, starts[len(starts)-1], `{"kind": "planner-started", "resumed": true, "replies": [{"kind": "answer", "subTaskId": "api"}]}`)
	equal(t, e.subTask("api")["state"], "todo")
	equal(t, len(e.workerCalls("api")), 1)

	e.commits("api")
	e.reply("api", "start", "")
	e.run()
	resumed := e.workerCalls("api")[1]
	equal(t, resumed.arg("--resume"), "worker-api")
	matches(t, resumed.Input, `Build api on 8080`)
	equal(t, e.subTask("api")["state"], "done")
}

func TestChangeThatNeedsReviewIsMergedAfterApprovalOrChangedOnRequest(t *testing.T) {
	e := newGitEnv(t)
	e.plan(todo("api", 1))
	review := doc.Copy(committed)
	review["needsReview"], review["reviewReason"] = true, "It drops a table."
	e.workerScript("api", commitStep("api", "v1"), workerDone(review))
	e.run()
	equal(t, e.subTask("api")["state"], "review")
	equal(t, e.subTask("api")["note"], "Added the endpoint It drops a table.")

	e.workerScript("api", commitStep("api", "v2"), workerDone(review))
	e.reply("api", "changes", "Keep the table")
	e.run()
	second := e.workerCalls("api")[1]
	equal(t, second.arg("--resume"), "worker-api")
	matches(t, second.Input, `asks for changes:\n\nKeep the table`)
	equal(t, e.subTask("api")["state"], "review")

	e.reply("api", "approve", "")
	e.run()
	equal(t, e.subTask("api")["state"], "done")
	equal(t, e.git("show", "HEAD:api.txt"), "v2")
	equal(t, doc.Truthy(e.state()["mergedCommit"]), true)
	equal(t, len(e.subTask("api")["commits"].([]any)), 2)
}

func TestConflictGoesBackToTheWorkerThenToTheUser(t *testing.T) {
	e := newGitEnv(t)
	release := filepath.Join(e.fake, "release")
	e.plan(todo("a", 1), todo("b", 2))
	e.workerScript("a", commitStep("shared", "a"), workerDone(committed))
	e.workerScript("b", step{"waitFile": release}, commitStep("shared", "b"), workerDone(committed))
	e.start()
	e.until(func() bool { return e.subTask("a")["state"] == "done" })
	fixture.WriteFile(t, release, "")
	e.finished()

	equal(t, e.subTask("b")["state"], "review")
	matches(t, e.subTask("b")["note"], `still conflicts after 3 attempts`)
	calls := e.workerCalls("b")
	equal(t, len(calls), 4)
	matches(t, calls[1].Input, `conflicts with the task branch`)
	equal(t, calls[3].arg("--resume"), "worker-b")
}

func TestWaitingSubTaskContinuesAfterItsNewDependency(t *testing.T) {
	e := newGitEnv(t)
	release := filepath.Join(e.fake, "release")
	e.plan(todo("a", 1), todo("b", 2))
	e.workerScript("a", step{"waitFile": release}, commitStep("a", "a"), workerDone(committed))
	e.workerScript("b", workerDone(doc.Doc{"outcome": "waiting", "summary": "Needs a", "commits": []any{}, "checks": []any{},
		"needsReview": false, "waitsFor": []any{"a"}}))
	e.start()
	e.until(func() bool {
		return e.subTask("b")["state"] == "todo" && e.worker("b")["status"] == store.WorkerApplied
	})
	equal(t, e.subTask("b")["dependsOn"], []any{"a"})

	e.commits("b")
	fixture.WriteFile(t, release, "")
	e.finished()
	equal(t, e.subTask("b")["state"], "done")
	matches(t, e.workerCalls("b")[1].Input, `^Continue the sub-task\. Its description`)
}

func TestNothingToBuildFinishesTheSubTaskWithoutCommits(t *testing.T) {
	e := newGitEnv(t)
	e.plan(todo("api", 1))
	e.workerScript("api", workerDone(doc.Doc{"outcome": "nothing-to-build", "summary": "Already there", "commits": []any{},
		"checks": []any{}, "needsReview": false}))
	e.run()
	subTask := e.subTask("api")
	equal(t, subTask["state"], "done")
	equal(t, subTask["commits"], []any{})
	equal(t, e.git("branch", "--list", "clarity/*"), "")
}

func TestFailedWorkerHoldsItsSubTaskUntilItIsResumed(t *testing.T) {
	e := newGitEnv(t)
	e.plan(todo("api", 1))
	e.workerScript("api", failing("boom")...)
	e.run()
	equal(t, e.subTask("api")["state"], "in_progress")
	equal(t, e.subTask("api")["stopped"], true)
	matches(t, e.subTask("api")["note"], `^The worker failed: boom`)
	equal(t, e.state()["status"], "idle")
	for _, event := range e.taskEvents() {
		if event["kind"] == "worker-finished" {
			jsonEqual(t, event, `{"kind": "worker-finished", "subTaskId": "api", "title": "API", "status": "failed", "error": "boom"}`)
		}
	}

	e.commits("api")
	e.reply("api", "resume", "")
	e.run()
	equal(t, e.subTask("api")["state"], "done")
}

func TestStoppingASubTaskStopsOnlyItsWorker(t *testing.T) {
	e := newGitEnv(t)
	e.plan(todo("a", 1), todo("b", 2))
	e.workerScript("a", hang)
	e.workerScript("b", hang)
	e.start()
	e.until(func() bool { return e.worker("a")["sessionId"] != nil && e.worker("b")["sessionId"] != nil })

	fixture.Must(t, e.runner.StopSubTask(e.taskDir, "a"))
	e.until(func() bool { return e.worker("a")["status"] == store.WorkerStopped })
	equal(t, e.worker("b")["status"], store.WorkerRunning)
	equal(t, []any{e.subTask("a")["stopped"], e.subTask("b")["stopped"]}, []any{true, false})
	equal(t, e.state()["stopReason"], nil)
	matches(t, e.runner.StopSubTask(e.taskDir, "a"), "not in progress")
	equal(t, e.callCount(), 3)

	e.commits("a")
	e.reply("a", "resume", "")
	fixture.Must(t, e.runner.Start(e.taskDir))
	e.until(func() bool { return e.subTask("a")["state"] == "done" })
	equal(t, e.workerCalls("a")[1].arg("--resume"), "worker-a")

	fixture.Must(t, e.runner.StopTask(e.taskDir))
	e.finished()
	equal(t, e.state()["status"], "interrupted")
	equal(t, e.state()["stopReason"], "user")
	equal(t, e.state()["stoppedSubTasks"], []any{"b"})
	jsonEqual(t, runEvents(e)[len(runEvents(e))-1:], `[{"kind": "run-stopped", "reason": "user"}]`)
}

func TestOnlyASubTaskInProgressOfARunningTaskCanBeStopped(t *testing.T) {
	e := newGitEnv(t)
	fixture.UpdateState(t, e.taskDir, doc.Doc{"auto": false})
	e.plan(todo("a", 1), todo("b", 2))
	e.run()
	matches(t, e.runner.StopSubTask(e.taskDir, "a"), "not running")
	e.workerScript("a", hang)
	e.reply("a", "start", "")
	e.start()
	e.until(func() bool { return e.worker("a")["sessionId"] != nil })
	matches(t, e.runner.StopSubTask(e.taskDir, "b"), "not in progress")
	matches(t, e.runner.StopSubTask(e.taskDir, "c"), "Unknown")
	e.stopRun()
}

func TestAppQuitResumesTheWorkersAtTheNextStart(t *testing.T) {
	e := newGitEnv(t)
	e.plan(todo("a", 1))
	e.workerScript("a", hang)
	e.start()
	e.until(func() bool { return e.worker("a")["sessionId"] != nil })
	e.runner.StopAll()
	e.finished()
	equal(t, e.state()["status"], "interrupted")
	equal(t, e.state()["stopReason"], "app-quit")
	resumed, err := store.RecoverInterrupted(e.home.ProjectsDir)
	fixture.Must(t, err)
	equal(t, resumed, []string{e.taskDir})

	e.commits("a")
	e.run()
	equal(t, e.subTask("a")["state"], "done")
	equal(t, e.workerCalls("a")[1].arg("--resume"), "worker-a")
	matches(t, e.workerCalls("a")[1].Input, `^Continue the sub-task\. The previous run`)
	equal(t, len(e.callIn(e.home.SourceDir)), 1)
}

func TestPlannerMovingASubTaskOutOfProgressStopsItsWorker(t *testing.T) {
	e := newGitEnv(t)
	e.plan(todo("a", 1), todo("c", 2, "state", "clarify", "questions", []any{}))
	e.workerScript("a", hang)
	e.start()
	e.until(func() bool { return e.worker("a")["sessionId"] != nil })

	e.script(write(store.SubTaskFileOf(e.taskDir, "a"), `{"title": "A", "state": "clarify", "questions": []}`), success)
	e.reply("c", "answer", "Drop a")
	fixture.Must(t, e.runner.Start(e.taskDir))
	e.finished()

	equal(t, e.worker("a")["status"], store.WorkerStopped)
	equal(t, e.subTask("a")["state"], "clarify")
	equal(t, e.state()["status"], "idle")
}

func TestDeletingASubTaskStopsItsWorkerAndTheOthersContinue(t *testing.T) {
	e := newGitEnv(t)
	release := filepath.Join(e.fake, "release")
	e.plan(todo("a", 1), todo("b", 2), todo("c", 3, "dependsOn", []any{"a"}))
	e.workerScript("a", hang)
	e.workerScript("b", step{"waitFile": release}, commitStep("b", "b"), workerDone(committed))
	e.commits("c")
	e.start()
	e.until(func() bool { return e.worker("a")["sessionId"] != nil && e.worker("b")["sessionId"] != nil })

	fixture.Must(t, e.runner.DeleteSubTask(e.taskDir, "a"))
	equal(t, exists(store.WorktreeOf(e.taskDir, "a")), false)
	equal(t, e.worker("b")["status"], store.WorkerRunning)
	fixture.WriteFile(t, release, "")
	e.finished()

	equal(t, []any{e.subTask("a"), e.subTask("b")["state"], e.subTask("c")["state"]}, []any{doc.Doc(nil), "done", "done"})
	equal(t, len(e.callIn(e.home.SourceDir)), 1)
}

func TestTheOwnerFollowsRequestsToStopASubTask(t *testing.T) {
	e := newGitEnv(t)
	equal(t, runner.Send(e.taskDir, runner.Request{Action: "stop"}), runner.ErrNoOwner)
	e.plan(todo("a", 1), todo("b", 2))
	e.workerScript("a", hang)
	e.workerScript("b", hang)
	e.start()
	e.until(func() bool { return e.worker("a")["sessionId"] != nil && e.worker("b")["sessionId"] != nil })

	fixture.Must(t, runner.Send(e.taskDir, runner.Request{Action: "stop-sub-task", SubTaskID: "a"}))
	e.until(func() bool { return e.worker("a")["status"] == store.WorkerStopped })
	fixture.Must(t, runner.Send(e.taskDir, runner.Request{Action: "stop"}))
	e.finished()
	equal(t, e.state()["stopReason"], "user")
	equal(t, e.state()["stoppedSubTasks"], []any{"a", "b"})
}

func TestPlannerGetsTheTaskBranchAndTheFeatureBranchIsNamedAtTheEnd(t *testing.T) {
	e := newGitEnv(t)
	e.git("branch", "-m", "trunk")
	initial := e.git("rev-parse", "HEAD")
	e.taskDir = e.createTask(store.TaskInput{Description: "Add echo", RequireReview: true, FeatureBranch: true})
	e.script(append([]step{write(store.BranchNameFile(e.taskDir), "feature/add-echo")}, e.planSteps(todo("echo", 1))...)...)
	e.commits("echo")
	e.run()

	task := e.task()
	equal(t, task["awaitingReview"], true)
	branch := task["taskBranch"].(doc.Doc)
	equal(t, branch["target"], "trunk")
	equal(t, branch["name"], "feature/add-echo")
	equal(t, e.git("rev-parse", "HEAD"), initial)
	prompt := e.callIn(e.home.SourceDir)[0].systemPrompt()
	equal(t, strings.Contains(prompt, doc.Str(task, "taskWorktreeDir")), true)
	equal(t, strings.Contains(prompt, store.BranchNameFile(e.taskDir)), true)
	matches(t, prompt, "Never merge to trunk")
	notMatches(t, prompt, `{{|undefined`)
}

func (e *env) planSteps(subTasks ...planned) []step {
	steps := []step{write(store.SpecOf(e.taskDir), `{"questions": []}`)}
	for _, subTask := range subTasks {
		data, _ := json.Marshal(subTask.content)
		steps = append(steps, write(store.SubTaskFileOf(e.taskDir, subTask.id), string(data)))
	}
	return append(steps, success)
}
