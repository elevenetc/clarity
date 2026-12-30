package runner

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/elevenetc/clarity/cli/internal/agentlog"
	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/git"
)

type spawnOptions struct {
	args         []string
	cwd          string
	message      string
	onSession    func(sessionID any)
	onToolResult func()
	onToolFailed func(call agentlog.ToolCall)
	onStop       func(reason string)
	// onClose gets the result event, nil if claude ended without one.
	onClose func(stopped bool, failure any, result doc.Doc)
}

type run struct {
	cmd     *exec.Cmd
	stopped bool
	onStop  func(reason string)
	done    chan struct{}
}

// lockedWriter keeps lines of stdout and chunks of stderr whole in the log.
type lockedWriter struct {
	mu   sync.Mutex
	file *os.File
}

func (w *lockedWriter) Write(data []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file != nil {
		w.file.Write(data)
	}
}

var signalNames = map[syscall.Signal]string{
	syscall.SIGTERM: "SIGTERM", syscall.SIGKILL: "SIGKILL", syscall.SIGINT: "SIGINT", syscall.SIGHUP: "SIGHUP",
	syscall.SIGABRT: "SIGABRT", syscall.SIGSEGV: "SIGSEGV", syscall.SIGPIPE: "SIGPIPE",
}

func exitDescription(state *os.ProcessState) string {
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		if name, ok := signalNames[status.Signal()]; ok {
			return name
		}
		return fmt.Sprintf("signal %d", status.Signal())
	}
	return fmt.Sprintf("code %d", state.ExitCode())
}

// failureReason is nil for a clean run, otherwise the text of the error.
func failureReason(startErr error, state *os.ProcessState, result doc.Doc, stderr string) any {
	if startErr != nil {
		return "Cannot start claude: " + startErr.Error()
	}
	if result != nil && doc.Truthy(result["is_error"]) {
		if doc.Truthy(result["result"]) {
			return result["result"]
		}
		if errs := doc.List(result, "errors"); errs != nil {
			parts := make([]string, len(errs))
			for i, item := range errs {
				if item != nil {
					parts[i] = jsText(item)
				}
			}
			if text := strings.Join(parts, "\n"); text != "" {
				return text
			}
		}
		return result["subtype"]
	}
	if state != nil && state.ExitCode() != 0 {
		if text := strings.TrimSpace(stderr); text != "" {
			return text
		}
		return "claude exited with " + exitDescription(state)
	}
	if result == nil {
		return "claude exited without a result"
	}
	return nil
}

func parseEvent(line string) doc.Doc {
	value, err := doc.Parse([]byte(line))
	if err != nil {
		return nil
	}
	event, _ := doc.Object(value)
	return event
}

// spawn starts claude for the directory and registers its run. Call it with the runner locked: the callbacks lock it.
func (r *Runner) spawn(dir string, options spawnOptions) {
	current := &run{onStop: options.onStop, done: make(chan struct{})}
	r.runs[dir] = current
	r.launch(current, dir, filepath.Join(dir, "agent.log"), options, func() { delete(r.runs, dir) })
}

// launch runs claude for a registered run, logs to logPath and calls forget with the runner locked once it exits, before
// onClose. dir is the directory whose lock the run holds.
func (r *Runner) launch(current *run, dir, logPath string, options spawnOptions, forget func()) {
	os.MkdirAll(filepath.Dir(logPath), 0o777)
	logFile, _ := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o666)
	log := &lockedWriter{file: logFile}

	cmd := exec.Command(r.claude(), options.args...)
	cmd.Dir = options.cwd
	cmd.Env = git.Environment()
	cmd.Stdin = strings.NewReader(options.message)
	stdout, stdoutErr := cmd.StdoutPipe()
	stderrPipe, stderrErr := cmd.StderrPipe()
	startErr := errors.Join(stdoutErr, stderrErr)
	if startErr == nil {
		startErr = cmd.Start()
	}
	current.cmd = cmd

	go func() {
		var result doc.Doc
		var stderr string
		var state *os.ProcessState
		if startErr == nil {
			collected := make(chan string)
			go func() { collected <- collectStderr(stderrPipe, log) }()
			reader := bufio.NewReader(stdout)
			var failedCalls agentlog.FailedCalls
			for {
				line, err := reader.ReadString('\n')
				if line != "" {
					line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
					log.Write([]byte(line + "\n"))
					result = r.handleEvent(parseEvent(line), options, result, &failedCalls)
				}
				if err != nil {
					break
				}
			}
			stderr = <-collected
			cmd.Wait()
			state = cmd.ProcessState
		}
		r.mu.Lock()
		forget()
		log.mu.Lock()
		if log.file != nil {
			log.file.Close()
			log.file = nil
		}
		log.mu.Unlock()
		var failure any
		if !current.stopped {
			failure = failureReason(startErr, state, result, stderr)
		}
		options.onClose(current.stopped, failure, result)
		r.releaseUnlessRunning(dir)
		r.mu.Unlock()
		close(current.done)
	}()
}

func collectStderr(pipe io.Reader, log *lockedWriter) string {
	var tail string
	buffer := make([]byte, 4096)
	for {
		count, err := pipe.Read(buffer)
		if count > 0 {
			log.Write(buffer[:count])
			tail += string(buffer[:count])
			if len(tail) > 2000 {
				tail = tail[len(tail)-2000:]
			}
		}
		if err != nil {
			return tail
		}
	}
}

func (r *Runner) handleEvent(event doc.Doc, options spawnOptions, result doc.Doc, failedCalls *agentlog.FailedCalls) doc.Doc {
	if event == nil {
		return result
	}
	if failed := failedCalls.Add(event); len(failed) > 0 && options.onToolFailed != nil {
		r.mu.Lock()
		for _, call := range failed {
			options.onToolFailed(call)
		}
		r.mu.Unlock()
	}
	switch {
	case event["type"] == "system" && event["subtype"] == "init" && options.onSession != nil:
		r.mu.Lock()
		options.onSession(event["session_id"])
		r.mu.Unlock()
	case event["type"] == "user" && options.onToolResult != nil:
		r.mu.Lock()
		options.onToolResult()
		r.mu.Unlock()
	case event["type"] == "result":
		return event
	}
	return result
}
