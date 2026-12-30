// Package trace builds trace.json of a task: a tree of spans for the planner, the worker of each sub-task, their runs
// and tool calls, and the time spent waiting for the user. It is derived from the logs, events.jsonl and state.json,
// so it can be rebuilt at any time.
package trace

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/elevenetc/clarity/cli/internal/agentlog"
	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/events"
	"github.com/elevenetc/clarity/cli/internal/result"
	"github.com/elevenetc/clarity/cli/internal/store"
)

// Version changes with the builder, so that older traces are rebuilt.
const Version = 5

// Span follows the shape of OpenTelemetry. Times are milliseconds, nil when unknown.
type Span struct {
	ID       string   `json:"id"`
	ParentID *string  `json:"parentId"`
	Name     string   `json:"name"`
	Start    *float64 `json:"start"`
	End      *float64 `json:"end"`
	Attrs    doc.Doc  `json:"attrs"`
}

type Trace struct {
	Version int    `json:"version"`
	TaskID  string `json:"taskId"`
	Spans   []Span `json:"spans"`
}

func File(taskDir string) string { return filepath.Join(taskDir, "trace.json") }

// sources are the files the trace is derived from.
func sources(taskDir string) []string {
	files := []string{agentlog.File(taskDir), events.File(taskDir), store.StateFile(taskDir)}
	for _, pattern := range []string{"workers/*.log", "sub-task-*.json"} {
		matches, _ := filepath.Glob(filepath.Join(taskDir, pattern))
		files = append(files, matches...)
	}
	return files
}

func newestSource(taskDir string) time.Time {
	var newest time.Time
	for _, file := range sources(taskDir) {
		if info, err := os.Stat(file); err == nil && info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	return newest
}

func readCached(taskDir string) (Trace, bool) {
	info, err := os.Stat(File(taskDir))
	if err != nil || newestSource(taskDir).After(info.ModTime()) {
		return Trace{}, false
	}
	data, err := os.ReadFile(File(taskDir))
	if err != nil {
		return Trace{}, false
	}
	var cached Trace
	if err := json.Unmarshal(data, &cached); err != nil || cached.Version != Version {
		return Trace{}, false
	}
	return cached, true
}

// Read returns trace.json while it is newer than its sources, otherwise builds and writes it again.
func Read(taskDir string) (Trace, error) {
	if cached, ok := readCached(taskDir); ok {
		return cached, nil
	}
	built, err := Build(taskDir)
	if err != nil {
		return Trace{}, err
	}
	return built, write(File(taskDir), built)
}

func write(file string, value Trace) error {
	data, err := doc.Marshal(value)
	if err != nil {
		return err
	}
	temporary := file + ".tmp"
	if err := os.WriteFile(temporary, data, 0o666); err != nil {
		return err
	}
	return os.Rename(temporary, file)
}

// totals add up the runs of a lane.
type totals struct {
	agentMs     float64
	turns       float64
	tokens      *agentlog.Tokens
	cost        *float64
	toolCalls   map[string]float64
	failedTools float64
	minorTools  float64
	failures    []any
}

func (t *totals) addRun(run agentlog.Run) {
	t.addTools(run.Tools)
	if run.Start > 0 && run.End > run.Start {
		t.agentMs += run.End - run.Start
	}
	t.turns += run.Turns
	if run.Tokens != nil {
		if t.tokens == nil {
			t.tokens = &agentlog.Tokens{}
		}
		t.tokens.Add(run.Tokens)
	}
	t.addCost(run.Cost)
}

func (t *totals) addTools(tools []agentlog.ToolCall) {
	if t.toolCalls == nil {
		t.toolCalls = map[string]float64{}
	}
	for _, call := range tools {
		t.toolCalls[call.Name]++
		if !call.Failed {
			continue
		}
		t.failedTools++
		if call.Minor {
			t.minorTools++
		}
		t.failures = append(t.failures, doc.Doc{
			"tool": call.Name, "input": call.Input, "error": call.Error, "minor": call.Minor, "at": timeOrNil(call.End),
		})
	}
}

func (t *totals) addCost(cost *float64) {
	if cost == nil {
		return
	}
	sum := *cost
	if t.cost != nil {
		sum += *t.cost
	}
	t.cost = &sum
}

func (t *totals) add(other totals) {
	t.agentMs += other.agentMs
	t.turns += other.turns
	if other.tokens != nil {
		if t.tokens == nil {
			t.tokens = &agentlog.Tokens{}
		}
		t.tokens.Add(other.tokens)
	}
	t.addCost(other.cost)
	if t.toolCalls == nil {
		t.toolCalls = map[string]float64{}
	}
	for name, count := range other.toolCalls {
		t.toolCalls[name] += count
	}
	t.failedTools += other.failedTools
	t.minorTools += other.minorTools
	t.failures = append(t.failures, other.failures...)
}

func (t totals) attrs() doc.Doc {
	toolCalls := doc.Doc{}
	for name, count := range t.toolCalls {
		toolCalls[name] = count
	}
	var tokens *agentlog.Tokens
	if t.tokens != nil {
		copied := *t.tokens
		tokens = &copied
	}
	return doc.Doc{
		"agentMs": t.agentMs, "turns": t.turns, "tokens": tokens, "cost": t.cost,
		"toolCalls": toolCalls, "failedToolCalls": t.failedTools, "minorFailedToolCalls": t.minorTools,
		"failedTools": append([]any{}, t.failures...),
	}
}

type builder struct {
	spans []Span
}

func timeOrNil(at float64) *float64 {
	if at <= 0 || !doc.IsFinite(at) {
		return nil
	}
	return &at
}

func (b *builder) add(id, parentID, name string, start, end float64, attrs doc.Doc) {
	var parent *string
	if parentID != "" {
		parent = &parentID
	}
	b.spans = append(b.spans, Span{ID: id, ParentID: parent, Name: name, Start: timeOrNil(start), End: timeOrNil(end), Attrs: attrs})
}

// addTools adds one span per tool name from its first call to its last, with the time spent in its calls.
func (b *builder) addTools(parentID string, tools []agentlog.ToolCall) {
	type group struct {
		start, end, ms, calls, failed float64
	}
	groups := map[string]*group{}
	var names []string
	for _, call := range tools {
		current := groups[call.Name]
		if current == nil {
			current = &group{}
			groups[call.Name] = current
			names = append(names, call.Name)
		}
		current.calls++
		if call.Failed {
			current.failed++
		}
		if call.Start > 0 && (current.start == 0 || call.Start < current.start) {
			current.start = call.Start
		}
		current.end = max(current.end, call.End, call.Start)
		if call.Start > 0 && call.End > call.Start {
			current.ms += call.End - call.Start
		}
	}
	for _, name := range names {
		current := groups[name]
		b.add(parentID+"/tool:"+name, parentID, "tool", current.start, current.end, doc.Doc{
			"tool": name, "calls": current.calls, "failed": current.failed, "ms": current.ms,
		})
	}
}

// decisionsOf keeps the decisions of a worker result that have a text for what was chosen.
func decisionsOf(output doc.Doc) []any {
	decisions := []any{}
	for _, decision := range doc.Objects(doc.List(output, "decisions")) {
		if !doc.IsText(decision["what"]) {
			continue
		}
		alternatives := doc.Strings(doc.List(decision, "alternatives"))
		if alternatives == nil {
			alternatives = []string{}
		}
		decisions = append(decisions, doc.Doc{"what": decision["what"], "why": doc.Str(decision, "why"), "alternatives": alternatives})
	}
	return decisions
}

func (b *builder) addRuns(laneID string, runs []agentlog.Run) (totals, []any) {
	var lane totals
	decisions := []any{}
	for i, run := range runs {
		id := fmt.Sprintf("%s/run-%d", laneID, i+1)
		var runTotals totals
		runTotals.addRun(run)
		attrs := runTotals.attrs()
		attrs["sessionId"], attrs["failed"] = run.SessionID, run.Failed
		if run.Output != nil {
			attrs["outcome"], attrs["checks"] = run.Output["outcome"], run.Output["checks"]
			attrs["decisions"] = decisionsOf(run.Output)
			decisions = append(decisions, attrs["decisions"].([]any)...)
		}
		b.add(id, laneID, "run", run.Start, run.End, attrs)
		b.addTools(id, run.Tools)
		lane.add(runTotals)
	}
	return lane, decisions
}

// period is the earliest start and the latest end of the spans of a parent.
func (b *builder) period(parentID string) (float64, float64) {
	start, end := 0.0, 0.0
	for _, span := range b.spans {
		if span.ParentID == nil || *span.ParentID != parentID {
			continue
		}
		if span.Start != nil && (start == 0 || *span.Start < start) {
			start = *span.Start
		}
		if span.End != nil {
			end = max(end, *span.End)
		}
	}
	return start, end
}

func (b *builder) setPeriod(id string) {
	start, end := b.period(id)
	for i := range b.spans {
		if b.spans[i].ID == id {
			b.spans[i].Start, b.spans[i].End = timeOrNil(start), timeOrNil(end)
		}
	}
}

func countEvents(taskEvents []doc.Doc, kind, subTaskID string, match func(doc.Doc) bool) float64 {
	count := 0.0
	for _, event := range taskEvents {
		if event["kind"] == kind && event["subTaskId"] == subTaskID && match(event) {
			count++
		}
	}
	return count
}

func readLegacySubagents(taskDir string, subTasks []doc.Doc) (map[string][]agentlog.Subagent, error) {
	var ids []string
	for _, subTask := range subTasks {
		if _, err := os.Stat(agentlog.WorkerFile(taskDir, doc.Str(subTask, "id"))); errors.Is(err, os.ErrNotExist) {
			ids = append(ids, doc.Str(subTask, "id"))
		}
	}
	subagents, err := agentlog.ReadSubagents(taskDir, ids)
	if err != nil {
		return nil, err
	}
	bySubTask := map[string][]agentlog.Subagent{}
	for _, subagent := range subagents {
		bySubTask[subagent.SubTaskID] = append(bySubTask[subagent.SubTaskID], subagent)
	}
	return bySubTask, nil
}

func (b *builder) addSubagents(laneID string, subagents []agentlog.Subagent) totals {
	var lane totals
	for i, subagent := range subagents {
		id := fmt.Sprintf("%s/run-%d", laneID, i+1)
		var runTotals totals
		runTotals.addTools(subagent.Tools)
		if subagent.Start > 0 && subagent.End > subagent.Start {
			runTotals.agentMs = subagent.End - subagent.Start
		}
		b.add(id, laneID, "run", subagent.Start, subagent.End, runTotals.attrs())
		b.addTools(id, subagent.Tools)
		lane.add(runTotals)
	}
	return lane
}

func (b *builder) addWorker(taskDir string, subTask, state doc.Doc, taskEvents []doc.Doc, legacy []agentlog.Subagent) (totals, error) {
	id := doc.Str(subTask, "id")
	laneID := "worker:" + id
	b.add(laneID, "task", "worker", 0, 0, nil)
	var lane totals
	decisions := []any{}
	if _, err := os.Stat(agentlog.WorkerFile(taskDir, id)); err == nil {
		runs, err := agentlog.ReadWorkerRuns(taskDir, id)
		if err != nil {
			return totals{}, err
		}
		lane, decisions = b.addRuns(laneID, runs)
	} else {
		lane = b.addSubagents(laneID, legacy)
	}
	worker := store.Worker(state, id)
	workerResult, _ := doc.Object(worker["result"])
	attrs := lane.attrs()
	attrs["subTaskId"], attrs["title"], attrs["state"] = id, subTask["title"], subTask["state"]
	attrs["spentMs"] = result.SpentMs(taskEvents, id, nil)
	attrs["restarts"] = countEvents(taskEvents, "worker-started", id, func(event doc.Doc) bool { return doc.Truthy(event["resumed"]) })
	attrs["conflicts"] = 0.0
	if conflicts := doc.Num(worker, "conflicts"); doc.IsFinite(conflicts) {
		attrs["conflicts"] = conflicts
	}
	attrs["outcome"], attrs["checks"], attrs["decisions"] = workerResult["outcome"], workerResult["checks"], decisions
	b.spans[slices.IndexFunc(b.spans, func(span Span) bool { return span.ID == laneID })].Attrs = attrs
	b.setPeriod(laneID)
	return lane, nil
}

type wait struct {
	start  float64
	reason string
}

var waitingStates = []string{"clarify", "review"}

// mergeKey keeps the wait for the final merge apart from those of the planner and the sub-tasks.
const mergeKey = "\x00merge"

var mergeEnds = []string{"merged", "feature-branch", "no-changes"}

// addWaits adds a span for each time the task or a sub-task waited for the user: from a worker question, a sub-task in
// clarify or review, or the end of a planner run, to the reply, and from a queued or reviewed final merge to the merge.
// Any reply ends the wait after a planner run, because the user may answer it by starting sub-tasks. A wait that ends
// without a reply is not one. It returns the time covered by at least one wait.
func (b *builder) addWaits(taskEvents []doc.Doc, requireReview bool) float64 {
	open := map[string]wait{}
	openOnce := func(key string, at float64, reason string) {
		if _, ok := open[key]; !ok {
			open[key] = wait{at, reason}
		}
	}
	var periods [][2]float64
	count := 0
	closeWait := func(key string, at float64, attrs doc.Doc) {
		current, ok := open[key]
		if !ok {
			return
		}
		delete(open, key)
		count++
		attrs["reason"] = current.reason
		b.add(fmt.Sprintf("wait-%d", count), "task", "wait", current.start, at, attrs)
		if at > current.start {
			periods = append(periods, [2]float64{current.start, at})
		}
	}
	for _, event := range taskEvents {
		at := doc.Num(event, "at")
		subTaskID := doc.Str(event, "subTaskId")
		switch event["kind"] {
		case "worker-finished":
			if event["outcome"] == "question" {
				openOnce(subTaskID, at, "question")
			}
		case "sub-task":
			if slices.Contains(waitingStates, doc.Str(event, "to")) {
				openOnce(subTaskID, at, doc.Str(event, "to"))
			} else {
				delete(open, subTaskID)
			}
		case "run-finished":
			openOnce("", at, "planner")
		case "run-started":
			delete(open, "")
		case "all-done":
			if requireReview {
				openOnce(mergeKey, at, "review")
			}
		case "git":
			action := doc.Str(event, "action")
			if action == "merge-queued" {
				openOnce(mergeKey, at, "merge")
			} else if slices.Contains(mergeEnds, action) {
				closeWait(mergeKey, at, doc.Doc{"action": action})
			}
		case "reply":
			if subTaskID != "" {
				closeWait(subTaskID, at, doc.Doc{"reply": event["reply"], "subTaskId": subTaskID})
			}
			closeWait("", at, doc.Doc{"reply": event["reply"]})
		}
	}
	return coveredMs(periods)
}

// coveredMs is the length of the union of the periods.
func coveredMs(periods [][2]float64) float64 {
	sorted := slices.Clone(periods)
	slices.SortFunc(sorted, func(a, b [2]float64) int { return cmp.Compare(a[0], b[0]) })
	total, end := 0.0, 0.0
	for _, period := range sorted {
		if period[1] <= end {
			continue
		}
		total += period[1] - max(period[0], end)
		end = period[1]
	}
	return total
}

// MinGapMs is the shortest time without any agent run that the timeline collapses.
const MinGapMs = 30_000

// gaps lists the periods of the task longer than MinGapMs in which no planner or worker ran, with the reason and the
// reply of the wait that overlaps a gap the most, if any.
func (b *builder) gaps(start, end float64) []any {
	var runs [][2]float64
	var waits []Span
	for _, span := range b.spans {
		if span.Start == nil || span.End == nil {
			continue
		}
		switch span.Name {
		case "run":
			runs = append(runs, [2]float64{*span.Start, *span.End})
		case "wait":
			waits = append(waits, span)
		}
	}
	slices.SortFunc(runs, func(a, b [2]float64) int { return cmp.Compare(a[0], b[0]) })
	runs = append(runs, [2]float64{end, end})
	gaps := []any{}
	cursor := start
	for _, run := range runs {
		if run[0]-cursor >= MinGapMs {
			gaps = append(gaps, gapOf(cursor, min(run[0], end), waits))
		}
		cursor = max(cursor, run[1])
	}
	return gaps
}

func gapOf(start, end float64, waits []Span) doc.Doc {
	gap := doc.Doc{"start": start, "end": end}
	longest := 0.0
	for _, span := range waits {
		overlap := min(end, *span.End) - max(start, *span.Start)
		if overlap > longest {
			longest = overlap
			gap["reason"], gap["reply"] = span.Attrs["reason"], span.Attrs["reply"]
		}
	}
	return gap
}

// Build derives the trace from the files of the task.
func Build(taskDir string) (Trace, error) {
	task, err := store.ReadTask(taskDir)
	if err != nil {
		return Trace{}, err
	}
	state, err := store.ReadState(taskDir)
	if err != nil {
		return Trace{}, err
	}
	taskEvents, err := events.ReadTask(taskDir)
	if err != nil {
		return Trace{}, err
	}
	subTasks := store.TaskSubTasks(task)
	var ids []string
	for _, subTask := range subTasks {
		ids = append(ids, doc.Str(subTask, "id"))
	}
	legacy, err := readLegacySubagents(taskDir, subTasks)
	if err != nil {
		return Trace{}, err
	}
	plannerRuns, err := agentlog.ReadPlannerRuns(taskDir, ids)
	if err != nil {
		return Trace{}, err
	}

	b := &builder{}
	b.add("task", "", "task", 0, 0, nil)
	b.add("planner", "task", "planner", 0, 0, nil)
	planner, _ := b.addRuns("planner", plannerRuns)
	b.spans[1].Attrs = planner.attrs()
	b.setPeriod("planner")

	var all totals
	all.add(planner)
	sort.SliceStable(subTasks, func(i, j int) bool { return firstStart(taskEvents, subTasks[i]) < firstStart(taskEvents, subTasks[j]) })
	for _, subTask := range subTasks {
		lane, err := b.addWorker(taskDir, subTask, state, taskEvents, legacy[doc.Str(subTask, "id")])
		if err != nil {
			return Trace{}, err
		}
		all.add(lane)
	}
	waitMs := b.addWaits(taskEvents, doc.Truthy(state["requireReview"]))

	attrs := all.attrs()
	attrs["title"], attrs["status"], attrs["waitMs"] = task["title"], task["status"], waitMs
	b.spans[0].Attrs = attrs
	start, end := b.period("task")
	if len(taskEvents) > 0 {
		if first := firstRunStart(taskEvents); doc.IsFinite(first) && (start == 0 || first < start) {
			start = first
		}
		if last := doc.Num(taskEvents[len(taskEvents)-1], "at"); doc.IsFinite(last) {
			end = max(end, last)
		}
	}
	b.spans[0].Start, b.spans[0].End = timeOrNil(start), timeOrNil(end)
	if start > 0 && end > start {
		attrs["gaps"] = b.gaps(start, end)
	}
	return Trace{Version: Version, TaskID: doc.Str(state, "id"), Spans: b.spans}, nil
}

// firstRunStart is the first run-started event, so that the time a task waited as a draft is not part of the trace.
// Tasks without one start at their first event.
func firstRunStart(taskEvents []doc.Doc) float64 {
	if i := slices.IndexFunc(taskEvents, func(event doc.Doc) bool { return doc.Str(event, "kind") == "run-started" }); i >= 0 {
		return doc.Num(taskEvents[i], "at")
	}
	return doc.Num(taskEvents[0], "at")
}

// firstStart orders the lanes by the first time their sub-task went in progress, those that never did last.
func firstStart(taskEvents []doc.Doc, subTask doc.Doc) float64 {
	for _, event := range taskEvents {
		if event["kind"] == "sub-task" && event["subTaskId"] == subTask["id"] && event["to"] == "in_progress" {
			return doc.Num(event, "at")
		}
	}
	return float64(1 << 62)
}
