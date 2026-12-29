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
	"github.com/elevenetc/clarity/cli/internal/runner"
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
	before := store.NowMs()
	e.script(write(file, `{"state": "todo"}`), userEvent, step{"waitFile": proceed}, write(file, `{"state": "in_progress"}`), userEvent, success)
	e.start()
	e.until(func() bool { return e.subTask("a") != nil && e.subTask("a")["createdAt"] != nil })
	equal(t, e.runner.IsRunning(e.taskDir), true)
	createdAt, updatedAt := e.subTask("a")["createdAt"].(float64), e.subTask("a")["updatedAt"].(float64)
	if createdAt < before-1000 || createdAt > store.NowMs() {
		t.Fatalf("createdAt %v", createdAt)
	}
	fixture.WriteFile(t, proceed, "")
	e.finished()
	equal(t, e.subTask("a")["state"], "in_progress")
	equal(t, e.subTask("a")["createdAt"], createdAt)
	if e.subTask("a")["updatedAt"].(float64) <= updatedAt {
		t.Fatal("not updated")
	}

	e.script(write(file, `{"state": "done"}`), userEvent, success)
	e.run()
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

func TestEveryMessageStatesWhatMayBeImplemented(t *testing.T) {
	e := newEnv(t)
	e.script(success)
	matches(t, e.run().Input, "Mode: auto")
	fixture.UpdateState(t, e.taskDir, doc.Doc{"auto": nil})
	matches(t, e.run().Input, "Mode: auto")
	fixture.UpdateState(t, e.taskDir, doc.Doc{"auto": false})
	matches(t, e.run().Input, `Mode: manual. No sub-task is started`)

	fixture.WriteSubTask(t, e.taskDir, "a", doc.Doc{"state": "todo"})
	e.reply("a", "start", "")
	matches(t, e.run().Input, `only the started sub-tasks: a\.`)
	matches(t, e.run().Input, `only the started sub-tasks: a\.`)
}

func TestAnsweredSubTaskWaitsInTodoForAStart(t *testing.T) {
	for _, auto := range []bool{false, true} {
		e := newEnv(t)
		e.script(success)
		fixture.UpdateState(t, e.taskDir, doc.Doc{"auto": auto})
		fixture.WriteSubTask(t, e.taskDir, "a", doc.Doc{"state": "clarify"})
		e.reply("a", "answer", "x")
		input := e.run().Input
		if auto {
			matches(t, input, `Implement all sub-tasks except: a\. Leave these in todo\.`)
		} else {
			matches(t, input, `No sub-task is started: do not implement anything\.`)
		}
	}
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
		{"kind": "spec", "change": "writing"},
		{"kind": "spec", "change": "written"},
		{"kind": "sub-task", "subTaskId": "echo", "title": "Add echo", "from": null, "to": "todo"},
		{"kind": "sub-task", "subTaskId": "echo", "title": "Add echo", "from": "todo", "to": "done"},
		{"kind": "all-done"},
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
	second := e.run().systemPrompt()
	equal(t, strings.Contains(first, "Spec: `"+store.SpecOf(e.taskDir)+"`"), true)
	equal(t, strings.Contains(second, "Spec: `"+filepath.Join(e.taskDir, "spec.md")+"`"), true)
	equal(t, strings.Contains(second, "{{SPEC}}"), false)
}

func TestRunRecordsSpecWritingOnlyInTheSpecPhase(t *testing.T) {
	e := newEnv(t)
	e.script(success)
	e.run()
	fixture.WriteSubTask(t, e.taskDir, "a", doc.Doc{"state": "todo"})
	e.run()
	jsonEqual(t, e.taskEvents()[1:], `[
		{"kind": "run-started", "resumed": false, "stoppedSubTasks": []},
		{"kind": "spec", "change": "writing"},
		{"kind": "run-finished"},
		{"kind": "sub-task", "subTaskId": "a", "from": null, "to": "todo"},
		{"kind": "run-started", "resumed": true, "stoppedSubTasks": []},
		{"kind": "run-finished"}
	]`)
}

func TestChangesMadeBetweenRunsAreRecordedBeforeTheNextStart(t *testing.T) {
	e := newEnv(t)
	e.script(success)
	fixture.WriteSubTask(t, e.taskDir, "a", doc.Doc{"state": "todo"})
	e.start()
	equal(t, e.kinds(), []any{"created", "sub-task", "run-started"})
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

func TestRunRestartedForAQueuedReplyFinishesInTheLogBeforeTheNextOneStarts(t *testing.T) {
	e := newEnv(t)
	e.script(sleep(300), success)
	e.start()
	e.addAnswer("Yes")
	e.until(func() bool { return e.replies()[0]["status"] == "handled" })
	e.finished()
	jsonEqual(t, runEvents(e), `[
		{"kind": "run-started", "resumed": false, "stoppedSubTasks": []},
		{"kind": "run-finished"},
		{"kind": "run-started", "resumed": true, "stoppedSubTasks": []},
		{"kind": "run-finished"}
	]`)
}

func TestFailedRunRecordsTheError(t *testing.T) {
	e := newEnv(t)
	e.script(failing("boom")...)
	e.run()
	jsonEqual(t, e.last(1), `[{"kind": "run-failed", "error": "boom"}]`)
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
		equal(t, []any{e.last(3)[0]["kind"], e.last(3)[1]["change"], e.last(3)[2]["kind"]}, []any{"run-started", "writing", "run-stopped"})
	}
}

func TestCrashIsRecordedWhenTheTaskIsResumed(t *testing.T) {
	e := newEnv(t)
	e.script(success)
	fixture.UpdateState(t, e.taskDir, doc.Doc{"status": "running", "sessionId": "session-1"})
	_, err := store.RecoverInterrupted(e.home.ProjectsDir)
	fixture.Must(t, err)
	e.run()
	jsonEqual(t, e.taskEvents()[1:], `[
		{"kind": "run-stopped", "reason": "crash"},
		{"kind": "run-started", "resumed": true, "stoppedSubTasks": []},
		{"kind": "spec", "change": "writing"},
		{"kind": "run-finished"}
	]`)
}

func TestStoppingASubTaskResumesTheSessionForTheOthersAndHoldsTheStoppedOne(t *testing.T) {
	e := newEnv(t)
	e.writeSubTask("a", doc.Doc{"state": "in_progress"})
	e.writeSubTask("b", doc.Doc{"state": "in_progress"})
	e.startRun(slowToStop, hang)
	fixture.Must(t, e.runner.StopSubTask(e.taskDir, "a"))
	equal(t, e.state()["stopReason"], "restart")
	matches(t, e.runner.StopSubTask(e.taskDir, "b"), "not running")
	e.until(func() bool { return e.callCount() == 2 })
	equal(t, e.state()["status"], "running")
	equal(t, e.state()["stopReason"], nil)
	equal(t, []any{e.subTask("a")["stopped"], e.subTask("b")["stopped"]}, []any{true, false})
	matches(t, e.runner.StopSubTask(e.taskDir, "a"), "not in progress")
	second := e.calls()[1]
	equal(t, second.arg("--resume"), "session-1")
	matches(t, second.Input, `stopped these sub-tasks: a\. Do not work on them`)
	e.stopRun()
	jsonEqual(t, e.last(4), `[
		{"kind": "run-started", "resumed": false, "stoppedSubTasks": []},
		{"kind": "sub-task-stopped", "subTaskId": "a", "title": "A"},
		{"kind": "run-started", "resumed": true, "stoppedSubTasks": ["a"]},
		{"kind": "run-stopped", "reason": "user"}
	]`)
}

func TestStoppingTheOnlySubTaskThatCanMoveStopsTheTask(t *testing.T) {
	e := newEnv(t)
	e.writeSubTask("a", doc.Doc{"state": "in_progress"})
	e.writeSubTask("b", doc.Doc{"state": "todo", "dependsOn": []any{"a"}})
	e.startRun(slowToStop, hang)
	fixture.Must(t, e.runner.StopSubTask(e.taskDir, "a"))
	e.finished()
	pause(200)
	equal(t, e.callCount(), 1)
	equal(t, e.state()["status"], "interrupted")
	equal(t, e.state()["stopReason"], "user")
	kinds := e.kinds()
	equal(t, kinds[len(kinds)-2:], []any{"sub-task-stopped", "run-stopped"})
}

func TestOnlyASubTaskInProgressOfARunningTaskCanBeStopped(t *testing.T) {
	e := newEnv(t)
	e.writeSubTask("a", doc.Doc{"state": "in_progress"})
	e.writeSubTask("b", doc.Doc{"state": "todo"})
	matches(t, e.runner.StopSubTask(e.taskDir, "a"), "not running")
	e.startRun(slowToStop, hang)
	matches(t, e.runner.StopSubTask(e.taskDir, "b"), "not in progress")
	matches(t, e.runner.StopSubTask(e.taskDir, "c"), "Unknown")
	equal(t, e.state()["stopReason"], nil)
	e.stopRun()
}

func TestAfterStoppingAllSubTasksASingleOneCanBeResumedOrAllWithTheTask(t *testing.T) {
	e := newEnv(t)
	e.writeSubTask("a", doc.Doc{"state": "in_progress"})
	e.writeSubTask("b", doc.Doc{"state": "in_progress"})
	e.startRun(slowToStop, hang)
	fixture.Must(t, e.runner.StopTask(e.taskDir))
	e.finished()
	equal(t, e.state()["stoppedSubTasks"], []any{"a", "b"})
	equal(t, e.state()["stopReason"], "user")
	equal(t, e.callCount(), 1)

	e.script(success)
	e.reply("a", "resume", "")
	e.run()
	matches(t, e.calls()[1].Input, `stopped these sub-tasks: b\.`)
	matches(t, e.calls()[1].Input, `<reply sub-task="a" kind="resume"></reply>`)

	fixture.Must(t, e.runner.Resume(e.taskDir))
	e.finished()
	notMatches(t, e.calls()[2].Input, `stopped these sub-tasks|undefined`)
}

func TestSubTaskResumedWhileTheAgentWorksOnOthersIsContinuedAfterThatRun(t *testing.T) {
	e := newEnv(t)
	e.writeSubTask("a", doc.Doc{"state": "in_progress"})
	e.writeSubTask("b", doc.Doc{"state": "in_progress"})
	_, err := store.MarkStopped(e.taskDir, []string{"a"})
	fixture.Must(t, err)
	e.startRun(nil, sleep(400), success)
	e.reply("a", "resume", "")
	e.start()
	equal(t, e.state()["stopReason"], nil)
	equal(t, e.subTask("a")["replyPending"], true)
	e.until(func() bool { return e.callCount() == 2 })
	matches(t, e.calls()[1].Input, `<reply sub-task="a" kind="resume">`)
	e.finished()
}

func TestResumeWhileTheAgentIsBeingStoppedStartsItAgainAfterTheExit(t *testing.T) {
	e := newEnv(t)
	e.writeSubTask("a", doc.Doc{"state": "in_progress"})
	e.startRun(slowToStop, hang)
	fixture.Must(t, e.runner.StopTask(e.taskDir))
	e.reply("a", "resume", "")
	e.start()
	equal(t, e.callCount(), 1)
	e.until(func() bool { return e.callCount() == 2 })
	equal(t, e.state()["stoppedSubTasks"], []any{})
	e.stopRun()
}

func TestAppQuitCancelsARestartAndLetsTheTaskResumeAtTheNextStart(t *testing.T) {
	e := newEnv(t)
	e.writeSubTask("a", doc.Doc{"state": "in_progress"})
	e.writeSubTask("b", doc.Doc{"state": "in_progress"})
	e.startRun(slowToStop, hang)
	fixture.Must(t, e.runner.StopSubTask(e.taskDir, "a"))
	e.runner.StopAll()
	e.start()
	equal(t, e.state()["stopReason"], "app-quit")
	e.finished()
	pause(200)
	equal(t, e.callCount(), 1)
	equal(t, e.state()["status"], "interrupted")
	resumed, err := store.RecoverInterrupted(e.home.ProjectsDir)
	fixture.Must(t, err)
	equal(t, resumed, []string{e.taskDir})
	equal(t, e.state()["stoppedSubTasks"], []any{"a"})
}

func TestAppQuitRightAfterAStopByTheUserDoesNotResumeTheTaskAtTheNextStart(t *testing.T) {
	e := newEnv(t)
	e.writeSubTask("a", doc.Doc{"state": "in_progress"})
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
	matches(t, plan.Input, `Mode: manual\. No sub-task is started`)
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

func TestDeletingAProjectCancelsAPendingRestartOfItsAgent(t *testing.T) {
	e := newEnv(t)
	e.writeSubTask("a", doc.Doc{"state": "in_progress"})
	e.writeSubTask("b", doc.Doc{"state": "in_progress"})
	e.startRun(slowToStop, hang)
	fixture.Must(t, e.runner.StopSubTask(e.taskDir, "a"))
	equal(t, e.state()["stopReason"], "restart")
	fixture.Must(t, e.runner.DeleteProject(e.projectDir()))
	pause(200)
	equal(t, e.callCount(), 1)
	equal(t, e.runner.IsRunning(e.taskDir) || exists(e.taskDir), false)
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
		equal(t, e.state()["stopReason"], "restart")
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

func TestDeletingATaskCancelsAPendingRestartOfItsAgent(t *testing.T) {
	e := newEnv(t)
	e.writeSubTask("a", doc.Doc{"state": "in_progress"})
	e.writeSubTask("b", doc.Doc{"state": "in_progress"})
	e.startRun(slowToStop, hang)
	fixture.Must(t, e.runner.StopSubTask(e.taskDir, "a"))
	fixture.Must(t, e.runner.DeleteTask(e.taskDir))
	pause(200)
	equal(t, e.callCount(), 1)
	equal(t, e.runner.IsRunning(e.taskDir) || exists(e.taskDir), false)
}

func TestDeletingASubTaskInterruptsTheAgentRemovesTheFilesAfterItsExitAndContinuesWithTheOthers(t *testing.T) {
	e := newEnv(t)
	file := filepath.Join(e.taskDir, "sub-task-a.json")
	worktree := filepath.Join(e.taskDir, "worktrees", "a")
	fixture.Must(t, os.MkdirAll(worktree, 0o755))
	e.writeSubTask("a", doc.Doc{"state": "in_progress"})
	e.writeSubTask("b", doc.Doc{"state": "todo", "dependsOn": []any{"a"}})
	e.startRun(doc.Doc{"delayMs": 400, "sh": "printf '%s' " + quote(`{"title": "A", "state": "in_progress"}`) + " > " + quote(file)}, hang)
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
	jsonEqual(t, e.last(2), `[
		{"kind": "sub-task", "subTaskId": "a", "title": "A", "from": "in_progress", "to": null},
		{"kind": "run-started", "resumed": true, "stoppedSubTasks": []}
	]`)
	e.stopRun()
}

func TestDeletingASubTaskOfATaskThatDoesNotRunOnlyRecordsIt(t *testing.T) {
	e := newEnv(t)
	e.script(success)
	fixture.UpdateState(t, e.taskDir, doc.Doc{"auto": false})
	for _, id := range []string{"a", "b"} {
		e.writeSubTask(id, doc.Doc{"state": "todo"})
		e.reply(id, "start", "")
	}
	e.run()
	fixture.Must(t, e.runner.DeleteSubTask(e.taskDir, "a"))
	equal(t, e.runner.IsRunning(e.taskDir), false)
	equal(t, e.callCount(), 1)
	jsonEqual(t, e.last(1), `[{"kind": "sub-task", "subTaskId": "a", "title": "A", "from": "todo", "to": null}]`)
	for range 2 {
		input := e.run().Input
		matches(t, input, `only the started sub-tasks: b\.`)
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

func TestDeletedSubTaskIsNotNamedAsPostponed(t *testing.T) {
	e := newEnv(t)
	e.script(success)
	for _, id := range []string{"a", "b"} {
		e.writeSubTask(id, doc.Doc{"state": "clarify"})
	}
	e.reply("a", "answer", "x")
	e.run()
	fixture.Must(t, e.runner.DeleteSubTask(e.taskDir, "a"))
	matches(t, e.run().Input, `Mode: auto\. Implement all sub-tasks\.\n`)
}

func TestDeletingASubTaskWhileAnotherOneIsBeingStoppedStartsTheAgentOnce(t *testing.T) {
	e := newEnv(t)
	for _, id := range []string{"a", "b", "c"} {
		e.writeSubTask(id, doc.Doc{"state": "in_progress"})
	}
	e.startRun(slowToStop, hang)
	fixture.Must(t, e.runner.StopSubTask(e.taskDir, "a"))
	equal(t, e.state()["stopReason"], "restart")
	fixture.Must(t, e.runner.DeleteSubTask(e.taskDir, "b"))
	e.until(func() bool { return e.callCount() == 2 })
	matches(t, e.calls()[1].Input, `stopped these sub-tasks: a\.`)
	matches(t, e.calls()[1].Input, `deleted these sub-tasks: b\.`)
	e.stopRun()
	equal(t, e.callCount(), 2)
}

func TestDeletingASubTaskDoesNotContinueATaskThatIsBeingStoppedByTheUserOrTheApp(t *testing.T) {
	e := newEnv(t)
	for _, id := range []string{"a", "b", "c"} {
		e.writeSubTask(id, doc.Doc{"state": "in_progress"})
	}
	e.startRun(slowToStop, hang)
	fixture.Must(t, e.runner.StopTask(e.taskDir))
	fixture.Must(t, e.runner.DeleteSubTask(e.taskDir, "a"))
	equal(t, e.runner.IsRunning(e.taskDir), false)
	equal(t, e.state()["stopReason"], "user")
	equal(t, e.state()["stoppedSubTasks"], []any{"b", "c"})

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
	e.writeSubTask("a", doc.Doc{"state": "in_progress"})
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

func TestTheAgentMergesSubTasksInTheTaskWorktreeAndLeavesTheFinalMergeToTheApp(t *testing.T) {
	e := newEnv(t)
	source := filepath.Join(e.home.Root, "service")
	fixture.Must(t, os.MkdirAll(source, 0o755))
	git := func(args ...string) string { return fixture.Git(t, source, args...) }
	git("init", "-q", "-b", "trunk")
	git("config", "user.name", "Test")
	git("config", "user.email", "test@example.com")
	git("config", "commit.gpgSign", "false")
	git("commit", "-qm", "Initial", "--allow-empty")
	initial := git("rev-parse", "HEAD")
	e.taskDir = e.createTask(store.TaskInput{Description: "Add echo", SourceDir: source, RequireReview: true, FeatureBranch: true})
	tree := filepath.Join(e.taskDir, "task-worktree")
	e.script(
		write(store.BranchNameFile(e.taskDir), "feature/add-echo"),
		sh("cd "+quote(tree)+" && git commit -qm 'Add echo' --allow-empty && "+
			`printf '{"state": "done", "commits": ["%s"]}' "$(git rev-parse HEAD)" > `+quote(filepath.Join(e.taskDir, "sub-task-echo.json"))),
		success,
	)
	e.run()
	task := e.task()
	equal(t, task["awaitingReview"], true)
	branch := task["taskBranch"].(doc.Doc)
	equal(t, branch["target"], "trunk")
	equal(t, git("rev-parse", "HEAD"), initial)
	prompt := e.calls()[0].systemPrompt()
	equal(t, strings.Contains(prompt, doc.Str(task, "taskWorktreeDir")), true)
	equal(t, strings.Contains(prompt, "clarity-task/"+doc.Str(task, "id")), true)
	equal(t, strings.Contains(prompt, store.BranchNameFile(e.taskDir)), true)
	equal(t, branch["name"], "feature/add-echo")
	equal(t, git("-C", doc.Str(task, "taskWorktreeDir"), "branch", "--show-current"), "feature/add-echo")
	matches(t, prompt, "Never merge to trunk")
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

func TestTheOwnerFollowsRequestsOfOtherProcesses(t *testing.T) {
	e := newEnv(t)
	equal(t, runner.Send(e.taskDir, runner.Request{Action: "stop"}), runner.ErrNoOwner)
	e.writeSubTask("a", doc.Doc{"state": "in_progress"})
	e.writeSubTask("b", doc.Doc{"state": "in_progress"})
	e.startRun(nil, hang)
	fixture.Must(t, runner.Send(e.taskDir, runner.Request{Action: "stop-sub-task", SubTaskID: "a"}))
	e.until(func() bool { return e.callCount() == 2 })
	equal(t, e.subTask("a")["stopped"], true)
	fixture.Must(t, runner.Send(e.taskDir, runner.Request{Action: "stop"}))
	e.finished()
	equal(t, e.state()["stopReason"], "user")
	equal(t, e.state()["stoppedSubTasks"], []any{"a", "b"})
	entries, err := os.ReadDir(runner.RequestsDir(e.taskDir))
	fixture.Must(t, err)
	equal(t, len(entries), 0)
}
