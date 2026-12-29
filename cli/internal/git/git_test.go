package git

import (
	"path/filepath"
	"testing"

	"github.com/elevenetc/clarity/cli/internal/fixture"
)

func initRepository(t *testing.T, branch string) string {
	directory := t.TempDir()
	fixture.Git(t, directory, "init", "--quiet")
	fixture.Git(t, directory, "symbolic-ref", "HEAD", "refs/heads/"+branch)
	return directory
}

func commit(t *testing.T, directory string) {
	fixture.Git(t, directory, "-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgSign=false",
		"commit", "--quiet", "--allow-empty", "-m", "Add echo")
}

func TestTheCurrentBranchIsTheCheckedOutOne(t *testing.T) {
	directory := initRepository(t, "trunk")
	commit(t, directory)
	fixture.Git(t, directory, "checkout", "--quiet", "-b", "feature/PROJ-123")
	if branch := CurrentBranch(directory); branch != "feature/PROJ-123" {
		t.Fatalf("branch %q", branch)
	}
}

func TestARepositoryWithoutCommitsHasACurrentBranch(t *testing.T) {
	if branch := CurrentBranch(initRepository(t, "trunk")); branch != "trunk" {
		t.Fatalf("branch %q", branch)
	}
}

func TestADetachedHeadHasNoCurrentBranch(t *testing.T) {
	directory := initRepository(t, "trunk")
	commit(t, directory)
	fixture.Git(t, directory, "checkout", "--quiet", "--detach")
	if branch := CurrentBranch(directory); branch != "" {
		t.Fatalf("branch %q", branch)
	}
}

func TestADirectoryWithoutARepositoryHasNoCurrentBranch(t *testing.T) {
	if branch := CurrentBranch(t.TempDir()); branch != "" {
		t.Fatalf("branch %q", branch)
	}
}

func TestAMissingDirectoryOrNoPathHasNoCurrentBranch(t *testing.T) {
	for _, directory := range []string{filepath.Join(t.TempDir(), "missing"), ""} {
		if branch := CurrentBranch(directory); branch != "" {
			t.Fatalf("%q: branch %q", directory, branch)
		}
	}
}
