// Package rpc serves the core to the desktop app: one JSON request per line on stdin, one JSON response per line on
// stdout. Method names are the IPC channels of the app, params the arguments of the channel in order.
//
//	{"id": 1, "method": "reply", "params": ["/path/to/task", {"subTaskId": "a", "kind": "start"}]}
//	{"id": 1, "result": null}
//	{"id": 2, "error": "Sub-task does not need this reply anymore"}
package rpc

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/elevenetc/clarity/cli/internal/agentlog"
	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/events"
	"github.com/elevenetc/clarity/cli/internal/git"
	"github.com/elevenetc/clarity/cli/internal/lock"
	"github.com/elevenetc/clarity/cli/internal/mergequeue"
	"github.com/elevenetc/clarity/cli/internal/result"
	"github.com/elevenetc/clarity/cli/internal/runner"
	"github.com/elevenetc/clarity/cli/internal/store"
	"github.com/elevenetc/clarity/cli/internal/taskbranch"
	"github.com/elevenetc/clarity/cli/internal/trace"
)

// ShutdownTimeout bounds the wait for stopped agents at the end of the input.
var ShutdownTimeout = 10 * time.Second

type request struct {
	ID     json.RawMessage   `json:"id"`
	Method string            `json:"method"`
	Params []json.RawMessage `json:"params"`
}

type Server struct {
	home        string
	projectsDir string
	runner      *runner.Runner
	queue       *mergequeue.Queue
	warn        func(string)
	output      sync.Mutex
}

func New(home string, warn func(string)) *Server {
	projectsDir := filepath.Join(home, "projects")
	r := runner.New(projectsDir)
	r.Warn = warn
	return &Server{
		home: home, projectsDir: projectsDir, runner: r, warn: warn,
		queue: mergequeue.New(projectsDir, r.Locker(), warn),
	}
}

// Recover marks the tasks of a dead owner as interrupted and resumes those that quitting or a crash stopped, and the
// pull requests whose creation did not end.
func (s *Server) Recover() {
	if err := s.runner.ContinuePullRequests(); err != nil {
		s.warn(fmt.Sprintf("Cannot continue pull requests: %v", err))
	}
	resumable, err := store.RecoverInterruptedExcept(s.projectsDir, heldElsewhere)
	if err != nil {
		s.warn(fmt.Sprintf("Cannot recover interrupted tasks: %v", err))
		return
	}
	for _, dir := range resumable {
		if err := s.runner.Start(dir); err != nil {
			s.warn(fmt.Sprintf("Cannot resume %s: %v", dir, err))
		}
	}
}

// Serve answers requests concurrently until the input ends, then stops the agents like quitting the app.
func (s *Server) Serve(input io.Reader, output io.Writer) error {
	reader := bufio.NewReader(input)
	var pending sync.WaitGroup
	var readErr error
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			pending.Add(1)
			go func() {
				defer pending.Done()
				s.answer(line, output)
			}()
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				readErr = err
			}
			break
		}
	}
	s.Shutdown()
	pending.Wait()
	return readErr
}

func (s *Server) Shutdown() {
	s.runner.StopAll()
	idle := make(chan struct{})
	go func() {
		s.runner.WaitIdle()
		close(idle)
	}()
	select {
	case <-idle:
	case <-time.After(ShutdownTimeout):
		s.warn("Agents did not stop in time")
	}
	s.queue.Close()
	s.runner.Close()
}

func (s *Server) answer(line []byte, output io.Writer) {
	var call request
	response := doc.Doc{}
	if err := json.Unmarshal(line, &call); err != nil {
		response["id"], response["error"] = nil, "Invalid request: "+err.Error()
	} else {
		response["id"] = call.ID
		value, err := s.dispatch(call.Method, params(call.Params))
		if err != nil {
			response["error"] = err.Error()
		} else {
			response["result"] = value
		}
	}
	data, err := doc.MarshalLine(response)
	if err != nil {
		data, _ = doc.MarshalLine(doc.Doc{"id": response["id"], "error": err.Error()})
	}
	s.output.Lock()
	defer s.output.Unlock()
	output.Write(data)
}

type params []json.RawMessage

// decode reads the param at the index into target. A missing param is null, like undefined in the app.
func (p params) decode(index int, target any) error {
	if index >= len(p) {
		return nil
	}
	if err := json.Unmarshal(p[index], target); err != nil {
		return fmt.Errorf("Invalid argument %d: %w", index+1, err)
	}
	return nil
}

func (p params) text(index int) (string, error) {
	var value string
	return value, p.decode(index, &value)
}

func (p params) texts(indexes ...int) ([]string, error) {
	values := make([]string, len(indexes))
	for i, index := range indexes {
		value, err := p.text(index)
		if err != nil {
			return nil, err
		}
		values[i] = value
	}
	return values, nil
}

// heldElsewhere is true while another process, such as `clarity run` in a terminal, runs the agent of the directory.
func heldElsewhere(dir string) bool {
	pid := lock.Holder(dir)
	return pid != 0 && pid != os.Getpid()
}

// act runs the action here, or asks the process that runs the agent of the directory.
func (s *Server) act(dir string, request runner.Request, here func() error) error {
	if heldElsewhere(dir) {
		return runner.Send(dir, request)
	}
	return here()
}

func (s *Server) start(dir string) error {
	return s.act(dir, runner.Request{Action: "start"}, func() error { return s.runner.Start(dir) })
}

func (s *Server) checkNotHeldElsewhere(dirs ...string) error {
	for _, dir := range dirs {
		if pid := lock.Holder(dir); pid != 0 && pid != os.Getpid() {
			return fmt.Errorf("Another process (pid %d) runs %s, stop it there first", pid, dir)
		}
	}
	return nil
}

func (s *Server) dispatch(method string, p params) (any, error) {
	handler, ok := s.methods()[method]
	if !ok {
		return nil, fmt.Errorf("Unknown method: %s", method)
	}
	return handler(p)
}

func none(err error) (any, error) { return nil, err }

func (s *Server) methods() map[string]func(params) (any, error) {
	return map[string]func(params) (any, error){
		"board": func(params) (any, error) {
			projects, err := store.ListProjects(s.projectsDir)
			if err != nil {
				return nil, err
			}
			s.queue.Sync(projects)
			return projects, nil
		},
		"retry-merge": func(p params) (any, error) {
			dir, err := p.text(0)
			if err != nil {
				return nil, err
			}
			merged, err := s.queue.Trigger(dir)
			return doc.Doc{"merged": merged}, err
		},
		"merge-blockers": func(p params) (any, error) {
			dir, err := p.text(0)
			if err != nil {
				return nil, err
			}
			checked, err := store.CheckedTaskDir(s.projectsDir, dir)
			if err != nil {
				return nil, err
			}
			return taskbranch.MergeBlockers(checked)
		},
		"settings": func(params) (any, error) { return store.ReadSettings(s.home) },
		"update-settings": func(p params) (any, error) {
			var change doc.Doc
			if err := p.decode(0, &change); err != nil {
				return nil, err
			}
			return none(store.UpdateSettings(s.home, change))
		},
		"read-current-branch": func(p params) (any, error) {
			dir, err := p.text(0)
			if err != nil {
				return nil, err
			}
			if branch := git.CurrentBranch(dir); branch != "" {
				return branch, nil
			}
			return nil, nil
		},
		"read-branches": func(p params) (any, error) {
			dir, err := p.text(0)
			if err != nil {
				return nil, err
			}
			branches := doc.Doc{"repository": git.IsRepository(dir)}
			if branch := git.CurrentBranch(dir); branch != "" {
				branches["branch"] = branch
			}
			if branch := git.DefaultBranch(dir); branch != "" {
				branches["defaultBranch"] = branch
			}
			return branches, nil
		},
		"create-task": func(p params) (any, error) {
			var input store.TaskInput
			if err := p.decode(0, &input); err != nil {
				return nil, err
			}
			taskDir, err := store.CreateTask(s.projectsDir, input, time.Now())
			if err != nil {
				return nil, err
			}
			if !input.Draft {
				if err := s.start(taskDir); err != nil {
					return nil, err
				}
			}
			return taskDir, nil
		},
		"task-diff": func(p params) (any, error) {
			dir, err := p.text(0)
			if err != nil {
				return nil, err
			}
			return taskbranch.TaskDiff(s.projectsDir, dir)
		},
		"approve-task": func(p params) (any, error) {
			dir, err := p.text(0)
			if err != nil {
				return nil, err
			}
			var approval *taskbranch.Approval
			if err := p.decode(1, &approval); err != nil {
				return nil, err
			}
			return none(s.runner.Approve(dir, approval))
		},
		"request-changes": func(p params) (any, error) {
			dir, err := p.text(0)
			if err != nil {
				return nil, err
			}
			var request store.ChangeRequest
			if err := p.decode(1, &request); err != nil {
				return nil, err
			}
			checked, err := store.CheckedTaskDir(s.projectsDir, dir)
			if err != nil {
				return nil, err
			}
			if _, err := store.RequestChanges(checked, request, store.NowMs()); err != nil {
				return nil, err
			}
			return none(s.start(checked))
		},
		"create-pull-request": func(p params) (any, error) {
			dir, err := p.text(0)
			if err != nil {
				return nil, err
			}
			return none(s.runner.CreatePullRequest(dir))
		},
		"describe-draft": func(p params) (any, error) {
			args, err := p.texts(0, 1)
			if err != nil {
				return nil, err
			}
			_, err = store.DescribeDraft(args[0], args[1])
			return none(err)
		},
		"attach-to-draft": func(p params) (any, error) {
			taskDir, err := p.text(0)
			if err != nil {
				return nil, err
			}
			var attachments []store.Attachment
			if err := p.decode(1, &attachments); err != nil {
				return nil, err
			}
			_, err = store.AttachToDraft(taskDir, attachments)
			return none(err)
		},
		"detach-from-draft": func(p params) (any, error) {
			args, err := p.texts(0, 1)
			if err != nil {
				return nil, err
			}
			_, err = store.DetachFromDraft(args[0], args[1])
			return none(err)
		},
		"implement-draft": func(p params) (any, error) {
			args, err := p.texts(0, 1)
			if err != nil {
				return nil, err
			}
			if _, err := store.DescribeDraft(args[0], args[1]); err != nil {
				return nil, err
			}
			if _, err := store.ImplementDraft(args[0]); err != nil {
				return nil, err
			}
			return none(s.start(args[0]))
		},
		"create-project": func(p params) (any, error) {
			sourceDir, err := p.text(0)
			if err != nil {
				return nil, err
			}
			projectDir, err := store.CreateProject(s.projectsDir, sourceDir)
			if err != nil {
				return nil, err
			}
			return projectDir, s.runner.ClarifyProject(projectDir)
		},
		"delete-project": func(p params) (any, error) {
			projectDir, err := p.text(0)
			if err != nil {
				return nil, err
			}
			project, err := store.ReadProject(projectDir)
			if err != nil {
				return nil, fmt.Errorf("Not a project directory: %s", projectDir)
			}
			dirs := []string{projectDir}
			for _, task := range store.ProjectTasks(project) {
				dirs = append(dirs, doc.Str(task, "dir"))
			}
			if err := s.checkNotHeldElsewhere(dirs...); err != nil {
				return nil, err
			}
			return none(s.runner.DeleteProject(projectDir))
		},
		"delete-task": func(p params) (any, error) {
			taskDir, err := p.text(0)
			if err != nil {
				return nil, err
			}
			if err := s.checkNotHeldElsewhere(taskDir); err != nil {
				return nil, err
			}
			return none(s.runner.DeleteTask(taskDir))
		},
		"delete-sub-task": func(p params) (any, error) {
			args, err := p.texts(0, 1)
			if err != nil {
				return nil, err
			}
			return none(s.act(args[0], runner.Request{Action: "delete-sub-task", SubTaskID: args[1]}, func() error {
				return s.runner.DeleteSubTask(args[0], args[1])
			}))
		},
		"attachment-path": func(p params) (any, error) {
			args, err := p.texts(0, 1)
			if err != nil {
				return nil, err
			}
			return store.AttachmentPath(args[0], args[1])
		},
		"unsaved-attachment-path": func(p params) (any, error) {
			var attachment store.Attachment
			if err := p.decode(0, &attachment); err != nil {
				return nil, err
			}
			return store.UnsavedAttachmentPath(attachment)
		},
		"read-spec": func(p params) (any, error) {
			dir, err := p.text(0)
			if err != nil {
				return nil, err
			}
			content, err := store.ReadSpec(dir)
			if err != nil || content == nil {
				return nil, err
			}
			return content, nil
		},
		"read-sub-task-log": func(p params) (any, error) {
			args, err := p.texts(0, 1)
			if err != nil {
				return nil, err
			}
			return agentlog.ReadSubTask(args[0], args[1])
		},
		"read-sub-task-duration": func(p params) (any, error) {
			args, err := p.texts(0, 1)
			if err != nil {
				return nil, err
			}
			return result.ReadSubTaskDuration(args[0], args[1], time.Now())
		},
		"read-task-events": func(p params) (any, error) {
			dir, err := p.text(0)
			if err != nil {
				return nil, err
			}
			return events.ReadTask(dir)
		},
		"read-results": func(p params) (any, error) {
			dir, err := p.text(0)
			if err != nil {
				return nil, err
			}
			entries, err := result.Read(dir)
			if err != nil {
				return nil, err
			}
			cost, err := agentlog.ReadCost(dir)
			if err != nil {
				return nil, err
			}
			spent, err := result.ReadTaskSpentMs(dir)
			if err != nil {
				return nil, err
			}
			return doc.Doc{"entries": entries, "cost": cost, "spentMs": spent}, nil
		},
		"read-trace": func(p params) (any, error) {
			dir, err := p.text(0)
			if err != nil {
				return nil, err
			}
			return trace.Read(dir)
		},
		"read-task-results": func(p params) (any, error) {
			var dirs []string
			if err := p.decode(0, &dirs); err != nil {
				return nil, err
			}
			return result.ReadTasks(dirs), nil
		},
		"describe-sub-task": func(p params) (any, error) {
			args, err := p.texts(0, 1, 2)
			if err != nil {
				return nil, err
			}
			return none(store.DescribeSubTask(args[0], args[1], args[2]))
		},
		"reply": func(p params) (any, error) {
			taskDir, err := p.text(0)
			if err != nil {
				return nil, err
			}
			var reply store.Reply
			if err := p.decode(1, &reply); err != nil {
				return nil, err
			}
			if _, err := store.AddReply(taskDir, reply, store.NowMs()); err != nil {
				return nil, err
			}
			return none(s.start(taskDir))
		},
		"start-all": func(p params) (any, error) {
			taskDir, err := p.text(0)
			if err != nil {
				return nil, err
			}
			if _, err := store.StartAll(taskDir); err != nil {
				return nil, err
			}
			return none(s.start(taskDir))
		},
		"clarify-task": func(p params) (any, error) {
			taskDir, err := p.text(0)
			if err != nil {
				return nil, err
			}
			if _, err := store.RequestClarification(taskDir, store.NowMs()); err != nil {
				return nil, err
			}
			return none(s.start(taskDir))
		},
		"resume": func(p params) (any, error) {
			taskDir, err := p.text(0)
			if err != nil {
				return nil, err
			}
			return none(s.act(taskDir, runner.Request{Action: "resume"}, func() error { return s.runner.Resume(taskDir) }))
		},
		"stop": func(p params) (any, error) {
			dir, err := p.text(0)
			if err != nil {
				return nil, err
			}
			return none(s.act(dir, runner.Request{Action: "stop"}, func() error {
				s.runner.Stop(dir, "user")
				return nil
			}))
		},
		"stop-all": func(p params) (any, error) {
			var dirs []string
			if err := p.decode(0, &dirs); err != nil {
				return nil, err
			}
			for _, dir := range dirs {
				if err := s.act(dir, runner.Request{Action: "stop"}, func() error { return s.runner.StopTask(dir) }); err != nil {
					return nil, err
				}
			}
			return nil, nil
		},
		"stop-sub-task": func(p params) (any, error) {
			args, err := p.texts(0, 1)
			if err != nil {
				return nil, err
			}
			return none(s.act(args[0], runner.Request{Action: "stop-sub-task", SubTaskID: args[1]}, func() error {
				return s.runner.StopSubTask(args[0], args[1])
			}))
		},
		"collapse": func(p params) (any, error) {
			projectDir, err := p.text(0)
			if err != nil {
				return nil, err
			}
			var collapsed any
			if err := p.decode(1, &collapsed); err != nil {
				return nil, err
			}
			_, err = store.SetState(projectDir, doc.Doc{"collapsed": collapsed})
			return none(err)
		},
	}
}
