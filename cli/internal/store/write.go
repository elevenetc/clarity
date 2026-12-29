package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
)

func writeJSON(file string, value any) error {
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

// UpdateState merges the change computed from the current state into state.json and returns the new state.
func UpdateState(directory string, change func(doc.Doc) doc.Doc) (doc.Doc, error) {
	current, err := ReadState(directory)
	if err != nil {
		return nil, err
	}
	next := doc.Copy(current)
	for key, value := range change(current) {
		next[key] = value
	}
	if err := writeJSON(StateFile(directory), next); err != nil {
		return nil, err
	}
	return next, nil
}

func SetState(directory string, change doc.Doc) (doc.Doc, error) {
	return UpdateState(directory, func(doc.Doc) doc.Doc { return change })
}

func UpdateSettings(clarityHome string, change doc.Doc) error {
	if err := os.MkdirAll(clarityHome, 0o777); err != nil {
		return err
	}
	settings, err := ReadSettings(clarityHome)
	if err != nil {
		return err
	}
	for key, value := range change {
		settings[key] = value
	}
	return writeJSON(StateFile(clarityHome), settings)
}

func isoTime(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05.000Z") }

func NowMs() float64 { return float64(time.Now().UnixMilli()) }

func slugify(text string) string {
	var slug strings.Builder
	dash := false
	for _, char := range strings.ToLower(text) {
		if (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') {
			slug.WriteRune(char)
			dash = false
		} else if !dash {
			slug.WriteByte('-')
			dash = true
		}
	}
	result := slug.String()
	if len(result) > 40 {
		result = result[:40]
	}
	if result = strings.Trim(result, "-"); result == "" {
		return "task"
	}
	return result
}

func newTaskID(title string, now time.Time) string {
	return now.UTC().Format("20060102-150405") + "-" + slugify(title)
}

func ParseDescription(description string) (string, error) {
	text := strings.TrimSpace(description)
	if text == "" {
		return "", errors.New("Description is empty")
	}
	return text, nil
}

func ResolveSourceDir(sourceDir string) (string, error) {
	source := strings.TrimSpace(sourceDir)
	if !filepath.IsAbs(source) {
		return "", errors.New("Path must be absolute")
	}
	if info, err := os.Stat(source); err != nil || !info.IsDir() {
		return "", fmt.Errorf("Not a directory: %s", source)
	}
	return filepath.EvalSymlinks(source)
}

func ensureProject(projectsDir, sourceDir string) (string, error) {
	hash := sha256.Sum256([]byte(sourceDir))
	directory := filepath.Join(projectsDir, slugify(filepath.Base(sourceDir))+"-"+hex.EncodeToString(hash[:])[:8])
	if exists(StateFile(directory)) {
		return directory, nil
	}
	if err := os.MkdirAll(filepath.Join(directory, "tasks"), 0o777); err != nil {
		return "", err
	}
	state := doc.Doc{"path": sourceDir, "collapsed": false, "createdAt": isoTime(time.Now())}
	return directory, writeJSON(StateFile(directory), state)
}

// CreateProject returns the existing project of the directory, whatever spelling of its path is given.
func CreateProject(projectsDir, sourceDir string) (string, error) {
	source, err := ResolveSourceDir(sourceDir)
	if err != nil {
		return "", err
	}
	return ensureProject(projectsDir, source)
}

func RecordFoldedTasks(projectDir string, ids []string) (doc.Doc, error) {
	return UpdateState(projectDir, func(state doc.Doc) doc.Doc {
		return doc.Doc{"specTasks": union(doc.List(state, "specTasks"), ids)}
	})
}

// union is `[...new Set([...list, ...ids])]`.
func union(list []any, ids []string) []any {
	all := append([]any{}, list...)
	for _, id := range ids {
		all = append(all, id)
	}
	seen := map[string]bool{}
	result := []any{}
	for _, value := range all {
		if key := jsonOf(value); !seen[key] {
			seen[key] = true
			result = append(result, value)
		}
	}
	return result
}

func isInside(directory, target string) bool {
	relative, err := filepath.Rel(directory, target)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}
