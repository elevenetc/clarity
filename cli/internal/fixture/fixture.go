// Package fixture writes Clarity homes, projects and tasks for tests the way the app does.
package fixture

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
)

type Home struct {
	Root        string
	ProjectsDir string
	SourceDir   string
}

func NewHome(t *testing.T) Home {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := Home{Root: root, ProjectsDir: filepath.Join(root, "projects"), SourceDir: filepath.Join(root, "my-service")}
	Must(t, os.MkdirAll(home.SourceDir, 0o755))
	return home
}

func Must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func WriteJSON(t *testing.T, file string, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	Must(t, err)
	WriteFile(t, file, string(data))
}

func WriteFile(t *testing.T, file, text string) {
	t.Helper()
	Must(t, os.MkdirAll(filepath.Dir(file), 0o755))
	Must(t, os.WriteFile(file, []byte(text), 0o644))
}

func ReadJSON(t *testing.T, file string) doc.Doc {
	t.Helper()
	object, err := doc.ReadObject(file)
	Must(t, err)
	return object
}

// UpdateState merges the change into state.json. A nil value removes the field, like undefined in JSON.stringify.
func UpdateState(t *testing.T, directory string, change doc.Doc) {
	t.Helper()
	file := filepath.Join(directory, "state.json")
	state := ReadJSON(t, file)
	for key, value := range change {
		if value == nil {
			delete(state, key)
		} else {
			state[key] = value
		}
	}
	WriteJSON(t, file, state)
}

func slugify(text string) string {
	var slug strings.Builder
	dash := false
	for _, char := range strings.ToLower(text) {
		if (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') {
			slug.WriteRune(char)
			dash = false
		} else if !dash {
			slug.WriteRune('-')
			dash = true
		}
	}
	result := slug.String()
	if len(result) > 40 {
		result = result[:40]
	}
	result = strings.Trim(result, "-")
	if result == "" {
		return "task"
	}
	return result
}

func (h Home) Project(t *testing.T, sourceDir string) string {
	t.Helper()
	hash := sha256.Sum256([]byte(sourceDir))
	directory := filepath.Join(h.ProjectsDir, slugify(filepath.Base(sourceDir))+"-"+hex.EncodeToString(hash[:])[:8])
	if _, err := os.Stat(filepath.Join(directory, "state.json")); err != nil {
		Must(t, os.MkdirAll(filepath.Join(directory, "tasks"), 0o755))
		WriteJSON(t, filepath.Join(directory, "state.json"), doc.Doc{
			"path": sourceDir, "collapsed": false, "createdAt": time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		})
	}
	return directory
}

// Task creates a task like createTask of the app. The change overrides fields of its state.
func (h Home) Task(t *testing.T, description string, createdAt time.Time, change doc.Doc) string {
	t.Helper()
	title := strings.TrimSpace(strings.SplitN(strings.TrimSpace(description), "\n", 2)[0])
	id := createdAt.UTC().Format("20060102-150405") + "-" + slugify(title)
	taskDir := filepath.Join(h.Project(t, h.SourceDir), "tasks", id)
	Must(t, os.MkdirAll(taskDir, 0o755))
	state := doc.Doc{
		"id": id, "title": title, "description": strings.TrimSpace(description), "attachments": []any{},
		"auto": true, "requireReview": false, "featureBranch": false, "createPullRequest": false, "status": "idle",
		"sessionId": nil, "error": nil, "replies": []any{},
		"createdAt": createdAt.UTC().Format("2006-01-02T15:04:05.000Z"),
	}
	WriteJSON(t, filepath.Join(taskDir, "state.json"), state)
	if change != nil {
		UpdateState(t, taskDir, change)
	}
	return taskDir
}

func WriteSubTask(t *testing.T, taskDir, id string, content any) string {
	t.Helper()
	file := filepath.Join(taskDir, "sub-task-"+id+".json")
	if text, ok := content.(string); ok {
		WriteFile(t, file, text)
	} else {
		WriteJSON(t, file, content)
	}
	return file
}

func SetModified(t *testing.T, file string, at time.Time) {
	t.Helper()
	Must(t, os.Chtimes(file, at, at))
}

func Millis(ms float64) time.Time {
	return time.UnixMicro(int64(ms * 1000))
}

func AppendEvents(t *testing.T, taskDir string, events ...doc.Doc) {
	t.Helper()
	file, err := os.OpenFile(filepath.Join(taskDir, "events.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	Must(t, err)
	defer file.Close()
	for _, event := range events {
		data, err := json.Marshal(event)
		Must(t, err)
		_, err = file.Write(append(data, '\n'))
		Must(t, err)
	}
}

func Git(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

func InitRepository(t *testing.T, directory string) {
	t.Helper()
	Git(t, directory, "init", "--quiet")
	Git(t, directory, "config", "user.name", "Test")
	Git(t, directory, "config", "user.email", "test@example.com")
	Git(t, directory, "config", "commit.gpgSign", "false")
}

func Commit(t *testing.T, directory, subject string, files map[string]string) string {
	t.Helper()
	for name, content := range files {
		WriteFile(t, filepath.Join(directory, name), content)
	}
	Git(t, directory, "add", ".")
	Git(t, directory, "commit", "--quiet", "-m", subject)
	return Git(t, directory, "rev-parse", "HEAD")
}
