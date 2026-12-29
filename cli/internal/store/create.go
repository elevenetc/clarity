package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
)

type TaskInput struct {
	Description           string       `json:"description"`
	SourceDir             string       `json:"sourceDir"`
	Auto                  *bool        `json:"auto"`
	RequireReview         bool         `json:"requireReview"`
	FeatureBranch         bool         `json:"featureBranch"`
	CreatePullRequest     bool         `json:"createPullRequest"`
	Draft                 bool         `json:"draft"`
	Attachments           []Attachment `json:"attachments"`
	InitialImplementation bool         `json:"initialImplementation"`
}

// CreateTask attaches the current project spec first and leaves no task directory behind if anything fails.
func CreateTask(projectsDir string, input TaskInput, now time.Time) (string, error) {
	text, err := ParseDescription(input.Description)
	if err != nil {
		return "", err
	}
	if err := checkAttachmentSources(input.Attachments); err != nil {
		return "", err
	}
	projectDir, err := CreateProject(projectsDir, input.SourceDir)
	if err != nil {
		return "", err
	}
	title := TitleFrom(text)
	id := newTaskID(title, now)
	taskDir := filepath.Join(projectDir, "tasks", id)
	if err := os.Mkdir(taskDir, 0o777); err != nil {
		return "", err
	}
	if err := writeNewTask(taskDir, projectDir, id, title, text, input, now); err != nil {
		_ = os.RemoveAll(taskDir)
		return "", err
	}
	return taskDir, nil
}

func writeNewTask(taskDir, projectDir, id, title, text string, input TaskInput, now time.Time) error {
	specs, err := projectSpecAttachments(projectDir, input.InitialImplementation)
	if err != nil {
		return err
	}
	attachments, err := saveAttachments(taskDir, append(specs, input.Attachments...))
	if err != nil {
		return err
	}
	status := "idle"
	if input.Draft {
		status = "draft"
	}
	return writeJSON(StateFile(taskDir), doc.Doc{
		"id":                id,
		"title":             title,
		"description":       text,
		"attachments":       attachments,
		"auto":              input.Auto == nil || *input.Auto,
		"requireReview":     input.RequireReview,
		"featureBranch":     input.FeatureBranch,
		"createPullRequest": input.FeatureBranch && input.CreatePullRequest,
		"status":            status,
		"sessionId":         nil,
		"error":             nil,
		"replies":           []any{},
		"createdAt":         isoTime(now),
	})
}

func NewProjectFileOf(projectDir string) string { return filepath.Join(projectDir, "new-project.json") }

func briefAttachment(sourceDir string, file any) (Attachment, error) {
	name, ok := file.(string)
	if !ok {
		name = jsonOf(file)
	}
	source := name
	if !filepath.IsAbs(source) {
		source = filepath.Join(sourceDir, source)
	}
	source = filepath.Clean(source)
	if !isInside(sourceDir, source) {
		return Attachment{}, fmt.Errorf("Brief file is outside the project: %s", name)
	}
	return Attachment{Name: filepath.Base(source), Path: source}, nil
}

// CreateNewProjectTask turns new-project.json written by the agent into one manual task, once per project. Empty if
// there is nothing to create.
func CreateNewProjectTask(projectsDir, projectDir string, now time.Time) (string, error) {
	file := NewProjectFileOf(projectDir)
	state, err := ReadState(projectDir)
	if err != nil {
		return "", err
	}
	if doc.Truthy(state["newProjectTask"]) || !exists(file) {
		return "", nil
	}
	content, err := doc.ReadObject(file)
	if err != nil {
		return "", err
	}
	files, ok := content["files"].([]any)
	if _, present := content["files"]; present && !ok {
		return "", errors.New("files of new-project.json is not a list")
	}
	sourceDir := doc.Str(state, "path")
	attachments := []Attachment{}
	for _, brief := range files {
		attachment, err := briefAttachment(sourceDir, brief)
		if err != nil {
			return "", err
		}
		attachments = append(attachments, attachment)
	}
	settings, err := ReadSettings(filepath.Dir(projectsDir))
	if err != nil {
		return "", err
	}
	manual := false
	taskDir, err := CreateTask(projectsDir, TaskInput{
		Description:           doc.Str(content, "description"),
		SourceDir:             sourceDir,
		Auto:                  &manual,
		RequireReview:         settings["requireReview"] == true,
		FeatureBranch:         settings["featureBranch"] == true,
		CreatePullRequest:     settings["createPullRequest"] == true,
		Attachments:           attachments,
		InitialImplementation: true,
	}, now)
	if err != nil {
		return "", err
	}
	_, err = SetState(projectDir, doc.Doc{"newProjectTask": filepath.Base(taskDir)})
	return taskDir, err
}

func checkDraft(taskDir string) error {
	state, err := ReadState(taskDir)
	if err != nil {
		return err
	}
	if state["status"] != "draft" {
		return errors.New("Task is not a draft")
	}
	return nil
}

func updateDraft(taskDir string, change doc.Doc) (doc.Doc, error) {
	if err := checkDraft(taskDir); err != nil {
		return nil, err
	}
	return SetState(taskDir, change)
}

func DescribeDraft(taskDir, description string) (doc.Doc, error) {
	text, err := ParseDescription(description)
	if err != nil {
		return nil, err
	}
	return updateDraft(taskDir, doc.Doc{"title": TitleFrom(text), "description": text})
}

func AttachToDraft(taskDir string, attachments []Attachment) (doc.Doc, error) {
	if err := checkDraft(taskDir); err != nil {
		return nil, err
	}
	if err := checkAttachmentSources(attachments); err != nil {
		return nil, err
	}
	saved, err := saveAttachments(taskDir, attachments)
	if err != nil {
		return nil, err
	}
	state, err := attachSaved(taskDir, saved)
	if err != nil {
		_ = deleteAttachments(taskDir, saved)
		return nil, err
	}
	return state, nil
}

func attachSaved(taskDir string, saved []string) (doc.Doc, error) {
	names, err := attachmentNames(taskDir)
	if err != nil {
		return nil, err
	}
	all := []any{}
	for _, name := range names {
		all = append(all, name)
	}
	return updateDraft(taskDir, doc.Doc{"attachments": union(all, saved)})
}

// DetachFromDraft removes only the copy of the attachment, and restores the state if that fails.
func DetachFromDraft(taskDir, name string) (doc.Doc, error) {
	names, err := attachmentNames(taskDir)
	if err != nil {
		return nil, err
	}
	if err := checkDraft(taskDir); err != nil {
		return nil, err
	}
	if !slices.Contains(names, name) {
		return nil, fmt.Errorf("Unknown attachment: %s", name)
	}
	state, err := updateDraft(taskDir, doc.Doc{"attachments": slices.DeleteFunc(slices.Clone(names), func(other string) bool { return other == name })})
	if err != nil {
		return nil, err
	}
	if err := deleteAttachments(taskDir, []string{name}); err != nil {
		_, _ = updateDraft(taskDir, doc.Doc{"attachments": names})
		return nil, err
	}
	return state, nil
}

// ImplementDraft is the only way out of the status draft.
func ImplementDraft(taskDir string) (doc.Doc, error) {
	return updateDraft(taskDir, doc.Doc{"status": "idle"})
}
