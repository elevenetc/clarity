package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/elevenetc/clarity/cli/internal/doc"
)

// Attachment is a file to copy, or pasted data when Path is empty.
type Attachment struct {
	Name string `json:"name"`
	Path string `json:"path,omitempty"`
	Data []byte `json:"data,omitempty"`
}

var (
	controlCharacter = regexp.MustCompile(`\p{Cc}`)
	unclearSection   = regexp.MustCompile(`(?im)^## Unclear[ \t]*\r?$`)
)

func attachmentsDirOf(taskDir string) string { return filepath.Join(taskDir, "attachments") }

func checkAttachmentSource(source string) error {
	info, err := os.Stat(source)
	if err != nil {
		return fmt.Errorf("File not found: %s", source)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("Only files can be attached: %s", source)
	}
	return nil
}

func checkAttachmentSources(attachments []Attachment) error {
	for _, attachment := range attachments {
		if attachment.Path == "" {
			continue
		}
		if err := checkAttachmentSource(attachment.Path); err != nil {
			return err
		}
	}
	return nil
}

func safeFileName(name string) string {
	fileName := filepath.Base(name)
	if fileName == string(filepath.Separator) {
		fileName = ""
	}
	fileName = controlCharacter.ReplaceAllString(fileName, "-")
	if slices.Contains([]string{"", ".", ".."}, fileName) {
		return "attachment"
	}
	return fileName
}

// splitExtension follows path.parse of Node: a leading dot does not start an extension.
func splitExtension(fileName string) (string, string) {
	if dot := strings.LastIndex(fileName, "."); dot > 0 {
		return fileName[:dot], fileName[dot:]
	}
	return fileName, ""
}

// unusedFileName asks the file system instead of comparing names, because only it knows whether they are case-sensitive.
func unusedFileName(directory, fileName string) string {
	name, extension := splitExtension(fileName)
	unused := fileName
	for number := 2; exists(filepath.Join(directory, unused)); number++ {
		unused = name + "-" + strconv.Itoa(number) + extension
	}
	return unused
}

func deleteAttachments(taskDir string, names []string) error {
	for _, name := range names {
		if err := os.Remove(filepath.Join(attachmentsDirOf(taskDir), name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func copyFile(source, target string) error {
	from, err := os.Open(source)
	if err != nil {
		return err
	}
	defer from.Close()
	info, err := from.Stat()
	if err != nil {
		return err
	}
	to, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(to, from); err != nil {
		to.Close()
		return err
	}
	return to.Close()
}

func writeAttachment(attachment Attachment, target string) error {
	if attachment.Path != "" {
		return copyFile(attachment.Path, target)
	}
	if attachment.Data == nil {
		return fmt.Errorf("Attachment %s has neither a path nor data", attachment.Name)
	}
	return os.WriteFile(target, attachment.Data, 0o666)
}

func saveAttachments(taskDir string, attachments []Attachment) ([]string, error) {
	directory := attachmentsDirOf(taskDir)
	saved := []string{}
	if len(attachments) > 0 {
		if err := os.MkdirAll(directory, 0o777); err != nil {
			return nil, err
		}
	}
	for _, attachment := range attachments {
		fileName := unusedFileName(directory, safeFileName(attachment.Name))
		saved = append(saved, fileName)
		if err := writeAttachment(attachment, filepath.Join(directory, fileName)); err != nil {
			_ = deleteAttachments(taskDir, saved)
			return nil, err
		}
	}
	return saved, nil
}

func attachmentNames(taskDir string) ([]string, error) {
	state, err := ReadState(taskDir)
	if err != nil {
		return nil, err
	}
	return doc.Strings(doc.List(state, "attachments")), nil
}

func AttachmentPaths(taskDir string) ([]string, error) {
	names, err := attachmentNames(taskDir)
	if err != nil {
		return nil, err
	}
	paths := []string{}
	for _, name := range names {
		paths = append(paths, filepath.Join(attachmentsDirOf(taskDir), name))
	}
	return paths, nil
}

// AttachmentPath finds the file of an attachment only by its name in the state of the task.
func AttachmentPath(taskDir, name string) (string, error) {
	names, err := attachmentNames(taskDir)
	if err != nil {
		return "", err
	}
	if !slices.Contains(names, name) {
		return "", fmt.Errorf("Unknown attachment: %s", name)
	}
	file := filepath.Join(attachmentsDirOf(taskDir), name)
	if !exists(file) {
		return "", fmt.Errorf("File not found: %s", file)
	}
	return file, nil
}

// UnsavedAttachmentPath is the original of an attached file or a temporary copy of pasted data, before the task exists.
func UnsavedAttachmentPath(attachment Attachment) (string, error) {
	if attachment.Path != "" {
		return attachment.Path, checkAttachmentSource(attachment.Path)
	}
	directory, err := os.MkdirTemp("", "clarity-")
	if err != nil {
		return "", err
	}
	copied := filepath.Join(directory, safeFileName(attachment.Name))
	return copied, writeAttachment(attachment, copied)
}

// splitSections splits Markdown before each line that starts with `## `.
func splitSections(text string) []string {
	var sections []string
	start := 0
	for i := 1; i < len(text); i++ {
		if (text[i-1] == '\n' || text[i-1] == '\r') && strings.HasPrefix(text[i:], "## ") {
			sections = append(sections, text[start:i])
			start = i
		}
	}
	return append(sections, text[start:])
}

// projectSpecAttachments snapshots the project spec for a new task. Only the first implementation gets the questions
// that are still open, the other tasks would otherwise inherit them and their defaults.
func projectSpecAttachments(projectDir string, initialImplementation bool) ([]Attachment, error) {
	file := ExistingSpecOf(projectDir)
	if file == "" {
		return nil, nil
	}
	name := "project-spec" + filepath.Ext(file)
	if initialImplementation {
		return []Attachment{{Name: name, Path: file}}, nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	text := string(data)
	if file == legacySpecOf(projectDir) {
		var kept strings.Builder
		for _, section := range splitSections(text) {
			if !unclearSection.MatchString(section) {
				kept.WriteString(section)
			}
		}
		return []Attachment{{Name: name, Data: []byte(kept.String())}}, nil
	}

	var value any
	if json.Unmarshal(data, &value) != nil {
		return nil, nil
	}
	content, _ := doc.Object(value)
	questions, ok := content["questions"].([]any)
	if !ok {
		return []Attachment{{Name: name, Data: data}}, nil
	}
	decisions := []any{}
	for _, question := range questions {
		if object, ok := doc.Object(question); ok && slices.Contains([]any{"answered", "obsolete"}, object["status"]) {
			decisions = append(decisions, question)
		}
	}
	if len(decisions) == len(questions) {
		return []Attachment{{Name: name, Data: data}}, nil
	}
	snapshot := doc.Copy(content)
	snapshot["questions"] = decisions
	encoded, err := doc.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return []Attachment{{Name: name, Data: []byte(strings.TrimSuffix(string(encoded), "\n"))}}, nil
}
