// Command fakeclaude stands in for the claude CLI in tests. It records each call to calls.jsonl and follows script.json,
// both in $FAKE_CLAUDE_DIR. The script is read at each start, so tests change it between runs. A worker, started in the
// worktree of a sub-task, follows script-<name of the worktree>.json instead if it exists.
//
//	{"sessionId": "session-1",
//	 "steps": [{"emit": {...}}, {"sh": "..."}, {"sleepMs": 300}, {"waitFile": "..."}, {"stderr": "boom"}, {"exit": 3},
//	           {"hang": true}],
//	 "onTerm": {"delayMs": 400, "sh": "..."}}
//
// `sh` runs with $CLAUDE_INPUT set to the message on stdin. Without onTerm, SIGTERM ends the process at once.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

type step struct {
	Emit     json.RawMessage `json:"emit"`
	Sh       string          `json:"sh"`
	SleepMs  int             `json:"sleepMs"`
	WaitFile string          `json:"waitFile"`
	Stderr   string          `json:"stderr"`
	Exit     *int            `json:"exit"`
	Hang     bool            `json:"hang"`
}

type script struct {
	SessionID string `json:"sessionId"`
	Steps     []step `json:"steps"`
	OnTerm    *struct {
		DelayMs int    `json:"delayMs"`
		Sh      string `json:"sh"`
	} `json:"onTerm"`
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "fakeclaude:", err)
	os.Exit(70)
}

func run(input, command string) {
	shell := exec.Command("sh", "-c", command)
	shell.Env = append(os.Environ(), "CLAUDE_INPUT="+input)
	shell.Stdout, shell.Stderr = os.Stderr, os.Stderr
	if err := shell.Run(); err != nil {
		fail(fmt.Errorf("%s: %w", command, err))
	}
}

func record(dir string, input []byte) {
	cwd, _ := os.Getwd()
	line, _ := json.Marshal(map[string]any{"args": os.Args[1:], "cwd": cwd, "input": string(input)})
	file, err := os.OpenFile(filepath.Join(dir, "calls.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		fail(err)
	}
	defer file.Close()
	if _, err := file.Write(append(line, '\n')); err != nil {
		fail(err)
	}
}

func main() {
	dir := os.Getenv("FAKE_CLAUDE_DIR")
	cwd, _ := os.Getwd()
	data, err := os.ReadFile(filepath.Join(dir, "script-"+filepath.Base(cwd)+".json"))
	if os.IsNotExist(err) {
		data, err = os.ReadFile(filepath.Join(dir, "script.json"))
	}
	if err != nil {
		fail(err)
	}
	var plan script
	if err := json.Unmarshal(data, &plan); err != nil {
		fail(err)
	}
	if plan.OnTerm != nil {
		terms := make(chan os.Signal, 1)
		signal.Notify(terms, syscall.SIGTERM)
		onTerm := plan.OnTerm
		go func() {
			<-terms
			time.Sleep(time.Duration(onTerm.DelayMs) * time.Millisecond)
			if onTerm.Sh != "" {
				run("", onTerm.Sh)
			}
			os.Exit(143)
		}()
	}
	input, err := io.ReadAll(os.Stdin)
	if err != nil {
		fail(err)
	}
	record(dir, input)
	if plan.SessionID == "" {
		plan.SessionID = "session-1"
	}
	initEvent, _ := json.Marshal(map[string]any{"type": "system", "subtype": "init", "session_id": plan.SessionID})
	fmt.Println(string(initEvent))
	for _, current := range plan.Steps {
		switch {
		case current.Emit != nil:
			fmt.Println(string(current.Emit))
		case current.Sh != "":
			run(string(input), current.Sh)
		case current.SleepMs > 0:
			time.Sleep(time.Duration(current.SleepMs) * time.Millisecond)
		case current.WaitFile != "":
			for _, err := os.Stat(current.WaitFile); err != nil; _, err = os.Stat(current.WaitFile) {
				time.Sleep(20 * time.Millisecond)
			}
		case current.Stderr != "":
			fmt.Fprintln(os.Stderr, current.Stderr)
		case current.Exit != nil:
			os.Exit(*current.Exit)
		case current.Hang:
			for {
				time.Sleep(time.Hour)
			}
		}
	}
}
