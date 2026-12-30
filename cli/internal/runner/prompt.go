package runner

import (
	_ "embed"
	"fmt"
	"regexp"
	"strings"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/store"
)

//go:embed orchestrator.md
var orchestratorPrompt string

//go:embed limits.md
var subagentLimits string

var placeholder = regexp.MustCompile(`{{(\w+)}}`)

// jsText writes a value the way a JavaScript template literal does.
func jsText(value any) string {
	switch typed := value.(type) {
	case nil:
		return "undefined"
	case string:
		return typed
	case []any:
		parts := make([]string, len(typed))
		for i, item := range typed {
			if item != nil {
				parts[i] = jsText(item)
			}
		}
		return strings.Join(parts, ",")
	default:
		return fmt.Sprint(typed)
	}
}

func joinIDs(values []any) string {
	parts := make([]string, len(values))
	for i, value := range values {
		if value != nil {
			parts[i] = jsText(value)
		}
	}
	return strings.Join(parts, ", ")
}

func taskBranchInstructions(dir string, state doc.Doc) string {
	branch, _ := doc.Object(state["taskBranch"])
	target, name := jsText(branch["target"]), jsText(branch["name"])
	tree := store.TaskWorktreeOf(dir, state["taskBranch"])
	lines := []string{"The base branch for every sub-task is `" + name + "` in the task worktree `" + tree + "`."}
	if doc.Truthy(state["featureBranch"]) {
		lines = append(lines, "When all sub-tasks are done, write the final feature branch name to "+store.BranchNameFile(dir)+
			". Use one line, feature/ followed by a short lowercase kebab-case summary of the entire change, for example "+
			"feature/add-echo-endpoint. Do not rename the branch yourself.")
	}
	if !doc.Truthy(branch["base"]) {
		lines = append(lines, "If missing, initialize Git on "+target+" in the source directory and make only an empty initial "+
			`commit (git commit --allow-empty --only -m "Initialize repository"). Before implementation create the task worktree at `+
			tree+" on "+name+" from "+target+". Reuse it on resume.")
	}
	lines = append(lines, "Never merge to "+target+" or implement in the source directory. The app handles final review and "+
		"branch cleanup. Leave the task branch and its worktree intact.")
	return strings.Join(lines, "\n")
}

func systemPrompt(taskDir string, state doc.Doc) (string, error) {
	sourceDir, err := store.SourceDirOf(taskDir)
	if err != nil {
		return "", err
	}
	spec := store.ExistingSpecOf(taskDir)
	if spec == "" {
		spec = store.SpecOf(taskDir)
	}
	values := map[string]string{
		"TASK_BRANCH": "Legacy task: the base branch and task worktree are the current source branch and source directory. " +
			"Initialize Git there if needed.",
		"SOURCE_DIR":      sourceDir,
		"TASK_DIR":        taskDir,
		"TASK_ID":         jsText(state["id"]),
		"SPEC":            spec,
		"SUBAGENT_LIMITS": strings.TrimSuffix(subagentLimits, "\n"),
	}
	if doc.Truthy(state["taskBranch"]) {
		values["TASK_BRANCH"] = taskBranchInstructions(taskDir, state)
	}
	return fill(orchestratorPrompt, values), nil
}

func fill(template string, values map[string]string) string {
	return placeholder.ReplaceAllStringFunc(template, func(match string) string {
		if value, ok := values[placeholder.FindStringSubmatch(match)[1]]; ok {
			return value
		}
		return "undefined"
	})
}

type decision struct {
	id    any
	start any
}

// decisions keeps the order in which sub-tasks first got a decision, like a JavaScript Map.
func decisions(state doc.Doc) []decision {
	var ordered []decision
	index := map[string]int{}
	for _, reply := range doc.Objects(doc.List(state, "replies")) {
		start, ok := reply["start"]
		if reply["kind"] == "start" {
			start, ok = true, true
		}
		if !ok {
			continue
		}
		key := jsText(reply["subTaskId"])
		if i, seen := index[key]; seen {
			ordered[i].start = start
			continue
		}
		index[key] = len(ordered)
		ordered = append(ordered, decision{id: reply["subTaskId"], start: start})
	}
	return ordered
}

func describeMode(state doc.Doc) string {
	deleted := doc.List(state, "deletedSubTasks")
	idsWith := func(start bool) string {
		var ids []any
		for _, decision := range decisions(state) {
			if id, isText := decision.id.(string); isText && doc.Contains(deleted, id) {
				continue
			}
			if decision.start == start {
				ids = append(ids, decision.id)
			}
		}
		return joinIDs(ids)
	}
	if state["auto"] != false {
		if postponed := idsWith(false); postponed != "" {
			return "Mode: auto. Implement all sub-tasks except: " + postponed + ". Leave these in todo."
		}
		return "Mode: auto. Implement all sub-tasks."
	}
	if started := idsWith(true); started != "" {
		return "Mode: manual. Implement only the started sub-tasks: " + started + "."
	}
	return "Mode: manual. No sub-task is started: do not implement anything."
}

func buildMessage(taskDir string, state doc.Doc) (string, error) {
	mode := describeMode(state)
	if !doc.Truthy(state["sessionId"]) {
		attachments, err := store.AttachmentPaths(taskDir)
		if err != nil {
			return "", err
		}
		parts := []string{"Work on this task from phase 1.", mode, "<task>\n" + jsText(state["description"]) + "\n</task>"}
		if len(attachments) > 0 {
			parts = append(parts, "<attachments>\n"+strings.Join(attachments, "\n")+"\n</attachments>")
		}
		return strings.Join(parts, "\n\n"), nil
	}
	var sent, replies []doc.Doc
	for _, reply := range doc.Objects(doc.List(state, "replies")) {
		if reply["status"] != "sent" {
			continue
		}
		sent = append(sent, reply)
		if reply["kind"] != "clarify-again" {
			replies = append(replies, reply)
		}
	}
	stopped, deleted := doc.List(state, "stoppedSubTasks"), doc.List(state, "deletedSubTasks")
	parts := []string{
		"Continue the task. The previous run may have been interrupted: compare the sub-task files with the actual git state first.",
		mode,
	}
	if len(stopped) > 0 {
		parts = append(parts, "The user stopped these sub-tasks: "+joinIDs(stopped)+". Do not work on them and do not wait for them. "+
			"Leave their sub-task files, branches and worktrees as they are until the user resumes them. Continue with the others.")
	}
	if len(deleted) > 0 {
		parts = append(parts, "The user deleted these sub-tasks: "+joinIDs(deleted)+". Their files and worktrees are gone. "+
			"Do not create them again, do not implement them and leave their branches alone.")
	}
	if len(replies) < len(sent) {
		parts = append(parts, `The user asked to clarify the task again: follow "Clarify again" of your instructions before implementing anything.`)
	}
	lines := []string{}
	resumed := false
	for _, reply := range replies {
		resumed = resumed || reply["kind"] == "resume"
		lines = append(lines, fmt.Sprintf(`<reply sub-task="%s" kind="%s">%s</reply>`, jsText(reply["subTaskId"]), jsText(reply["kind"]), jsText(reply["text"])))
	}
	if resumed {
		parts = append(parts, `Continue the sub-tasks with a "resume" reply in their existing worktrees. The user had stopped them before.`)
	}
	if len(lines) > 0 {
		parts = append(parts, "User replies:\n"+strings.Join(lines, "\n"))
	}
	return strings.Join(parts, "\n\n"), nil
}

func baseArguments(dir string) []string {
	return []string{
		"--print",
		"--output-format", "stream-json",
		"--verbose",
		"--permission-mode", "auto",
		"--permission-prompts", "none",
		"--add-dir", dir,
	}
}

func buildArguments(taskDir string, state doc.Doc) ([]string, error) {
	prompt, err := systemPrompt(taskDir, state)
	if err != nil {
		return nil, err
	}
	args := append(baseArguments(taskDir), "--append-system-prompt", prompt)
	if doc.Truthy(state["sessionId"]) {
		args = append(args, "--resume", jsText(state["sessionId"]))
	}
	return args, nil
}

func clarifyProjectMessage(projectDir, sourceDir string) string {
	return strings.Join([]string{
		"/clarify " + sourceDir,
		"Write the spec to " + store.SpecOf(projectDir),
		"If the directory has no implementation yet, only a brief of what to build, such as a README, notes or a PDF, also " +
			"write " + store.NewProjectFileOf(projectDir) + ` as {"description": "...", "files": ["..."]}. ` +
			"`description`: first line \"Implement <project name>\", then what to build in a few sentences. " +
			"`files`: paths of the brief files relative to the directory. Otherwise do not write this file.",
	}, "\n\n")
}

func refreshProjectMessage(projectDir, sourceDir, spec string, tasks []store.SpecToFold) string {
	folded := "No finished tasks to fold in: only check the spec against the current code."
	if len(tasks) > 0 {
		lines := make([]string, len(tasks))
		for i, task := range tasks {
			lines[i] = "- task:" + task.ID + " " + task.Spec
		}
		folded = "Finished task specs to fold in, oldest first:\n" + strings.Join(lines, "\n")
	}
	return strings.Join([]string{
		"/clarify refresh of the project spec " + spec,
		"Project directory: " + sourceDir,
		folded,
		"Write the spec to " + store.SpecOf(projectDir),
	}, "\n\n")
}
