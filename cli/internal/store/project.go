package store

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"github.com/elevenetc/clarity/cli/internal/doc"
)

func listStateDirs(parent string) ([]string, error) {
	entries, err := os.ReadDir(parent)
	if os.IsNotExist(err) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	directories := []string{}
	for _, entry := range entries {
		directory := filepath.Join(parent, entry.Name())
		if exists(StateFile(directory)) {
			directories = append(directories, directory)
		}
	}
	return directories, nil
}

type SpecToFold struct {
	ID   string `json:"id"`
	Spec string `json:"spec"`
}

// tasksToFold lists finished tasks whose specs are not folded into the project spec yet, oldest first.
func tasksToFold(tasks []doc.Doc, specTasks []any) []SpecToFold {
	folded := []SpecToFold{}
	for i := len(tasks) - 1; i >= 0; i-- {
		task := tasks[i]
		id := doc.Str(task, "id")
		finalized := !doc.Truthy(task["taskBranch"]) || doc.Truthy(task["branchFinalized"])
		if doc.Truthy(task["featureBranch"]) || !AllDone(TaskSubTasks(task), TaskProblems(task)) || !finalized ||
			doc.Contains(specTasks, id) {
			continue
		}
		if spec := ExistingSpecOf(doc.Str(task, "dir")); spec != "" {
			folded = append(folded, SpecToFold{ID: id, Spec: spec})
		}
	}
	return folded
}

func ReadProject(projectDir string) (doc.Doc, error) {
	state, err := ReadState(projectDir)
	if err != nil {
		return nil, err
	}
	taskDirs, err := listStateDirs(filepath.Join(projectDir, "tasks"))
	if err != nil {
		return nil, err
	}
	sort.Sort(sort.Reverse(sort.StringSlice(taskDirs)))
	tasks := []doc.Doc{}
	for _, taskDir := range taskDirs {
		task, err := ReadTask(taskDir)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	project := doc.Copy(state)
	project["dir"] = projectDir
	project["spec"] = nil
	if spec := ExistingSpecOf(projectDir); spec != "" {
		project["spec"] = spec
	}
	project["tasks"] = tasks
	project["tasksToFold"] = tasksToFold(tasks, doc.List(state, "specTasks"))
	return project, nil
}

func ProjectTasks(project doc.Doc) []doc.Doc { return project["tasks"].([]doc.Doc) }

func lastCreatedAt(project doc.Doc) string {
	if tasks := ProjectTasks(project); len(tasks) > 0 {
		if createdAt, ok := tasks[0]["createdAt"].(string); ok {
			return createdAt
		}
	}
	return doc.Str(project, "createdAt")
}

func ListProjects(projectsDir string) ([]doc.Doc, error) {
	projectDirs, err := listStateDirs(projectsDir)
	if err != nil {
		return nil, err
	}
	projects := []doc.Doc{}
	for _, projectDir := range projectDirs {
		project, err := ReadProject(projectDir)
		if err != nil {
			return nil, err
		}
		projects = append(projects, project)
	}
	sort.SliceStable(projects, func(i, j int) bool {
		a, b := lastCreatedAt(projects[i]), lastCreatedAt(projects[j])
		if a != b {
			return a > b
		}
		return doc.Str(projects[i], "path") < doc.Str(projects[j], "path")
	})
	return projects, nil
}

// CheckedTaskDir accepts only a directory of a task of a project in projectsDir.
func CheckedTaskDir(projectsDir, taskDir string) (string, error) {
	directory, _ := filepath.Abs(taskDir)
	projectDir := ProjectDirOf(directory)
	projects, _ := filepath.Abs(projectsDir)
	isTask := filepath.Dir(projectDir) == projects &&
		filepath.Dir(directory) == filepath.Join(projectDir, "tasks") &&
		!slices.ContainsFunc([]string{projectDir, directory}, func(parent string) bool { return !exists(StateFile(parent)) })
	if !isTask {
		return "", fmt.Errorf("Not a task directory: %s", directory)
	}
	return directory, nil
}
