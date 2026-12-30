package agentlog

import (
	"strings"
	"testing"

	"github.com/elevenetc/clarity/cli/internal/doc"
)

func TestFailureKeepsTheExitCodeAndTheErrorLines(t *testing.T) {
	text := strings.Join([]string{
		"Exit code 1",
		"ugrep: warning: cli/main.go: No such file or directory",
		"sed: app/src/main.js: No such file or directory",
		"0b83cd9ca5e1325c",
		"/opt/homebrew/bin/playwright-cli",
		"playwright not found",
	}, "\n")
	failure, minor := failureOf("Bash", text)
	expected := "Exit code 1\nugrep: warning: cli/main.go: No such file or directory\n" +
		"sed: app/src/main.js: No such file or directory\nplaywright not found"
	if failure != expected || minor {
		t.Fatalf("failure %q, minor %v", failure, minor)
	}
}

func TestBashExitingWith1WithoutAnErrorLineIsMinor(t *testing.T) {
	cases := map[string]string{
		"grep output":  "Exit code 1\n1341:function questionField() {\n1342-  throw new Error('No such file or directory')\n1343-}",
		"no output":    "Exit code 1",
		"diff":         "Exit code 1\ndiff --git a/x b/x\n-error: old\n+fatal: new",
		"test summary": "Exit code 1\nℹ tests 202\nℹ pass 202\nℹ fail 0",
	}
	for name, text := range cases {
		failure, minor := failureOf("Bash", text)
		if !minor || !strings.HasPrefix(failure, "Exit code 1") || len(strings.Split(failure, "\n")) > 1+maxOutputLines {
			t.Fatalf("%s: failure %q, minor %v", name, failure, minor)
		}
	}
}

func TestRealErrorsAreNotMinor(t *testing.T) {
	cases := []struct{ tool, text string }{
		{"Bash", "Exit code 1\n(eval):14: no matches found: http://[::1]"},
		{"Bash", "Exit code 1\n(eval):24: command not found: playwright-cli"},
		{"Bash", "Exit code 1\n./main.go:12:3: undefined: handler"},
		{"Bash", "Exit code 1\n--- FAIL: TestEcho (0.00s)\nFAIL"},
		{"Bash", "Exit code 128\nfatal: not a git repository"},
		{"Bash", "Exit code 2\nsome output"},
		{"Read", "<tool_use_error>File does not exist.</tool_use_error>"},
	}
	for _, test := range cases {
		if failure, minor := failureOf(test.tool, test.text); minor || failure == "" || strings.Contains(failure, "tool_use_error") {
			t.Fatalf("%q: failure %q, minor %v", test.text, failure, minor)
		}
	}
}

func TestInputOfAToolCallIsItsCommandOrFileShortened(t *testing.T) {
	long := strings.Repeat("x", maxInputLength+10)
	cases := map[string]doc.Doc{
		"go test ./...":               {"command": "go test ./...", "description": "Run tests"},
		"/src/a.go":                   {"file_path": "/src/a.go"},
		`{"query":"select:Read"}`:     {"query": "select:Read"},
		long[:maxInputLength-1] + "…": {"command": long},
		"":                            {},
	}
	for expected, input := range cases {
		if actual := inputOf(doc.Doc{"name": "Bash", "input": input}); actual != expected {
			t.Fatalf("input of %v is %q, want %q", input, actual, expected)
		}
	}
}
