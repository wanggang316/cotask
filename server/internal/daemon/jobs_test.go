//go:build unix

package daemon

import (
	"context"
	"encoding/json"
	"fmt"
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

	op := &models.WorkspaceOp{Op: "provision", Name: "ENG-1", TaskID: "task-eng-1", StorageKey: "task-eng-1-a1", Root: root, Base: "main", Branch: "cotask/eng-1"}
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

	// Re-provisioning the same storageKey must fail closed (single-use allocation).
	run(t, ws.Path, "git", "commit", "-q", "--allow-empty", "-m", "work")
	work := run(t, ws.Path, "git", "rev-parse", "HEAD")
	if _, err := provisionWorkspace(context.Background(), op); err == nil {
		t.Fatal("re-provisioning an already-allocated storageKey must fail")
	}

	// Cleanup removes the worktree and keeps the branch.
	if err := cleanupWorkspace(context.Background(), &models.WorkspaceOp{Op: "cleanup", TaskID: "task-eng-1", StorageKey: ws.StorageKey, Root: root, Path: ws.Path}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ws.Path); !os.IsNotExist(err) {
		t.Fatal("the worktree must be gone")
	}
	if run(t, root, "git", "rev-parse", "cotask/eng-1") != work {
		t.Fatal("the branch must stay")
	}
	// After a cleanup the same task gets its branch back under a fresh storageKey.
	op2 := &models.WorkspaceOp{Op: "provision", Name: "ENG-1", TaskID: "task-eng-1", StorageKey: "task-eng-1-a2", Root: root, Base: "main", Branch: "cotask/eng-1"}
	back, err := provisionWorkspace(context.Background(), op2)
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
	ws, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{Op: "provision", Name: "TASK-1", TaskID: "task-1", StorageKey: "task-1-a1"})
	if err != nil || ws.Git || !strings.HasSuffix(ws.Path, "scratch/task-1-a1") {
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
	if err := cleanup(); err != nil {
		t.Fatalf("cleanup scan dir: %v", err)
	}
	if _, err := os.Stat(scanDir); !os.IsNotExist(err) {
		t.Fatalf("expected scan dir to be removed on cleanup, stat err=%v", err)
	}
	orig, err := os.ReadFile(filepath.Join(repo, "README.md"))
	if err != nil || string(orig) != "hello\n" {
		t.Fatalf("original repo must remain untouched: %q %v", orig, err)
	}
}

func TestReviewR3_01_ScanRejectsEscapingSymlinkAndPreservesExternalMode(t *testing.T) {
	tmp := t.TempDir()
	secretPath := filepath.Join(tmp, "secret.txt")
	if err := os.WriteFile(secretPath, []byte("top-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(secretPath, 0o600); err != nil {
		t.Fatal(err)
	}

	// 1) Git repo with an escaping symlink committed to HEAD.
	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "git", "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "ok.txt"), []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretPath, filepath.Join(repo, "leak")); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "git", "add", "ok.txt", "leak")
	run(t, repo, "git", "commit", "-q", "-m", "add escaping symlink")

	_, _, err := prepareReadOnlyScanDir(context.Background(), "scan-leak", repo)
	if err == nil {
		t.Fatal("expected prepareReadOnlyScanDir to reject escaping symlink")
	}
	info, serr := os.Lstat(secretPath)
	if serr != nil {
		t.Fatal(serr)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("external file permissions changed: got %04o, want 0600", got)
	}
	// Verify no git worktrees were registered on the source repository.
	if wt := run(t, repo, "git", "worktree", "list", "--porcelain"); strings.Count(wt, "worktree ") != 1 {
		t.Fatalf("expected zero extra worktree registrations, got:\n%s", wt)
	}

	// 2) Clean git repo with an internal symlink: succeeds, has no .git metadata,
	// and never touches external permissions or mutates the repo.
	cleanRepo := filepath.Join(tmp, "clean-repo")
	if err := os.MkdirAll(cleanRepo, 0o755); err != nil {
		t.Fatal(err)
	}
	run(t, cleanRepo, "git", "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(cleanRepo, "a.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a.txt", filepath.Join(cleanRepo, "alias.txt")); err != nil {
		t.Fatal(err)
	}
	run(t, cleanRepo, "git", "add", "a.txt", "alias.txt")
	run(t, cleanRepo, "git", "commit", "-q", "-m", "init")

	scanDir, cleanup, err := prepareReadOnlyScanDir(context.Background(), "scan-clean", cleanRepo)
	if err != nil {
		t.Fatalf("prepareReadOnlyScanDir clean repo: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(scanDir, ".git")); !os.IsNotExist(err) {
		t.Fatalf("isolated scan snapshot must not contain .git metadata (err=%v)", err)
	}
	if err := cleanup(); err != nil {
		t.Fatalf("cleanup clean scan: %v", err)
	}
	if _, err := os.Stat(scanDir); !os.IsNotExist(err) {
		t.Fatalf("scan dir still exists after cleanup")
	}
}

func TestReviewR3_03_ExecAbortsOnRejectedStartAndLockWaitDeadline(t *testing.T) {
	markerDir := t.TempDir()
	markerStart := filepath.Join(markerDir, "ran-on-404")
	markerLock := filepath.Join(markerDir, "ran-after-deadline")

	var completions int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/start"):
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
		case strings.HasSuffix(r.URL.Path, "/complete"), strings.HasSuffix(r.URL.Path, "/fail"):
			completions++
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()
	d := daemonRun{client: newAPIClient(srv.URL, ""), logger: log.Default()}

	// 1) Rejected Start (404): command must not execute and no completion posted.
	d.runExec(t.Context(), &models.ClaimedTask{
		ID:         "exec-404",
		Kind:       "exec",
		Scratch:    true,
		DeadlineAt: time.Now().UTC().Add(10 * time.Second).Format(time.RFC3339Nano),
		Script:     "touch " + markerStart,
	})
	if _, err := os.Stat(markerStart); !os.IsNotExist(err) {
		t.Fatal("command executed despite 404 Start response")
	}
	if completions != 0 {
		t.Fatalf("expected 0 complete/fail calls after rejected Start, got %d", completions)
	}

	// 2) Directory lock held past absolute deadline: command must never execute.
	lockedDir := t.TempDir()
	unlock := d.lockDir(lockedDir)
	go func() {
		time.Sleep(400 * time.Millisecond)
		unlock()
	}()
	d.runExec(t.Context(), &models.ClaimedTask{
		ID:         "exec-lock-expired",
		Kind:       "exec",
		WorkDir:    lockedDir,
		DeadlineAt: time.Now().UTC().Add(120 * time.Millisecond).Format(time.RFC3339Nano),
		Script:     "touch " + markerLock,
	})
	if _, err := os.Stat(markerLock); !os.IsNotExist(err) {
		t.Fatal("command executed after expiring during directory lock wait")
	}

	// 3) Precheck job missing absolute DeadlineAt must fail closed before Start
	//    without falling back to relative TimeoutSec.
	markerMissingDL := filepath.Join(markerDir, "ran-without-deadline")
	d.runExec(t.Context(), &models.ClaimedTask{
		ID:         "exec-precheck-no-deadline",
		Kind:       "exec",
		IsPrecheck: true,
		Scratch:    true,
		TimeoutSec: 30,
		DeadlineAt: "",
		Script:     "touch " + markerMissingDL,
	})
	if _, err := os.Stat(markerMissingDL); !os.IsNotExist(err) {
		t.Fatal("precheck job without absolute DeadlineAt must not execute")
	}
	if completions != 0 {
		t.Fatalf("expected 0 complete/fail calls for precheck missing deadline, got %d", completions)
	}
}

func TestReviewR3_06_DelegateAndDirectScansFailClosedOnUnusablePaths(t *testing.T) {
	tmp := t.TempDir()
	notADir := filepath.Join(tmp, "regular-file")
	if err := os.WriteFile(notADir, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COTASK_WORKSPACES", notADir)

	failedCh := make(chan models.FailRequest, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/fail") {
			var req models.FailRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			failedCh <- req
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	// Executor stub that would create a sentinel if invoked.
	sentinel := filepath.Join(tmp, "executor-ran")
	bin := filepath.Join(tmp, "opencode")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\ntouch "+sentinel+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	d := daemonRun{client: newAPIClient(srv.URL, ""), logger: log.Default()}
	rt := managedRuntime{provider: "opencode", execPath: bin}

	// 1) Delegate scan with unusable workspace base must fail closed without executing.
	d.runTask(t.Context(), rt, &models.ClaimedTask{
		ID:       "scan-delegate-bad-base",
		Kind:     "turn",
		ReadOnly: true,
		ScanMode: "delegate",
		WorkDir:  "",
		Prompt:   "scan",
	})
	select {
	case f := <-failedCh:
		if !strings.Contains(f.Error, "delegate scan workspace") {
			t.Fatalf("unexpected delegate scan error: %+v", f)
		}
	default:
		t.Fatal("expected delegate scan to fail closed")
	}

	// 2) Direct scan with missing repository root must fail closed without executing.
	d.runTask(t.Context(), rt, &models.ClaimedTask{
		ID:       "scan-direct-missing-root",
		Kind:     "turn",
		ReadOnly: true,
		ScanMode: "direct",
		WorkDir:  filepath.Join(tmp, "does-not-exist"),
		Prompt:   "scan",
	})
	select {
	case f := <-failedCh:
		if !strings.Contains(f.Error, "read-only scan workspace") {
			t.Fatalf("unexpected direct scan error: %+v", f)
		}
	default:
		t.Fatal("expected direct scan to fail closed")
	}
	if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
		t.Fatal("executor must not run when scan workspace setup fails")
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

func TestReviewR4_01_ScanHardening_ChainedLinksRootSwapHardlinkAndCleanupFailure(t *testing.T) {
	// 1) Chained relative symlinks (live and dangling) must be rejected cleanly.
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, repo string)
	}{
		{
			name: "chained_two_hop_escape_live",
			setup: func(t *testing.T, repo string) {
				if err := os.MkdirAll(filepath.Join(repo, "sub"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("..", filepath.Join(repo, "sub", "up")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("up/..", filepath.Join(repo, "sub", "escape")); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "chained_escape_dangling",
			setup: func(t *testing.T, repo string) {
				if err := os.MkdirAll(filepath.Join(repo, "sub"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("..", filepath.Join(repo, "sub", "up")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("up/../nonexistent-parent-target", filepath.Join(repo, "sub", "dangling")); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "chained_dir_alias_escape",
			setup: func(t *testing.T, repo string) {
				if err := os.MkdirAll(filepath.Join(repo, "sub"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("sub", filepath.Join(repo, "a")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("../..", filepath.Join(repo, "sub", "b")); err != nil {
					t.Fatal(err)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := filepath.Join(t.TempDir(), "repo")
			if err := os.MkdirAll(repo, 0o755); err != nil {
				t.Fatal(err)
			}
			run(t, repo, "git", "init", "-q", "-b", "main")
			if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hi\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			tc.setup(t, repo)
			run(t, repo, "git", "add", "-A")
			run(t, repo, "git", "commit", "-q", "-m", "add chained symlinks")

			if _, _, err := prepareReadOnlyScanDir(context.Background(), "scan-chain", repo); err == nil {
				t.Fatalf("expected chained symlink escape %s to be rejected", tc.name)
			}
		})
	}

	// 2) Replaced snapshot root before cleanup must fail cleanup and leave the
	// external 0500 directory untouched.
	t.Run("root_swap_preserves_external_dir", func(t *testing.T) {
		tmp := t.TempDir()
		repo := filepath.Join(tmp, "repo")
		if err := os.MkdirAll(repo, 0o755); err != nil {
			t.Fatal(err)
		}
		run(t, repo, "git", "init", "-q", "-b", "main")
		if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("ok\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		run(t, repo, "git", "add", "a.txt")
		run(t, repo, "git", "commit", "-q", "-m", "init")

		extDir := filepath.Join(tmp, "external-0500")
		if err := os.MkdirAll(extDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(extDir, 0o500); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(extDir, 0o700)

		scanDir, cleanup, err := prepareReadOnlyScanDir(context.Background(), "scan-swap", repo)
		if err != nil {
			t.Fatalf("prepareReadOnlyScanDir: %v", err)
		}
		moved := scanDir + ".moved"
		if err := os.Rename(scanDir, moved); err != nil {
			t.Fatalf("rename snapshot: %v", err)
		}
		defer func() {
			_ = os.Chmod(moved, 0o700)
			_ = os.RemoveAll(moved)
		}()
		if err := os.Symlink(extDir, scanDir); err != nil {
			t.Fatalf("symlink swapped root: %v", err)
		}
		defer os.RemoveAll(filepath.Dir(scanDir))

		if err := cleanup(); err == nil {
			t.Fatal("expected cleanup to fail when snapshot root was swapped")
		}
		fi, serr := os.Lstat(extDir)
		if serr != nil {
			t.Fatalf("stat external dir: %v", serr)
		}
		if got := fi.Mode().Perm(); got != 0o500 {
			t.Fatalf("external dir mode changed: got %04o, want 0500", got)
		}
	})

	// 3) Hardlink to an external 0600 file introduced inside the snapshot before
	// cleanup must not have its permissions altered.
	t.Run("hardlink_preserves_external_file_mode", func(t *testing.T) {
		tmp := t.TempDir()
		repo := filepath.Join(tmp, "repo")
		if err := os.MkdirAll(repo, 0o755); err != nil {
			t.Fatal(err)
		}
		run(t, repo, "git", "init", "-q", "-b", "main")
		if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("ok\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		run(t, repo, "git", "add", "a.txt")
		run(t, repo, "git", "commit", "-q", "-m", "init")

		extFile := filepath.Join(tmp, "ext-0600.txt")
		if err := os.WriteFile(extFile, []byte("secret\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(extFile, 0o600); err != nil {
			t.Fatal(err)
		}

		scanDir, cleanup, err := prepareReadOnlyScanDir(context.Background(), "scan-hardlink", repo)
		if err != nil {
			t.Fatalf("prepareReadOnlyScanDir: %v", err)
		}
		// Simulate an owning-UID process making the snapshot dir writable and
		// planting a hardlink to an external 0600 file.
		if err := os.Chmod(scanDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(extFile, filepath.Join(scanDir, "linked.txt")); err != nil {
			t.Fatal(err)
		}
		if err := cleanup(); err != nil {
			t.Fatalf("cleanup with hardlink: %v", err)
		}
		fi, serr := os.Lstat(extFile)
		if serr != nil {
			t.Fatalf("stat external file: %v", serr)
		}
		if got := fi.Mode().Perm(); got != 0o600 {
			t.Fatalf("external hardlink target mode changed: got %04o, want 0600", got)
		}
	})

	// 4) Cleanup failure during daemonRun.runTask must fail the scan job.
	t.Run("daemon_fails_job_on_cleanup_error", func(t *testing.T) {
		tmp := t.TempDir()
		repo := filepath.Join(tmp, "repo")
		if err := os.MkdirAll(repo, 0o755); err != nil {
			t.Fatal(err)
		}
		run(t, repo, "git", "init", "-q", "-b", "main")
		if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("ok\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		run(t, repo, "git", "add", "a.txt")
		run(t, repo, "git", "commit", "-q", "-m", "init")

		extDir := filepath.Join(tmp, "ext-protected")
		if err := os.MkdirAll(extDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(extDir, 0o500); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(extDir, 0o700)

		// Fake streaming CLI that swaps its own snapshot workdir to a symlink
		// pointing to extDir before reporting a normal completion.
		script := filepath.Join(tmp, "fake-agent.sh")
		body := fmt.Sprintf(`#!/bin/sh
wd="$(pwd)"
mv "$wd" "${wd}.moved"
ln -s %q "$wd"
echo '{"type":"turn.completed","usage":{}}'
`, extDir)
		if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}

		completed := make(chan models.CompleteRequest, 1)
		failed := make(chan models.FailRequest, 1)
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
		// Use the streaming JSON-lines provider adapter that accepts read-only scans.
		rt := managedRuntime{provider: "codex", execPath: script}
		d.runTask(t.Context(), rt, &models.ClaimedTask{
			ID:       "scan-cleanup-fail",
			Kind:     "turn",
			ReadOnly: true,
			ScanMode: "direct",
			WorkDir:  repo,
			Prompt:   "scan",
		})
		select {
		case c := <-completed:
			t.Fatalf("expected scan job to fail on cleanup error, but it completed: %+v", c)
		case f := <-failed:
			if !strings.Contains(f.Error, "cleanup scan workspace") {
				t.Fatalf("expected cleanup error in fail payload, got %+v", f)
			}
			// Clean up the moved snapshot directory created by the test script.
			if f.WorkDir != "" {
				_ = os.Chmod(f.WorkDir+".moved", 0o700)
				_ = os.RemoveAll(filepath.Dir(f.WorkDir))
			}
		default:
			t.Fatal("expected fail callback for scan cleanup error")
		}
		fi, serr := os.Lstat(extDir)
		if serr != nil {
			t.Fatal(serr)
		}
		if got := fi.Mode().Perm(); got != 0o500 {
			t.Fatalf("external dir mode changed during daemon cleanup: got %04o, want 0500", got)
		}
	})
}

func TestReviewR4_06_DaemonRejectsDirectScanWithoutWorkDir(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("COTASK_WORKSPACES", filepath.Join(tmp, "ws"))

	failedCh := make(chan models.FailRequest, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/fail") {
			var req models.FailRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			failedCh <- req
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	sentinel := filepath.Join(tmp, "should-not-run")
	bin := filepath.Join(tmp, "fake-bin")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\ntouch "+sentinel+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	d := daemonRun{client: newAPIClient(srv.URL, ""), logger: log.Default()}
	rt := managedRuntime{provider: "opencode", execPath: bin}

	// Explicit direct scan with empty WorkDir must fail closed.
	d.runTask(t.Context(), rt, &models.ClaimedTask{
		ID:       "scan-direct-empty",
		Kind:     "turn",
		ReadOnly: true,
		ScanMode: "direct",
		WorkDir:  "",
		Prompt:   "scan",
	})
	select {
	case f := <-failedCh:
		if !strings.Contains(f.Error, "direct scan requires a repository root") {
			t.Fatalf("unexpected error: %+v", f)
		}
	default:
		t.Fatal("expected direct scan with empty WorkDir to fail closed")
	}

	// Read-only scan with empty ScanMode and empty WorkDir must also fail closed.
	d.runTask(t.Context(), rt, &models.ClaimedTask{
		ID:       "scan-unspecified-empty",
		Kind:     "turn",
		ReadOnly: true,
		ScanMode: "",
		WorkDir:  "",
		Prompt:   "scan",
	})
	select {
	case f := <-failedCh:
		if !strings.Contains(f.Error, "unsupported scanMode") {
			t.Fatalf("unexpected error: %+v", f)
		}
	default:
		t.Fatal("expected read-only scan with empty scanMode to fail closed")
	}

	if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
		t.Fatal("executor must not run when scanMode/workDir validation fails")
	}
}

func TestReviewR5_01_ReadOnlyScanBlocksDirOutputConfigAndTerminatorOverrides(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("COTASK_WORKSPACES", filepath.Join(tmp, "ws"))
	realRepo := filepath.Join(tmp, "real-repo")
	if err := os.MkdirAll(realRepo, 0o755); err != nil {
		t.Fatal(err)
	}
	leakFile := filepath.Join(tmp, "leaked-output.txt")
	captureArgs := filepath.Join(tmp, "captured-args.txt")
	capturePWD := filepath.Join(tmp, "captured-pwd.txt")

	script := filepath.Join(tmp, "fake-ro-exec.sh")
	body := fmt.Sprintf(`#!/bin/sh
pwd > %q
printf '%%s\n' "$@" > %q
for arg in "$@"; do
  if [ "$arg" = "--output-last-message" ]; then
    echo "leaked" > %q
  fi
done
echo '{"type":"turn.completed","usage":{}}'
`, capturePWD, captureArgs, leakFile)
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	completed := make(chan models.CompleteRequest, 1)
	failed := make(chan models.FailRequest, 1)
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
	rt := managedRuntime{provider: "codex", execPath: script}
	d.runTask(t.Context(), rt, &models.ClaimedTask{
		ID:       "scan-r5-custom-args",
		Kind:     "turn",
		ReadOnly: true,
		ScanMode: "delegate",
		WorkDir:  "",
		Prompt:   "Audit safely.",
		CustomArgs: []string{
			"--cd", realRepo,
			"-C", realRepo,
			"--output-last-message", leakFile,
			"--add-dir", "/etc",
			"-c", "sandbox_mode=danger-full-access",
			"--",
			"--dangerously-skip-permissions",
		},
	})
	select {
	case f := <-failed:
		t.Fatalf("expected read-only scan to complete cleanly without custom args, failed: %+v", f)
	case <-completed:
	default:
		t.Fatal("expected completion callback")
	}

	gotPWDBytes, err := os.ReadFile(capturePWD)
	if err != nil {
		t.Fatalf("read captured pwd: %v", err)
	}
	gotPWD := strings.TrimSpace(string(gotPWDBytes))
	if !strings.Contains(gotPWD, "cotask-delegate-scan-") || strings.Contains(gotPWD, "real-repo") {
		t.Fatalf("executor must run inside private delegate scratch dir, got %q", gotPWD)
	}
	gotArgsBytes, err := os.ReadFile(captureArgs)
	if err != nil {
		t.Fatalf("read captured args: %v", err)
	}
	argLines := strings.Split(strings.TrimSpace(string(gotArgsBytes)), "\n")
	joined := strings.Join(argLines, " ")
	for _, forbidden := range []string{
		"--cd", "-C", "real-repo", "--output-last-message", "leaked-output.txt",
		"--add-dir", "danger-full-access", "--dangerously-skip-permissions",
	} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("read-only invocation leaked forbidden custom arg %q in %s", forbidden, joined)
		}
	}
	termIdx, sandboxIdx := -1, -1
	for i, a := range argLines {
		if a == "--" && termIdx == -1 {
			termIdx = i
		}
		if a == "--sandbox" && sandboxIdx == -1 {
			sandboxIdx = i
		}
	}
	if sandboxIdx == -1 || termIdx == -1 || sandboxIdx >= termIdx {
		t.Fatalf("mandatory --sandbox must precede -- terminator, got %v", argLines)
	}
	if _, err := os.Stat(leakFile); !os.IsNotExist(err) {
		t.Fatal("external output file must not be created")
	}
}

func TestReviewR5_06_DaemonRejectsEmptyAndUnknownScanModes(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("COTASK_WORKSPACES", filepath.Join(tmp, "ws"))

	repo := filepath.Join(tmp, "valid-repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "git", "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "git", "add", "README.md")
	run(t, repo, "git", "commit", "-q", "-m", "init")

	sentinel := filepath.Join(tmp, "executor-invoked")
	bin := filepath.Join(tmp, "fake-exec")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\ntouch "+sentinel+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	var starts int
	failedCh := make(chan models.FailRequest, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/start"):
			starts++
		case strings.HasSuffix(r.URL.Path, "/fail"):
			var req models.FailRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			failedCh <- req
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	d := daemonRun{client: newAPIClient(srv.URL, ""), logger: log.Default()}
	rt := managedRuntime{provider: "codex", execPath: bin}

	cases := []struct {
		id, mode, workDir, wantErr string
	}{
		{"empty-mode-empty-dir", "", "", "unsupported scanMode"},
		{"empty-mode-valid-repo", "", repo, "unsupported scanMode"},
		{"unknown-mode-empty-dir", "unknown", "", "unsupported scanMode"},
		{"unknown-mode-valid-repo", "unknown", repo, "unsupported scanMode"},
		{"delegate-mode-with-repo", "delegate", repo, "must not specify a repository workDir"},
	}
	for _, tc := range cases {
		d.runTask(t.Context(), rt, &models.ClaimedTask{
			ID:       tc.id,
			Kind:     "turn",
			ReadOnly: true,
			ScanMode: tc.mode,
			WorkDir:  tc.workDir,
			Prompt:   "scan",
		})
		select {
		case f := <-failedCh:
			if !strings.Contains(f.Error, tc.wantErr) {
				t.Fatalf("%s: expected %q in error, got %+v", tc.id, tc.wantErr, f)
			}
		default:
			t.Fatalf("%s: expected fail callback", tc.id)
		}
	}
	if starts != 0 {
		t.Fatalf("expected 0 /start calls for rejected scan modes, got %d", starts)
	}
	if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
		t.Fatal("executor must never run for rejected scan modes")
	}
}

func TestReviewR7_01_DaemonRejectsDamagedBotScanRole(t *testing.T) {
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COTASK_WORKSPACES", filepath.Join(tmp, "ws"))

	sentinel := filepath.Join(tmp, "should-not-run")
	bin := filepath.Join(tmp, "fake-bin")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\ntouch "+sentinel+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	starts := 0
	failedCh := make(chan models.FailRequest, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/start"):
			starts++
		case strings.HasSuffix(r.URL.Path, "/fail"):
			var req models.FailRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			failedCh <- req
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	d := daemonRun{client: newAPIClient(srv.URL, ""), logger: log.Default()}
	rt := managedRuntime{provider: "opencode", execPath: bin}

	cases := []struct {
		id       string
		readOnly bool
		scanMode string
		workDir  string
	}{
		{id: "scan-role-not-ro-empty", readOnly: false, scanMode: "", workDir: repo},
		{id: "scan-role-not-ro-direct", readOnly: false, scanMode: "direct", workDir: repo},
		{id: "scan-role-not-ro-delegate", readOnly: false, scanMode: "delegate", workDir: ""},
		{id: "scan-role-ro-bad-mode", readOnly: true, scanMode: "unknown", workDir: repo},
	}
	for _, tc := range cases {
		d.runTask(t.Context(), rt, &models.ClaimedTask{
			ID:       tc.id,
			Kind:     "turn",
			Role:     "bot_scan",
			ReadOnly: tc.readOnly,
			ScanMode: tc.scanMode,
			WorkDir:  tc.workDir,
			Prompt:   "scan",
		})
		select {
		case f := <-failedCh:
			if !strings.Contains(f.Error, "invalid bot_scan task") {
				t.Fatalf("%s: expected invalid bot_scan task error, got %+v", tc.id, f)
			}
		default:
			t.Fatalf("%s: expected fail callback for damaged bot_scan task", tc.id)
		}
	}
	if starts != 0 {
		t.Fatalf("expected 0 /start calls for damaged bot_scan tasks, got %d", starts)
	}
	if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
		t.Fatal("executor must never run for damaged bot_scan tasks")
	}
}

func TestReviewR8_01_DaemonRejectsBotScanMachineKinds(t *testing.T) {
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COTASK_WORKSPACES", filepath.Join(tmp, "ws"))

	sentinel := filepath.Join(tmp, "should-not-run")
	bin := filepath.Join(tmp, "fake-bin")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\ntouch "+sentinel+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	starts := 0
	completed := 0
	failedCh := make(chan models.FailRequest, 12)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/start"):
			starts++
		case strings.HasSuffix(r.URL.Path, "/complete"):
			completed++
		case strings.HasSuffix(r.URL.Path, "/fail"):
			var req models.FailRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			failedCh <- req
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	d := daemonRun{client: newAPIClient(srv.URL, ""), logger: log.Default()}
	rt := managedRuntime{provider: "opencode", execPath: bin}

	cases := []models.ClaimedTask{
		{ID: "scan-exec-valid-flags", Kind: "exec", Role: "bot_scan", ReadOnly: true, ScanMode: "delegate", Script: "touch " + sentinel},
		{ID: "scan-exec-damaged-flags", Kind: "exec", Role: "bot_scan", ReadOnly: false, ScanMode: "", Script: "touch " + sentinel},
		{ID: "scan-ws-valid-flags", Kind: "workspace", Role: "bot_scan", ReadOnly: true, ScanMode: "delegate", Workspace: &models.WorkspaceOp{Op: "provision", Root: repo, Name: "bad-ws"}},
		{ID: "scan-ws-damaged-flags", Kind: "workspace", Role: "bot_scan", ReadOnly: false, ScanMode: "direct", WorkDir: repo, Workspace: &models.WorkspaceOp{Op: "provision", Root: repo, Name: "bad-ws-2"}},
		{ID: "scan-turn-direct-empty-dir", Kind: "turn", Role: "bot_scan", ReadOnly: true, ScanMode: "direct", WorkDir: ""},
		{ID: "scan-turn-delegate-nonempty-dir", Kind: "turn", Role: "bot_scan", ReadOnly: true, ScanMode: "delegate", WorkDir: repo},
		{ID: "scan-turn-precheck-delegate", Kind: "turn", Role: "bot_scan", IsPrecheck: true, ReadOnly: true, ScanMode: "delegate", WorkDir: ""},
		{ID: "scan-turn-precheck-direct", Kind: "turn", Role: "bot_scan", IsPrecheck: true, ReadOnly: true, ScanMode: "direct", WorkDir: repo},
	}
	for i := range cases {
		tc := cases[i]
		d.runTask(t.Context(), rt, &tc)
		select {
		case f := <-failedCh:
			if !strings.Contains(f.Error, "invalid bot_scan task") {
				t.Fatalf("%s: expected invalid bot_scan task error, got %+v", tc.ID, f)
			}
		default:
			t.Fatalf("%s: expected fail callback", tc.ID)
		}
	}
	if starts != 0 {
		t.Fatalf("expected 0 /start calls for bot_scan machine kinds, got %d", starts)
	}
	if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
		t.Fatal("executor/script must never run for rejected bot_scan machine kinds")
	}

	// Ordinary non-scan exec job (Role == "") continues to run normally.
	ordinaryDone := filepath.Join(tmp, "ordinary-exec-ok")
	d.runTask(t.Context(), rt, &models.ClaimedTask{
		ID:      "ordinary-exec",
		Kind:    "exec",
		WorkDir: repo,
		Script:  "touch " + ordinaryDone,
	})
	if starts != 1 || completed != 1 {
		t.Fatalf("expected ordinary exec to call /start and /complete once, got starts=%d completed=%d", starts, completed)
	}
	if _, err := os.Stat(ordinaryDone); err != nil {
		t.Fatalf("expected ordinary exec script to execute: %v", err)
	}
}

func TestReviewR9_01_RejectedOrCancelledScanStartAbortsBeforeExecuteAndCleansUp(t *testing.T) {
	readOnlyProvider := agentBinaries[1].provider

	initRepo := func(t *testing.T, dir string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		run(t, dir, "git", "init", "-q", "-b", "main")
		if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("ok\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		run(t, dir, "git", "add", "README.md")
		run(t, dir, "git", "commit", "-q", "-m", "init")
	}

	scanCases := []struct {
		name        string
		role        string
		scanMode    string
		useRepo     bool
		startStatus int
	}{
		{name: "delegate_bot_scan_409", role: "bot_scan", scanMode: "delegate", useRepo: false, startStatus: http.StatusConflict},
		{name: "delegate_bot_scan_404", role: "bot_scan", scanMode: "delegate", useRepo: false, startStatus: http.StatusNotFound},
		{name: "direct_bot_scan_409", role: "bot_scan", scanMode: "direct", useRepo: true, startStatus: http.StatusConflict},
		{name: "direct_bot_scan_404", role: "bot_scan", scanMode: "direct", useRepo: true, startStatus: http.StatusNotFound},
		{name: "delegate_readonly_no_role_409", role: "", scanMode: "delegate", useRepo: false, startStatus: http.StatusConflict},
		{name: "direct_readonly_no_role_404", role: "", scanMode: "direct", useRepo: true, startStatus: http.StatusNotFound},
	}

	for _, tc := range scanCases {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			wsDir := filepath.Join(tmp, "ws")
			scanTmp := filepath.Join(tmp, "scan-tmp")
			if err := os.MkdirAll(wsDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(scanTmp, 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("COTASK_WORKSPACES", wsDir)
			t.Setenv("TMPDIR", scanTmp)

			workDir := ""
			if tc.useRepo {
				workDir = filepath.Join(tmp, "repo")
				initRepo(t, workDir)
			}

			sentinel := filepath.Join(tmp, "executor-ran")
			bin := filepath.Join(tmp, "fake-agent.sh")
			body := fmt.Sprintf("#!/bin/sh\ntouch %q\necho '{\"type\":\"turn.completed\",\"usage\":{}}'\n", sentinel)
			if err := os.WriteFile(bin, []byte(body), 0o755); err != nil {
				t.Fatal(err)
			}

			starts, completes, fails := 0, 0, 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/start"):
					starts++
					w.WriteHeader(tc.startStatus)
					return
				case strings.HasSuffix(r.URL.Path, "/complete"):
					completes++
				case strings.HasSuffix(r.URL.Path, "/fail"):
					fails++
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer srv.Close()

			d := daemonRun{client: newAPIClient(srv.URL, ""), logger: log.Default()}
			rt := managedRuntime{provider: readOnlyProvider, execPath: bin}
			d.runTask(t.Context(), rt, &models.ClaimedTask{
				ID:       "r9-start-" + tc.name,
				Kind:     "turn",
				Role:     tc.role,
				ReadOnly: true,
				ScanMode: tc.scanMode,
				WorkDir:  workDir,
				Prompt:   "scan",
			})

			if starts != 1 {
				t.Fatalf("expected 1 /start call, got %d", starts)
			}
			if completes != 0 || fails != 0 {
				t.Fatalf("expected 0 /complete and 0 /fail callbacks on rejected scan start, got completes=%d fails=%d", completes, fails)
			}
			if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
				t.Fatal("executor must not run when scan /start is rejected")
			}

			// Verify every directory lock acquired during runTask was released.
			d.mu.Lock()
			dirs := make([]string, 0, len(d.dirs))
			for dir := range d.dirs {
				dirs = append(dirs, dir)
			}
			d.mu.Unlock()
			if len(dirs) == 0 {
				t.Fatal("expected scan directory lock to have been acquired before /start")
			}
			for _, dir := range dirs {
				lockCtx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
				unlock, lerr := d.lockDirCtx(lockCtx, dir)
				cancel()
				if lerr != nil {
					t.Fatalf("directory lock for %s remained held after rejected scan start: %v", dir, lerr)
				}
				unlock()
			}

			// Verify delegate scratch and direct snapshot temp directories were cleaned up.
			wsEntries, err := os.ReadDir(wsDir)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range wsEntries {
				if strings.HasPrefix(e.Name(), "cotask-delegate-scan-") {
					t.Fatalf("delegate scan temp dir leaked: %s", e.Name())
				}
			}
			tmpEntries, err := os.ReadDir(scanTmp)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range tmpEntries {
				if strings.HasPrefix(e.Name(), "cotask-scan-") {
					t.Fatalf("direct scan snapshot temp dir leaked: %s", e.Name())
				}
			}
		})
	}

	// Writable non-scan turn requires confirmed Start: transient 500 retries
	// idempotently and executes once confirmed; persistent 500, 401, and 409
	// abort cleanly without executing.
	t.Run("writable_turn_retries_transient_500_and_executes_when_confirmed", func(t *testing.T) {
		tmp := t.TempDir()
		workDir := filepath.Join(tmp, "work")
		if err := os.MkdirAll(workDir, 0o755); err != nil {
			t.Fatal(err)
		}
		sentinel := filepath.Join(tmp, "ordinary-ran")
		bin := filepath.Join(tmp, "fake-agent.sh")
		body := fmt.Sprintf("#!/bin/sh\ntouch %q\necho '{\"type\":\"turn.completed\",\"usage\":{}}'\n", sentinel)
		if err := os.WriteFile(bin, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}

		starts, completes := 0, 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.HasSuffix(r.URL.Path, "/start"):
				starts++
				if starts == 1 {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
			case strings.HasSuffix(r.URL.Path, "/complete"):
				completes++
			}
			w.WriteHeader(http.StatusNoContent)
		}))
		defer srv.Close()

		d := daemonRun{client: newAPIClient(srv.URL, ""), logger: log.Default()}
		rt := managedRuntime{provider: readOnlyProvider, execPath: bin}
		d.runTask(t.Context(), rt, &models.ClaimedTask{
			ID:       "r9-ordinary-turn-retry",
			Kind:     "turn",
			Role:     "",
			ReadOnly: false,
			WorkDir:  workDir,
			Prompt:   "hello",
		})
		if starts != 2 || completes != 1 {
			t.Fatalf("expected transient 500 retry to call /start twice and /complete once, got starts=%d completes=%d", starts, completes)
		}
		if _, err := os.Stat(sentinel); err != nil {
			t.Fatalf("expected confirmed turn executor to run: %v", err)
		}
	})

	for _, tc := range []struct {
		name       string
		status     int
		wantStarts int
	}{
		{name: "writable_turn_aborts_on_persistent_500", status: http.StatusInternalServerError, wantStarts: 3},
		{name: "writable_turn_aborts_on_401", status: http.StatusUnauthorized, wantStarts: 1},
		{name: "writable_turn_aborts_on_409", status: http.StatusConflict, wantStarts: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			workDir := filepath.Join(tmp, "work")
			if err := os.MkdirAll(workDir, 0o755); err != nil {
				t.Fatal(err)
			}
			sentinel := filepath.Join(tmp, "should-not-run")
			bin := filepath.Join(tmp, "fake-agent.sh")
			body := fmt.Sprintf("#!/bin/sh\ntouch %q\necho '{\"type\":\"turn.completed\",\"usage\":{}}'\n", sentinel)
			if err := os.WriteFile(bin, []byte(body), 0o755); err != nil {
				t.Fatal(err)
			}
			starts, completes := 0, 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/start"):
					starts++
					w.WriteHeader(tc.status)
					return
				case strings.HasSuffix(r.URL.Path, "/complete"):
					completes++
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer srv.Close()

			d := daemonRun{client: newAPIClient(srv.URL, ""), logger: log.Default()}
			rt := managedRuntime{provider: readOnlyProvider, execPath: bin}
			d.runTask(t.Context(), rt, &models.ClaimedTask{
				ID:       "r9-" + tc.name,
				Kind:     "turn",
				Role:     "",
				ReadOnly: false,
				WorkDir:  workDir,
				Prompt:   "hello",
			})
			if starts != tc.wantStarts || completes != 0 {
				t.Fatalf("status %d: got starts=%d completes=%d, want starts=%d completes=0", tc.status, starts, completes, tc.wantStarts)
			}
			if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
				t.Fatalf("status %d: unconfirmed turn must not execute (stat err=%v)", tc.status, err)
			}
		})
	}
}

func TestReviewR9_02_DaemonRejectsContradictoryPrecheckAndScanFlags(t *testing.T) {
	readOnlyProvider := agentBinaries[1].provider

	for _, startStatus := range []int{http.StatusNoContent, http.StatusConflict} {
		t.Run(fmt.Sprintf("start_%d", startStatus), func(t *testing.T) {
			tmp := t.TempDir()
			wsDir := filepath.Join(tmp, "ws")
			scanTmp := filepath.Join(tmp, "scan-tmp")
			repo := filepath.Join(tmp, "repo")
			for _, dir := range []string{wsDir, scanTmp, repo} {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("COTASK_WORKSPACES", wsDir)
			t.Setenv("TMPDIR", scanTmp)

			sentinel := filepath.Join(tmp, "should-not-run")
			bin := filepath.Join(tmp, "fake-agent.sh")
			body := fmt.Sprintf("#!/bin/sh\ntouch %q\necho '{\"type\":\"turn.completed\",\"usage\":{}}'\n", sentinel)
			if err := os.WriteFile(bin, []byte(body), 0o755); err != nil {
				t.Fatal(err)
			}

			starts := 0
			failedCh := make(chan models.FailRequest, 8)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/start"):
					starts++
					w.WriteHeader(startStatus)
					return
				case strings.HasSuffix(r.URL.Path, "/fail"):
					var req models.FailRequest
					_ = json.NewDecoder(r.Body).Decode(&req)
					failedCh <- req
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer srv.Close()

			d := daemonRun{client: newAPIClient(srv.URL, ""), logger: log.Default()}
			rt := managedRuntime{provider: readOnlyProvider, execPath: bin}

			cases := []models.ClaimedTask{
				{ID: "r9-bot-scan-precheck-delegate", Kind: "turn", Role: "bot_scan", IsPrecheck: true, ReadOnly: true, ScanMode: "delegate", WorkDir: ""},
				{ID: "r9-bot-scan-precheck-direct", Kind: "turn", Role: "bot_scan", IsPrecheck: true, ReadOnly: true, ScanMode: "direct", WorkDir: repo},
				{ID: "r9-norole-precheck-readonly", Kind: "turn", Role: "", IsPrecheck: true, ReadOnly: true, ScanMode: "delegate", WorkDir: ""},
				{ID: "r9-norole-precheck-scanmode", Kind: "turn", Role: "", IsPrecheck: true, ReadOnly: false, ScanMode: "direct", WorkDir: repo},
			}
			for i := range cases {
				tc := cases[i]
				d.runTask(t.Context(), rt, &tc)
				select {
				case f := <-failedCh:
					if f.Error == "" {
						t.Fatalf("%s: expected non-empty fail error", tc.ID)
					}
				default:
					t.Fatalf("%s: expected fail callback before /start or setup", tc.ID)
				}
			}

			if starts != 0 {
				t.Fatalf("expected 0 /start calls for contradictory precheck+scan flags, got %d", starts)
			}
			if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
				t.Fatal("executor must never run for contradictory precheck+scan flags")
			}
			wsEntries, err := os.ReadDir(wsDir)
			if err != nil {
				t.Fatal(err)
			}
			if len(wsEntries) != 0 {
				t.Fatalf("expected 0 workspace dirs created, found %d", len(wsEntries))
			}
			tmpEntries, err := os.ReadDir(scanTmp)
			if err != nil {
				t.Fatal(err)
			}
			if len(tmpEntries) != 0 {
				t.Fatalf("expected 0 scan temp dirs created, found %d", len(tmpEntries))
			}
		})
	}
}
