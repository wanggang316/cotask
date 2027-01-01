//go:build unix

package daemon

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/gump/cotask/server/internal/models"
)

func TestClonePath(t *testing.T) {
	for url, want := range map[string]string{
		"https://github.com/owner/name":       "/w/.repos/github.com/owner/name",
		"https://github.com/owner/name.git":   "/w/.repos/github.com/owner/name",
		"git@github.com:owner/name.git":       "/w/.repos/github.com/owner/name",
		"ssh://git@host.example:22/g/../repo": "/w/.repos/host.example/22/g/repo",
	} {
		if got := clonePath("/w", url); got != want {
			t.Errorf("clonePath(%q) = %q; want %q", url, got, want)
		}
	}
}

// A project with a repository URL and no path on the machine: the daemon
// clones the repository once and makes the worktree of each task from the
// clone, on the default branch of the remote.
func TestWorkspaceFromARepositoryURL(t *testing.T) {
	tmp := t.TempDir()
	base := filepath.Join(tmp, "ws")
	t.Setenv("COTASK_WORKSPACES", base)
	origin := filepath.Join(tmp, "origin.git")
	run(t, tmp, "git", "init", "-q", "--bare", "-b", "trunk", origin)
	seed := filepath.Join(tmp, "seed")
	run(t, tmp, "git", "clone", "-q", origin, seed)
	run(t, seed, "git", "commit", "-q", "--allow-empty", "-m", "first")
	run(t, seed, "git", "push", "-q", "origin", "HEAD:trunk")
	head := run(t, seed, "git", "rev-parse", "HEAD")

	op := &models.WorkspaceOp{Op: "provision", Name: "ENG-1", TaskID: "t-eng-1", StorageKey: "t-eng-1-a1", URL: origin, Branch: "cotask/eng-1"}
	ws, err := provisionWorkspace(context.Background(), op)
	if err != nil {
		t.Fatal(err)
	}
	if !ws.Git || ws.Base != "trunk" || run(t, ws.Path, "git", "rev-parse", "HEAD") != head {
		t.Fatalf("workspace: %+v", ws)
	}
	clone := clonePath(base, origin)
	if _, err := os.Stat(filepath.Join(clone, ".git")); err != nil {
		t.Fatalf("no clone at %s: %v", clone, err)
	}

	// A second task uses the same clone and sees what was pushed since.
	run(t, seed, "git", "commit", "-q", "--allow-empty", "-m", "second")
	run(t, seed, "git", "push", "-q", "origin", "HEAD:trunk")
	head2 := run(t, seed, "git", "rev-parse", "HEAD")
	ws2, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{Op: "provision", Name: "ENG-2", TaskID: "t-eng-2", StorageKey: "t-eng-2-a1", URL: origin, Branch: "cotask/eng-2"})
	if err != nil {
		t.Fatal(err)
	}
	if got := run(t, ws2.Path, "git", "rev-parse", "HEAD"); got != head2 {
		t.Fatalf("the second task must start from the new head %s, got %s", head2, got)
	}

	if err := cleanupWorkspace(context.Background(), &models.WorkspaceOp{Op: "cleanup", TaskID: "t-eng-1", StorageKey: ws.StorageKey, URL: origin, Path: ws.Path}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ws.Path); !os.IsNotExist(err) {
		t.Fatalf("the worktree is still there: %v", err)
	}
}

// A clone that fails leaves no directory behind, and tells why.
func TestCloneFailureLeavesNothing(t *testing.T) {
	tmp := t.TempDir()
	base := filepath.Join(tmp, "ws")
	_, err := ensureClone(context.Background(), base, filepath.Join(tmp, "missing.git"))
	if err == nil {
		t.Fatal("the clone of a missing repository must fail")
	}
	entries, _ := os.ReadDir(filepath.Dir(clonePath(base, filepath.Join(tmp, "missing.git"))))
	if len(entries) != 0 {
		t.Fatalf("left behind: %v", entries)
	}
}
