package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/lock"
	"github.com/elevenetc/clarity/cli/internal/runner"
	"github.com/elevenetc/clarity/cli/internal/store"
)

type fileList []string

func (f *fileList) String() string         { return strings.Join(*f, ",") }
func (f *fileList) Set(value string) error { *f = append(*f, value); return nil }

// textOf joins the arguments, or reads stdin for a single -.
func textOf(e env, args []string) (string, error) {
	if len(args) == 1 && args[0] == "-" {
		data, err := io.ReadAll(e.stdin)
		return string(data), err
	}
	return strings.Join(args, " "), nil
}

func absolute(path string) (string, error) {
	if path == "" {
		return os.Getwd()
	}
	return filepath.Abs(path)
}

func printLine(e env, text string) error {
	_, err := fmt.Fprintln(e.stdout, text)
	return err
}

func subcommand(args []string, kind string, commands map[string]func([]string) error) error {
	if len(args) == 0 {
		return usagef("Expected a %s command", kind)
	}
	command, ok := commands[args[0]]
	if !ok {
		return usagef("Unknown %s command: %s", kind, args[0])
	}
	return command(args[1:])
}

func settingsSet(e env, args []string) error {
	if len(args) == 0 {
		return usagef("Expected <key>=<value>...")
	}
	change := doc.Doc{}
	for _, arg := range args {
		key, text, ok := strings.Cut(arg, "=")
		if !ok || key == "" {
			return usagef("Expected <key>=<value>, got %s", arg)
		}
		var value any
		if json.Unmarshal([]byte(text), &value) != nil {
			value = text
		}
		change[key] = value
	}
	return store.UpdateSettings(e.home, change)
}

// checkNotRunning keeps the CLI away from tasks that an agent is working on. The app does not lock the tasks it runs,
// hence the check of the status too.
func checkNotRunning(taskDir string) error {
	state, err := store.ReadState(taskDir)
	if err != nil {
		return err
	}
	if state["status"] == "running" || lock.Holder(taskDir) != 0 {
		return fmt.Errorf("Task is running, stop it first: %s", taskDir)
	}
	return nil
}

// notifyOwner starts or restarts the agent if a clarity process owns the task, like the app does after a reply.
func notifyOwner(taskDir string) error {
	if err := runner.Send(taskDir, runner.Request{Action: "start"}); err != nil && !errors.Is(err, runner.ErrNoOwner) {
		return err
	}
	return nil
}

func project(e env, args []string) error {
	return subcommand(args, "project", map[string]func([]string) error{
		"clarify": func(args []string) error { return clarifyProject(e, args) },
		"create": func(args []string) error {
			if err := expectArgs(args, "<dir>"); err != nil {
				return err
			}
			source, err := absolute(args[0])
			if err != nil {
				return err
			}
			projectDir, err := store.CreateProject(e.projectsDir(), source)
			if err != nil {
				return err
			}
			return printLine(e, projectDir)
		},
		"delete": func(args []string) error {
			if err := expectArgs(args, "<project>"); err != nil {
				return err
			}
			projectDir, err := store.DeletableProjectDir(e.projectsDir(), args[0])
			if err != nil {
				return err
			}
			value, err := store.ReadProject(projectDir)
			if err != nil {
				return err
			}
			for _, task := range store.ProjectTasks(value) {
				if err := checkNotRunning(doc.Str(task, "dir")); err != nil {
					return err
				}
			}
			return store.RemoveProject(e.projectsDir(), projectDir)
		},
	})
}

func taskCreate(e env, args []string) error {
	defaults, err := store.ReadSettings(e.home)
	if err != nil {
		return err
	}
	flags := flag.NewFlagSet("task create", flag.ContinueOnError)
	source := flags.String("project", "", "")
	draft := flags.Bool("draft", false, "")
	auto := flags.Bool("auto", defaults["auto"] != false, "")
	review := flags.Bool("review", defaults["requireReview"] == true, "")
	featureBranch := flags.Bool("feature-branch", defaults["featureBranch"] == true, "")
	createPR := flags.Bool("create-pr", defaults["createPullRequest"] == true, "")
	var attached fileList
	flags.Var(&attached, "attach", "")
	positional, err := parseInterspersed(flags, args)
	if err != nil {
		return err
	}
	if len(positional) == 0 {
		return usagef("Expected <text>")
	}
	flags.Visit(func(set *flag.Flag) {
		if set.Name == "create-pr" && *createPR && !*featureBranch {
			err = usagef("--create-pr needs --feature-branch")
		}
	})
	if err != nil {
		return err
	}
	description, err := textOf(e, positional)
	if err != nil {
		return err
	}
	sourceDir, err := absolute(*source)
	if err != nil {
		return err
	}
	attachments, err := attachmentsOf(attached)
	if err != nil {
		return err
	}
	taskDir, err := store.CreateTask(e.projectsDir(), store.TaskInput{
		Description:       description,
		SourceDir:         sourceDir,
		Auto:              auto,
		RequireReview:     *review,
		FeatureBranch:     *featureBranch,
		CreatePullRequest: *createPR,
		Draft:             *draft,
		Attachments:       attachments,
	}, time.Now())
	if err != nil {
		return err
	}
	return printLine(e, taskDir)
}

func attachmentsOf(files []string) ([]store.Attachment, error) {
	attachments := []store.Attachment{}
	for _, file := range files {
		path, err := filepath.Abs(file)
		if err != nil {
			return nil, err
		}
		attachments = append(attachments, store.Attachment{Name: filepath.Base(path), Path: path})
	}
	return attachments, nil
}

func taskDelete(e env, args []string) error {
	if err := expectArgs(args, "<task>"); err != nil {
		return err
	}
	taskDir, err := resolveTask(e, args[0])
	if err != nil {
		return err
	}
	if err := checkNotRunning(taskDir); err != nil {
		return err
	}
	return store.RemoveTask(e.projectsDir(), taskDir)
}

// withTask resolves the first argument and passes the others.
func withTask(e env, args []string, minimum int, names string, action func(taskDir string, rest []string) error) error {
	if len(args) < minimum {
		return usagef("Expected %s", names)
	}
	taskDir, err := resolveTask(e, args[0])
	if err != nil {
		return err
	}
	return action(taskDir, args[1:])
}

func draft(e env, args []string) error {
	return subcommand(args, "draft", map[string]func([]string) error{
		"describe": func(args []string) error {
			return withTask(e, args, 2, "<task> <text>", func(taskDir string, rest []string) error {
				text, err := textOf(e, rest)
				if err != nil {
					return err
				}
				_, err = store.DescribeDraft(taskDir, text)
				return err
			})
		},
		"attach": func(args []string) error {
			return withTask(e, args, 2, "<task> <file>...", func(taskDir string, rest []string) error {
				attachments, err := attachmentsOf(rest)
				if err != nil {
					return err
				}
				_, err = store.AttachToDraft(taskDir, attachments)
				return err
			})
		},
		"detach": func(args []string) error {
			if err := expectArgs(args, "<task>", "<name>"); err != nil {
				return err
			}
			return withTask(e, args, 2, "<task> <name>", func(taskDir string, rest []string) error {
				_, err := store.DetachFromDraft(taskDir, rest[0])
				return err
			})
		},
		"implement": func(args []string) error {
			return withTask(e, args, 1, "<task> [<text>]", func(taskDir string, rest []string) error {
				if len(rest) > 0 {
					text, err := textOf(e, rest)
					if err != nil {
						return err
					}
					if _, err := store.DescribeDraft(taskDir, text); err != nil {
						return err
					}
				}
				_, err := store.ImplementDraft(taskDir)
				return err
			})
		},
	})
}

func subTask(e env, args []string) error {
	return subcommand(args, "sub-task", map[string]func([]string) error{
		"describe": func(args []string) error {
			return withTask(e, args, 3, "<task> <id> <text>", func(taskDir string, rest []string) error {
				text, err := textOf(e, rest[1:])
				if err != nil {
					return err
				}
				return store.DescribeSubTask(taskDir, rest[0], text)
			})
		},
		"delete": func(args []string) error {
			if err := expectArgs(args, "<task>", "<id>"); err != nil {
				return err
			}
			return withTask(e, args, 2, "<task> <id>", func(taskDir string, rest []string) error {
				return deleteSubTask(e, taskDir, rest[0])
			})
		},
	})
}

func reply(e env, args []string) error {
	return withTask(e, args, 3, "<task> <sub-task> <kind> [<text>]", func(taskDir string, rest []string) error {
		text, err := textOf(e, rest[2:])
		if err != nil {
			return err
		}
		if _, err := store.AddReply(taskDir, store.Reply{SubTaskID: rest[0], Kind: rest[1], Text: text}, store.NowMs()); err != nil {
			return err
		}
		return notifyOwner(taskDir)
	})
}

func startAll(e env, args []string) error {
	if err := expectArgs(args, "<task>"); err != nil {
		return err
	}
	return withTask(e, args, 1, "<task>", func(taskDir string, _ []string) error {
		if _, err := store.StartAll(taskDir); err != nil {
			return err
		}
		return notifyOwner(taskDir)
	})
}

func clarify(e env, args []string) error {
	if err := expectArgs(args, "<task>"); err != nil {
		return err
	}
	return withTask(e, args, 1, "<task>", func(taskDir string, _ []string) error {
		if _, err := store.RequestClarification(taskDir, store.NowMs()); err != nil {
			return err
		}
		return notifyOwner(taskDir)
	})
}
