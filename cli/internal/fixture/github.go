package fixture

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const PullRequestURL = "https://github.com/example/my-service/pull/1"

// GitHub is a fake `gh` that comes first on the PATH, so that tests never reach the real one. It keeps its open pull
// requests in open.json.
type GitHub struct {
	t   *testing.T
	dir string
}

const fakeGitHub = `#!/bin/sh
cd "$(dirname "$0")" || exit 70
for argument in "$@"; do printf '%s\n' "$argument"; done > "args-$2"
echo "$1 $2" >> calls
while [ -f hang ]; do sleep 0.05; done
if [ -f error ]; then cat error >&2; exit 1; fi
case "$1 $2" in
"pr list") cat open.json ;;
"pr create")
  cat > body
  printf '[{"url": "%s", "isCrossRepository": false}]' '` + PullRequestURL + `' > open.json
  echo '` + PullRequestURL + `' ;;
*) exit 70 ;;
esac
`

func NewGitHub(t *testing.T) GitHub {
	t.Helper()
	g := GitHub{t: t, dir: t.TempDir()}
	Must(t, os.WriteFile(filepath.Join(g.dir, "gh"), []byte(fakeGitHub), 0o755))
	g.SetOpen("[]")
	t.Setenv("PATH", g.dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return g
}

func (g GitHub) SetOpen(pullRequests string) {
	WriteFile(g.t, filepath.Join(g.dir, "open.json"), pullRequests)
}

// Fail makes each call fail with the message, or succeed again without one.
func (g GitHub) Fail(message string) { g.toggle("error", message) }

// Hang blocks each call until Release.
func (g GitHub) Hang()    { g.toggle("hang", "yes") }
func (g GitHub) Release() { g.toggle("hang", "") }

func (g GitHub) toggle(name, content string) {
	g.t.Helper()
	file := filepath.Join(g.dir, name)
	if content == "" {
		Must(g.t, os.Remove(file))
		return
	}
	WriteFile(g.t, file, content)
}

func (g GitHub) read(name string) string {
	data, err := os.ReadFile(filepath.Join(g.dir, name))
	if !os.IsNotExist(err) {
		Must(g.t, err)
	}
	return strings.TrimSpace(string(data))
}

// Calls are the subcommands in order, such as "pr list".
func (g GitHub) Calls() []string {
	if calls := g.read("calls"); calls != "" {
		return strings.Split(calls, "\n")
	}
	return nil
}

func (g GitHub) CreateArgs() []string { return strings.Split(g.read("args-create"), "\n") }
func (g GitHub) Body() string         { return g.read("body") }

// AddRemote creates a bare repository in a temporary directory and adds it as a remote.
func AddRemote(t *testing.T, source, name string) string {
	t.Helper()
	remote := filepath.Join(t.TempDir(), name+".git")
	Git(t, source, "init", "--quiet", "--bare", remote)
	Git(t, source, "remote", "add", name, remote)
	return remote
}
