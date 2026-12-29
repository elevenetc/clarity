package runner

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/elevenetc/clarity/cli/internal/lock"
)

// Request asks the process that owns a task to act on it: start, stop, stop-sub-task, resume or delete-sub-task.
type Request struct {
	Action    string `json:"action"`
	SubTaskID string `json:"subTaskId,omitempty"`
}

var ErrNoOwner = errors.New("No clarity process runs the agent of this directory")

// RequestInterval is how often an owner looks for requests.
var RequestInterval = 200 * time.Millisecond

func RequestsDir(dir string) string { return filepath.Join(dir, "requests") }

// Send leaves the request for the owner of the directory, which picks it up within RequestInterval.
func Send(dir string, request Request) error {
	if lock.Holder(dir) == 0 {
		return ErrNoOwner
	}
	directory := RequestsDir(dir)
	if err := os.MkdirAll(directory, 0o777); err != nil {
		return err
	}
	data, err := json.Marshal(request)
	if err != nil {
		return err
	}
	name := fmt.Sprintf("%020d-%d", time.Now().UnixNano(), os.Getpid())
	temporary := filepath.Join(directory, name+".tmp")
	if err := os.WriteFile(temporary, data, 0o666); err != nil {
		return err
	}
	return os.Rename(temporary, filepath.Join(directory, name+".json"))
}

func (r *Runner) followRequests() {
	defer close(r.done)
	ticker := time.NewTicker(RequestInterval)
	defer ticker.Stop()
	for {
		select {
		case <-r.stop:
			return
		case <-ticker.C:
			r.takeRequests()
		}
	}
}

func (r *Runner) takeRequests() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for dir := range r.locks {
		entries, err := os.ReadDir(RequestsDir(dir))
		if err != nil {
			continue
		}
		names := []string{}
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), ".json") {
				names = append(names, entry.Name())
			}
		}
		slices.Sort(names)
		for _, name := range names {
			file := filepath.Join(RequestsDir(dir), name)
			data, readErr := os.ReadFile(file)
			os.Remove(file)
			var request Request
			if readErr != nil || json.Unmarshal(data, &request) != nil {
				r.warnf("Cannot read the request %s", file)
				continue
			}
			if err := r.handle(dir, request); err != nil {
				r.warnf("Cannot %s %s: %v", request.Action, dir, err)
			}
		}
	}
}

func (r *Runner) handle(dir string, request Request) error {
	switch request.Action {
	case "start":
		return r.start(dir)
	case "stop":
		return r.stopTask(dir)
	case "stop-sub-task":
		return r.stopSubTask(dir, request.SubTaskID)
	case "resume":
		return r.resume(dir)
	case "delete-sub-task":
		go func() {
			if err := r.DeleteSubTask(dir, request.SubTaskID); err != nil {
				r.warnf("Cannot delete the sub-task %s of %s: %v", request.SubTaskID, dir, err)
			}
		}()
		return nil
	default:
		return fmt.Errorf("unknown action %q", request.Action)
	}
}
