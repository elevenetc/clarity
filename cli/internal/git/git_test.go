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

func TestTheDefaultBranchIsTheHeadOfTheRemote(t *testing.T) {
	remote := initRepository(t, "trunk")
	commit(t, remote)
	clone := t.TempDir()
	fixture.Git(t, clone, "clone", "--quiet", remote, ".")
	fixture.Git(t, clone, "checkout", "--quiet", "-b", "feature/PROJ-123")
	if branch := DefaultBranch(clone); branch != "trunk" {
		t.Fatalf("branch %q", branch)
	}
}

func TestOriginNamesTheDefaultBranchBeforeOtherRemotes(t *testing.T) {
	directory := initRepository(t, "trunk")
	commit(t, directory)
	fixture.Git(t, directory, "branch", "develop")
	fixture.Git(t, directory, "update-ref", "refs/remotes/fork/develop", "HEAD")
	fixture.Git(t, directory, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	fixture.Git(t, directory, "remote", "add", "fork", directory)
	fixture.Git(t, directory, "remote", "add", "origin", directory)
	fixture.Git(t, directory, "symbolic-ref", "refs/remotes/fork/HEAD", "refs/remotes/fork/develop")
	fixture.Git(t, directory, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
	if branch := DefaultBranch(directory); branch != "trunk" {
		t.Fatalf("branch %q", branch)
	}
}

func TestWithoutARemoteTheDefaultBranchIsTheConfiguredOneIfItExists(t *testing.T) {
	directory := initRepository(t, "trunk")
	commit(t, directory)
	fixture.Git(t, directory, "config", "init.defaultBranch", "trunk")
	if branch := DefaultBranch(directory); branch != "trunk" {
		t.Fatalf("branch %q", branch)
	}
	fixture.Git(t, directory, "config", "init.defaultBranch", "develop")
	if branch := DefaultBranch(directory); branch != "" {
		t.Fatalf("missing branch %q", branch)
	}
}

func TestOnlyADirectoryInsideARepositoryIsARepository(t *testing.T) {
	directory := initRepository(t, "trunk")
	if !IsRepository(directory) || !IsRepository(filepath.Join(directory, ".git")) {
		t.Fatal("repository not recognized")
	}
	for _, directory := range []string{t.TempDir(), filepath.Join(t.TempDir(), "missing"), ""} {
		if IsRepository(directory) {
			t.Fatalf("%q is a repository", directory)
		}
	}
}

func TestAMissingDirectoryOrNoPathHasNoDefaultBranch(t *testing.T) {
	for _, directory := range []string{filepath.Join(t.TempDir(), "missing"), t.TempDir(), ""} {
		if branch := DefaultBranch(directory); branch != "" {
			t.Fatalf("%q: branch %q", directory, branch)
		}
	}
}

func TestAMissingDirectoryOrNoPathHasNoCurrentBranch(t *testing.T) {
	for _, directory := range []string{filepath.Join(t.TempDir(), "missing"), ""} {
		if branch := CurrentBranch(directory); branch != "" {
			t.Fatalf("%q: branch %q", directory, branch)
		}
	}
}
