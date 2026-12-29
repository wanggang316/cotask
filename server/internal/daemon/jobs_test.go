//go:build unix

package daemon

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// A CLI that starts slowly, for example a Node.js CLI on a cold machine or a
// new binary that macOS scans on its first run, is not broken. The daemon
// waits for it longer than the 5 seconds that skipped Codex before (COT-30).
func TestDetectVersionWaitsForASlowCLI(t *testing.T) {
	if versionTimeout < 30*time.Second {
		t.Fatalf("versionTimeout = %s, want at least 30s", versionTimeout)
	}
	bin := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n/bin/sleep 1\necho 'codex-cli 0.172.0'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if v, err := detectVersion(bin); err != nil || v != "0.172.0" {
		t.Fatalf("detectVersion = %q, %v", v, err)
	}
}

// A CLI that does not answer in time is reported as such, not as "signal:
// killed". A child process that keeps the output open does not block the
// daemon.
func TestDetectVersionReportsATimeout(t *testing.T) {
	old := versionTimeout
	versionTimeout = 200 * time.Millisecond
	t.Cleanup(func() { versionTimeout = old })
	bin := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n/bin/sleep 10\necho 'codex-cli 0.172.0'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err := detectVersion(bin)
	if err == nil || !strings.Contains(err.Error(), "did not answer in 200ms") {
		t.Fatalf("detectVersion: %v", err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("detectVersion took %s", took)
	}
}

// The daemon probes the CLIs at the same time, so the longer wait for one
// slow CLI does not add up over all of them.
func TestDiscoverAgentsProbesTheCLIsInParallel(t *testing.T) {
	dir := t.TempDir()
	for _, bin := range []string{"claude", "codex", "cursor-agent", "opencode"} {
		script := "#!/bin/sh\n/bin/sleep 1\necho '" + bin + " 1.2.3'\n"
		if err := os.WriteFile(filepath.Join(dir, bin), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	start := time.Now()
	found, broken := discoverAgents(nil)
	took := time.Since(start)
	if len(found) != 4 || len(broken) != 0 {
		t.Fatalf("found %v, broken %v", found, broken)
	}
	for i, a := range agentBinaries {
		if found[i].Provider != a.provider || found[i].Version != "1.2.3" {
			t.Fatalf("found[%d] = %+v", i, found[i])
		}
	}
	if took > 3*time.Second {
		t.Fatalf("discoverAgents took %s; the probes ran one after the other", took)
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

func TestTurnWarningReachesAgentAndTurnCompletes(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "opencode")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nprintf '%s' \"$2\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	outputs := make(chan string, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/complete") {
			var req models.CompleteRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			outputs <- req.Output
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	d := daemonRun{client: newAPIClient(srv.URL, ""), logger: log.Default()}
	d.register.CLIVersion = "1.2.3"
	calls := 0
	d.turnWarning = func(_ context.Context, path, version string) string {
		calls++
		if path != dir || version != "1.2.3" {
			t.Fatalf("probe got %q, %q", path, version)
		}
		if calls == 1 {
			return "Warning: stale CLI"
		}
		return ""
	}
	rt := managedRuntime{provider: "opencode", execPath: bin}
	task := &models.ClaimedTask{ID: "t1", WorkDir: dir, Prompt: "Do the work", Env: map[string]string{"PATH": dir}}
	for _, want := range []string{"Warning: stale CLI\n\nDo the work", "Do the work"} {
		d.runTask(t.Context(), rt, task)
		select {
		case got := <-outputs:
			if got != want {
				t.Fatalf("agent received %q, want %q", got, want)
			}
		default:
			t.Fatal("turn did not complete")
		}
	}
	if calls != 2 {
		t.Fatalf("got %d checks for two turns", calls)
	}
}

func TestPrepareReadOnlyScanDirIsolatesAndProtectsRepo(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("COTASK_WORKSPACES", filepath.Join(tmp, "ws"))
	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "git", "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "git", "add", "README.md")
	run(t, repo, "git", "commit", "-q", "-m", "init")

	scanDir, cleanup, err := prepareReadOnlyScanDir(context.Background(), "scan-test-1", repo)
	if err != nil {
		t.Fatalf("prepareReadOnlyScanDir: %v", err)
	}
	if scanDir == repo {
		t.Fatal("scan dir must not be the live repository checkout")
	}
	data, err := os.ReadFile(filepath.Join(scanDir, "README.md"))
	if err != nil || string(data) != "hello\n" {
		t.Fatalf("read scan file: %q %v", data, err)
	}
	// Attempting to mutate the read-only scan directory must fail when non-root.
	if os.Geteuid() != 0 {
		if err := os.WriteFile(filepath.Join(scanDir, "README.md"), []byte("mutated"), 0o644); err == nil {
			t.Fatal("expected write to read-only scan file to fail")
		}
		if err := os.WriteFile(filepath.Join(scanDir, "new.txt"), []byte("x"), 0o644); err == nil {
			t.Fatal("expected creating file in read-only scan dir to fail")
		}
	}
	cleanup()
	if _, err := os.Stat(scanDir); !os.IsNotExist(err) {
		t.Fatalf("expected scan dir to be removed on cleanup, stat err=%v", err)
	}
	orig, err := os.ReadFile(filepath.Join(repo, "README.md"))
	if err != nil || string(orig) != "hello\n" {
		t.Fatalf("original repo must remain untouched: %q %v", orig, err)
	}
}

func TestRunExecEnforcesTimeoutAndScratchIsolation(t *testing.T) {
	completed := make(chan models.CompleteRequest, 2)
	failed := make(chan models.FailRequest, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/complete"):
			var req models.CompleteRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			completed <- req
		case strings.HasSuffix(r.URL.Path, "/fail"):
			var req models.FailRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			failed <- req
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	d := daemonRun{client: newAPIClient(srv.URL, ""), logger: log.Default()}

	// 1) Scratch mode runs inside an isolated temp directory, not a repo checkout.
	d.runExec(t.Context(), &models.ClaimedTask{
		ID:         "exec-scratch",
		Kind:       "exec",
		Scratch:    true,
		TimeoutSec: 5,
		Script:     `printf '{"pwd":"%s"}' "$(pwd)" > "$STEP_OUT"`,
	})
	select {
	case res1 := <-completed:
		if !strings.Contains(res1.WorkDir, "cotask-exec-") || !strings.Contains(res1.Output, "cotask-exec-") {
			t.Fatalf("expected scratch temp dir, got workDir=%q output=%q", res1.WorkDir, res1.Output)
		}
	case f1 := <-failed:
		t.Fatalf("scratch exec failed unexpectedly: %+v", f1)
	}

	// 2) TimeoutSec cancels long-running commands promptly.
	start := time.Now()
	d.runExec(t.Context(), &models.ClaimedTask{
		ID:         "exec-timeout",
		Kind:       "exec",
		Scratch:    true,
		TimeoutSec: 1,
		Script:     "sleep 10",
	})
	select {
	case res2 := <-failed:
		if !strings.Contains(res2.Error, "timed out") {
			t.Fatalf("expected timeout error, got %+v", res2)
		}
	case c2 := <-completed:
		t.Fatalf("timed-out exec completed unexpectedly: %+v", c2)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("exec timeout took too long: %s", took)
	}
}
