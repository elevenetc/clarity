package taskbranch_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/elevenetc/clarity/cli/internal/fixture"
	"github.com/elevenetc/clarity/cli/internal/taskbranch"
)

func TestReadsTheDirtyPathsOfAStatus(t *testing.T) {
	status := " M src/main.go\x00R  new name.go\x00old name.go\x00?? build/\x00 D gone.txt\x00"
	expected := []string{"src/main.go", "new name.go", "build/", "gone.txt"}
	if paths := taskbranch.DirtyPaths(status); !reflect.DeepEqual(paths, expected) {
		t.Fatalf("paths %q", paths)
	}
	if paths := taskbranch.DirtyPaths(""); paths != nil {
		t.Fatalf("paths %q", paths)
	}
}

func TestTellsTrackedChangesFromUntrackedFiles(t *testing.T) {
	equal(t, taskbranch.HasTrackedChanges("?? notes.pdf\x00?? build/\x00"), false)
	equal(t, taskbranch.HasTrackedChanges("?? notes.pdf\x00 M src/main.go\x00"), true)
	equal(t, taskbranch.HasTrackedChanges("A  new.go\x00"), true)
	equal(t, taskbranch.HasTrackedChanges(""), false)
}

func (s *setup) blockers() taskbranch.Blockers {
	return must(taskbranch.MergeBlockers(s.dir))
}

func TestUntrackedFilesOutsideTheMergeDoNotBlockIt(t *testing.T) {
	s := newSetup(t)
	s.implement("two")
	fixture.WriteFile(t, filepath.Join(s.source, "notes.pdf"), "instructions")
	fixture.WriteFile(t, filepath.Join(s.source, "build", "out.txt"), "output")
	s.finish()
	equal(t, s.task()["branchFinalized"], true)
	equal(t, s.git(s.source, "show", "HEAD:two"), "updated")
	equal(t, string(must(os.ReadFile(filepath.Join(s.source, "notes.pdf")))), "instructions")
}

func TestUntrackedFilesInTheWayQueueTheMergeAndAreListed(t *testing.T) {
	s := newSetup(t)
	s.commit(s.tree, filepath.Join("src", "main.go"), "package main")
	s.implement("two")
	fixture.WriteFile(t, filepath.Join(s.source, "two"), "local")
	fixture.WriteFile(t, filepath.Join(s.source, "src"), "a file where the merge needs a directory")
	fixture.WriteFile(t, filepath.Join(s.source, "notes.pdf"), "instructions")
	s.finish()
	equal(t, s.task()["waitingForTarget"], true)
	equal(t, reflect.DeepEqual(s.blockers().Paths, []string{"src/main.go", "two"}), true)

	fixture.Must(t, os.Remove(filepath.Join(s.source, "src")))
	equal(t, reflect.DeepEqual(s.blockers().Paths, []string{"two"}), true)
	fixture.Must(t, os.Remove(filepath.Join(s.source, "two")))
	equal(t, len(s.blockers().Paths), 0)
	merged, err := taskbranch.Trigger(s.dir)
	fixture.Must(t, err)
	equal(t, merged, true)
}

func TestIgnoredFilesInTheWayBlockTheMerge(t *testing.T) {
	s := newSetup(t)
	s.commit(s.source, ".gitignore", "*.log\n")
	s.implement("debug.log")
	fixture.WriteFile(t, filepath.Join(s.source, "debug.log"), "local")
	fixture.WriteFile(t, filepath.Join(s.source, "other.log"), "local")
	s.finish()
	equal(t, s.task()["waitingForTarget"], true)
	equal(t, reflect.DeepEqual(s.blockers().Paths, []string{"debug.log"}), true)
}

func TestBlockersNameTrackedChangesAndAnotherCheckedOutBranch(t *testing.T) {
	s := newSetup(t)
	s.implement("two")
	s.stage("other", "local")
	fixture.WriteFile(t, filepath.Join(s.source, "one"), "edited")
	s.finish()
	equal(t, reflect.DeepEqual(s.blockers().Paths, []string{"one", "other"}), true)
	s.git(s.source, "stash", "-q", "--include-untracked")
	s.git(s.source, "switch", "-qc", "unrelated")
	blockers := s.blockers()
	equal(t, blockers.Branch, "unrelated")
	equal(t, len(blockers.Paths), 0)
}

func TestBlockersOfATaskThatDoesNotWaitAreEmpty(t *testing.T) {
	s := newSetup(t)
	s.implement("two")
	equal(t, reflect.DeepEqual(s.blockers(), taskbranch.Blockers{}), true)
}
