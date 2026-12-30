package agentlog

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/elevenetc/clarity/cli/internal/doc"
)

const (
	maxInputLength = 500
	maxLineLength  = 200
	maxErrorLines  = 6
	maxOutputLines = 3
)

var (
	exitCodeLine  = regexp.MustCompile(`^Exit code (\d+)$`)
	compilerLine  = regexp.MustCompile(`^\S+:\d+:\d+: `)
	grepOrDiff    = regexp.MustCompile(`^(\d+[:-]|[\w./-]+:\d+[:-]|[+@]|-([^-]|$)|diff --git )`)
	errorLine     = regexp.MustCompile(`(?i)(no such file or directory|command not found|no matches found|permission denied|not a git repository|\bnot found$|^(fatal|error|panic|traceback)\b|^\S+: (error|fatal)\b|^\w*(error|exception):|^(--- )?FAIL\b|^ℹ fail [1-9])`)
	toolUseErrors = strings.NewReplacer("<tool_use_error>", "", "</tool_use_error>", "")
)

// inputOf is the part of the input of a tool call that tells what it did, shortened.
func inputOf(block doc.Doc) string {
	input, _ := doc.Object(block["input"])
	for _, key := range []string{"command", "file_path", "pattern", "url", "description", "prompt"} {
		if value := doc.Str(input, key); strings.TrimSpace(value) != "" {
			return shorten(value, maxInputLength)
		}
	}
	if len(input) == 0 {
		return ""
	}
	data, _ := json.Marshal(input)
	return shorten(string(data), maxInputLength)
}

func shorten(text string, limit int) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit-1]) + "…"
}

func isErrorLine(line string) bool {
	if compilerLine.MatchString(line) {
		return true
	}
	return !grepOrDiff.MatchString(line) && errorLine.MatchString(line)
}

// failureOf keeps the lines of the result of a failed call that explain it: the exit code and the error lines, or the
// first lines of the output when none looks like an error. A Bash call that only exited with 1 without an error line is
// minor: grep, diff or pgrep finding nothing, or a check that came out negative.
func failureOf(name, text string) (string, bool) {
	exitCode := ""
	var errors, output []string
	for _, line := range strings.Split(toolUseErrors.Replace(text), "\n") {
		line = strings.TrimRight(line, " \t\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if match := exitCodeLine.FindStringSubmatch(line); match != nil && exitCode == "" && len(errors)+len(output) == 0 {
			exitCode = match[1]
			continue
		}
		if isErrorLine(line) && len(errors) < maxErrorLines {
			errors = append(errors, shorten(line, maxLineLength))
		} else if len(output) < maxOutputLines {
			output = append(output, shorten(line, maxLineLength))
		}
	}
	minor := name == "Bash" && exitCode == "1" && len(errors) == 0
	lines := errors
	if len(lines) == 0 {
		lines = output
	}
	if exitCode != "" {
		lines = append([]string{"Exit code " + exitCode}, lines...)
	}
	return strings.Join(lines, "\n"), minor
}
