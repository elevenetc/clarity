package runner_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/fixture"
	"github.com/elevenetc/clarity/cli/internal/lock"
	"github.com/elevenetc/clarity/cli/internal/store"
)

func TestFirstRunStartsASessionTheNextOneResumesItWithReplies(t *testing.T) {
	e := newEnv(t)
	e.script(success)
	e.start()
	equal(t, e.state()["status"], "running")
	e.finished()
	equal(t, e.state()["status"], "idle")
	equal(t, e.state()["sessionId"], "session-1")

	e.addAnswer("Use port 8080")
	e.run()

	calls := e.calls()
	first, second := calls[0], calls[1]
	matches(t, first.Input, "Echo service")
	equal(t, first.Cwd, e.home.SourceDir)
	equal(t, first.has("--resume"), false)
	prompt := first.systemPrompt()
	equal(t, strings.Contains(prompt, e.taskDir), true)
	notMatches(t, prompt, `{{|undefined`)
	equal(t, second.arg("--resume"), "session-1")
	matches(t, second.Input, `<reply sub-task="a" kind="answer">Use port 8080</reply>`)
	equal(t, e.replies()[0]["status"], "handled")
}

func TestOnlyTheFirstMessageListsTheAttachments(t *testing.T) {
	e := newEnv(t)
	e.taskDir = e.createTask(store.TaskInput{Description: "With files", Attachments: []store.Attachment{
		{Name: "my notes.txt", Data: []byte("notes")}, {Name: "image.png", Data: []byte("pixels")},
	}})
	e.script(success)
	e.run()
	e.addAnswer("Yes")
	e.run()
	calls := e.calls()
	directory := filepath.Join(e.taskDir, "attachments")
	block := "<attachments>\n" + directory + "/my notes.txt\n" + directory + "/image.png\n</attachments>"
	equal(t, strings.HasSuffix(calls[0].Input, "<task>\nWith files\n</task>\n\n"+block), true)
	notMatches(t, calls[1].Input, "attachments")
}

func TestMessageOfATaskWithoutAttachmentsDoesNotMentionThem(t *testing.T) {
	e := newEnv(t)
	fixture.UpdateState(t, e.taskDir, doc.Doc{"attachments": nil})
	e.script(success)
	equal(t, strings.HasSuffix(e.run().Input, "<task>\nEcho service\n</task>"), true)
}

func TestReplyQueuedDuringARunIsDeliveredRightAfterIt(t *testing.T) {
	e := newEnv(t)
	e.script(sleep(300), success)
	e.start()
	e.addAnswer("Yes")
	e.until(func() bool { return e.replies()[0]["status"] == "handled" })
	e.finished()
	equal(t, e.callCount(), 2)
	matches(t, e.calls()[1].Input, ">Yes<")
}

func TestCreationTimeOfASubTaskIsRecordedDuringTheRunAndSurvivesRewritesAndResumedRuns(t *testing.T) {
	e := newEnv(t)
	file := filepath.Join(e.taskDir, "sub-task-a.json")
	proceed := filepath.Join(e.home.Root, "continue")
	fixture.WriteSubTask(t, e.taskDir, "old", doc.Doc{"state": "done"})
	fixture.UpdateState(t, e.taskDir, doc.Doc{"auto": false})
	before := store.NowMs()
	e.script(write(file, `{"state": "todo"}`), userEvent, step{"waitFile": proceed}, write(file, `{"state": "clarify"}`), userEvent, success)
	e.start()
	e.until(func() bool { return e.subTask("a") != nil && e.subTask("a")["createdAt"] != nil })
	equal(t, e.runner.IsRunning(e.taskDir), true)
	createdAt, updatedAt := e.subTask("a")["createdAt"].(float64), e.subTask("a")["updatedAt"].(float64)
	if createdAt < before-1000 || createdAt > store.NowMs() {
		t.Fatalf("createdAt %v", createdAt)
	}
	fixture.WriteFile(t, proceed, "")
	e.finished()
	equal(t, e.subTask("a")["state"], "clarify")
	equal(t, e.subTask("a")["createdAt"], createdAt)
	if e.subTask("a")["updatedAt"].(float64) <= updatedAt {
		t.Fatal("not updated")
	}

	e.script(write(file, `{"state": "done"}`), userEvent, success)
	e.again()
	equal(t, e.subTask("a")["state"], "done")
	equal(t, e.subTask("a")["createdAt"], createdAt)
	equal(t, e.subTask("old")["createdAt"], nil)
}

func TestSubTaskWrittenAfterTheLastEventIsRecordedWhenTheRunEnds(t *testing.T) {
	e := newEnv(t)
	e.script(success, write(filepath.Join(e.taskDir, "sub-task-a.json"), `{"state": "todo"}`))
	e.run()
	subTask := e.subTask("a")
	equal(t, subTask["createdAt"], subTask["updatedAt"])
}

func TestFailureToRecordSubTasksDoesNotBreakTheRun(t *testing.T) {
	e := newEnv(t)
	e.script(sh("ln -s missing "+quote(filepath.Join(e.taskDir, "sub-task-a.json"))), success)
	e.run()
	equal(t, e.state()["status"], "idle")
	if len(e.warnings) == 0 {
		t.Fatal("no warning")
	}
}

func TestFailedRunKeepsTheReasonAndReturnsRepliesToTheQueue(t *testing.T) {
	e := newEnv(t)
	e.script(failing("boom")...)
	e.addAnswer("Yes")
	e.run()
	equal(t, e.state()["status"], "failed")
	equal(t, e.state()["error"], "boom")
	equal(t, e.replies()[0]["status"], "queued")
	equal(t, e.callCount(), 1)
}

func TestClarifyAgainIsDeliveredToTheResumedSessionAloneOrWithReplies(t *testing.T) {
	e := newEnv(t)
	e.script(success)
	e.run()
	fixture.WriteSubTask(t, e.taskDir, "a", doc.Doc{"state": "clarify"})

	_, err := store.RequestClarification(e.taskDir, store.NowMs())
	fixture.Must(t, err)
	alone := e.run()
	equal(t, alone.arg("--resume"), "session-1")
	matches(t, alone.Input, `follow "Clarify again"`)
	notMatches(t, alone.Input, `undefined|<reply|User replies`)
	equal(t, e.replies()[0]["status"], "handled")

	_, err = store.RequestClarification(e.taskDir, store.NowMs())
	fixture.Must(t, err)
	e.addAnswer("Use port 8080")
	input := e.run().Input
	matches(t, input, `follow "Clarify again"`)
	equal(t, strings.Count(input, "<reply "), 1)
	matches(t, input, `<reply sub-task="a" kind="answer">Use port 8080</reply>`)
	notMatches(t, input, "undefined")

	e.addAnswer("Use port 9090")
	notMatches(t, e.run().Input, "Clarify again")
}

func TestClarifyAgainStaysQueuedAfterAFailedRunAndIsDeliveredByTheNextOne(t *testing.T) {
	e := newEnv(t)
	e.script(success)
	e.run()
	fixture.WriteSubTask(t, e.taskDir, "a", doc.Doc{"state": "todo"})
	_, err := store.RequestClarification(e.taskDir, store.NowMs())
	fixture.Must(t, err)
	e.script(failing("boom")...)
	e.run()
	equal(t, e.state()["status"], "failed")
	equal(t, e.replies()[0]["kind"], "clarify-again")
	equal(t, e.replies()[0]["status"], "queued")
	e.script(success)
	matches(t, e.run().Input, `follow "Clarify again"`)
	equal(t, e.replies()[0]["status"], "handled")
}

func TestErrorResultIsAFailureEvenWithACleanExit(t *testing.T) {
	e := newEnv(t)
	e.script(step{"emit": doc.Doc{"type": "result", "subtype": "success", "is_error": true, "result": "Usage limit"}})
	e.run()
	equal(t, e.state()["status"], "failed")
	equal(t, e.state()["error"], "Usage limit")
}

func TestErrorResultFallsBackToItsErrorsAndSubtype(t *testing.T) {
	e := newEnv(t)
	e.script(step{"emit": doc.Doc{"type": "result", "subtype": "error_during_execution", "is_error": true, "errors": []any{"one", "two"}}})
	e.run()
	equal(t, e.state()["error"], "one\ntwo")
	e.script(step{"emit": doc.Doc{"type": "result", "subtype": "error_max_turns", "is_error": true}})
	e.run()
	equal(t, e.state()["error"], "error_max_turns")
}

func TestRunWithoutAResultOrKilledIsAFailure(t *testing.T) {
	e := newEnv(t)
	e.script()
	e.run()
	equal(t, e.state()["error"], "claude exited without a result")
	e.script(sh("kill -KILL $PPID"))
	e.run()
	equal(t, e.state()["error"], "claude exited with SIGKILL")
}

func TestMissingSourceDirectoryIsAFailure(t *testing.T) {
	e := newEnv(t)
	e.script(success)
	fixture.UpdateState(t, e.projectDir(), doc.Doc{"path": filepath.Join(e.home.Root, "gone")})
	e.start()
	e.finished()
	equal(t, e.state()["status"], "failed")
	matches(t, e.state()["error"], "Cannot start claude")
}

func TestStoppedRunIsInterruptedNotFailed(t *testing.T) {
	e := newEnv(t)
	e.script(hang)
	e.start()
	e.until(func() bool { return doc.Truthy(e.state()["sessionId"]) })
	e.stopRun()
	equal(t, e.state()["status"], "interrupted")
	equal(t, e.state()["error"], nil)
	equal(t, e.state()["stopReason"], "user")
}

func TestAppQuitRecordsTheStopReasonBeforeTheAgentExits(t *testing.T) {
	e := newEnv(t)
	e.script(hang)
	e.start()
	e.until(func() bool { return doc.Truthy(e.state()["sessionId"]) })
	e.runner.StopAll()
	equal(t, e.state()["stopReason"], "app-quit")
	e.finished()
	equal(t, e.state()["status"], "interrupted")
	e.start()
	equal(t, e.state()["stopReason"], nil)
	e.stopRun()
}

func TestRunRecordsItsStartTheChangesBehindEachToolResultAndItsEnd(t *testing.T) {
	e := newEnv(t)
	file := filepath.Join(e.taskDir, "sub-task-echo.json")
	e.script(
		write(filepath.Join(e.taskDir, "spec.json"), "{}"), toolResult,
		sleep(300), write(file, `{"title": "Add echo", "state": "todo"}`), toolResult,
		sleep(700), write(file, `{"title": "Add echo", "state": "done"}`), success,
	)
	e.start()
	e.until(func() bool { return strings.Contains(strings.Join(anyStrings(e.kinds()), ","), "sub-task") })
	equal(t, e.runner.IsRunning(e.taskDir), true)
	e.finished()
	jsonEqual(t, e.taskEvents(), `[
		{"kind": "created"},
		{"kind": "run-started", "resumed": false, "stoppedSubTasks": []},
		{"kind": "planner-started", "resumed": false},
		{"kind": "spec", "change": "writing"},
		{"kind": "spec", "change": "written"},
		{"kind": "sub-task", "subTaskId": "echo", "title": "Add echo", "from": null, "to": "todo"},
		{"kind": "sub-task", "subTaskId": "echo", "title": "Add echo", "from": "todo", "to": "done"},
		{"kind": "all-done"},
		{"kind": "planner-finished", "status": "finished"},
		{"kind": "run-finished"}
	]`)
}

func anyStrings(values []any) []string {
	texts := []string{}
	for _, value := range values {
		texts = append(texts, doc.Str(doc.Doc{"v": value}, "v"))
	}
	return texts
}

func TestRunThatRechecksTheSpecOnRequestRecordsIt(t *testing.T) {
	e := newEnv(t)
	e.script(success)
	e.run()
	fixture.WriteFile(t, store.SpecOf(e.taskDir), "{}")
	fixture.SetModified(t, store.SpecOf(e.taskDir), time.Now().Add(-24*time.Hour))
	fixture.WriteSubTask(t, e.taskDir, "a", doc.Doc{"state": "todo"})
	_, err := store.RequestClarification(e.taskDir, store.NowMs())
	fixture.Must(t, err)
	e.script(write(store.SpecOf(e.taskDir), `{"title": "v2"}`), success)
	e.run()
	changes := []any{}
	for _, event := range e.taskEvents() {
		if event["kind"] == "spec" {
			changes = append(changes, event["change"])
		}
	}
	equal(t, changes, []any{"written", "writing", "writing", "rechecked"})
}

func TestAgentGetsSpecJSONAsTheSpecOrTheSpecMDOfATaskFromBeforeIt(t *testing.T) {
	e := newEnv(t)
	e.script(success)
	first := e.run().systemPrompt()
	fixture.WriteFile(t, filepath.Join(e.taskDir, "spec.md"), "# Echo service")
	second := e.again().systemPrompt()
	equal(t, strings.Contains(first, "Spec: `"+store.SpecOf(e.taskDir)+"`"), true)
	equal(t, strings.Contains(second, "Spec: `"+filepath.Join(e.taskDir, "spec.md")+"`"), true)
	equal(t, strings.Contains(second, "{{SPEC}}"), false)
}

func TestRunRecordsSpecWritingOnlyInTheSpecPhase(t *testing.T) {
	e := newEnv(t)
	e.script(success)
	fixture.UpdateState(t, e.taskDir, doc.Doc{"auto": false})
	e.run()
	fixture.WriteSubTask(t, e.taskDir, "a", doc.Doc{"state": "todo"})
	e.again()
	jsonEqual(t, e.taskEvents()[1:], `[
		{"kind": "run-started", "resumed": false, "stoppedSubTasks": []},
		{"kind": "planner-started", "resumed": false},
		{"kind": "spec", "change": "writing"},
		{"kind": "planner-finished", "status": "finished"},
		{"kind": "run-finished"},
		{"kind": "sub-task", "subTaskId": "a", "from": null, "to": "todo"},
		{"kind": "run-started", "resumed": true, "stoppedSubTasks": []},
		{"kind": "planner-started", "resumed": true},
		{"kind": "planner-finished", "status": "finished"},
		{"kind": "run-finished"}
	]`)
}

func TestChangesMadeBetweenRunsAreRecordedBeforeTheNextStart(t *testing.T) {
	e := newEnv(t)
	e.script(success)
	fixture.WriteSubTask(t, e.taskDir, "a", doc.Doc{"state": "todo"})
	e.start()
	equal(t, e.kinds(), []any{"created", "sub-task", "run-started", "planner-started"})
	e.finished()
}

func runEvents(e *env) []doc.Doc {
	result := []doc.Doc{}
	for _, event := range e.taskEvents() {
		if strings.HasPrefix(doc.Str(event, "kind"), "run-") {
			result = append(result, event)
		}
	}
	return result
}

func TestReplyQueuedWhileThePlannerRunsStartsItAgainInTheSameRun(t *testing.T) {
	e := newEnv(t)
	e.script(sleep(300), success)
	e.start()
	e.addAnswer("Yes")
	e.until(func() bool { return e.replies()[0]["status"] == "handled" })
	e.finished()
	equal(t, e.callCount(), 2)
	jsonEqual(t, runEvents(e), `[
		{"kind": "run-started", "resumed": false, "stoppedSubTasks": []},
		{"kind": "run-finished"}
	]`)
}

func TestFailedRunRecordsTheError(t *testing.T) {
	e := newEnv(t)
	e.script(failing("boom")...)
	e.run()
	jsonEqual(t, e.last(1), `[{"kind": "run-failed", "error": "boom"}]`)
}

func TestPlannerRecordsItsFailedToolCalls(t *testing.T) {
	e := newEnv(t)
	e.script(toolUse("t1", "Read", doc.Doc{"file_path": "missing.go"}), toolError("t1", "<tool_use_error>File does not exist.</tool_use_error>"), success)
	e.run()
	jsonEqual(t, e.eventsOf("tool-failed"), `[{"kind": "tool-failed", "tool": "Read", "input": "missing.go", "error": "File does not exist.", "minor": false}]`)
}

func TestStoppedRunRecordsTheReasonOnceBeforeTheAgentExits(t *testing.T) {
	e := newEnv(t)
	e.script(hang)
	stops := []struct {
		stop   func()
		reason string
	}{
		{func() { e.runner.Stop(e.taskDir, "user") }, "user"},
		{e.runner.StopAll, "app-quit"},
	}
	for _, stop := range stops {
		e.start()
		stop.stop()
		jsonEqual(t, e.last(1), `[{"kind": "run-stopped", "reason": "`+stop.reason+`"}]`)
		stop.stop()
		e.finished()
		last := e.last(5)
		equal(t, []any{last[0]["kind"], last[1]["kind"], last[2]["change"], last[3]["kind"]}, []any{"run-started", "planner-started", "writing", "run-stopped"})
		jsonEqual(t, last[4], `{"kind": "planner-finished", "status": "stopped"}`)
	}
}

func TestCrashIsRecordedWhenTheTaskIsResumed(t *testing.T) {
	e := newEnv(t)
	e.script(success)
	fixture.UpdateState(t, e.taskDir, doc.Doc{"status": "running", "sessionId": "session-1", "plannerPending": true})
	_, err := store.RecoverInterrupted(e.home.ProjectsDir)
	fixture.Must(t, err)
	e.run()
	jsonEqual(t, e.taskEvents()[1:], `[
		{"kind": "run-stopped", "reason": "crash"},
		{"kind": "run-started", "resumed": true, "stoppedSubTasks": []},
		{"kind": "planner-started", "resumed": true},
		{"kind": "spec", "change": "writing"},
		{"kind": "planner-finished", "status": "finished"},
		{"kind": "run-finished"}
	]`)
}

func TestAppQuitRightAfterAStopByTheUserDoesNotResumeTheTaskAtTheNextStart(t *testing.T) {
	e := newEnv(t)
	e.startRun(slowToStop, hang)
	fixture.Must(t, e.runner.StopTask(e.taskDir))
	e.runner.StopAll()
	e.finished()
	equal(t, e.state()["stopReason"], "user")
	resumed, err := store.RecoverInterrupted(e.home.ProjectsDir)
	fixture.Must(t, err)
	equal(t, resumed, []string{})
}

func (e *env) clarifyProject() {
	fixture.Must(e.t, e.runner.ClarifyProject(e.projectDir()))
}

func TestProjectClarifyRunsTheSkillOnTheSourceDirectoryAndWritesTheSpecToTheProject(t *testing.T) {
	e := newEnv(t)
	e.script(success)
	e.clarifyProject()
	equal(t, e.projectState()["specStatus"], "running")
	e.runner.Wait(e.projectDir())
	equal(t, e.projectState()["specStatus"], "idle")
	equal(t, e.projectState()["specError"], nil)
	clarify := e.calls()[0]
	equal(t, clarify.Cwd, e.home.SourceDir)
	equal(t, clarify.arg("--add-dir"), e.projectDir())
	equal(t, clarify.has("--append-system-prompt"), false)
	equal(t, strings.HasPrefix(clarify.Input, "/clarify "+e.home.SourceDir+"\n"), true)
	equal(t, strings.Contains(clarify.Input, store.SpecOf(e.projectDir())), true)
	equal(t, exists(filepath.Join(e.projectDir(), "events.jsonl")), false)
}

func TestProjectClarifyOfANewProjectStartsAManualTaskThatOnlyPlans(t *testing.T) {
	e := newEnv(t)
	e.script(sh(`target=$(printf '%s' "$CLAUDE_INPUT" | grep -o '[^ ]*new-project\.json' | head -1)
printf '{"description": "Implement my-service"}' > "$target"`), success)
	e.clarifyProject()
	e.runner.WaitIdle()
	equal(t, e.projectState()["specError"], nil)
	newTask := doc.Str(e.projectState(), "newProjectTask")
	if newTask == "" {
		t.Fatal("no new project task")
	}
	equal(t, e.callCount(), 2)
	clarify, plan := e.calls()[0], e.calls()[1]
	equal(t, strings.Contains(clarify.Input, store.NewProjectFileOf(e.projectDir())), true)
	newState, err := store.ReadState(filepath.Join(e.projectDir(), "tasks", newTask))
	fixture.Must(t, err)
	equal(t, newState["auto"], false)
	matches(t, plan.Input, "Implement my-service")

	e.clarifyProject()
	e.runner.WaitIdle()
	equal(t, e.callCount(), 3)
}

func TestProjectClarifyReportsAnInvalidNewProjectFile(t *testing.T) {
	e := newEnv(t)
	e.script(write(store.NewProjectFileOf(e.projectDir()), "{"), success)
	e.clarifyProject()
	e.runner.WaitIdle()
	equal(t, e.projectState()["specStatus"], "idle")
	matches(t, e.projectState()["specError"], "^Cannot create the task of the new project")
}

func TestFailedProjectClarifyKeepsTheReason(t *testing.T) {
	e := newEnv(t)
	e.script(failing("boom")...)
	e.clarifyProject()
	e.runner.WaitIdle()
	equal(t, e.projectState()["specStatus"], "failed")
	equal(t, e.projectState()["specError"], "boom")
}

func (e *env) finishTaskWithSpec() {
	fixture.WriteSubTask(e.t, e.taskDir, "a", doc.Doc{"state": "done"})
	fixture.WriteFile(e.t, store.SpecOf(e.taskDir), "{}")
}

func TestProjectClarifyWithASpecRefreshesItFromFinishedTasksAndRecordsThemOnce(t *testing.T) {
	e := newEnv(t)
	fixture.WriteFile(t, store.SpecOf(e.projectDir()), "{}")
	e.finishTaskWithSpec()
	e.script(success)
	e.clarifyProject()
	e.runner.WaitIdle()
	equal(t, e.projectState()["specTasks"], []any{filepath.Base(e.taskDir)})
	e.clarifyProject()
	e.runner.WaitIdle()
	refresh, again := e.calls()[0], e.calls()[1]
	equal(t, strings.HasPrefix(refresh.Input, "/clarify refresh of the project spec "+store.SpecOf(e.projectDir())+"\n"), true)
	equal(t, strings.Contains(refresh.Input, "- task:"+filepath.Base(e.taskDir)+" "+store.SpecOf(e.taskDir)), true)
	equal(t, strings.Contains(refresh.Input, "Write the spec to "+store.SpecOf(e.projectDir())), true)
	equal(t, strings.Contains(refresh.Input, "new-project.json"), false)
	matches(t, again.Input, "No finished tasks to fold in")
}

func TestFailedProjectRefreshFoldsInNoTask(t *testing.T) {
	e := newEnv(t)
	fixture.WriteFile(t, filepath.Join(e.projectDir(), "spec.md"), "# my-service")
	e.finishTaskWithSpec()
	e.script(failing("boom")...)
	e.clarifyProject()
	e.runner.WaitIdle()
	equal(t, strings.HasPrefix(e.calls()[0].Input, "/clarify refresh of the project spec "+filepath.Join(e.projectDir(), "spec.md")+"\n"), true)
	equal(t, e.projectState()["specTasks"], nil)
	project, err := store.ReadProject(e.projectDir())
	fixture.Must(t, err)
	equal(t, len(project["tasksToFold"].([]store.SpecToFold)), 1)
}

func async(action func() error) chan error {
	result := make(chan error, 1)
	go func() { result <- action() }()
	return result
}

func TestDeletingAProjectStopsTheAgentsOfItsTaskAndItsSpecFirst(t *testing.T) {
	e := newEnv(t)
	otherSource := filepath.Join(e.home.Root, "other")
	fixture.Must(t, os.MkdirAll(otherSource, 0o755))
	otherTask := e.createTask(store.TaskInput{Description: "Other", SourceDir: otherSource})
	e.startRun(slowToStop, hang)
	e.clarifyProject()
	fixture.Must(t, e.runner.Start(otherTask))
	e.until(func() bool { return e.callCount() == 3 })

	deletion := async(func() error { return e.runner.DeleteProject(e.projectDir()) })
	pause(50)
	equal(t, e.runner.IsRunning(e.taskDir) && e.runner.IsRunning(e.projectDir()) && exists(e.projectDir()), true)
	fixture.Must(t, <-deletion)
	equal(t, e.runner.IsRunning(e.taskDir) || e.runner.IsRunning(e.projectDir()) || exists(e.projectDir()), false)
	equal(t, e.runner.IsRunning(otherTask) && exists(otherSource), true)
	pause(200)
	equal(t, exists(e.projectDir()), false)
}

func TestAgentRestartedWhileItsTaskIsBeingDeletedIsStoppedToo(t *testing.T) {
	for _, deleteProject := range []bool{false, true} {
		e := newEnv(t)
		e.startRun(slowToStop, hang)
		deletion := async(func() error {
			if deleteProject {
				return e.runner.DeleteProject(e.projectDir())
			}
			return e.runner.DeleteTask(e.taskDir)
		})
		e.until(func() bool { return e.state()["stopReason"] == "user" })
		e.start()
		equal(t, e.state()["stopReason"], nil)
		fixture.Must(t, <-deletion)
		pause(200)
		equal(t, e.runner.IsRunning(e.taskDir) || exists(e.taskDir), false)
	}
}

func TestRefusedDeletionDoesNotStopTheAgent(t *testing.T) {
	e := newEnv(t)
	worktree := filepath.Join(e.taskDir, "worktrees", "a")
	fixture.Must(t, os.MkdirAll(worktree, 0o755))
	_, err := store.CreateProject(e.home.ProjectsDir, worktree)
	fixture.Must(t, err)
	e.startRun(slowToStop, hang)
	matches(t, e.runner.DeleteProject(e.projectDir()), "contains the sources")
	matches(t, e.runner.DeleteProject(e.taskDir), "Not a project directory")
	matches(t, e.runner.DeleteTask(e.taskDir), "contains the sources")
	matches(t, e.runner.DeleteTask(e.projectDir()), "Not a task directory")
	pause(600)
	equal(t, e.runner.IsRunning(e.taskDir) && exists(worktree), true)
	equal(t, e.state()["stopReason"], nil)
	e.stopRun()
}

func TestDeletingATaskStopsOnlyItsAgentFirst(t *testing.T) {
	e := newEnv(t)
	sibling := e.createTask(store.TaskInput{Description: "Sibling"})
	e.startRun(slowToStop, hang)
	e.clarifyProject()
	fixture.Must(t, e.runner.Start(sibling))
	e.until(func() bool { return e.callCount() == 3 })

	deletion := async(func() error { return e.runner.DeleteTask(e.taskDir) })
	pause(50)
	equal(t, e.runner.IsRunning(e.taskDir) && exists(e.taskDir), true)
	fixture.Must(t, <-deletion)
	equal(t, e.runner.IsRunning(e.taskDir) || exists(e.taskDir), false)
	pause(600)
	equal(t, exists(e.taskDir), false)
	equal(t, e.runner.IsRunning(sibling) && e.runner.IsRunning(e.projectDir()) && exists(sibling), true)
	state, err := store.ReadState(sibling)
	fixture.Must(t, err)
	equal(t, state["stopReason"], nil)
}

func TestDeletingASubTaskInterruptsTheAgentRemovesTheFilesAfterItsExitAndContinuesWithTheOthers(t *testing.T) {
	e := newEnv(t)
	file := filepath.Join(e.taskDir, "sub-task-a.json")
	worktree := filepath.Join(e.taskDir, "worktrees", "a")
	fixture.Must(t, os.MkdirAll(worktree, 0o755))
	fixture.UpdateState(t, e.taskDir, doc.Doc{"auto": false})
	e.writeSubTask("a", doc.Doc{"state": "todo"})
	e.writeSubTask("b", doc.Doc{"state": "todo", "dependsOn": []any{"a"}})
	e.startRun(doc.Doc{"delayMs": 400, "sh": "printf '%s' " + quote(`{"title": "A", "state": "todo"}`) + " > " + quote(file)}, hang)
	deletion := async(func() error { return e.runner.DeleteSubTask(e.taskDir, "a") })
	e.until(func() bool { return e.state()["stopReason"] == "sub-task-deletion" })
	equal(t, e.runner.IsRunning(e.taskDir) && exists(file) && exists(worktree), true)
	fixture.Must(t, <-deletion)
	equal(t, e.runner.IsRunning(e.taskDir), true)
	equal(t, exists(file) || exists(worktree), false)
	equal(t, e.state()["status"], "running")
	equal(t, e.state()["stopReason"], nil)
	e.until(func() bool { return e.callCount() == 2 })
	second := e.calls()[1]
	equal(t, second.arg("--resume"), "session-1")
	matches(t, second.Input, `deleted these sub-tasks: a\. .* Do not create them again`)
	equal(t, len(store.TaskSubTasks(e.task())), 1)
	equal(t, e.subTask("b")["dependsOn"], []any{})
	jsonEqual(t, e.last(3), `[
		{"kind": "sub-task", "subTaskId": "a", "title": "A", "from": "todo", "to": null},
		{"kind": "run-started", "resumed": true, "stoppedSubTasks": []},
		{"kind": "planner-started", "resumed": true}
	]`)
	e.stopRun()
}

func TestDeletingASubTaskOfATaskThatDoesNotRunOnlyRecordsIt(t *testing.T) {
	e := newEnv(t)
	e.script(success)
	fixture.UpdateState(t, e.taskDir, doc.Doc{"auto": false})
	for _, id := range []string{"a", "b"} {
		e.writeSubTask(id, doc.Doc{"state": "todo"})
	}
	e.run()
	fixture.Must(t, e.runner.DeleteSubTask(e.taskDir, "a"))
	equal(t, e.runner.IsRunning(e.taskDir), false)
	equal(t, e.callCount(), 1)
	jsonEqual(t, e.last(1), `[{"kind": "sub-task", "subTaskId": "a", "title": "A", "from": "todo", "to": null}]`)
	for range 2 {
		input := e.again().Input
		matches(t, input, `deleted these sub-tasks: a\.`)
		notMatches(t, input, `<reply|undefined`)
	}
}

func TestDeletedSubTaskThatWasNotInTheLogYetIsRecordedWithItsRemoval(t *testing.T) {
	e := newEnv(t)
	for _, id := range []string{"a", "b"} {
		e.writeSubTask(id, doc.Doc{"state": "todo"})
	}
	fixture.Must(t, e.runner.DeleteSubTask(e.taskDir, "a"))
	changes := [][]any{}
	for _, event := range e.taskEvents() {
		if event["subTaskId"] == "a" {
			changes = append(changes, []any{event["from"], event["to"]})
		}
	}
	equal(t, changes, [][]any{{nil, "todo"}, {"todo", nil}})
}

func TestDeletingASubTaskDoesNotContinueATaskThatIsBeingStoppedByTheUserOrTheApp(t *testing.T) {
	e := newEnv(t)
	fixture.UpdateState(t, e.taskDir, doc.Doc{"auto": false})
	for _, id := range []string{"a", "b", "c"} {
		e.writeSubTask(id, doc.Doc{"state": "todo"})
	}
	e.startRun(slowToStop, hang)
	fixture.Must(t, e.runner.StopTask(e.taskDir))
	fixture.Must(t, e.runner.DeleteSubTask(e.taskDir, "a"))
	equal(t, e.runner.IsRunning(e.taskDir), false)
	equal(t, e.state()["stopReason"], "user")

	e.startRun(slowToStop, hang)
	deletion := async(func() error { return e.runner.DeleteSubTask(e.taskDir, "b") })
	e.until(func() bool { return e.state()["stopReason"] == "sub-task-deletion" })
	e.runner.StopAll()
	fixture.Must(t, <-deletion)
	equal(t, e.runner.IsRunning(e.taskDir), false)
	equal(t, e.state()["stopReason"], "app-quit")
	equal(t, e.callCount(), 2)
}

func TestRefusedDeletionOfASubTaskDoesNotStopTheAgentAFailedOneContinuesIt(t *testing.T) {
	e := newEnv(t)
	fixture.UpdateState(t, e.taskDir, doc.Doc{"auto": false})
	e.writeSubTask("a", doc.Doc{"state": "todo"})
	e.startRun(slowToStop, hang)
	matches(t, e.runner.DeleteSubTask(e.taskDir, "a"), "only sub-task")
	matches(t, e.runner.DeleteSubTask(e.taskDir, "b"), "Unknown sub-task")
	equal(t, e.state()["stopReason"], nil)

	e.writeSubTask("b", doc.Doc{"state": "todo"})
	deletion := async(func() error { return e.runner.DeleteSubTask(e.taskDir, "b") })
	e.until(func() bool { return e.state()["stopReason"] == "sub-task-deletion" })
	fixture.Must(t, os.Remove(filepath.Join(e.taskDir, "sub-task-b.json")))
	matches(t, <-deletion, "Unknown sub-task")
	e.until(func() bool { return e.callCount() == 2 })
	equal(t, e.runner.IsRunning(e.taskDir), true)
	equal(t, e.state()["stopReason"], nil)
	e.stopRun()
}

func TestOnlyOneRunnerDrivesATask(t *testing.T) {
	e := newEnv(t)
	e.startRun(nil, hang)
	other := e.newRunner()
	var held *lock.HeldError
	if err := other.Start(e.taskDir); !errors.As(err, &held) {
		t.Fatalf("error %v", err)
	}
	equal(t, e.callCount(), 1)
	e.stopRun()
	equal(t, lock.Holder(e.taskDir), 0)
	e.script(success)
	fixture.Must(t, other.Start(e.taskDir))
	other.Wait(e.taskDir)
	equal(t, e.callCount(), 2)
}
