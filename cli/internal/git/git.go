// Package git runs the git binary for the core.
package git

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Environment of child processes. Apps started from Finder do not inherit the shell PATH.
func Environment() []string {
	home, _ := os.UserHomeDir()
	fallbacks := []string{filepath.Join(home, ".local/bin"), "/opt/homebrew/bin", "/usr/local/bin"}
	path := strings.Join(append([]string{os.Getenv("PATH")}, fallbacks...), string(os.PathListSeparator))
	environment := []string{}
	for _, variable := range os.Environ() {
		if !strings.HasPrefix(variable, "PATH=") {
			environment = append(environment, variable)
		}
	}
	return append(environment, "PATH="+path)
}

// Executable finds a program on the PATH of child processes, which has more directories than the PATH of the process.
func Executable(name string) string {
	for _, variable := range Environment() {
		if !strings.HasPrefix(variable, "PATH=") {
			continue
		}
		for _, directory := range filepath.SplitList(strings.TrimPrefix(variable, "PATH=")) {
			candidate := filepath.Join(directory, name)
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
				return candidate
			}
		}
	}
	return name
}

func Command(directory string, args ...string) *exec.Cmd {
	command := exec.Command(Executable("git"), args...)
	command.Dir = directory
	command.Env = Environment()
	return command
}

// CurrentBranch is empty for a detached HEAD, a directory without a repository and an empty path. With an empty path
// git would read the working directory of the process.
func CurrentBranch(directory string) string {
	if directory == "" {
		return ""
	}
	output, err := Command(directory, "branch", "--show-current").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(output))
}

func IsRepository(directory string) bool {
	if directory == "" {
		return false
	}
	_, err := Run(directory, "rev-parse", "--git-dir")
	return err == nil
}

// DefaultBranch is the branch the HEAD of a remote points to, origin first, otherwise the local branch named by
// init.defaultBranch. Empty when neither is known: a repository without a clone or that setting has no default branch.
func DefaultBranch(directory string) string {
	if directory == "" {
		return ""
	}
	for _, remote := range remotes(directory) {
		prefix := "refs/remotes/" + remote + "/"
		if ref, err := Run(directory, "symbolic-ref", "--quiet", prefix+"HEAD"); err == nil && strings.HasPrefix(ref, prefix) {
			return strings.TrimPrefix(ref, prefix)
		}
	}
	name, err := Run(directory, "config", "init.defaultBranch")
	if err != nil || name == "" {
		return ""
	}
	if _, err := Run(directory, "rev-parse", "--verify", "--quiet", "refs/heads/"+name); err != nil {
		return ""
	}
	return name
}

func remotes(directory string) []string {
	output, err := Run(directory, "remote")
	if err != nil || output == "" {
		return nil
	}
	names := strings.Fields(output)
	if index := slices.Index(names, "origin"); index > 0 {
		names = append([]string{"origin"}, slices.Delete(names, index, index+1)...)
	}
	return names
}

// Run returns the output without trailing whitespace. Its error has the stderr of git, in the C locale.
func Run(directory string, args ...string) (string, error) {
	command := Command(directory, args...)
	command.Env = append(command.Env, "LC_ALL=C")
	var stderr strings.Builder
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		return "", &CommandError{Message: fmt.Sprintf("Command failed: git %s\n%s", strings.Join(args, " "), strings.TrimSpace(stderr.String())), Err: err}
	}
	return strings.TrimRight(string(output), " \t\r\n"), nil
}

type CommandError struct {
	Message string
	Err     error
}

func (e *CommandError) Error() string { return e.Message }
func (e *CommandError) Unwrap() error { return e.Err }
