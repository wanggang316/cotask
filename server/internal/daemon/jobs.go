package daemon

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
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

func parseExecDeadline(raw string) (time.Time, error) {
	s := strings.TrimSpace(raw)
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("invalid deadlineAt %q", raw)
}

// runExec executes the shell command of a run step or schedule precheck. The
// command writes its result as one JSON object to $STEP_OUT; a non-zero exit
// or timeout fails the job. Deadline budgets cover lock waits, Start, and
// execution, and a rejected Start aborts before launching any command.
func (d *daemonRun) runExec(ctx context.Context, t *models.ClaimedTask) {
	var execCtx context.Context
	var cancel context.CancelFunc
	if strings.TrimSpace(t.DeadlineAt) != "" {
		dl, err := parseExecDeadline(t.DeadlineAt)
		if err != nil {
			d.finishJob(t.ID, "", "", err)
			return
		}
		execCtx, cancel = context.WithDeadline(ctx, dl)
	} else if t.TimeoutSec > 0 {
		execCtx, cancel = context.WithTimeout(ctx, time.Duration(t.TimeoutSec)*time.Second)
	} else {
		execCtx, cancel = context.WithCancel(ctx)
	}
	defer cancel()

	if execCtx.Err() != nil {
		d.logger.Printf("task %s expired or cancelled before setup", t.ID)
		return
	}

	workDir := strings.TrimSpace(t.WorkDir)
	if t.Scratch || workDir == "" {
		scratchDir, err := os.MkdirTemp("", "cotask-exec-*")
		if err != nil {
			d.finishJob(t.ID, "", "", fmt.Errorf("create scratch directory: %w", err))
			return
		}
		defer os.RemoveAll(scratchDir)
		workDir = scratchDir
	}

	unlock, lerr := d.lockDirCtx(execCtx, workDir)
	if lerr != nil {
		d.logger.Printf("task %s expired or cancelled while waiting for directory lock", t.ID)
		return
	}
	defer unlock()

	if execCtx.Err() != nil {
		d.logger.Printf("task %s expired or cancelled before start", t.ID)
		return
	}

	if err := d.client.Start(execCtx, t.ID); err != nil {
		d.logger.Printf("task %s: start rejected: %v", t.ID, err)
		return
	}
	out, err := os.CreateTemp("", "cotask-step-*.json")
	if err != nil {
		d.finishJob(t.ID, workDir, "", fmt.Errorf("create step output: %w", err))
		return
	}
	out.Close()
	defer os.Remove(out.Name())

	go d.watchCancel(execCtx, cancel, t.ID)

	cmd := exec.CommandContext(execCtx, "bash", "-c", t.Script)
	if _, statErr := os.Stat(workDir); statErr != nil {
		d.finishJob(t.ID, workDir, "", fmt.Errorf("working directory %s: %w", workDir, statErr))
		return
	}
	cmd.Dir = workDir
	cmd.Env = d.jobEnv(t.Env, "STEP_OUT="+out.Name())
	agent.Isolate(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	runErr := cmd.Run()

	if errors.Is(execCtx.Err(), context.DeadlineExceeded) {
		msg := "timed out"
		if t.TimeoutSec > 0 {
			msg = fmt.Sprintf("timed out after %ds", t.TimeoutSec)
		}
		d.finishJob(t.ID, workDir, "", errors.New(msg))
		return
	}
	if execCtx.Err() != nil && ctx.Err() == nil {
		d.logger.Printf("task %s cancelled by server", t.ID)
		return
	}
	if runErr != nil {
		reason := lastNonEmptyLine(stderr.String())
		if reason == "" {
			reason = runErr.Error()
		}
		d.finishJob(t.ID, workDir, "", fmt.Errorf("%s", reason))
		return
	}
	body, _ := os.ReadFile(out.Name())
	d.finishJob(t.ID, workDir, strings.TrimSpace(string(body)), nil)
}

// prepareDelegateScanDir allocates a unique private 0700 scratch directory
// under the workspace base for delegate scans. Setup fails closed if the base
// path is unavailable so scans never fall back to the daemon working directory.
func prepareDelegateScanDir(taskID string) (string, func() error, error) {
	base, err := workspaceBase()
	if err != nil {
		return "", nil, fmt.Errorf("resolve workspace base: %w", err)
	}
	if fi, serr := os.Stat(base); errors.Is(serr, os.ErrNotExist) {
		if merr := os.MkdirAll(base, 0o700); merr != nil {
			return "", nil, fmt.Errorf("create workspace base: %w", merr)
		}
	} else if serr != nil {
		return "", nil, fmt.Errorf("stat workspace base: %w", serr)
	} else if !fi.IsDir() {
		return "", nil, fmt.Errorf("workspace base %s is not a directory", base)
	}
	dir, err := os.MkdirTemp(base, "cotask-delegate-scan-*")
	if err != nil {
		return "", nil, fmt.Errorf("create delegate scan dir: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return "", nil, fmt.Errorf("chmod delegate scan dir: %w", err)
	}
	cleanup := func() error {
		return os.RemoveAll(dir)
	}
	return dir, cleanup, nil
}

// prepareReadOnlyScanDir exports an isolated snapshot without .git metadata
// into a unique 0700 temp directory, rejects escaping symlinks, and strips
// write bits using no-follow os.Root operations. Permission bits alone do not
// restrict a process running as the owning UID, so snapshot isolation without
// shared Git metadata and executor read-only flags provide defense in depth.
func prepareReadOnlyScanDir(ctx context.Context, taskID, repoRoot string) (string, func() error, error) {
	fi, err := os.Stat(repoRoot)
	if err != nil {
		return "", nil, err
	}
	if !fi.IsDir() {
		return "", nil, fmt.Errorf("%s is not a directory", repoRoot)
	}
	tmpParent, err := os.MkdirTemp("", "cotask-scan-*")
	if err != nil {
		return "", nil, err
	}
	if err := os.Chmod(tmpParent, 0o700); err != nil {
		_ = os.RemoveAll(tmpParent)
		return "", nil, err
	}
	target := filepath.Join(tmpParent, "snapshot")
	if err := os.Mkdir(target, 0o700); err != nil {
		_ = os.RemoveAll(tmpParent)
		return "", nil, err
	}
	abort := func(cause error) (string, func() error, error) {
		_ = setTreeWritableNoFollow(target, true)
		_ = os.RemoveAll(tmpParent)
		return "", nil, cause
	}

	hasGitHead := exec.CommandContext(ctx, "git", "-C", repoRoot, "rev-parse", "--verify", "--quiet", "HEAD").Run() == nil
	if hasGitHead {
		if err := exportGitArchiveNoEscape(ctx, repoRoot, target); err != nil {
			return abort(err)
		}
	} else {
		if err := copyDirNoEscape(repoRoot, target); err != nil {
			return abort(err)
		}
	}
	if err := setTreeWritableNoFollow(target, false); err != nil {
		return abort(err)
	}
	cleanup := func() error {
		werr := setTreeWritableNoFollow(target, true)
		rerr := os.RemoveAll(tmpParent)
		return errors.Join(werr, rerr)
	}
	return target, cleanup, nil
}

func validateContainedRelPath(name string) (string, error) {
	clean := filepath.Clean(strings.TrimPrefix(name, "./"))
	if clean == "." || clean == "" {
		return "", nil
	}
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q escapes snapshot root", name)
	}
	if clean == ".git" || strings.HasPrefix(clean, ".git"+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q references git metadata", name)
	}
	return clean, nil
}

func validateSymlinkInSnapshot(relPath, linkTarget string) error {
	if linkTarget == "" {
		return fmt.Errorf("symlink %q has empty target", relPath)
	}
	if filepath.IsAbs(linkTarget) {
		return fmt.Errorf("symlink %q points to absolute path %q outside snapshot", relPath, linkTarget)
	}
	resolved := filepath.Clean(filepath.Join(filepath.Dir(relPath), linkTarget))
	if filepath.IsAbs(resolved) || resolved == ".." || strings.HasPrefix(resolved, ".."+string(filepath.Separator)) {
		return fmt.Errorf("symlink %q -> %q escapes snapshot root", relPath, linkTarget)
	}
	return nil
}

func exportGitArchiveNoEscape(ctx context.Context, repoRoot, target string) error {
	cmd := exec.CommandContext(ctx, "git", "-C", repoRoot, "archive", "--format=tar", "HEAD")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	root, err := os.OpenRoot(target)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	defer root.Close()

	tr := tar.NewReader(stdout)
	for {
		hdr, rerr := tr.Next()
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return fmt.Errorf("read git archive: %w", rerr)
		}
		if hdr.Typeflag == tar.TypeXGlobalHeader || hdr.Typeflag == tar.TypeXHeader {
			continue
		}
		rel, verr := validateContainedRelPath(hdr.Name)
		if verr != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return verr
		}
		if rel == "" {
			continue
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(rel, 0o700); err != nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				return err
			}
		case tar.TypeReg:
			if parent := filepath.Dir(rel); parent != "." {
				if err := root.MkdirAll(parent, 0o700); err != nil {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
					return err
				}
			}
			mode := fs.FileMode(hdr.Mode).Perm()
			if mode == 0 {
				mode = 0o600
			}
			f, err := root.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_EXCL, mode|0o200)
			if err != nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				return err
			}
			if _, err := io.Copy(f, tr); err != nil {
				f.Close()
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				return err
			}
			if err := f.Close(); err != nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				return err
			}
			if err := root.Chmod(rel, mode&^0o222); err != nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				return err
			}
		case tar.TypeSymlink:
			if err := validateSymlinkInSnapshot(rel, hdr.Linkname); err != nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				return err
			}
			if parent := filepath.Dir(rel); parent != "." {
				if err := root.MkdirAll(parent, 0o700); err != nil {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
					return err
				}
			}
			if err := root.Symlink(hdr.Linkname, rel); err != nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				return err
			}
		case tar.TypeLink:
			linkRel, lerr := validateContainedRelPath(hdr.Linkname)
			if lerr != nil || linkRel == "" {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				return fmt.Errorf("hardlink %q -> %q escapes snapshot root", rel, hdr.Linkname)
			}
			if parent := filepath.Dir(rel); parent != "." {
				if err := root.MkdirAll(parent, 0o700); err != nil {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
					return err
				}
			}
			if err := root.Link(linkRel, rel); err != nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				return err
			}
		default:
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return fmt.Errorf("unsupported archive entry type %q for %q", hdr.Typeflag, rel)
		}
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("git archive: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func copyDirNoEscape(srcRoot, target string) error {
	root, err := os.OpenRoot(target)
	if err != nil {
		return err
	}
	defer root.Close()

	return filepath.WalkDir(srcRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == srcRoot {
			return nil
		}
		rel, err := filepath.Rel(srcRoot, path)
		if err != nil {
			return err
		}
		if rel == ".git" || strings.HasPrefix(rel, ".git"+string(filepath.Separator)) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		linfo, err := os.Lstat(path)
		if err != nil {
			return err
		}
		switch {
		case linfo.Mode()&os.ModeSymlink != 0:
			linkTarget, err := os.Readlink(path)
			if err != nil {
				return err
			}
			if err := validateSymlinkInSnapshot(rel, linkTarget); err != nil {
				return err
			}
			if parent := filepath.Dir(rel); parent != "." {
				if err := root.MkdirAll(parent, 0o700); err != nil {
					return err
				}
			}
			return root.Symlink(linkTarget, rel)
		case linfo.IsDir():
			return root.MkdirAll(rel, 0o700)
		case linfo.Mode().IsRegular():
			if parent := filepath.Dir(rel); parent != "." {
				if err := root.MkdirAll(parent, 0o700); err != nil {
					return err
				}
			}
			in, err := os.Open(path)
			if err != nil {
				return err
			}
			defer in.Close()
			mode := linfo.Mode().Perm()
			out, err := root.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_EXCL, mode|0o200)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, in); err != nil {
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
			return root.Chmod(rel, mode&^0o222)
		default:
			return fmt.Errorf("unsupported file type for %q", rel)
		}
	})
}

// setTreeWritableNoFollow updates write bits strictly inside rootDir using
// os.Root and os.Lstat, never calling Chmod on symlinks and propagating every
// walk or permission error.
func setTreeWritableNoFollow(rootDir string, writable bool) error {
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return err
	}
	defer root.Close()

	if writable {
		if info, serr := os.Lstat(rootDir); serr != nil {
			return serr
		} else if err := os.Chmod(rootDir, info.Mode().Perm()|0o700); err != nil {
			return err
		}
	}

	var dirs []string
	walkErr := filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == rootDir {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		rel, rerr := filepath.Rel(rootDir, path)
		if rerr != nil {
			return rerr
		}
		info, ierr := root.Lstat(rel)
		if ierr != nil {
			return ierr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		mode := info.Mode().Perm()
		if info.IsDir() {
			if writable {
				if cerr := root.Chmod(rel, mode|0o700); cerr != nil {
					return cerr
				}
			} else {
				dirs = append(dirs, rel)
			}
			return nil
		}
		if writable {
			return root.Chmod(rel, mode|0o200)
		}
		return root.Chmod(rel, mode&^0o222)
	})
	if walkErr != nil {
		return walkErr
	}
	if !writable {
		for i := len(dirs) - 1; i >= 0; i-- {
			info, ierr := root.Lstat(dirs[i])
			if ierr != nil {
				return ierr
			}
			if cerr := root.Chmod(dirs[i], info.Mode().Perm()&^0o222); cerr != nil {
				return cerr
			}
		}
		info, serr := os.Lstat(rootDir)
		if serr != nil {
			return serr
		}
		if cerr := os.Chmod(rootDir, info.Mode().Perm()&^0o222); cerr != nil {
			return cerr
		}
	}
	return nil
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
