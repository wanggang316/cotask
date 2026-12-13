package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/gump/cotask/server/internal/daemon/agent"
	"github.com/gump/cotask/server/internal/models"
)

// workspaceBase is the directory under which the daemon creates the working
// directories of tasks.
func workspaceBase() (string, error) {
	// COTASK_WORKSPACES moves the directories, for a test or a second disk.
	if dir := os.Getenv("COTASK_WORKSPACES"); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "cotask_workspaces"), nil
}

// jobEnv builds the environment of a job's process: the daemon's own
// environment, the variables of the job, the API address, and a PATH that
// finds this cotask binary, so that an agent can run `cotask deliver`.
// COTASK_TEAM comes only from the job, the team of its task: a cotask
// command of the agent acts in that team, not in a team of the daemon.
func (d *daemonRun) jobEnv(job map[string]string, extra ...string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "COTASK_TEAM=") {
			env = append(env, kv)
		}
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		env = append(env, "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	env = append(env, "COTASK_API="+d.apiURL)
	for k, v := range job {
		env = append(env, k+"="+v)
	}
	return append(env, extra...)
}

// Like os/exec, use the last value when the job overrides PATH.
func jobPath(env []string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if path, ok := strings.CutPrefix(env[i], "PATH="); ok {
			return path
		}
	}
	return ""
}

// finishJob reports the end of an exec or workspace job. These jobs have no
// timeline of their own; the engine reads only the output or the error.
func (d *daemonRun) finishJob(taskID, workDir, output string, err error) {
	if err != nil {
		d.failTask(taskID, workDir, "", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), finalizeTimeout)
	defer cancel()
	if cerr := d.client.Complete(ctx, taskID, models.CompleteRequest{Output: output, WorkDir: workDir}); cerr != nil {
		d.logger.Printf("task %s: complete: %v", taskID, cerr)
		return
	}
	d.logger.Printf("task %s completed", taskID)
}

// runExec executes the shell command of a run step. The command writes its
// result as one JSON object to the file named by $STEP_OUT; that object is the
// output of the job. A non-zero exit fails the job with the last stderr line.
func (d *daemonRun) runExec(ctx context.Context, t *models.ClaimedTask) {
	defer d.lockDir(t.WorkDir)()
	if err := d.client.Start(ctx, t.ID); err != nil {
		d.logger.Printf("task %s: start: %v", t.ID, err)
	}
	out, err := os.CreateTemp("", "cotask-step-*.json")
	if err != nil {
		d.finishJob(t.ID, t.WorkDir, "", fmt.Errorf("create step output: %w", err))
		return
	}
	out.Close()
	defer os.Remove(out.Name())

	execCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go d.watchCancel(execCtx, cancel, t.ID)

	cmd := exec.CommandContext(execCtx, "bash", "-c", t.Script)
	if t.WorkDir != "" {
		if _, statErr := os.Stat(t.WorkDir); statErr != nil {
			d.finishJob(t.ID, t.WorkDir, "", fmt.Errorf("working directory %s: %w", t.WorkDir, statErr))
			return
		}
		cmd.Dir = t.WorkDir
	}
	cmd.Env = d.jobEnv(t.Env, "STEP_OUT="+out.Name())
	agent.Isolate(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	runErr := cmd.Run()

	if execCtx.Err() != nil && ctx.Err() == nil {
		d.logger.Printf("task %s cancelled by server", t.ID)
		return
	}
	if runErr != nil {
		reason := lastNonEmptyLine(stderr.String())
		if reason == "" {
			reason = runErr.Error()
		}
		d.finishJob(t.ID, t.WorkDir, "", fmt.Errorf("%s", reason))
		return
	}
	body, _ := os.ReadFile(out.Name())
	d.finishJob(t.ID, t.WorkDir, strings.TrimSpace(string(body)), nil)
}

// watchCancel stops a job when the server reports it as ended.
func (d *daemonRun) watchCancel(ctx context.Context, cancel context.CancelFunc, taskID string) {
	t := time.NewTicker(statusInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if st, err := d.client.Status(ctx, taskID); err == nil && isTerminalStatus(st) {
				cancel()
				return
			}
		}
	}
}

// runWorkspace prepares or removes the working directory of a task.
func (d *daemonRun) runWorkspace(ctx context.Context, t *models.ClaimedTask) {
	if err := d.client.Start(ctx, t.ID); err != nil {
		d.logger.Printf("task %s: start: %v", t.ID, err)
	}
	op := t.Workspace
	if op == nil {
		d.finishJob(t.ID, "", "", fmt.Errorf("the workspace job has no operation"))
		return
	}
	switch op.Op {
	case "provision":
		ws, err := provisionWorkspace(ctx, op)
		if err != nil {
			d.finishJob(t.ID, "", "", err)
			return
		}
		body, _ := json.Marshal(ws)
		d.finishJob(t.ID, ws.Path, string(body), nil)
	case "cleanup":
		d.finishJob(t.ID, op.Path, "{}", cleanupWorkspace(ctx, op))
	default:
		d.finishJob(t.ID, "", "", fmt.Errorf("unknown workspace operation %q", op.Op))
	}
}

// workspaceResult is what a provision reports to the engine.
type workspaceResult struct {
	Path   string `json:"path"`
	Branch string `json:"branch,omitempty"`
	Base   string `json:"base,omitempty"`
	Git    bool   `json:"git,omitempty"`
}

// expandHome replaces a leading "~" with the home directory. A person types
// the repository path in the web app, where no shell expands it.
func expandHome(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(home, path[1:])
}

// provisionWorkspace creates the working directory of a task. With a
// repository it is a git worktree on a branch of its own; without one it is
// an empty directory. A directory that exists is used again, so that a task
// keeps its work across runs.
func provisionWorkspace(ctx context.Context, op *models.WorkspaceOp) (*workspaceResult, error) {
	base, err := workspaceBase()
	if err != nil {
		return nil, err
	}
	name := safeName(op.Name)
	if name == "" {
		return nil, fmt.Errorf("the workspace has no name")
	}
	op.Root = expandHome(op.Root)
	if op.Root == "" && op.URL != "" {
		root, err := ensureClone(ctx, base, op.URL)
		if err != nil {
			return nil, err
		}
		op.Root = root
	}
	if op.Root == "" {
		dir := filepath.Join(base, "scratch", name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
		return &workspaceResult{Path: dir}, nil
	}

	if _, err := git(ctx, op.Root, "rev-parse", "--git-dir"); err != nil {
		return nil, fmt.Errorf("%s is not a git repository", op.Root)
	}
	baseBranch := op.Base
	if baseBranch == "" {
		baseBranch = defaultBranch(ctx, op.Root)
	}
	dir := filepath.Join(base, safeName(filepath.Base(op.Root)), name)
	res := &workspaceResult{Path: dir, Branch: op.Branch, Base: baseBranch, Git: true}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		return res, nil
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return nil, err
	}
	// The branch can exist from an earlier workspace of the same task.
	if _, err := git(ctx, op.Root, "rev-parse", "--verify", "--quiet", "refs/heads/"+op.Branch); err == nil {
		if _, err := git(ctx, op.Root, "worktree", "add", dir, op.Branch); err != nil {
			return nil, err
		}
		return res, nil
	}
	if _, err := git(ctx, op.Root, "worktree", "add", "--no-track", "-b", op.Branch, dir, startPoint(ctx, op.Root, baseBranch)); err != nil {
		return nil, err
	}
	return res, nil
}

// startPoint returns the commit a new task branch starts from. With a remote
// it is the remote's base branch after a fetch, because the local base
// branch is behind as soon as a pull request of an earlier task is merged.
// Without a remote, or offline, it is the local base branch.
func startPoint(ctx context.Context, root, base string) string {
	if _, err := git(ctx, root, "remote", "get-url", "origin"); err != nil {
		return base
	}
	_, _ = git(ctx, root, "fetch", "--quiet", "origin", base)
	if _, err := git(ctx, root, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+base); err != nil {
		return base
	}
	return "origin/" + base
}

// cleanupWorkspace removes the working directory of a task. It keeps the
// branch, and git refuses to remove a worktree with uncommitted changes, so
// no work is lost.
func cleanupWorkspace(ctx context.Context, op *models.WorkspaceOp) error {
	base, err := workspaceBase()
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(base, op.Path)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return fmt.Errorf("%s is not a workspace of this daemon", op.Path)
	}
	if _, err := os.Stat(op.Path); os.IsNotExist(err) {
		return nil
	}
	if op.Root = expandHome(op.Root); op.Root == "" && op.URL != "" {
		op.Root = clonePath(base, op.URL)
	}
	if op.Root != "" {
		if _, err := os.Stat(filepath.Join(op.Path, ".git")); err == nil {
			_, err := git(ctx, op.Root, "worktree", "remove", op.Path)
			return err
		}
	}
	return os.RemoveAll(op.Path)
}

// defaultBranch returns the default branch of the remote, else the branch
// that the repository has checked out.
func defaultBranch(ctx context.Context, root string) string {
	if out, err := git(ctx, root, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		return strings.TrimPrefix(out, "origin/")
	}
	if out, err := git(ctx, root, "rev-parse", "--abbrev-ref", "HEAD"); err == nil && out != "HEAD" {
		return out
	}
	return "main"
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		reason := lastNonEmptyLine(stderr.String())
		if reason == "" {
			reason = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", args[0], reason)
	}
	return strings.TrimSpace(string(out)), nil
}

// safeName keeps the characters that are safe in a directory name.
func safeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-.")
}

func lastNonEmptyLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			if len(line) > 300 {
				line = line[:300]
			}
			return line
		}
	}
	return ""
}

// gitCommonDirs returns the directory of the repository that owns a git
// worktree, when it is outside the worktree. A commit in a worktree writes
// there, so a sandboxed agent needs it writable.
func gitCommonDirs(ctx context.Context, dir string) []string {
	if dir == "" {
		return nil
	}
	common, err := git(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || common == "" {
		return nil
	}
	if rel, err := filepath.Rel(dir, common); err == nil && !strings.HasPrefix(rel, "..") {
		return nil
	}
	return []string{common}
}
