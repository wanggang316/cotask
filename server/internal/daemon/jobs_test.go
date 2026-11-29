//go:build unix

package daemon

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gump/cotask/server/internal/models"
)

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// A new task branch starts from the remote's base branch, also when the
// local base branch is behind it.
func TestWorkspaceStartsFromTheRemoteBaseAndIsReused(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("COTASK_WORKSPACES", filepath.Join(tmp, "ws"))
	origin := filepath.Join(tmp, "origin.git")
	run(t, tmp, "git", "init", "-q", "--bare", "-b", "main", origin)
	root := filepath.Join(tmp, "repo")
	run(t, tmp, "git", "clone", "-q", origin, root)
	run(t, root, "git", "commit", "-q", "--allow-empty", "-m", "first")
	run(t, root, "git", "push", "-q", "origin", "HEAD:main")

	// Someone else merges into the remote; the local main does not move.
	other := filepath.Join(tmp, "other")
	run(t, tmp, "git", "clone", "-q", origin, other)
	run(t, other, "git", "commit", "-q", "--allow-empty", "-m", "merged elsewhere")
	run(t, other, "git", "push", "-q", "origin", "HEAD:main")
	remoteHead := run(t, other, "git", "rev-parse", "HEAD")
	if run(t, root, "git", "rev-parse", "main") == remoteHead {
		t.Fatal("setup: the local main must be behind")
	}

	op := &models.WorkspaceOp{Op: "provision", Name: "ENG-1", Root: root, Base: "main", Branch: "cotask/eng-1"}
	ws, err := provisionWorkspace(context.Background(), op)
	if err != nil {
		t.Fatal(err)
	}
	if !ws.Git || ws.Branch != "cotask/eng-1" || ws.Base != "main" {
		t.Fatalf("workspace: %+v", ws)
	}
	if got := run(t, ws.Path, "git", "rev-parse", "HEAD"); got != remoteHead {
		t.Fatalf("the branch must start from origin/main %s, got %s", remoteHead, got)
	}
	// The directory of the repository is writable for a sandboxed agent.
	if dirs := gitCommonDirs(context.Background(), ws.Path); len(dirs) != 1 || !strings.HasSuffix(dirs[0], "repo/.git") {
		t.Fatalf("common dirs: %v", dirs)
	}

	// A second provision keeps the work that is there.
	run(t, ws.Path, "git", "commit", "-q", "--allow-empty", "-m", "work")
	work := run(t, ws.Path, "git", "rev-parse", "HEAD")
	again, err := provisionWorkspace(context.Background(), op)
	if err != nil || again.Path != ws.Path || run(t, again.Path, "git", "rev-parse", "HEAD") != work {
		t.Fatalf("reuse: %+v %v", again, err)
	}

	// Cleanup removes the worktree and keeps the branch.
	if err := cleanupWorkspace(context.Background(), &models.WorkspaceOp{Op: "cleanup", Root: root, Path: ws.Path}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ws.Path); !os.IsNotExist(err) {
		t.Fatal("the worktree must be gone")
	}
	if run(t, root, "git", "rev-parse", "cotask/eng-1") != work {
		t.Fatal("the branch must stay")
	}
	// After a cleanup the same task gets its branch back.
	back, err := provisionWorkspace(context.Background(), op)
	if err != nil || run(t, back.Path, "git", "rev-parse", "HEAD") != work {
		t.Fatalf("after cleanup: %+v %v", back, err)
	}
	// A path outside the workspaces is refused.
	if err := cleanupWorkspace(context.Background(), &models.WorkspaceOp{Op: "cleanup", Path: root}); err == nil {
		t.Fatal("cleanup must refuse a directory that is not a workspace")
	}
}

func TestWorkspaceWithoutARepositoryIsAnEmptyDirectory(t *testing.T) {
	t.Setenv("COTASK_WORKSPACES", t.TempDir())
	ws, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{Op: "provision", Name: "TASK-1"})
	if err != nil || ws.Git || !strings.HasSuffix(ws.Path, "scratch/TASK-1") {
		t.Fatalf("workspace: %+v %v", ws, err)
	}
}

func TestExpandHome(t *testing.T) {
	t.Setenv("HOME", "/home/dev")
	for in, want := range map[string]string{
		"~/src/app": "/home/dev/src/app",
		"~":         "/home/dev",
		"/src/app":  "/src/app",
		"~other/x":  "~other/x",
		"":          "",
	} {
		if got := expandHome(in); got != want {
			t.Errorf("expandHome(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDetectVersionReportsACLIThatDoesNotRun(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "codex")
	script := "#!/bin/sh\necho 'Error: Missing optional dependency' >&2\necho 'Node.js v22' >&2\nexit 1\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := detectVersion(bin); err == nil || !strings.Contains(err.Error(), "Missing optional dependency") {
		t.Fatalf("detectVersion: %v", err)
	}
}

// A job acts in the team of its task: the team of the daemon's own
// environment does not reach a job, and the team of the job does.
func TestJobEnvHasOnlyTheTeamOfTheJob(t *testing.T) {
	t.Setenv("COTASK_TEAM", "daemon-team")
	d := &daemonRun{apiURL: "http://api"}
	teams := func(env []string) []string {
		var out []string
		for _, kv := range env {
			if strings.HasPrefix(kv, "COTASK_TEAM=") {
				out = append(out, kv)
			}
		}
		return out
	}
	if got := teams(d.jobEnv(map[string]string{"COTASK_TEAM": "acme"})); len(got) != 1 || got[0] != "COTASK_TEAM=acme" {
		t.Fatalf("a job of a task: %v", got)
	}
	if got := teams(d.jobEnv(nil)); len(got) != 0 {
		t.Fatalf("a job without a task: %v", got)
	}
}
