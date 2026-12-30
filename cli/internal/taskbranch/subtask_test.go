package taskbranch_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/elevenetc/clarity/cli/internal/fixture"
	"github.com/elevenetc/clarity/cli/internal/store"
	"github.com/elevenetc/clarity/cli/internal/taskbranch"
)

func (s *setup) prepareSubTask(id string) string {
	branch, worktree, err := taskbranch.PrepareSubTask(s.dir, id)
	fixture.Must(s.t, err)
	if branch != "clarity/"+s.task()["id"].(string)+"/"+id || worktree != store.WorktreeOf(s.dir, id) {
		s.t.Fatalf("got %s in %s", branch, worktree)
	}
	return worktree
}

func TestPrepareSubTaskBranchesFromTheTaskBranchAndReusesTheWorktree(t *testing.T) {
	s := newSetup(t)
	s.startTask(store.TaskInput{Description: "Echo service"})
	tip := s.commit(s.tree, "base", "task")

	worktree := s.prepareSubTask("api")

	if head := s.git(worktree, "rev-parse", "HEAD"); head != tip {
		t.Fatalf("worktree at %s, want %s", head, tip)
	}
	s.commit(worktree, "api", "work")
	if again := s.prepareSubTask("api"); again != worktree {
		t.Fatal("worktree not reused")
	}
	s.git(s.tree, "worktree", "remove", "--force", worktree)
	s.prepareSubTask("api")
	if text := s.git(worktree, "show", "HEAD:api"); text != "work" {
		t.Fatalf("branch not reused: %q", text)
	}
}

func TestMergeSubTaskBringsItsCommitsToTheTaskBranchAndRemovesItsBranch(t *testing.T) {
	s := newSetup(t)
	s.startTask(store.TaskInput{Description: "Echo service"})
	worktree := s.prepareSubTask("api")
	first := s.commit(worktree, "api", "one")
	second := s.commit(worktree, "api", "two")
	s.commit(s.tree, "other", "merged meanwhile")

	commits, err := taskbranch.MergeSubTask(s.dir, "api", nil, ignore)

	fixture.Must(t, err)
	equalStrings(t, commits, []string{first, second})
	if text := s.git(s.tree, "show", "HEAD:api"); text != "two" {
		t.Fatalf("task branch has %q", text)
	}
	if subject := s.git(s.tree, "log", "-1", "--format=%s"); subject != "Merge sub-task api" {
		t.Fatalf("merge commit %q", subject)
	}
	if parents := s.git(s.tree, "log", "-1", "--format=%p"); len(parents) < 2*7+1 {
		t.Fatalf("not a merge: %q", parents)
	}
	if exists(worktree) {
		t.Fatal("worktree kept")
	}
	if branches := s.git(s.tree, "branch", "--list", "clarity/*"); branches != "" {
		t.Fatalf("branch kept: %s", branches)
	}
}

func TestMergeSubTaskReportsAConflictAndLeavesTheWorktreeClean(t *testing.T) {
	s := newSetup(t)
	s.startTask(store.TaskInput{Description: "Echo service"})
	worktree := s.prepareSubTask("api")
	s.commit(worktree, "shared", "api")
	s.commit(s.tree, "shared", "other")

	_, err := taskbranch.MergeSubTask(s.dir, "api", nil, ignore)

	if !errors.Is(err, taskbranch.ErrConflict) {
		t.Fatalf("got %v", err)
	}
	if status := s.git(worktree, "status", "--porcelain"); status != "" {
		t.Fatalf("worktree left dirty: %s", status)
	}
}

func TestMergeSubTaskWithUncommittedWorkIsAConflictForItsWorker(t *testing.T) {
	s := newSetup(t)
	s.startTask(store.TaskInput{Description: "Echo service"})
	worktree := s.prepareSubTask("api")
	fixture.WriteFile(t, filepath.Join(worktree, "api"), "unsaved")

	_, err := taskbranch.MergeSubTask(s.dir, "api", nil, ignore)

	if !errors.Is(err, taskbranch.ErrConflict) {
		t.Fatalf("got %v", err)
	}
}

func TestMergeSubTaskRefusesADirtyTaskWorktree(t *testing.T) {
	s := newSetup(t)
	s.startTask(store.TaskInput{Description: "Echo service"})
	worktree := s.prepareSubTask("api")
	s.commit(worktree, "api", "one")
	fixture.WriteFile(t, filepath.Join(s.tree, "scratch"), "user")

	_, err := taskbranch.MergeSubTask(s.dir, "api", nil, ignore)

	if err == nil || errors.Is(err, taskbranch.ErrConflict) {
		t.Fatalf("got %v", err)
	}
}

func TestDropSubTaskRemovesItsWorktreeAndBranch(t *testing.T) {
	s := newSetup(t)
	s.startTask(store.TaskInput{Description: "Echo service"})
	worktree := s.prepareSubTask("api")

	fixture.Must(t, taskbranch.DropSubTask(s.dir, "api"))

	if exists(worktree) || s.git(s.tree, "branch", "--list", "clarity/*") != "" {
		t.Fatal("not removed")
	}
}

func TestPrepareSubTaskNeedsTheTaskWorktree(t *testing.T) {
	s := newSetup(t)
	s.startTask(store.TaskInput{Description: "Echo service"})
	s.git(s.source, "worktree", "remove", "--force", s.tree)

	if _, _, err := taskbranch.PrepareSubTask(s.dir, "api"); err == nil {
		t.Fatal("no error")
	}
}

func equalStrings(t *testing.T, actual, expected []string) {
	t.Helper()
	if len(actual) != len(expected) {
		t.Fatalf("got %v, want %v", actual, expected)
	}
	for i := range actual {
		if actual[i] != expected[i] {
			t.Fatalf("got %v, want %v", actual, expected)
		}
	}
}

func ignore([]string) error { return nil }

func TestMergeSubTaskSavesItsCommitsFirstAndFinishesAnInterruptedMerge(t *testing.T) {
	for _, branchRemoved := range []bool{false, true} {
		s := newSetup(t)
		s.startTask(store.TaskInput{Description: "Echo service"})
		worktree := s.prepareSubTask("api")
		commit := s.commit(worktree, "api", "one")
		s.commit(s.tree, "other", "meanwhile")
		var saved []string
		_, err := taskbranch.MergeSubTask(s.dir, "api", nil, func(commits []string) error {
			saved = commits
			return errors.New("interrupted")
		})
		if err == nil || len(saved) != 1 || saved[0] != commit {
			t.Fatalf("got %v, saved %v", err, saved)
		}
		s.git(s.tree, "merge", "--no-edit", "-m", "Merge sub-task api", "clarity/"+s.task()["id"].(string)+"/api")
		if branchRemoved {
			s.git(s.tree, "worktree", "remove", "--force", worktree)
		}
		tip := s.git(s.tree, "rev-parse", "HEAD")

		commits, err := taskbranch.MergeSubTask(s.dir, "api", saved, func([]string) error {
			t.Fatal("merged again")
			return nil
		})

		fixture.Must(t, err)
		equalStrings(t, commits, []string{commit})
		if s.git(s.tree, "rev-parse", "HEAD") != tip || exists(worktree) || s.git(s.tree, "branch", "--list", "clarity/*") != "" {
			t.Fatal("not finished cleanly")
		}
	}
}
