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
	"sync"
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
	if t.IsPrecheck && strings.TrimSpace(t.DeadlineAt) == "" {
		d.logger.Printf("task %s: precheck job missing absolute deadlineAt; refusing execution", t.ID)
		return
	}
	if strings.TrimSpace(t.DeadlineAt) != "" {
		dl, err := parseExecDeadline(t.DeadlineAt)
		if err != nil || dl.IsZero() || dl.Year() <= 1 {
			if t.IsPrecheck {
				d.logger.Printf("task %s: precheck job has invalid deadlineAt %q; refusing execution", t.ID, t.DeadlineAt)
				return
			}
			if err == nil {
				err = fmt.Errorf("invalid deadlineAt %q", t.DeadlineAt)
			}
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
// path is unavailable, and cleanup verifies the original directory identity
// via pinned handles before removing contents without chmodding regular files.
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
	dirFD, err := os.Open(dir)
	if err != nil {
		rerr := os.Remove(dir)
		return "", nil, errors.Join(fmt.Errorf("open delegate scan dir: %w", err), rerr)
	}
	origInfo, err := dirFD.Stat()
	if err != nil {
		dirFD.Close()
		rerr := os.Remove(dir)
		return "", nil, errors.Join(fmt.Errorf("stat delegate scan dir: %w", err), rerr)
	}
	if err := dirFD.Chmod(0o700); err != nil {
		dirFD.Close()
		rerr := os.Remove(dir)
		return "", nil, errors.Join(fmt.Errorf("chmod delegate scan dir: %w", err), rerr)
	}
	dirRoot, err := os.OpenRoot(dir)
	if err != nil {
		dirFD.Close()
		rerr := os.Remove(dir)
		return "", nil, errors.Join(fmt.Errorf("open delegate scan root: %w", err), rerr)
	}
	var once sync.Once
	var cleanupErr error
	cleanup := func() error {
		once.Do(func() {
			defer func() {
				_ = dirFD.Close()
				_ = dirRoot.Close()
			}()
			cur, lerr := os.Lstat(dir)
			if lerr != nil {
				cleanupErr = fmt.Errorf("lstat delegate scan dir: %w", lerr)
				return
			}
			if cur.Mode()&os.ModeSymlink != 0 || !os.SameFile(origInfo, cur) {
				cleanupErr = fmt.Errorf("delegate scan dir %s was replaced before cleanup", dir)
				return
			}
			if cerr := dirFD.Chmod(0o700); cerr != nil {
				cleanupErr = fmt.Errorf("restore delegate scan dir permissions: %w", cerr)
				return
			}
			remErr := removeRootContentsByHandle(dirRoot, dirFD, "")
			curAfter, lerr2 := os.Lstat(dir)
			if lerr2 != nil {
				cleanupErr = errors.Join(remErr, fmt.Errorf("re-verify delegate scan dir: %w", lerr2))
				return
			}
			if curAfter.Mode()&os.ModeSymlink != 0 || !os.SameFile(origInfo, curAfter) {
				cleanupErr = errors.Join(remErr, fmt.Errorf("delegate scan dir %s was replaced during cleanup", dir))
				return
			}
			_ = dirFD.Close()
			_ = dirRoot.Close()
			cleanupErr = errors.Join(remErr, os.Remove(dir))
		})
		return cleanupErr
	}
	return dir, cleanup, nil
}

// prepareReadOnlyScanDir exports an isolated snapshot without .git metadata
// into a unique 0700 temp directory, validates full symlink resolution chains
// against escape, and pins open directory handles through cleanup. Because
// permission bits alone do not prevent a process running as the owning UID
// from restoring write bits, snapshot isolation without shared Git metadata
// and executor read-only restrictions provide the primary write boundary.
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
	parentFD, err := os.Open(tmpParent)
	if err != nil {
		return "", nil, errors.Join(err, os.Remove(tmpParent))
	}
	origParentInfo, err := parentFD.Stat()
	if err != nil {
		parentFD.Close()
		return "", nil, errors.Join(err, os.Remove(tmpParent))
	}
	if err := parentFD.Chmod(0o700); err != nil {
		parentFD.Close()
		return "", nil, errors.Join(err, os.Remove(tmpParent))
	}
	parentRoot, err := os.OpenRoot(tmpParent)
	if err != nil {
		parentFD.Close()
		return "", nil, errors.Join(err, os.Remove(tmpParent))
	}
	if err := parentRoot.Mkdir("snapshot", 0o700); err != nil {
		parentRoot.Close()
		parentFD.Close()
		return "", nil, errors.Join(err, os.Remove(tmpParent))
	}
	target := filepath.Join(tmpParent, "snapshot")
	snapDirFD, err := parentRoot.Open("snapshot")
	if err != nil {
		r1 := parentRoot.Remove("snapshot")
		parentRoot.Close()
		parentFD.Close()
		return "", nil, errors.Join(err, r1, os.Remove(tmpParent))
	}
	origSnapInfo, err := snapDirFD.Stat()
	if err != nil {
		snapDirFD.Close()
		r1 := parentRoot.Remove("snapshot")
		parentRoot.Close()
		parentFD.Close()
		return "", nil, errors.Join(err, r1, os.Remove(tmpParent))
	}
	snapRoot, err := os.OpenRoot(target)
	if err != nil {
		snapDirFD.Close()
		r1 := parentRoot.Remove("snapshot")
		parentRoot.Close()
		parentFD.Close()
		return "", nil, errors.Join(err, r1, os.Remove(tmpParent))
	}
	curSnapCheck, err := parentRoot.Lstat("snapshot")
	if err != nil || curSnapCheck.Mode()&os.ModeSymlink != 0 || !os.SameFile(origSnapInfo, curSnapCheck) {
		snapRoot.Close()
		snapDirFD.Close()
		parentRoot.Close()
		parentFD.Close()
		if err == nil {
			err = fmt.Errorf("snapshot directory changed during setup")
		}
		return "", nil, err
	}

	var once sync.Once
	var cleanupErr error
	cleanup := func() error {
		once.Do(func() {
			defer func() {
				_ = snapDirFD.Close()
				_ = snapRoot.Close()
				_ = parentRoot.Close()
				_ = parentFD.Close()
			}()
			curParent, perr := os.Lstat(tmpParent)
			if perr != nil {
				cleanupErr = fmt.Errorf("lstat scan parent: %w", perr)
				return
			}
			if curParent.Mode()&os.ModeSymlink != 0 || !os.SameFile(origParentInfo, curParent) {
				cleanupErr = fmt.Errorf("scan parent %s was replaced before cleanup", tmpParent)
				return
			}
			curSnap, serr := parentRoot.Lstat("snapshot")
			if serr != nil {
				cleanupErr = fmt.Errorf("lstat snapshot dir: %w", serr)
				return
			}
			if curSnap.Mode()&os.ModeSymlink != 0 || !os.SameFile(origSnapInfo, curSnap) {
				cleanupErr = fmt.Errorf("snapshot dir %s was replaced before cleanup", target)
				return
			}
			if cerr := snapDirFD.Chmod(0o700); cerr != nil {
				cleanupErr = fmt.Errorf("restore snapshot dir permissions: %w", cerr)
				return
			}
			remErr := removeRootContentsByHandle(snapRoot, snapDirFD, "")
			curSnapAfter, serr2 := parentRoot.Lstat("snapshot")
			if serr2 != nil {
				cleanupErr = errors.Join(remErr, fmt.Errorf("re-verify snapshot dir: %w", serr2))
				return
			}
			if curSnapAfter.Mode()&os.ModeSymlink != 0 || !os.SameFile(origSnapInfo, curSnapAfter) {
				cleanupErr = errors.Join(remErr, fmt.Errorf("snapshot dir %s was replaced during cleanup", target))
				return
			}
			_ = snapDirFD.Close()
			_ = snapRoot.Close()
			rmSnapErr := parentRoot.Remove("snapshot")
			_ = parentRoot.Close()
			_ = parentFD.Close()
			curParentAfter, perr2 := os.Lstat(tmpParent)
			if perr2 != nil {
				cleanupErr = errors.Join(remErr, rmSnapErr, fmt.Errorf("re-verify scan parent: %w", perr2))
				return
			}
			if curParentAfter.Mode()&os.ModeSymlink != 0 || !os.SameFile(origParentInfo, curParentAfter) {
				cleanupErr = errors.Join(remErr, rmSnapErr, fmt.Errorf("scan parent %s was replaced during cleanup", tmpParent))
				return
			}
			rmParentErr := os.Remove(tmpParent)
			cleanupErr = errors.Join(remErr, rmSnapErr, rmParentErr)
		})
		return cleanupErr
	}

	abort := func(cause error) (string, func() error, error) {
		return "", nil, errors.Join(cause, cleanup())
	}

	hasGitHead := exec.CommandContext(ctx, "git", "-C", repoRoot, "rev-parse", "--verify", "--quiet", "HEAD").Run() == nil
	if hasGitHead {
		if err := exportGitArchiveNoEscape(ctx, repoRoot, snapRoot); err != nil {
			return abort(err)
		}
	} else {
		if err := copyDirNoEscape(repoRoot, snapRoot); err != nil {
			return abort(err)
		}
	}
	if err := verifySnapshotSymlinks(snapRoot, snapDirFD, ""); err != nil {
		return abort(err)
	}
	if err := makeTreeReadOnlyByHandle(snapRoot, snapDirFD, ""); err != nil {
		return abort(err)
	}
	return target, cleanup, nil
}

const maxSymlinkHops = 40

func splitRelComponents(rel string) []string {
	if rel == "" || rel == "." {
		return nil
	}
	raw := strings.Split(filepath.ToSlash(rel), "/")
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		if s != "" && s != "." {
			out = append(out, s)
		}
	}
	return out
}

// resolveSymlinkInRoot resolves a symlink inside root hop-by-hop, rejecting
// cycles, absolute targets, and any intermediate or final component (including
// dangling targets) that escapes root.
func resolveSymlinkInRoot(root *os.Root, linkRel string) error {
	target, err := root.Readlink(linkRel)
	if err != nil {
		return err
	}
	if target == "" || filepath.IsAbs(target) || strings.HasPrefix(target, "/") || strings.HasPrefix(target, "\\") {
		return fmt.Errorf("symlink %q points outside snapshot (%q)", linkRel, target)
	}
	stack := splitRelComponents(filepath.Dir(linkRel))
	queue := strings.Split(filepath.ToSlash(target), "/")
	hops := 1

	for len(queue) > 0 {
		seg := queue[0]
		queue = queue[1:]
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			if len(stack) == 0 {
				return fmt.Errorf("symlink %q escapes snapshot root via chained resolution", linkRel)
			}
			stack = stack[:len(stack)-1]
			continue
		}
		stack = append(stack, seg)
		cur := filepath.Join(stack...)
		if cur == ".git" || strings.HasPrefix(cur, ".git"+string(filepath.Separator)) {
			return fmt.Errorf("symlink %q resolves into git metadata", linkRel)
		}
		info, lerr := root.Lstat(cur)
		if lerr == nil && info.Mode()&os.ModeSymlink != 0 {
			hops++
			if hops > maxSymlinkHops {
				return fmt.Errorf("symlink %q exceeds max resolution depth", linkRel)
			}
			nextTarget, rerr := root.Readlink(cur)
			if rerr != nil {
				return rerr
			}
			if nextTarget == "" || filepath.IsAbs(nextTarget) || strings.HasPrefix(nextTarget, "/") || strings.HasPrefix(nextTarget, "\\") {
				return fmt.Errorf("symlink %q resolves to absolute target %q", linkRel, nextTarget)
			}
			stack = stack[:len(stack)-1]
			nextParts := strings.Split(filepath.ToSlash(nextTarget), "/")
			queue = append(nextParts, queue...)
		} else if lerr != nil && !errors.Is(lerr, os.ErrNotExist) {
			return lerr
		}
	}
	return nil
}

func verifySnapshotSymlinks(root *os.Root, dirFD *os.File, relDir string) error {
	if _, err := dirFD.Seek(0, io.SeekStart); err != nil {
		return err
	}
	entries, err := dirFD.ReadDir(-1)
	if err != nil {
		return err
	}
	for _, e := range entries {
		childRel := e.Name()
		if relDir != "" {
			childRel = filepath.Join(relDir, e.Name())
		}
		info, lerr := root.Lstat(childRel)
		if lerr != nil {
			return lerr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			if verr := resolveSymlinkInRoot(root, childRel); verr != nil {
				return verr
			}
			continue
		}
		if info.IsDir() {
			subFD, oerr := root.Open(childRel)
			if oerr != nil {
				return oerr
			}
			subErr := verifySnapshotSymlinks(root, subFD, childRel)
			_ = subFD.Close()
			if subErr != nil {
				return subErr
			}
		}
	}
	return nil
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
	if filepath.IsAbs(linkTarget) || strings.HasPrefix(linkTarget, "/") || strings.HasPrefix(linkTarget, "\\") {
		return fmt.Errorf("symlink %q points to absolute path %q outside snapshot", relPath, linkTarget)
	}
	resolved := filepath.Clean(filepath.Join(filepath.Dir(relPath), linkTarget))
	if filepath.IsAbs(resolved) || resolved == ".." || strings.HasPrefix(resolved, ".."+string(filepath.Separator)) {
		return fmt.Errorf("symlink %q -> %q escapes snapshot root", relPath, linkTarget)
	}
	return nil
}

func exportGitArchiveNoEscape(ctx context.Context, repoRoot string, root *os.Root) error {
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
			if err := f.Chmod(mode &^ 0o222); err != nil {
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

func copyDirNoEscape(srcRoot string, root *os.Root) error {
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
			if err := out.Chmod(mode &^ 0o222); err != nil {
				out.Close()
				return err
			}
			return out.Close()
		default:
			return fmt.Errorf("unsupported file type for %q", rel)
		}
	})
}

// makeTreeReadOnlyByHandle clears write bits strictly through open file
// descriptors rooted at snapRoot, never following or chmodding symlinks.
func makeTreeReadOnlyByHandle(root *os.Root, dirFD *os.File, relDir string) error {
	if _, err := dirFD.Seek(0, io.SeekStart); err != nil {
		return err
	}
	entries, err := dirFD.ReadDir(-1)
	if err != nil {
		return err
	}
	for _, e := range entries {
		childRel := e.Name()
		if relDir != "" {
			childRel = filepath.Join(relDir, e.Name())
		}
		info, lerr := root.Lstat(childRel)
		if lerr != nil {
			return lerr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if info.IsDir() {
			subFD, oerr := root.Open(childRel)
			if oerr != nil {
				return oerr
			}
			subInfo, serr := subFD.Stat()
			if serr != nil {
				_ = subFD.Close()
				return serr
			}
			if !subInfo.IsDir() || !os.SameFile(info, subInfo) {
				_ = subFD.Close()
				return fmt.Errorf("snapshot directory %q changed during read-only setup", childRel)
			}
			if rerr := makeTreeReadOnlyByHandle(root, subFD, childRel); rerr != nil {
				_ = subFD.Close()
				return rerr
			}
			_ = subFD.Close()
			continue
		}
		if info.Mode().IsRegular() {
			f, oerr := root.Open(childRel)
			if oerr != nil {
				return oerr
			}
			fi, serr := f.Stat()
			if serr != nil {
				_ = f.Close()
				return serr
			}
			if !fi.Mode().IsRegular() || !os.SameFile(info, fi) {
				_ = f.Close()
				return fmt.Errorf("snapshot file %q changed during read-only setup", childRel)
			}
			cerr := f.Chmod(fi.Mode().Perm() &^ 0o222)
			_ = f.Close()
			if cerr != nil {
				return cerr
			}
		}
	}
	di, serr := dirFD.Stat()
	if serr != nil {
		return serr
	}
	return dirFD.Chmod(di.Mode().Perm() &^ 0o222)
}

// removeRootContentsByHandle empties dirFD bottom-up through open directory
// handles. Only directories are chmodded to 0700 via their open FD; regular
// files and symlinks are unlinked directly without chmod so external hardlinks
// created during execution never have their permissions altered.
func removeRootContentsByHandle(root *os.Root, dirFD *os.File, relDir string) error {
	if _, err := dirFD.Seek(0, io.SeekStart); err != nil {
		return err
	}
	entries, err := dirFD.ReadDir(-1)
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		childRel := e.Name()
		if relDir != "" {
			childRel = filepath.Join(relDir, e.Name())
		}
		info, lerr := root.Lstat(childRel)
		if lerr != nil {
			errs = append(errs, lerr)
			continue
		}
		if info.Mode()&os.ModeSymlink == 0 && info.IsDir() {
			subFD, oerr := root.Open(childRel)
			if oerr != nil {
				errs = append(errs, oerr)
				continue
			}
			subInfo, serr := subFD.Stat()
			if serr != nil || !subInfo.IsDir() || !os.SameFile(info, subInfo) {
				_ = subFD.Close()
				if serr == nil {
					serr = fmt.Errorf("directory %q changed during cleanup", childRel)
				}
				errs = append(errs, serr)
				continue
			}
			if cerr := subFD.Chmod(0o700); cerr != nil {
				_ = subFD.Close()
				errs = append(errs, cerr)
				continue
			}
			if rerr := removeRootContentsByHandle(root, subFD, childRel); rerr != nil {
				errs = append(errs, rerr)
			}
			_ = subFD.Close()
			if uerr := root.Remove(childRel); uerr != nil {
				errs = append(errs, uerr)
			}
			continue
		}
		if uerr := root.Remove(childRel); uerr != nil {
			errs = append(errs, uerr)
		}
	}
	return errors.Join(errs...)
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
	if len(op.Resources) == 0 && len(t.ProjectResources) > 0 {
		op.Resources = t.ProjectResources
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

type provisionedResource struct {
	ID            string   `json:"id"`
	Kind          string   `json:"kind"`
	Name          string   `json:"name"`
	Path          string   `json:"path"`
	RepoURL       string   `json:"repoUrl,omitempty"`
	BaseBranch    string   `json:"baseBranch,omitempty"`
	Branch        string   `json:"branch,omitempty"`
	SparsePaths   []string `json:"sparsePaths,omitempty"`
	ExecutionMode string   `json:"executionMode,omitempty"`
	IsPrimary     bool     `json:"isPrimary,omitempty"`
}

type workspaceManifest struct {
	TaskName      string                `json:"taskName"`
	WorkspacePath string                `json:"workspacePath"`
	ExecutionMode string                `json:"executionMode"`
	Resources     []provisionedResource `json:"resources"`
}

// workspaceResult is what a provision reports to the engine.
type workspaceResult struct {
	Path          string                `json:"path"`
	Branch        string                `json:"branch,omitempty"`
	Base          string                `json:"base,omitempty"`
	Git           bool                  `json:"git,omitempty"`
	ExecutionMode string                `json:"executionMode,omitempty"`
	ManifestPath  string                `json:"manifestPath,omitempty"`
	Resources     []provisionedResource `json:"resources,omitempty"`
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

func safeSubDir(parent, name string) (string, error) {
	clean := safeName(name)
	if clean == "" || clean == "." || clean == ".." {
		return "", fmt.Errorf("invalid directory name %q", name)
	}
	target := filepath.Join(parent, clean)
	rel, err := filepath.Rel(parent, target)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || strings.ContainsRune(rel, filepath.Separator) {
		return "", fmt.Errorf("directory name %q escapes parent", name)
	}
	return target, nil
}

func validateInPlaceDir(raw string) (string, error) {
	expanded := strings.TrimSpace(expandHome(raw))
	if expanded == "" {
		return "", fmt.Errorf("in_place mode requires a local directory path")
	}
	absPath, err := filepath.Abs(expanded)
	if err != nil {
		return "", fmt.Errorf("resolve local directory %q: %w", raw, err)
	}
	if filepath.Dir(absPath) == absPath {
		return "", fmt.Errorf("in_place mode refuses filesystem root %q", absPath)
	}
	fi, err := os.Stat(absPath)
	if err != nil {
		return "", fmt.Errorf("local directory %q: %w", absPath, err)
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("%q is not a directory", absPath)
	}
	return absPath, nil
}

func applySparseCheckout(ctx context.Context, dir string, rawPaths []string) error {
	if len(rawPaths) == 0 {
		return nil
	}
	sparse, err := models.NormalizeSparsePaths(rawPaths)
	if err != nil {
		return fmt.Errorf("sparse paths: %w", err)
	}
	if len(sparse) == 0 {
		return nil
	}
	if _, err := git(ctx, dir, "sparse-checkout", "init", "--cone"); err != nil {
		return fmt.Errorf("sparse-checkout init: %w", err)
	}
	args := append([]string{"sparse-checkout", "set", "--"}, sparse...)
	if _, err := git(ctx, dir, args...); err != nil {
		return fmt.Errorf("sparse-checkout set: %w", err)
	}
	return nil
}

func provisionWorktree(ctx context.Context, repoRoot, dir, branch, baseBranch string, sparsePaths []string) (string, error) {
	if _, err := git(ctx, repoRoot, "rev-parse", "--git-dir"); err != nil {
		return "", fmt.Errorf("%s is not a git repository", repoRoot)
	}
	if baseBranch == "" {
		baseBranch = defaultBranch(ctx, repoRoot)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
			return "", err
		}
		// The branch can exist from an earlier workspace of the same task.
		if _, err := git(ctx, repoRoot, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
			if _, err := git(ctx, repoRoot, "worktree", "add", dir, branch); err != nil {
				return "", err
			}
		} else {
			if _, err := git(ctx, repoRoot, "worktree", "add", "--no-track", "-b", branch, dir, startPoint(ctx, repoRoot, baseBranch)); err != nil {
				return "", err
			}
		}
	}
	if err := applySparseCheckout(ctx, dir, sparsePaths); err != nil {
		return "", err
	}
	return baseBranch, nil
}

func writeWorkspaceManifest(base, taskName string, m workspaceManifest) (string, error) {
	metaDir, err := safeSubDir(filepath.Join(base, ".meta"), taskName)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(metaDir, 0o700); err != nil {
		return "", fmt.Errorf("create workspace meta dir: %w", err)
	}
	manifestPath := filepath.Join(metaDir, "resources.json")
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return "", err
	}
	data = append(data, '\n')
	if err := os.WriteFile(manifestPath, data, 0o600); err != nil {
		return "", fmt.Errorf("write resources manifest: %w", err)
	}
	return manifestPath, nil
}

// provisionWorkspace creates the working directory of a task. With a
// repository it is a git worktree on a branch of its own (with optional cone
// sparse-checkout), or the local directory directly in in_place mode; without
// one it is an empty directory. A directory that exists is used again, so that
// a task keeps its work across runs.
func provisionWorkspace(ctx context.Context, op *models.WorkspaceOp) (*workspaceResult, error) {
	base, err := workspaceBase()
	if err != nil {
		return nil, err
	}
	name := safeName(op.Name)
	if name == "" {
		return nil, fmt.Errorf("the workspace has no name")
	}
	mode := op.ExecutionMode
	if mode == "" {
		mode = models.ExecutionModeWorktree
	}
	origRoot := strings.TrimSpace(expandHome(op.Root))
	origURL := strings.TrimSpace(op.URL)

	var res *workspaceResult
	switch mode {
	case models.ExecutionModeInPlace:
		if origRoot == "" {
			return nil, fmt.Errorf("in_place execution mode is only supported for local_directory resources")
		}
		absPath, err := validateInPlaceDir(origRoot)
		if err != nil {
			return nil, err
		}
		isGit := false
		curBranch := ""
		baseBranch := op.Base
		if _, gerr := git(ctx, absPath, "rev-parse", "--git-dir"); gerr == nil {
			isGit = true
			if b, berr := git(ctx, absPath, "rev-parse", "--abbrev-ref", "HEAD"); berr == nil && b != "HEAD" {
				curBranch = b
			}
			if baseBranch == "" {
				baseBranch = defaultBranch(ctx, absPath)
			}
		}
		res = &workspaceResult{
			Path:          absPath,
			Branch:        curBranch,
			Base:          baseBranch,
			Git:           isGit,
			ExecutionMode: models.ExecutionModeInPlace,
		}
	case models.ExecutionModeWorktree:
		root := origRoot
		if root == "" && origURL != "" {
			cloned, err := ensureClone(ctx, base, origURL)
			if err != nil {
				return nil, err
			}
			root = cloned
		}
		if root == "" {
			dir := filepath.Join(base, "scratch", name)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, err
			}
			res = &workspaceResult{Path: dir, ExecutionMode: models.ExecutionModeWorktree}
		} else {
			dir := filepath.Join(base, safeName(filepath.Base(root)), name)
			baseBranch, err := provisionWorktree(ctx, root, dir, op.Branch, op.Base, op.SparsePaths)
			if err != nil {
				return nil, err
			}
			res = &workspaceResult{
				Path:          dir,
				Branch:        op.Branch,
				Base:          baseBranch,
				Git:           true,
				ExecutionMode: models.ExecutionModeWorktree,
			}
		}
	default:
		return nil, fmt.Errorf("unsupported execution mode %q", mode)
	}

	// Build resolved resources list and provision any secondary resources outside
	// the primary working tree.
	manifestResources, err := provisionSecondaryResources(ctx, base, name, op, origRoot, origURL, res)
	if err != nil {
		return nil, err
	}
	res.Resources = manifestResources
	if len(manifestResources) > 0 {
		manifestPath, err := writeWorkspaceManifest(base, name, workspaceManifest{
			TaskName:      name,
			WorkspacePath: res.Path,
			ExecutionMode: res.ExecutionMode,
			Resources:     manifestResources,
		})
		if err != nil {
			return nil, err
		}
		res.ManifestPath = manifestPath
	}
	return res, nil
}

func provisionSecondaryResources(
	ctx context.Context,
	base, taskName string,
	op *models.WorkspaceOp,
	origRoot, origURL string,
	primaryRes *workspaceResult,
) ([]provisionedResource, error) {
	if len(op.Resources) == 0 {
		if origRoot == "" && origURL == "" {
			return nil, nil
		}
		kind := models.ResourceKindGitRepo
		if origRoot != "" {
			kind = models.ResourceKindLocalDirectory
		}
		return []provisionedResource{{
			ID:            "primary",
			Kind:          kind,
			Name:          "primary",
			Path:          primaryRes.Path,
			RepoURL:       origURL,
			BaseBranch:    primaryRes.Base,
			Branch:        primaryRes.Branch,
			SparsePaths:   op.SparsePaths,
			ExecutionMode: primaryRes.ExecutionMode,
			IsPrimary:     true,
		}}, nil
	}

	primaryIdx := -1
	absOrigRoot := ""
	if origRoot != "" {
		if a, err := filepath.Abs(origRoot); err == nil {
			absOrigRoot = a
		}
	}
	for i, r := range op.Resources {
		if r.Kind == models.ResourceKindLocalDirectory && absOrigRoot != "" {
			if a, err := filepath.Abs(expandHome(r.LocalPath)); err == nil && a == absOrigRoot {
				if r.IsPrimary || primaryIdx == -1 {
					primaryIdx = i
				}
			}
		} else if r.Kind == models.ResourceKindGitRepo && origRoot == "" && origURL != "" && r.RepoURL == origURL {
			if r.IsPrimary || primaryIdx == -1 {
				primaryIdx = i
			}
		}
	}

	out := make([]provisionedResource, 0, len(op.Resources))
	if primaryIdx >= 0 {
		p := op.Resources[primaryIdx]
		out = append(out, provisionedResource{
			ID:            p.ID,
			Kind:          p.Kind,
			Name:          p.Name,
			Path:          primaryRes.Path,
			RepoURL:       p.RepoURL,
			BaseBranch:    primaryRes.Base,
			Branch:        primaryRes.Branch,
			SparsePaths:   p.SparsePaths,
			ExecutionMode: primaryRes.ExecutionMode,
			IsPrimary:     true,
		})
	}

	secTaskDir, err := safeSubDir(filepath.Join(base, ".secondary"), taskName)
	if err != nil {
		return nil, err
	}
	usedSlugs := map[string]bool{}
	nextSlug := func(r models.WorkspaceResource, idx int) string {
		slug := safeName(r.Name)
		if slug == "" {
			slug = safeName(r.ID)
		}
		if slug == "" {
			slug = fmt.Sprintf("resource-%d", idx)
		}
		if usedSlugs[slug] {
			suffix := safeName(r.ID)
			if suffix == "" {
				suffix = fmt.Sprintf("%d", idx)
			}
			slug = slug + "-" + suffix
		}
		usedSlugs[slug] = true
		return slug
	}

	secBranch := op.Branch
	if secBranch == "" {
		secBranch = "cotask/" + strings.ToLower(taskName)
	}

	for i, r := range op.Resources {
		if i == primaryIdx {
			continue
		}
		switch r.Kind {
		case models.ResourceKindGitRepo:
			if strings.TrimSpace(r.RepoURL) == "" {
				continue
			}
			secRoot, err := ensureClone(ctx, base, r.RepoURL)
			if err != nil {
				return nil, fmt.Errorf("secondary resource %q: %w", r.Name, err)
			}
			secDir, err := safeSubDir(secTaskDir, nextSlug(r, i))
			if err != nil {
				return nil, err
			}
			secBase, err := provisionWorktree(ctx, secRoot, secDir, secBranch, r.BaseBranch, r.SparsePaths)
			if err != nil {
				return nil, fmt.Errorf("secondary resource %q: %w", r.Name, err)
			}
			out = append(out, provisionedResource{
				ID:            r.ID,
				Kind:          r.Kind,
				Name:          r.Name,
				Path:          secDir,
				RepoURL:       r.RepoURL,
				BaseBranch:    secBase,
				Branch:        secBranch,
				SparsePaths:   r.SparsePaths,
				ExecutionMode: models.ExecutionModeWorktree,
				IsPrimary:     false,
			})
		case models.ResourceKindLocalDirectory:
			if strings.TrimSpace(r.LocalPath) == "" {
				continue
			}
			absSec, err := validateInPlaceDir(r.LocalPath)
			if err != nil {
				return nil, fmt.Errorf("secondary local resource %q: %w", r.Name, err)
			}
			secMode := r.ExecutionMode
			if secMode == "" {
				secMode = models.ExecutionModeWorktree
			}
			if secMode == models.ExecutionModeInPlace {
				out = append(out, provisionedResource{
					ID:            r.ID,
					Kind:          r.Kind,
					Name:          r.Name,
					Path:          absSec,
					BaseBranch:    r.BaseBranch,
					SparsePaths:   r.SparsePaths,
					ExecutionMode: models.ExecutionModeInPlace,
					IsPrimary:     false,
				})
			} else {
				secDir, err := safeSubDir(secTaskDir, nextSlug(r, i))
				if err != nil {
					return nil, err
				}
				secBase, err := provisionWorktree(ctx, absSec, secDir, secBranch, r.BaseBranch, r.SparsePaths)
				if err != nil {
					return nil, fmt.Errorf("secondary local resource %q: %w", r.Name, err)
				}
				out = append(out, provisionedResource{
					ID:            r.ID,
					Kind:          r.Kind,
					Name:          r.Name,
					Path:          secDir,
					BaseBranch:    secBase,
					Branch:        secBranch,
					SparsePaths:   r.SparsePaths,
					ExecutionMode: models.ExecutionModeWorktree,
					IsPrimary:     false,
				})
			}
		}
	}
	return out, nil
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

func cleanupTaskMetaAndSecondary(ctx context.Context, base, taskName string) {
	if strings.TrimSpace(taskName) == "" {
		return
	}
	if secDir, err := safeSubDir(filepath.Join(base, ".secondary"), taskName); err == nil {
		if entries, rerr := os.ReadDir(secDir); rerr == nil {
			for _, e := range entries {
				sub := filepath.Join(secDir, e.Name())
				if common, gerr := git(ctx, sub, "rev-parse", "--path-format=absolute", "--git-common-dir"); gerr == nil && common != "" {
					_, _ = git(ctx, common, "worktree", "remove", "--force", sub)
				}
			}
		}
		_ = os.RemoveAll(secDir)
	}
	if metaDir, err := safeSubDir(filepath.Join(base, ".meta"), taskName); err == nil {
		_ = os.RemoveAll(metaDir)
	}
}

// cleanupWorkspace removes the working directory of a task. For in_place mode
// it is a strict no-op on op.Path (never deleting files or running git worktree
// remove against it), cleaning only daemon-owned .meta and .secondary dirs.
func cleanupWorkspace(ctx context.Context, op *models.WorkspaceOp) error {
	base, err := workspaceBase()
	if err != nil {
		return err
	}
	cleanupTaskMetaAndSecondary(ctx, base, op.Name)
	if op.ExecutionMode == models.ExecutionModeInPlace {
		return nil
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
