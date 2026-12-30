package agentlog

import (
	"slices"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
)

type Tokens struct {
	Input         float64 `json:"input"`
	Output        float64 `json:"output"`
	CacheRead     float64 `json:"cacheRead"`
	CacheCreation float64 `json:"cacheCreation"`
}

func (t *Tokens) Add(other *Tokens) {
	if other == nil {
		return
	}
	t.Input += other.Input
	t.Output += other.Output
	t.CacheRead += other.CacheRead
	t.CacheCreation += other.CacheCreation
}

// ToolCall spans from its tool_use to its tool_result. Times are milliseconds, 0 when the log has none. Error and
// Minor are set only for a failed call, see failureOf.
type ToolCall struct {
	Name   string
	Input  string
	Start  float64
	End    float64
	Failed bool
	Error  string
	Minor  bool
}

// Run is one start of claude, from its init event to its result.
type Run struct {
	SessionID string
	Start     float64
	End       float64
	Turns     float64
	Tokens    *Tokens
	// Cost of this run alone: a resumed session reports the cost of its earlier runs too.
	Cost   *float64
	Failed bool
	Output doc.Doc
	Tools  []ToolCall
}

// Subagent worked on a sub-task for the planner in a task from before workers.
type Subagent struct {
	SubTaskID string
	Start     float64
	End       float64
	Tools     []ToolCall
}

// timeOf reads `timestamp` of messages and `written_at` of system and result events, 0 without either.
func timeOf(event doc.Doc) float64 {
	for _, key := range []string{"timestamp", "written_at"} {
		if at, err := time.Parse(time.RFC3339Nano, doc.Str(event, key)); err == nil {
			return float64(at.UnixMilli())
		}
	}
	return 0
}

func tokensOf(result doc.Doc) *Tokens {
	usage, ok := doc.Object(result["usage"])
	if !ok {
		return nil
	}
	number := func(key string) float64 {
		if value := doc.Num(usage, key); doc.IsFinite(value) {
			return value
		}
		return 0
	}
	return &Tokens{
		Input:         number("input_tokens"),
		Output:        number("output_tokens"),
		CacheRead:     number("cache_read_input_tokens"),
		CacheCreation: number("cache_creation_input_tokens"),
	}
}

// toolCalls follows the tool calls of the events for which include is true, by the id of their tool_use.
type toolCalls struct {
	calls []ToolCall
	index map[string]int
}

func (t *toolCalls) use(event doc.Doc) {
	for _, block := range contentOf(event) {
		if block["type"] != "tool_use" {
			continue
		}
		if t.index == nil {
			t.index = map[string]int{}
		}
		t.index[keyOf(block["id"])] = len(t.calls)
		t.calls = append(t.calls, ToolCall{Name: doc.Str(block, "name"), Input: inputOf(block), Start: timeOf(event)})
	}
}

// result returns the calls whose results in the event failed.
func (t *toolCalls) result(event doc.Doc) []ToolCall {
	var failed []ToolCall
	for _, block := range contentOf(event) {
		index, ok := t.index[keyOf(block["tool_use_id"])]
		if block["type"] != "tool_result" || !ok {
			continue
		}
		call := &t.calls[index]
		call.End = timeOf(event)
		call.Failed = doc.Truthy(block["is_error"])
		if call.Failed {
			call.Error, call.Minor = failureOf(call.Name, resultText(block))
			failed = append(failed, *call)
		}
	}
	return failed
}

// FailedCalls follows the tool calls of a running agent, event by event.
type FailedCalls struct{ calls toolCalls }

// Add returns the calls whose results in the event failed.
func (f *FailedCalls) Add(event doc.Doc) []ToolCall {
	switch event["type"] {
	case "assistant":
		f.calls.use(event)
	case "user":
		return f.calls.result(event)
	}
	return nil
}

// parseRuns skips the events of the subagents in skip, with their tool calls.
func parseRuns(events []doc.Doc, skip map[string]bool) []Run {
	runs := []Run{}
	var current *Run
	var tools toolCalls
	// Hooks write their events before the init event of their run.
	initialized := false
	costs := map[string]float64{}
	finish := func() {
		if current == nil {
			return
		}
		current.Tools = tools.calls
		runs = append(runs, *current)
		current, tools, initialized = nil, toolCalls{}, false
	}
	for _, event := range events {
		parent := event["parent_tool_use_id"]
		if doc.Truthy(parent) && skip[keyOf(parent)] {
			continue
		}
		if isRunStart(event) {
			if initialized {
				finish()
			}
			initialized = true
		}
		if current == nil {
			current = &Run{SessionID: doc.Str(event, "session_id")}
		}
		if at := timeOf(event); at > 0 {
			if current.Start == 0 {
				current.Start = at
			}
			current.End = at
		}
		switch event["type"] {
		case "assistant":
			tools.use(event)
		case "user":
			tools.result(event)
		case "result":
			if doc.Truthy(parent) {
				continue
			}
			current.Turns = doc.Num(event, "num_turns")
			if !doc.IsFinite(current.Turns) {
				current.Turns = 0
			}
			current.Tokens = tokensOf(event)
			current.Failed = doc.Truthy(event["is_error"])
			current.Output, _ = doc.Object(event["structured_output"])
			if cost, ok := event["total_cost_usd"].(float64); ok && doc.IsFinite(cost) && cost >= 0 {
				session := keyOf(event["session_id"])
				own := cost - costs[session]
				if own < 0 {
					own = cost
				}
				costs[session] = cost
				current.Cost = &own
			}
			finish()
		}
	}
	finish()
	return runs
}

// subagentCalls are the Agent and Task calls of the planner with the sub-task whose worktree their prompt names.
func subagentCalls(events []doc.Doc, subTaskIDs []string) map[string]string {
	calls := map[string]string{}
	for _, event := range events {
		if event["type"] != "assistant" || doc.Truthy(event["parent_tool_use_id"]) {
			continue
		}
		for _, block := range contentOf(event) {
			input, _ := doc.Object(block["input"])
			if block["type"] != "tool_use" || !slices.Contains(agentTools, doc.Str(block, "name")) {
				continue
			}
			for _, id := range subTaskIDs {
				if mentionsWorktree(doc.Str(input, "prompt"), id) {
					calls[keyOf(block["id"])] = id
					break
				}
			}
		}
	}
	return calls
}

// ReadPlannerRuns reads the runs of agent.log without the subagents that worked on the sub-tasks.
func ReadPlannerRuns(taskDir string, subTaskIDs []string) ([]Run, error) {
	events, err := readEvents(taskDir, "")
	if err != nil {
		return nil, err
	}
	skip := map[string]bool{}
	for call := range subagentCalls(events, subTaskIDs) {
		skip[call] = true
	}
	return parseRuns(events, skip), nil
}

// ReadWorkerRuns reads the runs of the worker of a sub-task, with the tool calls of its own subagents.
func ReadWorkerRuns(taskDir, subTaskID string) ([]Run, error) {
	events, err := readFile(WorkerFile(taskDir, subTaskID), "")
	if err != nil {
		return nil, err
	}
	return parseRuns(events, nil), nil
}

// ReadSubagents reads the subagents of the planner that worked on the sub-tasks, in the order they started.
func ReadSubagents(taskDir string, subTaskIDs []string) ([]Subagent, error) {
	events, err := readEvents(taskDir, "")
	if err != nil {
		return nil, err
	}
	calls := subagentCalls(events, subTaskIDs)
	byCall := map[string]*Subagent{}
	tools := map[string]*toolCalls{}
	var order []string
	for _, event := range events {
		parent := keyOf(event["parent_tool_use_id"])
		if subagent := byCall[parent]; subagent != nil && doc.Truthy(event["parent_tool_use_id"]) {
			if at := timeOf(event); at > 0 {
				subagent.End = max(subagent.End, at)
			}
			switch event["type"] {
			case "assistant":
				tools[parent].use(event)
			case "user":
				tools[parent].result(event)
			}
			continue
		}
		for _, block := range contentOf(event) {
			id := keyOf(block["id"])
			if subTaskID, ok := calls[id]; ok && block["type"] == "tool_use" {
				byCall[id] = &Subagent{SubTaskID: subTaskID, Start: timeOf(event)}
				tools[id] = &toolCalls{}
				order = append(order, id)
			}
			if subagent := byCall[keyOf(block["tool_use_id"])]; subagent != nil && block["type"] == "tool_result" {
				if at := timeOf(event); at > 0 {
					subagent.End = at
				}
			}
		}
	}
	subagents := make([]Subagent, 0, len(order))
	for _, id := range order {
		subagent := *byCall[id]
		subagent.Tools = tools[id].calls
		subagents = append(subagents, subagent)
	}
	return subagents, nil
}
