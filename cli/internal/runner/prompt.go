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
	lines := []string{"Clarity implements every sub-task on a branch from `" + name + "`, the task branch in the task worktree `" + tree + "`."}
	if doc.Truthy(state["featureBranch"]) {
		lines = append(lines, "At the end of phase 1, write the final feature branch name to "+store.BranchNameFile(dir)+
			". Use one line, feature/ followed by a short lowercase kebab-case summary of the entire change, for example "+
			"feature/add-echo-endpoint. Do not rename the branch yourself.")
	}
	if !doc.Truthy(branch["base"]) {
		lines = append(lines, "If missing, initialize Git on "+target+" in the source directory and make only an empty initial "+
			`commit (git commit --allow-empty --only -m "Initialize repository"). Before the end of phase 1 create the task worktree at `+
			tree+" on "+name+" from "+target+". Reuse it on resume.")
	}
	lines = append(lines, "Never merge to "+target+". The app handles final review and branch cleanup. Leave the task branch and its "+
		"worktree intact.")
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
		"SOURCE_DIR": sourceDir,
		"TASK_DIR":   taskDir,
		"TASK_ID":    jsText(state["id"]),
		"SPEC":       spec,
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

// buildMessage starts the planner on a new task, or resumes its session with what changed since: deleted sub-tasks, a
// request to clarify again and the answers of the user.
func buildMessage(taskDir string, state doc.Doc) (string, error) {
	if !doc.Truthy(state["sessionId"]) {
		attachments, err := store.AttachmentPaths(taskDir)
		if err != nil {
			return "", err
		}
		parts := []string{"Work on this task from phase 1.", "<task>\n" + jsText(state["description"]) + "\n</task>"}
		if len(attachments) > 0 {
			parts = append(parts, "<attachments>\n"+strings.Join(attachments, "\n")+"\n</attachments>")
		}
		return strings.Join(parts, "\n\n"), nil
	}
	var sent, answers []doc.Doc
	for _, reply := range doc.Objects(doc.List(state, "replies")) {
		if reply["status"] != "sent" {
			continue
		}
		sent = append(sent, reply)
		if reply["kind"] == "answer" {
			answers = append(answers, reply)
		}
	}
	parts := []string{"Continue the task. The previous session may have been interrupted: check the spec and the sub-task files first."}
	if deleted := doc.List(state, "deletedSubTasks"); len(deleted) > 0 {
		parts = append(parts, "The user deleted these sub-tasks: "+joinIDs(deleted)+". Their files and worktrees are gone. "+
			"Do not create them again and do not plan them under another slug.")
	}
	if len(answers) < len(sent) {
		parts = append(parts, `The user asked to clarify the task again: follow "Clarify again" of your instructions.`)
	}
	if len(answers) > 0 {
		lines := []string{}
		for _, reply := range answers {
			lines = append(lines, fmt.Sprintf(`<reply sub-task="%s" kind="answer">%s</reply>`, jsText(reply["subTaskId"]), jsText(reply["text"])))
		}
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
