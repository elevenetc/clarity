// Package store reads and writes the state files of Clarity. Clarity home, projects and tasks are all directories with a
// state.json, identified by their path.
package store

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/elevenetc/clarity/cli/internal/doc"
)

var featureBranchName = regexp.MustCompile(`^feature/[a-z0-9]+(?:-[a-z0-9]+)*$`)

func StateFile(directory string) string { return filepath.Join(directory, "state.json") }

func ProjectDirOf(taskDir string) string {
	absolute, _ := filepath.Abs(filepath.Join(taskDir, "..", ".."))
	return absolute
}

func SpecOf(directory string) string       { return filepath.Join(directory, "spec.json") }
func legacySpecOf(directory string) string { return filepath.Join(directory, "spec.md") }
func BranchNameFile(taskDir string) string { return filepath.Join(taskDir, "branch-name.txt") }
func titleFile(taskDir string) string      { return filepath.Join(taskDir, "title.txt") }
func worktreeOf(taskDir, subTaskID string) string {
	return filepath.Join(taskDir, "worktrees", subTaskID)
}

func exists(file string) bool {
	_, err := os.Stat(file)
	return err == nil
}

// ExistingSpecOf falls back to the spec.md of tasks from before spec.json. Empty if there is none.
func ExistingSpecOf(directory string) string {
	for _, file := range []string{SpecOf(directory), legacySpecOf(directory)} {
		if exists(file) {
			return file
		}
	}
	return ""
}

func ReadFeatureBranchName(taskDir string) string {
	file := BranchNameFile(taskDir)
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 128 {
		return ""
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	name := strings.TrimSpace(string(data))
	if !featureBranchName.MatchString(name) {
		return ""
	}
	return name
}

// ReadState migrates the fields of older versions on the fly.
func ReadState(directory string) (doc.Doc, error) {
	state, err := doc.ReadObject(StateFile(directory))
	if err != nil {
		return nil, err
	}
	if autoMerge, ok := state["autoMerge"]; ok {
		if state["requireReview"] == nil {
			state["requireReview"] = !doc.Truthy(autoMerge)
		}
		delete(state, "autoMerge")
	}
	if mergeComplete, ok := state["mergeComplete"]; ok {
		state["branchFinalized"] = mergeComplete
		delete(state, "mergeComplete")
	}
	integration, ok := doc.Object(state["integration"])
	if !doc.Truthy(state["integration"]) {
		return state, nil
	}
	if !ok {
		integration = doc.Doc{}
	}
	integrated, hasIntegrated := state["integrated"]
	delete(state, "integration")
	delete(state, "integrated")
	taskBranch := doc.Doc{"legacyWorktree": true}
	for from, to := range map[string]string{"branch": "name", "target": "target", "base": "base"} {
		if value, ok := integration[from]; ok {
			taskBranch[to] = value
		}
	}
	state["taskBranch"] = taskBranch
	delete(state, "branchFinalized")
	if hasIntegrated {
		state["branchFinalized"] = integrated
	}
	return state, nil
}

// TaskWorktreeOf keeps the path of worktrees of older versions: Git records the original path of an existing worktree.
func TaskWorktreeOf(dir string, taskBranch any) string {
	if branch, ok := doc.Object(taskBranch); ok && doc.Truthy(branch["legacyWorktree"]) {
		return filepath.Join(dir, "integration")
	}
	return filepath.Join(dir, "task-worktree")
}

func SourceDirOf(taskDir string) (string, error) {
	state, err := ReadState(ProjectDirOf(taskDir))
	if err != nil {
		return "", err
	}
	return doc.Str(state, "path"), nil
}

var defaultSettings = doc.Doc{
	"auto":               true,
	"requireReview":      false,
	"featureBranch":      false,
	"createPullRequest":  false,
	"hideCompleted":      false,
	"hideSubTaskDetails": false,
	"hideEmptyColumns":   true,
	"logOpen":            true,
	"logHeight":          float64(220),
}

func ReadSettings(clarityHome string) (doc.Doc, error) {
	settings := doc.Copy(defaultSettings)
	if _, err := os.Stat(StateFile(clarityHome)); errors.Is(err, os.ErrNotExist) {
		return settings, nil
	}
	saved, err := ReadState(clarityHome)
	if err != nil {
		return nil, err
	}
	show, ok := saved["showSubTaskDetails"]
	if !ok || show == nil {
		show = true
	}
	delete(saved, "showSubTaskDetails")
	settings["hideSubTaskDetails"] = !doc.Truthy(show)
	for key, value := range saved {
		settings[key] = value
	}
	return settings, nil
}

// TitleFrom is the first line, trimmed and cut to 80 characters.
func TitleFrom(text string) string {
	line := strings.TrimSpace(strings.SplitN(strings.TrimSpace(text), "\n", 2)[0])
	runes := []rune(line)
	if len(runes) > 80 {
		return string(runes[:80])
	}
	return line
}

func readSavedTitle(taskDir string) string {
	data, err := os.ReadFile(titleFile(taskDir))
	if err != nil {
		return ""
	}
	return TitleFrom(string(data))
}
