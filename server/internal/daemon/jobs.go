package daemon

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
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
	var execScratchRoot *os.Root
	var execScratchBase string
	var execScratchID *dirIdentity
	defer func() {
		if execScratchRoot != nil {
			defer execScratchRoot.Close()
			if execScratchID != nil {
				_ = removeVerifiedRelWithID(context.Background(), execScratchRoot, execScratchBase, execScratchID, nil)
			}
		}
	}()
	if t.Scratch || workDir == "" {
		tmpBase := os.TempDir()
		if canon, cerr := filepath.EvalSymlinks(tmpBase); cerr == nil {
			tmpBase = filepath.Clean(canon)
		} else if abs, aerr := filepath.Abs(tmpBase); aerr == nil {
			tmpBase = filepath.Clean(abs)
		}
		tmpRoot, rerr := os.OpenRoot(tmpBase)
		if rerr != nil {
			d.finishJob(t.ID, "", "", fmt.Errorf("open scratch root: %w", rerr))
			return
		}
		var rnd [8]byte
		if _, err := rand.Read(rnd[:]); err != nil {
			_ = tmpRoot.Close()
			d.finishJob(t.ID, "", "", fmt.Errorf("create scratch directory: %w", err))
			return
		}
		dirSeg := "cotask-exec-" + hex.EncodeToString(rnd[:])
		dirID, merr := mkdirExclusiveNoFollow(tmpRoot, 0o700, dirSeg)
		if merr != nil {
			_ = tmpRoot.Close()
			d.finishJob(t.ID, "", "", fmt.Errorf("create scratch directory: %w", merr))
			return
		}
		execScratchRoot = tmpRoot
		execScratchBase = tmpBase
		execScratchID = dirID
		workDir = filepath.Join(tmpBase, dirSeg)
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
		d.logger.Printf("task %s: start rejected: %v", t.ID, err)
		return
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
	StorageKey    string                `json:"storageKey,omitempty"`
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

// canonicalWorkspaceBase ensures the daemon workspace root exists, is a real
// directory (never a symlink), and returns its symlink-resolved canonical path.
func canonicalWorkspaceBase() (string, error) {
	base, err := workspaceBase()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		return "", fmt.Errorf("prepare workspace base: %w", err)
	}
	fi, err := os.Lstat(base)
	if err != nil {
		return "", fmt.Errorf("stat workspace base: %w", err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return "", fmt.Errorf("workspace base must be a real directory")
	}
	canon, err := filepath.EvalSymlinks(base)
	if err != nil {
		return "", fmt.Errorf("resolve workspace base: %w", err)
	}
	return filepath.Clean(canon), nil
}

var (
	repoLocks  sync.Map // canonRepoRoot -> *sync.Mutex
	allocLocks sync.Map // storageKey -> *sync.Mutex
)

func lockRepo(repoRoot string) func() {
	key := filepath.Clean(repoRoot)
	if resolved, err := filepath.EvalSymlinks(repoRoot); err == nil {
		key = filepath.Clean(resolved)
	} else if abs, err := filepath.Abs(repoRoot); err == nil {
		key = filepath.Clean(abs)
	}
	v, _ := repoLocks.LoadOrStore(key, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func lockAlloc(storageKey string) func() {
	v, _ := allocLocks.LoadOrStore(storageKey, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func existingAncestors(p string) []os.FileInfo {
	p = filepath.Clean(p)
	if p == "" {
		return nil
	}
	var out []os.FileInfo
	cur := p
	for {
		if fi, err := os.Stat(cur); err == nil {
			out = append(out, fi)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return out
}

// pathsOverlap reports whether two paths are identical or one is an ancestor
// of the other in either direction, checking both lexical relationships and
// OS file identity (os.SameFile) across all existing ancestors. This catches
// case-insensitive filesystem aliases (e.g. Storage vs storage/child on APFS),
// firmlinks, and symlink aliases.
func pathsOverlap(a, b string) bool {
	a = filepath.Clean(a)
	b = filepath.Clean(b)
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	if rel, err := filepath.Rel(a, b); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return true
	}
	if rel, err := filepath.Rel(b, a); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return true
	}
	if fiA, err := os.Stat(a); err == nil {
		for _, ancB := range existingAncestors(b) {
			if os.SameFile(fiA, ancB) {
				return true
			}
		}
	}
	if fiB, err := os.Stat(b); err == nil {
		for _, ancA := range existingAncestors(a) {
			if os.SameFile(fiB, ancA) {
				return true
			}
		}
	}
	return false
}

func isFilesystemRoot(p string) bool {
	p = filepath.Clean(p)
	if filepath.Dir(p) == p {
		return true
	}
	if vol := filepath.VolumeName(p); vol != "" && (p == vol || p == vol+string(filepath.Separator)) {
		return true
	}
	if fi, err := os.Stat(p); err == nil {
		if rootFI, rerr := os.Stat(string(filepath.Separator)); rerr == nil && os.SameFile(fi, rootFI) {
			return true
		}
	}
	return false
}

// validateInPlaceDir strictly validates a local directory for in_place use:
// native absolute path, symlink-resolved real directory, non-root canonical
// path, and (when rejectOverlap is true) zero canonical overlap in either
// direction with daemon workspace storage. Error messages omit raw local paths.
func validateInPlaceDir(raw, canonBase string, rejectOverlap bool) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("in_place mode requires a local directory path")
	}
	if !filepath.IsAbs(trimmed) {
		return "", fmt.Errorf("in_place mode requires a native absolute local directory path")
	}
	resolved, err := filepath.EvalSymlinks(trimmed)
	if err != nil {
		return "", fmt.Errorf("in_place local directory does not exist or cannot be resolved")
	}
	resolved = filepath.Clean(resolved)
	if isFilesystemRoot(resolved) {
		return "", fmt.Errorf("in_place mode refuses filesystem root")
	}
	fi, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("in_place local directory cannot be accessed")
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("in_place local path is not a directory")
	}
	if rejectOverlap && canonBase != "" && pathsOverlap(resolved, canonBase) {
		return "", fmt.Errorf("in_place local directory must not overlap daemon workspace storage")
	}
	return resolved, nil
}

func validDirSegment(part string) error {
	if part == "" || part == "." || part == ".." || strings.ContainsAny(part, "/\\\x00") {
		return fmt.Errorf("invalid directory segment %q", part)
	}
	return nil
}

// ensureNoFollowSubDir verifies every component along parts inside root is a
// real non-symlink directory, creating missing shared parent components and
// handling concurrent EEXIST by re-verifying the entry via anchored root.Lstat.
func ensureNoFollowSubDir(root *os.Root, perm os.FileMode, parts ...string) (createdLeaf bool, err error) {
	cur := ""
	for i, part := range parts {
		if err := validDirSegment(part); err != nil {
			return false, err
		}
		if cur == "" {
			cur = part
		} else {
			cur = cur + "/" + part
		}
		fi, lerr := root.Lstat(cur)
		if os.IsNotExist(lerr) {
			merr := root.Mkdir(cur, perm)
			if merr != nil && !errors.Is(merr, os.ErrExist) {
				return false, merr
			}
			if merr == nil && i == len(parts)-1 {
				createdLeaf = true
			}
			fi, lerr = root.Lstat(cur)
			if lerr != nil {
				return false, lerr
			}
		} else if lerr != nil {
			return false, lerr
		}
		if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			return false, fmt.Errorf("refusing symlinked or non-directory daemon path segment %q", part)
		}
	}
	return createdLeaf, nil
}

// verifyNoFollowExistingDir checks every path segment under root via Lstat.
// Returns (false, nil) if any segment does not exist, (false, err) if any
// segment is a symlink or non-directory, and (true, nil) if all segments are
// real directories.
func verifyNoFollowExistingDir(root *os.Root, parts ...string) (bool, error) {
	cur := ""
	for _, part := range parts {
		if err := validDirSegment(part); err != nil {
			return false, err
		}
		if cur == "" {
			cur = part
		} else {
			cur = cur + "/" + part
		}
		fi, err := root.Lstat(cur)
		if os.IsNotExist(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			return false, fmt.Errorf("refusing symlinked or non-directory daemon path segment %q", part)
		}
	}
	return true, nil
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

// branchCheckedOutElsewhere reports whether branch is currently checked out by
// a different worktree of repoRoot.
func branchCheckedOutElsewhere(ctx context.Context, repoRoot, branch, targetDir string) bool {
	if branch == "" {
		return false
	}
	out, err := git(ctx, repoRoot, "worktree", "list", "--porcelain")
	if err != nil {
		return false
	}
	wantRef := "refs/heads/" + branch
	targetClean := filepath.Clean(targetDir)
	if canon, err := filepath.EvalSymlinks(targetDir); err == nil {
		targetClean = filepath.Clean(canon)
	}
	var curPath string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if p, ok := strings.CutPrefix(line, "worktree "); ok {
			curPath = filepath.Clean(p)
			if canon, err := filepath.EvalSymlinks(curPath); err == nil {
				curPath = filepath.Clean(canon)
			}
			continue
		}
		if ref, ok := strings.CutPrefix(line, "branch "); ok && ref == wantRef {
			if curPath != "" && curPath != targetClean {
				return true
			}
		}
	}
	return false
}

func shortKeySuffix(key string) string {
	s := strings.ToLower(safeName(key))
	if len(s) > 10 {
		s = s[len(s)-10:]
	}
	s = strings.Trim(s, "-.")
	if s == "" {
		return "ws"
	}
	return s
}

// fileIdentityFunc allows tests to exercise the non-Unix fail-closed path when
// OS file identity is unavailable.
var fileIdentityFunc = fileIdentity

// dirIdentity records the relative path, OS file identity (Dev, Ino), and any
// active staging paths (.trash/op-<rand>/target) of a daemon-created entry so
// cleanup verifies identity after atomic staging, resumes interrupted staged
// removals on retry, and quarantines replacements without deleting them.
type dirIdentity struct {
	Rel         string `json:"rel"`
	Dev         uint64 `json:"dev"`
	Ino         uint64 `json:"ino"`
	StagedOpRel string `json:"stagedOpRel,omitempty"`
	StagedRel   string `json:"stagedRel,omitempty"`
}

func extractFileIdentity(fi os.FileInfo) (uint64, uint64, error) {
	dev, ino, ok := fileIdentityFunc(fi)
	if !ok || dev == 0 || ino == 0 {
		return 0, 0, fmt.Errorf("OS file identity unavailable or incomplete")
	}
	return dev, ino, nil
}

func validIdentityPair(dev, ino uint64) bool {
	return dev != 0 && ino != 0
}

func captureDirIdentity(root *os.Root, rel string) (*dirIdentity, error) {
	fi, err := root.Lstat(rel)
	if err != nil {
		return nil, err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return nil, fmt.Errorf("refusing symlinked or non-directory path %q", rel)
	}
	dev, ino, err := extractFileIdentity(fi)
	if err != nil {
		return nil, fmt.Errorf("capture directory identity %q: %w", rel, err)
	}
	return &dirIdentity{Rel: rel, Dev: dev, Ino: ino}, nil
}

func captureFileIdentity(root *os.Root, rel string) (*dirIdentity, error) {
	fi, err := root.Lstat(rel)
	if err != nil {
		return nil, err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("refusing symlinked or non-regular file %q", rel)
	}
	dev, ino, err := extractFileIdentity(fi)
	if err != nil {
		return nil, fmt.Errorf("capture file identity %q: %w", rel, err)
	}
	return &dirIdentity{Rel: rel, Dev: dev, Ino: ino}, nil
}

// mkdirExclusiveNoFollow verifies every parent component under root is a real
// non-symlink directory, creates the final leaf exclusively via root.Mkdir
// (always failing closed on any pre-existing directory or symlink), and returns
// its captured (Dev, Ino) identity.
func mkdirExclusiveNoFollow(root *os.Root, perm os.FileMode, parts ...string) (*dirIdentity, error) {
	if len(parts) == 0 {
		return nil, fmt.Errorf("empty daemon path")
	}
	if len(parts) > 1 {
		if _, err := ensureNoFollowSubDir(root, 0o755, parts[:len(parts)-1]...); err != nil {
			return nil, err
		}
	}
	leaf := parts[len(parts)-1]
	if err := validDirSegment(leaf); err != nil {
		return nil, err
	}
	rel := strings.Join(parts, "/")
	if err := root.Mkdir(rel, perm); err != nil {
		return nil, fmt.Errorf("refusing pre-existing or inaccessible daemon directory %q: %w", rel, err)
	}
	return captureDirIdentity(root, rel)
}

type secondaryWorktreeRecord struct {
	RepoRoot  string       `json:"repoRoot"`
	Dir       dirIdentity  `json:"dir"`
	Container *dirIdentity `json:"container,omitempty"`
	Marker    *dirIdentity `json:"marker,omitempty"`
}

type worktreeOwnerMarker struct {
	StorageKey string `json:"storageKey"`
	TaskID     string `json:"taskId"`
	Nonce      string `json:"nonce"`
}

type pendingWorktreeRecord struct {
	RepoRoot         string       `json:"repoRoot"`
	Container        *dirIdentity `json:"container,omitempty"`
	Marker           *dirIdentity `json:"marker,omitempty"`
	Nonce            string       `json:"nonce,omitempty"`
	Rel              string       `json:"rel"`
	AbsPath          string       `json:"absPath"`
	Branch           string       `json:"branch"`
	Primary          bool         `json:"primary,omitempty"`
	Worktree         *dirIdentity `json:"worktree,omitempty"`
	StagedAsEmptyDir bool         `json:"stagedAsEmptyDir,omitempty"`
	CheckoutCleaned  bool         `json:"checkoutCleaned,omitempty"`
}

type allocationLedger struct {
	StorageKey         string                    `json:"storageKey"`
	TaskID             string                    `json:"taskId"`
	ExecutionMode      string                    `json:"executionMode,omitempty"`
	PrimaryRepoRoot    string                    `json:"primaryRepoRoot,omitempty"`
	PrimaryWorktree    *dirIdentity              `json:"primaryWorktree,omitempty"`
	PrimaryContainer   *dirIdentity              `json:"primaryContainer,omitempty"`
	PrimaryMarker      *dirIdentity              `json:"primaryMarker,omitempty"`
	Scratch            *dirIdentity              `json:"scratch,omitempty"`
	Secondary          *dirIdentity              `json:"secondary,omitempty"`
	SecondaryWorktrees []secondaryWorktreeRecord `json:"secondaryWorktrees,omitempty"`
	PendingWorktrees   []pendingWorktreeRecord   `json:"pendingWorktrees,omitempty"`
	Meta               *dirIdentity              `json:"meta,omitempty"`
	MetaFile           *dirIdentity              `json:"metaFile,omitempty"`
}

func allocationRel(storageKey string) string {
	return ".allocations/" + storageKey + ".json"
}

func tombstoneRel(storageKey string) string {
	return ".allocations/" + storageKey + ".tombstone"
}

// writeAtomicRootFile writes data to a unique O_CREATE|O_EXCL temp file inside
// root, fsyncs and closes it, and atomically renames it into rel so crashes
// never leave a truncated or partially written ledger or tombstone.
func writeAtomicRootFile(root *os.Root, rel string, data []byte, perm os.FileMode) error {
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return err
	}
	tmpRel := rel + ".tmp-" + hex.EncodeToString(rnd[:])
	f, err := root.OpenFile(tmpRel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	if _, werr := f.Write(data); werr != nil {
		_ = f.Close()
		_ = root.Remove(tmpRel)
		return werr
	}
	if serr := f.Sync(); serr != nil {
		_ = f.Close()
		_ = root.Remove(tmpRel)
		return serr
	}
	if cerr := f.Close(); cerr != nil {
		_ = root.Remove(tmpRel)
		return cerr
	}
	if rerr := root.Rename(tmpRel, rel); rerr != nil {
		_ = root.Remove(tmpRel)
		return rerr
	}
	return nil
}

// decodeStrictSingleJSON decodes exactly one JSON object with DisallowUnknownFields
// and rejects any trailing non-whitespace tokens or additional JSON objects.
func decodeStrictSingleJSON(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("unexpected trailing JSON value")
		}
		return fmt.Errorf("trailing data after JSON object: %w", err)
	}
	return nil
}

func readAllocationLedger(root *os.Root, storageKey string) (*allocationLedger, bool, error) {
	if err := validDirSegment(storageKey); err != nil {
		return nil, false, err
	}
	ok, err := verifyNoFollowExistingDir(root, ".allocations")
	if err != nil || !ok {
		return nil, false, err
	}
	rel := allocationRel(storageKey)
	fi, lerr := root.Lstat(rel)
	if os.IsNotExist(lerr) {
		return nil, false, nil
	}
	if lerr != nil {
		return nil, false, lerr
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil, false, fmt.Errorf("refusing symlinked or invalid allocation ledger")
	}
	f, err := root.Open(rel)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	data, err := readBoundedFile(f, maxLedgerFileBytes)
	if err != nil {
		return nil, false, fmt.Errorf("read allocation ledger: %w", err)
	}
	var rec allocationLedger
	if err := decodeStrictSingleJSON(data, &rec); err != nil {
		return nil, false, fmt.Errorf("decode allocation ledger: %w", err)
	}
	return &rec, true, nil
}

func writeAllocationLedgerWithLimit(root *os.Root, storageKey string, rec *allocationLedger, maxBytes int) error {
	if err := validDirSegment(storageKey); err != nil {
		return err
	}
	if _, err := ensureNoFollowSubDir(root, 0o700, ".allocations"); err != nil {
		return fmt.Errorf("prepare allocations dir: %w", err)
	}
	rel := allocationRel(storageKey)
	if fi, lerr := root.Lstat(rel); lerr == nil && (fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular()) {
		return fmt.Errorf("refusing symlinked allocation ledger")
	}
	// Encode compactly so ledgers avoid pretty-print indentation bloat and stay
	// well within bounded recovery budgets during cleanup transitions.
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if len(data) > maxBytes {
		return fmt.Errorf("allocation ledger exceeds maximum size of %d bytes", maxBytes)
	}
	if err := writeAtomicRootFile(root, rel, data, 0o600); err != nil {
		return fmt.Errorf("write allocation ledger: %w", err)
	}
	return nil
}

// writeAllocationLedger persists a new or growing allocation ledger under the
// admission cap (maxLedgerAdmissionBytes), reserving maxLedgerCleanupReserveBytes
// below maxLedgerFileBytes so every admitted allocation always has headroom for
// cleanup staging transitions and phase flags.
func writeAllocationLedger(root *os.Root, storageKey string, rec *allocationLedger) error {
	return writeAllocationLedgerWithLimit(root, storageKey, rec, maxLedgerAdmissionBytes)
}

// writeAllocationLedgerForCleanup persists cleanup and rollback progress using
// compact JSON up to the hard read limit (maxLedgerFileBytes), consuming the
// headroom reserved at admission and compacting any legacy indented ledger.
func writeAllocationLedgerForCleanup(root *os.Root, storageKey string, rec *allocationLedger) error {
	return writeAllocationLedgerWithLimit(root, storageKey, rec, maxLedgerFileBytes)
}

func removeAllocationLedger(root *os.Root, storageKey string) error {
	rel := allocationRel(storageKey)
	fi, lerr := root.Lstat(rel)
	if os.IsNotExist(lerr) {
		return nil
	}
	if lerr != nil {
		return lerr
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to remove symlinked allocation ledger")
	}
	return root.Remove(rel)
}

func hasAllocationTombstone(root *os.Root, storageKey string) (bool, error) {
	if err := validDirSegment(storageKey); err != nil {
		return false, err
	}
	ok, err := verifyNoFollowExistingDir(root, ".allocations")
	if err != nil || !ok {
		return false, err
	}
	rel := tombstoneRel(storageKey)
	fi, lerr := root.Lstat(rel)
	if os.IsNotExist(lerr) {
		return false, nil
	}
	if lerr != nil {
		return false, lerr
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return false, fmt.Errorf("refusing symlinked allocation tombstone")
	}
	return true, nil
}

type allocationTombstone struct {
	StorageKey string `json:"storageKey"`
	TaskID     string `json:"taskId"`
}

// readAllocationTombstone validates that .allocations/<storageKey>.tombstone is
// a regular non-symlink file and decodes its JSON strictly.
func readAllocationTombstone(root *os.Root, storageKey string) (*allocationTombstone, bool, error) {
	if err := validDirSegment(storageKey); err != nil {
		return nil, false, err
	}
	ok, err := verifyNoFollowExistingDir(root, ".allocations")
	if err != nil || !ok {
		return nil, false, err
	}
	rel := tombstoneRel(storageKey)
	fi, lerr := root.Lstat(rel)
	if os.IsNotExist(lerr) {
		return nil, false, nil
	}
	if lerr != nil {
		return nil, false, lerr
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil, true, fmt.Errorf("refusing symlinked or non-regular allocation tombstone %q", storageKey)
	}
	f, err := root.Open(rel)
	if err != nil {
		return nil, true, err
	}
	defer f.Close()
	data, err := readBoundedFile(f, maxTombstoneFileBytes)
	if err != nil {
		return nil, true, fmt.Errorf("read allocation tombstone %q: %w", storageKey, err)
	}
	var tomb allocationTombstone
	if err := decodeStrictSingleJSON(data, &tomb); err != nil {
		return nil, true, fmt.Errorf("invalid allocation tombstone %q: %w", storageKey, err)
	}
	return &tomb, true, nil
}

func writeAllocationTombstone(root *os.Root, storageKey, taskID string) error {
	if err := validDirSegment(storageKey); err != nil {
		return err
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return fmt.Errorf("allocation tombstone requires a non-empty taskId")
	}
	if _, err := ensureNoFollowSubDir(root, 0o700, ".allocations"); err != nil {
		return fmt.Errorf("prepare allocations dir: %w", err)
	}
	rel := tombstoneRel(storageKey)
	if fi, lerr := root.Lstat(rel); lerr == nil && (fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular()) {
		return fmt.Errorf("refusing symlinked allocation tombstone")
	}
	data, err := json.Marshal(allocationTombstone{StorageKey: storageKey, TaskID: taskID})
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if len(data) > maxTombstoneFileBytes {
		return fmt.Errorf("allocation tombstone exceeds maximum size of %d bytes", maxTombstoneFileBytes)
	}
	if err := writeAtomicRootFile(root, rel, data, 0o600); err != nil {
		return fmt.Errorf("write allocation tombstone: %w", err)
	}
	return nil
}

func canonicalRepoPath(repoRoot string) string {
	if resolved, err := filepath.EvalSymlinks(repoRoot); err == nil {
		return filepath.Clean(resolved)
	}
	if abs, err := filepath.Abs(repoRoot); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(repoRoot)
}

func worktreeRegistered(ctx context.Context, repoRoot, targetPath string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return true, err
	}
	out, err := git(ctx, repoRoot, "worktree", "list", "--porcelain")
	if err != nil {
		return true, err
	}
	wantClean := filepath.Clean(targetPath)
	wantCanon := wantClean
	if c, cerr := filepath.EvalSymlinks(targetPath); cerr == nil {
		wantCanon = filepath.Clean(c)
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		p, ok := strings.CutPrefix(line, "worktree ")
		if !ok {
			continue
		}
		pClean := filepath.Clean(p)
		pCanon := pClean
		if c, cerr := filepath.EvalSymlinks(pClean); cerr == nil {
			pCanon = filepath.Clean(c)
		}
		if pClean == wantClean || pCanon == wantClean || pClean == wantCanon || pCanon == wantCanon {
			return true, nil
		}
	}
	return false, nil
}

const (
	worktreeOwnerMarkerFile = ".cotask-owner"
	// maxMarkerFileBytes bounds .cotask-owner marker and .git pointer reads.
	maxMarkerFileBytes = 8 * 1024
	// maxTombstoneFileBytes bounds .allocations/<storageKey>.tombstone reads and writes.
	maxTombstoneFileBytes = 8 * 1024
	// maxLedgerFileBytes is the hard read and cleanup rewrite bound for
	// .allocations/<storageKey>.json.
	maxLedgerFileBytes = 256 * 1024
	// maxLedgerCleanupReserveBytes reserves headroom below maxLedgerFileBytes
	// for staging paths and phase-transition flags persisted during cleanup.
	maxLedgerCleanupReserveBytes = 8 * 1024
	// maxLedgerAdmissionBytes caps newly admitted and growing allocation ledgers
	// so every admitted ledger fits cleanup transitions without exceeding
	// maxLedgerFileBytes.
	maxLedgerAdmissionBytes = maxLedgerFileBytes - maxLedgerCleanupReserveBytes
)

// readBoundedFile reads at most limit+1 bytes from r and rejects any input
// larger than limit bytes so truncation can never synthesize a premature EOF
// hiding trailing JSON records or junk.
func readBoundedFile(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("file exceeds maximum size of %d bytes", limit)
	}
	return data, nil
}

// verifyContainerAndMarker checks that container matches its recorded (Dev, Ino)
// and that <container>/.cotask-owner is a regular non-symlink file matching its
// recorded (Dev, Ino) and exact (storageKey, taskId, nonce).
func verifyContainerAndMarker(root *os.Root, container, marker *dirIdentity, expectedStorageKey, expectedTaskID, expectedNonce string) error {
	if root == nil || container == nil || container.Rel == "" || marker == nil || marker.Rel == "" {
		return fmt.Errorf("missing container or owner marker identity")
	}
	if strings.TrimSpace(expectedStorageKey) == "" || strings.TrimSpace(expectedTaskID) == "" || strings.TrimSpace(expectedNonce) == "" {
		return fmt.Errorf("missing ownership nonce or task metadata")
	}
	if marker.Rel != container.Rel+"/"+worktreeOwnerMarkerFile {
		return fmt.Errorf("owner marker path %q does not match container %q", marker.Rel, container.Rel)
	}
	cParts := strings.Split(container.Rel, "/")
	if len(cParts) > 1 {
		ok, err := verifyNoFollowExistingDir(root, cParts[:len(cParts)-1]...)
		if err != nil || !ok {
			return fmt.Errorf("container parent invalid: %w", err)
		}
	}
	cfi, err := root.Lstat(container.Rel)
	if err != nil {
		return err
	}
	if cfi.Mode()&os.ModeSymlink != 0 || !cfi.IsDir() {
		return fmt.Errorf("container %q is symlinked or not a directory", container.Rel)
	}
	cDev, cIno, cErr := extractFileIdentity(cfi)
	if cErr != nil || !validIdentityPair(container.Dev, container.Ino) || cDev != container.Dev || cIno != container.Ino {
		return fmt.Errorf("container %q identity mismatch", container.Rel)
	}
	mfi, err := root.Lstat(marker.Rel)
	if err != nil {
		return err
	}
	if mfi.Mode()&os.ModeSymlink != 0 || !mfi.Mode().IsRegular() {
		return fmt.Errorf("owner marker %q is symlinked or not a regular file", marker.Rel)
	}
	mDev, mIno, mErr := extractFileIdentity(mfi)
	if mErr != nil || !validIdentityPair(marker.Dev, marker.Ino) || mDev != marker.Dev || mIno != marker.Ino {
		return fmt.Errorf("owner marker %q identity mismatch", marker.Rel)
	}
	f, err := root.Open(marker.Rel)
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := readBoundedFile(f, maxMarkerFileBytes)
	if err != nil {
		return fmt.Errorf("read owner marker %q: %w", marker.Rel, err)
	}
	var got worktreeOwnerMarker
	if err := decodeStrictSingleJSON(data, &got); err != nil {
		return fmt.Errorf("invalid owner marker %q: %w", marker.Rel, err)
	}
	if got.StorageKey != expectedStorageKey || got.TaskID != expectedTaskID || got.Nonce != expectedNonce {
		return fmt.Errorf("owner marker %q mismatch", marker.Rel)
	}
	return nil
}

// verifyWorktreeBacklinkAndBranch verifies that relDir under root is a real
// non-symlink directory whose .git file points into <canonRepoRoot>/.git/worktrees/<entry>
// (or bare worktrees/<entry>), whose <entry>/gitdir points back to <absWtPath>/.git,
// and whose <entry>/HEAD equals "ref: refs/heads/<expectedBranch>".
func verifyWorktreeBacklinkAndBranch(root *os.Root, relDir, absWtPath, repoRoot, expectedBranch string) error {
	if root == nil || relDir == "" || strings.TrimSpace(repoRoot) == "" || strings.TrimSpace(expectedBranch) == "" {
		return fmt.Errorf("missing worktree backlink parameters")
	}
	fi, err := root.Lstat(relDir)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("worktree %q is missing, symlinked, or not a directory", relDir)
	}
	gitFileRel := relDir + "/.git"
	gfi, err := root.Lstat(gitFileRel)
	if err != nil || gfi.Mode()&os.ModeSymlink != 0 || !gfi.Mode().IsRegular() {
		return fmt.Errorf("worktree %q has missing or invalid .git pointer", relDir)
	}
	f, err := root.Open(gitFileRel)
	if err != nil {
		return err
	}
	defer f.Close()
	raw, err := readBoundedFile(f, maxMarkerFileBytes)
	if err != nil {
		return fmt.Errorf("read worktree %q .git pointer: %w", relDir, err)
	}
	line := strings.TrimSpace(string(raw))
	gitDir, ok := strings.CutPrefix(line, "gitdir:")
	if !ok {
		return fmt.Errorf("worktree %q .git file lacks gitdir prefix", relDir)
	}
	gitDir = strings.TrimSpace(gitDir)
	if gitDir == "" || !filepath.IsAbs(gitDir) {
		return fmt.Errorf("worktree %q .git gitdir is empty or relative", relDir)
	}
	canonGitDir, rerr := filepath.EvalSymlinks(gitDir)
	if rerr != nil {
		return fmt.Errorf("worktree %q gitdir does not resolve: %w", relDir, rerr)
	}
	canonGitDir = filepath.Clean(canonGitDir)
	canonRepo := canonicalRepoPath(repoRoot)
	wantPrefix := filepath.Join(canonRepo, ".git", "worktrees") + string(filepath.Separator)
	wantBarePrefix := filepath.Join(canonRepo, "worktrees") + string(filepath.Separator)
	if !strings.HasPrefix(canonGitDir, wantPrefix) && !strings.HasPrefix(canonGitDir, wantBarePrefix) {
		return fmt.Errorf("worktree %q gitdir %q is outside repository %q", relDir, canonGitDir, canonRepo)
	}
	// Verify two-way backlink: <entry>/gitdir must point back to <absWtPath>/.git.
	backlinkBytes, err := os.ReadFile(filepath.Join(canonGitDir, "gitdir"))
	if err != nil {
		return fmt.Errorf("read worktree gitdir backlink: %w", err)
	}
	backlink := strings.TrimSpace(string(backlinkBytes))
	if !filepath.IsAbs(backlink) {
		backlink = filepath.Join(canonGitDir, backlink)
	}
	canonBacklink := filepath.Clean(backlink)
	if rb, err := filepath.EvalSymlinks(backlink); err == nil {
		canonBacklink = filepath.Clean(rb)
	}
	wantBacklink := filepath.Clean(filepath.Join(absWtPath, ".git"))
	if rw, err := filepath.EvalSymlinks(wantBacklink); err == nil {
		wantBacklink = filepath.Clean(rw)
	}
	if canonBacklink != wantBacklink {
		return fmt.Errorf("worktree backlink mismatch: got %q, want %q", canonBacklink, wantBacklink)
	}
	// Verify intended branch in <entry>/HEAD.
	headBytes, err := os.ReadFile(filepath.Join(canonGitDir, "HEAD"))
	if err != nil {
		return fmt.Errorf("read worktree HEAD: %w", err)
	}
	gotHead := strings.TrimSpace(string(headBytes))
	wantHead := "ref: refs/heads/" + expectedBranch
	if gotHead != wantHead {
		return fmt.Errorf("worktree branch mismatch: got %q, want %q", gotHead, wantHead)
	}
	return nil
}

func removePendingWorktree(ledger *allocationLedger, repoRoot, relDir string) {
	if ledger == nil || len(ledger.PendingWorktrees) == 0 {
		return
	}
	out := ledger.PendingWorktrees[:0]
	for _, pw := range ledger.PendingWorktrees {
		if pw.RepoRoot == repoRoot && pw.Rel == relDir {
			continue
		}
		out = append(out, pw)
	}
	if len(out) == 0 {
		ledger.PendingWorktrees = nil
	} else {
		ledger.PendingWorktrees = out
	}
}

// provisionWorktree allocates an exclusive parent container <containerRel>,
// writes an authenticated .cotask-owner marker with a random nonce outside the
// git working tree, persists the pending intent into ledger BEFORE running
// git worktree add into <containerRel>/wt, and reconciles on every exit.
func provisionWorktree(ctx context.Context, root *os.Root, canonBase, repoRoot, containerRel, branch, baseBranch, taskID, storageKey string, sparsePaths []string, ledger *allocationLedger, ledgerKey string, isPrimary bool) (usedBranch, usedBase string, wtAbs string, dirID *dirIdentity, err error) {
	if err := ctx.Err(); err != nil {
		return "", "", "", nil, err
	}
	unlock := lockRepo(repoRoot)
	defer unlock()
	if err := ctx.Err(); err != nil {
		return "", "", "", nil, err
	}
	if _, err := git(ctx, repoRoot, "rev-parse", "--git-dir"); err != nil {
		return "", "", "", nil, fmt.Errorf("repository root is not a git repository")
	}
	containerParts := strings.Split(containerRel, "/")
	if len(containerParts) < 2 {
		return "", "", "", nil, fmt.Errorf("invalid worktree container path %q", containerRel)
	}
	for _, seg := range containerParts {
		if err := validDirSegment(seg); err != nil {
			return "", "", "", nil, err
		}
	}

	if baseBranch == "" {
		baseBranch = defaultBranch(ctx, repoRoot)
	}
	candidate := branch
	if candidate == "" {
		candidate = "cotask/" + shortKeySuffix(storageKey)
	}
	ownerID := strings.TrimSpace(taskID)
	if ownerID == "" {
		return "", "", "", nil, fmt.Errorf("taskId is required for git worktree allocation")
	}

	wtRel := containerRel + "/wt"
	wtAbs = filepath.Join(append(append([]string{canonBase}, containerParts...), "wt")...)

	branchExists := func(b string) bool {
		_, err := git(ctx, repoRoot, "rev-parse", "--verify", "--quiet", "refs/heads/"+b)
		return err == nil
	}
	branchOwner := func(b string) string {
		v, _ := git(ctx, repoRoot, "config", "--get", "branch."+b+".cotaskTaskId")
		return strings.TrimSpace(v)
	}
	reuseExisting := false
	usedBranch = candidate
	if branchExists(usedBranch) {
		if branchOwner(usedBranch) == ownerID && !branchCheckedOutElsewhere(ctx, repoRoot, usedBranch, wtAbs) {
			reuseExisting = true
		} else {
			usedBranch = candidate + "-" + shortKeySuffix(ownerID)
			if branchExists(usedBranch) {
				if branchOwner(usedBranch) == ownerID && !branchCheckedOutElsewhere(ctx, repoRoot, usedBranch, wtAbs) {
					reuseExisting = true
				} else {
					usedBranch = candidate + "-" + shortKeySuffix(storageKey)
				}
			}
		}
	}

	// Create exclusive per-worktree parent container, authenticated owner
	// marker outside <containerRel>/wt, AND exclusive empty <containerRel>/wt
	// directory BEFORE persisting PendingWorktrees and invoking git worktree add.
	// git worktree add populates an existing empty directory in place while
	// preserving its OS (Dev, Ino) identity.
	containerID, cerr := mkdirExclusiveNoFollow(root, 0o755, containerParts...)
	if cerr != nil {
		return "", "", "", nil, cerr
	}
	var nonceBytes [16]byte
	if _, rerr := rand.Read(nonceBytes[:]); rerr != nil {
		_ = removeEmptyVerifiedDirWithID(context.Background(), root, canonBase, containerID, nil, nil)
		return "", "", "", nil, rerr
	}
	nonce := hex.EncodeToString(nonceBytes[:])
	markerRel := containerRel + "/" + worktreeOwnerMarkerFile
	markerData, merr := json.Marshal(worktreeOwnerMarker{
		StorageKey: ledgerKey,
		TaskID:     ownerID,
		Nonce:      nonce,
	})
	if merr != nil {
		_ = removeEmptyVerifiedDirWithID(context.Background(), root, canonBase, containerID, nil, nil)
		return "", "", "", nil, merr
	}
	markerData = append(markerData, '\n')
	if werr := writeAtomicRootFile(root, markerRel, markerData, 0o600); werr != nil {
		_ = removeEmptyVerifiedDirWithID(context.Background(), root, canonBase, containerID, nil, nil)
		return "", "", "", nil, fmt.Errorf("write worktree owner marker: %w", werr)
	}
	markerID, mferr := captureFileIdentity(root, markerRel)
	if mferr != nil {
		_ = removeEmptyVerifiedDirWithID(context.Background(), root, canonBase, containerID, nil, nil)
		return "", "", "", nil, mferr
	}
	wtParts := append(append([]string(nil), containerParts...), "wt")
	reservedWtID, wterr := mkdirExclusiveNoFollow(root, 0o755, wtParts...)
	if wterr != nil {
		_ = removeVerifiedFileWithID(context.Background(), root, markerID, nil)
		_ = removeEmptyVerifiedDirWithID(context.Background(), root, canonBase, containerID, nil, nil)
		return "", "", "", nil, wterr
	}

	pw := pendingWorktreeRecord{
		RepoRoot:  repoRoot,
		Container: containerID,
		Marker:    markerID,
		Nonce:     nonce,
		Rel:       wtRel,
		AbsPath:   wtAbs,
		Branch:    usedBranch,
		Primary:   isPrimary,
		Worktree:  reservedWtID,
	}
	if ledger != nil && ledgerKey != "" {
		ledger.PendingWorktrees = append(ledger.PendingWorktrees, pw)
		if werr := writeAllocationLedger(root, ledgerKey, ledger); werr != nil {
			removePendingWorktree(ledger, repoRoot, wtRel)
			_ = removeEmptyVerifiedDirWithID(context.Background(), root, canonBase, reservedWtID, nil, nil)
			_ = removeVerifiedFileWithID(context.Background(), root, markerID, nil)
			_ = removeEmptyVerifiedDirWithID(context.Background(), root, canonBase, containerID, nil, nil)
			return "", "", "", nil, fmt.Errorf("persist pending worktree intent: %w", werr)
		}
	}

	verifyReservedWorktree := func() error {
		wfi, err := root.Lstat(wtRel)
		if err != nil {
			return err
		}
		if wfi.Mode()&os.ModeSymlink != 0 || !wfi.IsDir() {
			return fmt.Errorf("worktree leaf %q is symlinked or not a directory", wtRel)
		}
		dev, ino, idErr := extractFileIdentity(wfi)
		if idErr != nil {
			return fmt.Errorf("OS file identity unavailable for %q: %w", wtRel, idErr)
		}
		if !validIdentityPair(reservedWtID.Dev, reservedWtID.Ino) {
			return fmt.Errorf("missing or incomplete pre-reserved identity for %q", wtRel)
		}
		if dev != reservedWtID.Dev || ino != reservedWtID.Ino {
			return fmt.Errorf("worktree leaf %q identity mismatch", wtRel)
		}
		return nil
	}

	var gitErr error
	if reuseExisting {
		_, gitErr = git(ctx, repoRoot, "worktree", "add", wtAbs, usedBranch)
	} else {
		sp := startPoint(ctx, repoRoot, baseBranch)
		_, gitErr = git(ctx, repoRoot, "worktree", "add", "--no-track", "-b", usedBranch, wtAbs, sp)
		if gitErr == nil {
			_, _ = git(ctx, repoRoot, "config", "branch."+usedBranch+".cotaskTaskId", ownerID)
		}
	}

	if gitErr != nil {
		// Reconcile partial checkout ONLY when container + marker + nonce +
		// exact pre-reserved child identity + two-way backlink + intended branch
		// all verify cleanly.
		if verifyContainerAndMarker(root, containerID, markerID, ledgerKey, ownerID, nonce) == nil &&
			verifyReservedWorktree() == nil &&
			verifyWorktreeBacklinkAndBranch(root, wtRel, wtAbs, repoRoot, usedBranch) == nil {
			if ledger != nil && ledgerKey != "" {
				removePendingWorktree(ledger, repoRoot, wtRel)
				if isPrimary {
					ledger.PrimaryRepoRoot = repoRoot
					ledger.PrimaryWorktree = reservedWtID
					ledger.PrimaryContainer = containerID
					ledger.PrimaryMarker = markerID
				} else {
					ledger.SecondaryWorktrees = append(ledger.SecondaryWorktrees, secondaryWorktreeRecord{
						RepoRoot:  repoRoot,
						Dir:       *reservedWtID,
						Container: containerID,
						Marker:    markerID,
					})
				}
				if werr := writeAllocationLedger(root, ledgerKey, ledger); werr != nil {
					return usedBranch, baseBranch, wtAbs, reservedWtID, errors.Join(gitErr, werr)
				}
			}
			return usedBranch, baseBranch, wtAbs, reservedWtID, gitErr
		}
		// Keep pending intent (with pre-reserved child identity, container,
		// marker, and nonce) in ledger so rollback/cleanup reconciles safely.
		return "", "", "", nil, gitErr
	}

	if verr := verifyReservedWorktree(); verr != nil {
		return usedBranch, baseBranch, wtAbs, nil, fmt.Errorf("worktree leaf %q failed identity verification after creation: %w", wtRel, verr)
	}
	dirID = reservedWtID
	if ledger != nil && ledgerKey != "" {
		removePendingWorktree(ledger, repoRoot, wtRel)
		if isPrimary {
			ledger.PrimaryRepoRoot = repoRoot
			ledger.PrimaryWorktree = dirID
			ledger.PrimaryContainer = containerID
			ledger.PrimaryMarker = markerID
		} else {
			ledger.SecondaryWorktrees = append(ledger.SecondaryWorktrees, secondaryWorktreeRecord{
				RepoRoot:  repoRoot,
				Dir:       *dirID,
				Container: containerID,
				Marker:    markerID,
			})
		}
		if werr := writeAllocationLedger(root, ledgerKey, ledger); werr != nil {
			return usedBranch, baseBranch, wtAbs, dirID, fmt.Errorf("persist worktree ledger: %w", werr)
		}
	}
	if err := ctx.Err(); err != nil {
		return usedBranch, baseBranch, wtAbs, dirID, err
	}
	if err := applySparseCheckout(ctx, wtAbs, sparsePaths); err != nil {
		return usedBranch, baseBranch, wtAbs, dirID, err
	}
	if err := ctx.Err(); err != nil {
		return usedBranch, baseBranch, wtAbs, dirID, err
	}
	return usedBranch, baseBranch, wtAbs, dirID, nil
}

func writeWorkspaceManifest(root *os.Root, canonBase, storageKey string, m workspaceManifest) (string, *dirIdentity, *dirIdentity, error) {
	key := safeName(storageKey)
	if key == "" {
		return "", nil, nil, fmt.Errorf("invalid manifest storage key")
	}
	metaID, err := mkdirExclusiveNoFollow(root, 0o700, ".meta", key)
	if err != nil {
		return "", nil, nil, fmt.Errorf("create workspace meta dir: %w", err)
	}
	relManifest := ".meta/" + key + "/resources.json"
	if fi, lerr := root.Lstat(relManifest); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
		return "", metaID, nil, fmt.Errorf("refusing symlinked manifest file")
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return "", metaID, nil, err
	}
	data = append(data, '\n')
	if err := writeAtomicRootFile(root, relManifest, data, 0o600); err != nil {
		return "", metaID, nil, fmt.Errorf("write resources manifest: %w", err)
	}
	fileID, ferr := captureFileIdentity(root, relManifest)
	if ferr != nil {
		return "", metaID, nil, fmt.Errorf("verify resources manifest identity: %w", ferr)
	}
	return filepath.Join(canonBase, ".meta", key, "resources.json"), metaID, fileID, nil
}

// restoreStagedNoReplace atomically restores stagedRel back to origRel using
// OS-level no-replace rename (RENAME_EXCL on darwin, RENAME_NOREPLACE on linux).
// If origRel is already occupied or atomic no-replace rename is unsupported,
// stagedRel remains quarantined inside .trash/ without overwriting origRel.
func restoreStagedNoReplace(root *os.Root, stagedRel, origRel, opRel string) error {
	if err := renameNoReplaceInRoot(root, stagedRel, origRel); err != nil {
		return err
	}
	_ = root.Remove(opRel)
	return nil
}

// stageForVerifiedDeletion eliminates the TOCTOU window between Lstat/identity
// verification and removal, and persists staging paths into the allocation
// ledger BEFORE calling root.Rename so interrupted retries resume cleanly:
//  1. If id.StagedRel is already present on disk (interrupted retry), verifies
//     identity directly at id.StagedRel and returns it.
//  2. Otherwise verifies parent components and non-symlink type of id.Rel
//     (without calling fileIdentityFunc), creates .trash/op-<rand>, persists
//     id.StagedOpRel/id.StagedRel via persist(), and atomically renames id.Rel
//     to stagedRel.
//  3. Calls root.Lstat + fileIdentityFunc on stagedRel.
//  4. On mismatch or unavailable OS identity, restores via atomic no-replace
//     rename (or leaves quarantined in .trash/ if occupied) and returns error.
func stageForVerifiedDeletion(root *os.Root, id *dirIdentity, expectDir bool, persist func() error) (opRel, stagedRel string, staged bool, err error) {
	if root == nil || id == nil || (id.Rel == "" && id.StagedRel == "") {
		return "", "", false, nil
	}
	if id.Rel == "" {
		return "", "", false, fmt.Errorf("quarantining staged path %q: missing original relative path", id.StagedRel)
	}
	if !validIdentityPair(id.Dev, id.Ino) {
		return "", "", false, fmt.Errorf("quarantining path %q: missing or incomplete recorded allocation identity", id.Rel)
	}
	verifyStaged := func(curOpRel, curStagedRel string) error {
		sfi, serr := root.Lstat(curStagedRel)
		if serr != nil {
			return serr
		}
		if sfi.Mode()&os.ModeSymlink != 0 || (expectDir && !sfi.IsDir()) || (!expectDir && !sfi.Mode().IsRegular()) {
			return fmt.Errorf("refusing unexpected staged entry type for %q", id.Rel)
		}
		dev, ino, idErr := extractFileIdentity(sfi)
		if idErr != nil {
			return fmt.Errorf("quarantining path %q: %w", id.Rel, idErr)
		}
		if !validIdentityPair(id.Dev, id.Ino) {
			return fmt.Errorf("quarantining path %q: missing or incomplete recorded allocation identity", id.Rel)
		}
		if dev != id.Dev || ino != id.Ino {
			if expectDir {
				return fmt.Errorf("quarantining replaced directory %q: directory identity mismatch", id.Rel)
			}
			return fmt.Errorf("quarantining replaced file %q: file identity mismatch", id.Rel)
		}
		return nil
	}

	// Resume from an interrupted staging operation if id.StagedRel exists.
	if id.StagedRel != "" && id.StagedOpRel != "" {
		if _, serr := root.Lstat(id.StagedRel); serr == nil {
			if verr := verifyStaged(id.StagedOpRel, id.StagedRel); verr != nil {
				if rerr := restoreStagedNoReplace(root, id.StagedRel, id.Rel, id.StagedOpRel); rerr == nil {
					id.StagedOpRel, id.StagedRel = "", ""
					if persist != nil {
						if perr := persist(); perr != nil {
							return "", "", false, errors.Join(verr, perr)
						}
					}
				}
				return "", "", false, verr
			}
			return id.StagedOpRel, id.StagedRel, true, nil
		} else if !os.IsNotExist(serr) {
			return "", "", false, serr
		}
		// Staged path no longer exists on disk; clean empty op dir if present.
		_ = root.Remove(id.StagedOpRel)
	}

	parts := strings.Split(id.Rel, "/")
	if len(parts) > 1 {
		ok, verr := verifyNoFollowExistingDir(root, parts[:len(parts)-1]...)
		if verr != nil || !ok {
			return id.StagedOpRel, id.StagedRel, false, verr
		}
	}
	if err := validDirSegment(parts[len(parts)-1]); err != nil {
		return "", "", false, err
	}
	fi, lerr := root.Lstat(id.Rel)
	if os.IsNotExist(lerr) {
		return id.StagedOpRel, id.StagedRel, false, nil
	}
	if lerr != nil {
		return "", "", false, lerr
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return "", "", false, fmt.Errorf("refusing symlinked daemon path %q", id.Rel)
	}
	if expectDir && !fi.IsDir() {
		return "", "", false, fmt.Errorf("refusing non-directory daemon path %q", id.Rel)
	}
	if !expectDir && !fi.Mode().IsRegular() {
		return "", "", false, fmt.Errorf("refusing non-regular daemon file %q", id.Rel)
	}

	if _, err := ensureNoFollowSubDir(root, 0o700, ".trash"); err != nil {
		return "", "", false, fmt.Errorf("prepare staging dir: %w", err)
	}
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", "", false, err
	}
	opSeg := "op-" + hex.EncodeToString(rnd[:])
	opRel = ".trash/" + opSeg
	if err := root.Mkdir(opRel, 0o700); err != nil {
		return "", "", false, fmt.Errorf("create staging dir: %w", err)
	}
	stagedRel = opRel + "/target"

	// Persist planned staging path into the ledger BEFORE root.Rename so any
	// crash/interruption after Rename or git worktree repair converges on retry.
	id.StagedOpRel = opRel
	id.StagedRel = stagedRel
	if persist != nil {
		if perr := persist(); perr != nil {
			id.StagedOpRel, id.StagedRel = "", ""
			_ = root.Remove(opRel)
			return "", "", false, fmt.Errorf("persist staging intent: %w", perr)
		}
	}

	if rerr := root.Rename(id.Rel, stagedRel); rerr != nil {
		_ = root.Remove(opRel)
		id.StagedOpRel, id.StagedRel = "", ""
		if persist != nil {
			_ = persist()
		}
		if os.IsNotExist(rerr) {
			return "", "", false, nil
		}
		return "", "", false, rerr
	}

	if verr := verifyStaged(opRel, stagedRel); verr != nil {
		if rerr := restoreStagedNoReplace(root, stagedRel, id.Rel, opRel); rerr == nil {
			id.StagedOpRel, id.StagedRel = "", ""
			if persist != nil {
				if perr := persist(); perr != nil {
					return "", "", false, errors.Join(verr, perr)
				}
			}
		}
		return "", "", false, verr
	}
	return opRel, stagedRel, true, nil
}

// removeVerifiedFileWithID removes a single verified regular file via atomic
// stage-then-verify and anchored stagedRoot.Remove("target").
func removeVerifiedFileWithID(ctx context.Context, root *os.Root, id *dirIdentity, persist func() error) error {
	if id == nil || id.Rel == "" {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	opRel, _, staged, err := stageForVerifiedDeletion(root, id, false, persist)
	if err != nil {
		return err
	}
	if staged {
		stagedRoot, oerr := root.OpenRoot(opRel)
		if oerr != nil {
			return oerr
		}
		rerr := stagedRoot.Remove("target")
		_ = stagedRoot.Close()
		if rerr != nil && !os.IsNotExist(rerr) {
			return rerr
		}
		_ = root.Remove(opRel)
	}
	id.StagedOpRel, id.StagedRel = "", ""
	return ctx.Err()
}

// removeEmptyVerifiedDirWithID removes a verified container directory strictly
// with non-recursive stagedRoot.Remove("target") (rmdir). If any unexpected
// child exists (ENOTEMPTY), it restores atomically via no-replace rename (or
// keeps quarantined in .trash/ if the original path is occupied) and returns an
// error without deleting foreign contents.
func removeEmptyVerifiedDirWithID(ctx context.Context, root *os.Root, canonBase string, id *dirIdentity, protected []string, persist func() error) error {
	if id == nil || id.Rel == "" {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if canonBase != "" && len(protected) > 0 {
		parts := strings.Split(id.Rel, "/")
		full := filepath.Join(append([]string{canonBase}, parts...)...)
		if overlapsProtected(full, protected) {
			return fmt.Errorf("refusing cleanup: path overlaps protected in_place directory")
		}
	}
	opRel, stagedRel, staged, err := stageForVerifiedDeletion(root, id, true, persist)
	if err != nil {
		return err
	}
	if staged {
		stagedRoot, oerr := root.OpenRoot(opRel)
		if oerr != nil {
			return oerr
		}
		rerr := stagedRoot.Remove("target")
		_ = stagedRoot.Close()
		if rerr != nil && !os.IsNotExist(rerr) {
			// Directory is non-empty (e.g., unexpected child placed inside):
			// restore atomically via no-replace rename without overwriting any
			// replacement at id.Rel, or retain quarantine in .trash/.
			if restErr := restoreStagedNoReplace(root, stagedRel, id.Rel, opRel); restErr == nil {
				id.StagedOpRel, id.StagedRel = "", ""
				if persist != nil {
					if perr := persist(); perr != nil {
						return errors.Join(rerr, perr)
					}
				}
			}
			return rerr
		}
		_ = root.Remove(opRel)
	}
	id.StagedOpRel, id.StagedRel = "", ""
	return ctx.Err()
}

// cleanupVerifiedManifest removes only the verified fallback manifest file and
// its empty verified meta directory via atomic stage-then-verify and anchored
// non-recursive removal, quarantining any replacement or foreign files untouched.
func cleanupVerifiedManifest(root *os.Root, dirID, fileID *dirIdentity) error {
	if root == nil || dirID == nil || dirID.Rel == "" {
		return nil
	}
	if fileID != nil && fileID.Rel != "" {
		if err := removeVerifiedFileWithID(context.Background(), root, fileID, nil); err != nil {
			return err
		}
	}
	return removeEmptyVerifiedDirWithID(context.Background(), root, "", dirID, nil, nil)
}

type createdArtifact struct {
	kind     string // "worktree" | "dir"
	repoRoot string
	dir      dirIdentity
}

// removeVerifiedRelWithID removes a verified daemon-owned leaf workspace
// directory (such as scratch/<key>, clone rollback temp dir, or exec scratch)
// via atomic stage-then-verify and anchored stagedRoot.RemoveAll("target").
// Container directories (.secondary/<key>, .meta/<key>, worktree containers)
// MUST use removeEmptyVerifiedDirWithID instead.
func removeVerifiedRelWithID(ctx context.Context, root *os.Root, canonBase string, id *dirIdentity, protected []string) error {
	return removeVerifiedRelWithIDPersist(ctx, root, canonBase, id, protected, nil)
}

func removeVerifiedRelWithIDPersist(ctx context.Context, root *os.Root, canonBase string, id *dirIdentity, protected []string, persist func() error) error {
	if id == nil || id.Rel == "" {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	parts := strings.Split(id.Rel, "/")
	full := filepath.Join(append([]string{canonBase}, parts...)...)
	if overlapsProtected(full, protected) {
		return fmt.Errorf("refusing cleanup: path overlaps protected in_place directory")
	}
	opRel, _, staged, err := stageForVerifiedDeletion(root, id, true, persist)
	if err != nil {
		return err
	}
	if staged {
		stagedRoot, oerr := root.OpenRoot(opRel)
		if oerr != nil {
			return oerr
		}
		rerr := stagedRoot.RemoveAll("target")
		if rerr == nil {
			if _, lerr := stagedRoot.Lstat("target"); !os.IsNotExist(lerr) {
				rerr = fmt.Errorf("staged directory %q still exists after cleanup", id.Rel)
			}
		}
		_ = stagedRoot.Close()
		if rerr != nil {
			return rerr
		}
		_ = root.Remove(opRel)
	}
	id.StagedOpRel, id.StagedRel = "", ""
	return ctx.Err()
}

// removeVerifiedWorktreeWithID removes a recorded git worktree using atomic
// stage-then-verify with durable staging persistence under lockRepo:
//  1. Persists StagedOpRel/StagedRel into ledger before moving the worktree
//     into .trash/op-<rand>/target, or resumes directly from id.StagedRel on
//     an interrupted retry.
//  2. Repairs Git's worktree pointer to the staged path and runs
//     git worktree remove --force against the staged path ONLY, so Git never
//     touches origAbsPath even if a replacement directory was swapped in there.
//  3. Requires both !worktreeRegistered(origAbsPath) and
//     !worktreeRegistered(stagedAbsPath) with ctx.Err() == nil.
func removeVerifiedWorktreeWithID(ctx context.Context, root *os.Root, canonBase, repoRoot string, id *dirIdentity, protected []string, persist func() error) error {
	if id == nil || (id.Rel == "" && id.StagedRel == "") {
		return nil
	}
	if id.Rel == "" {
		return fmt.Errorf("quarantining staged worktree %q: missing original relative path", id.StagedRel)
	}
	if !validIdentityPair(id.Dev, id.Ino) {
		return fmt.Errorf("quarantining worktree %q: missing or incomplete recorded allocation identity", id.Rel)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	parts := strings.Split(id.Rel, "/")
	full := filepath.Join(append([]string{canonBase}, parts...)...)
	if overlapsProtected(full, protected) {
		return fmt.Errorf("refusing cleanup: worktree overlaps protected in_place directory")
	}
	if repoRoot == "" {
		if _, lerr := root.Lstat(id.Rel); lerr == nil {
			return fmt.Errorf("refusing worktree cleanup for %q without recorded repository root", id.Rel)
		}
		return nil
	}
	unlock := lockRepo(repoRoot)
	defer unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	prevStagedRel := id.StagedRel
	opRel, stagedRel, staged, serr := stageForVerifiedDeletion(root, id, true, persist)
	if serr != nil {
		return serr
	}
	var stagedAbs string
	if stagedRel != "" {
		stagedAbs = filepath.Join(canonBase, filepath.FromSlash(stagedRel))
	} else if prevStagedRel != "" {
		stagedAbs = filepath.Join(canonBase, filepath.FromSlash(prevStagedRel))
	}

	if staged {
		_, _ = git(ctx, repoRoot, "worktree", "repair", stagedAbs)
		if _, gerr := git(ctx, repoRoot, "worktree", "remove", "--force", stagedAbs); gerr != nil {
			// Restore staged worktree via atomic no-replace rename if original
			// slot is vacant; otherwise keep StagedRel persisted for retry.
			if restErr := restoreStagedNoReplace(root, stagedRel, id.Rel, opRel); restErr == nil {
				_, _ = git(context.Background(), repoRoot, "worktree", "repair", full)
				id.StagedOpRel, id.StagedRel = "", ""
				if persist != nil {
					_ = persist()
				}
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("git worktree remove %q: %w", id.Rel, gerr)
		}
		_ = root.Remove(opRel)
		if err := ctx.Err(); err != nil {
			return err
		}
		if reg, rerr := worktreeRegistered(ctx, repoRoot, stagedAbs); rerr != nil {
			return rerr
		} else if reg {
			return fmt.Errorf("staged worktree %q is still registered in git after cleanup", id.Rel)
		}
	} else {
		needPrune := false
		if reg, rerr := worktreeRegistered(ctx, repoRoot, full); rerr != nil {
			return rerr
		} else if reg {
			needPrune = true
		}
		if stagedAbs != "" {
			if reg, rerr := worktreeRegistered(ctx, repoRoot, stagedAbs); rerr != nil {
				return rerr
			} else if reg {
				needPrune = true
			}
		}
		if needPrune {
			if _, perr := git(ctx, repoRoot, "worktree", "prune"); perr != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return fmt.Errorf("git worktree prune: %w", perr)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if reg, rerr := worktreeRegistered(ctx, repoRoot, full); rerr != nil {
		return rerr
	} else if reg {
		return fmt.Errorf("worktree %q is still registered in git after cleanup", id.Rel)
	}
	if stagedAbs != "" {
		if reg, rerr := worktreeRegistered(ctx, repoRoot, stagedAbs); rerr != nil {
			return rerr
		} else if reg {
			return fmt.Errorf("staged worktree %q is still registered in git after cleanup", id.Rel)
		}
	}
	id.StagedOpRel, id.StagedRel = "", ""
	return nil
}

// reconcilePendingWorktreeLocked cleans up a pending worktree intent in two
// durably persisted phases:
//   - Phase 1 (!pw.CheckoutCleaned): requires verified exclusive container
//     identity, authenticated marker identity + nonce, AND pre-reserved child
//     worktree identity (Dev, Ino) — never overwriting a recorded child identity
//     or adopting an unverified checkout. Removes the child checkout (resuming
//     from pw.Worktree.StagedRel if interrupted) and verifies Git registration
//     is absent, then sets pw.CheckoutCleaned = true, clears pw.Worktree, and
//     persists the ledger BEFORE touching pw.Marker.
//   - Phase 2 (pw.CheckoutCleaned): never re-enters Phase 1. Resumes or removes
//     pw.Marker (persisting pw.Marker = nil), then removes empty pw.Container
//     non-recursively (resuming from StagedRel or retaining Phase 2 state on
//     ENOTEMPTY so a retry after removing foreign files retires cleanly).
func reconcilePendingWorktreeLocked(ctx context.Context, root *os.Root, canonBase string, pw *pendingWorktreeRecord, expectedStorageKey, expectedTaskID string, protected []string, persist func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if pw == nil || pw.Rel == "" || pw.RepoRoot == "" {
		return fmt.Errorf("quarantining malformed pending worktree record")
	}

	if !pw.CheckoutCleaned {
		if pw.Container == nil || pw.Marker == nil || strings.TrimSpace(pw.Nonce) == "" || strings.TrimSpace(pw.Branch) == "" {
			return fmt.Errorf("quarantining ambiguous legacy pending worktree %q without container identity and ownership nonce", pw.Rel)
		}
		if pw.Rel != pw.Container.Rel+"/wt" {
			return fmt.Errorf("quarantining pending worktree %q: path does not match container %q", pw.Rel, pw.Container.Rel)
		}
		if pw.Worktree == nil || pw.Worktree.Rel != pw.Rel || !validIdentityPair(pw.Worktree.Dev, pw.Worktree.Ino) {
			return fmt.Errorf("quarantining pending worktree %q without complete pre-reserved child directory identity", pw.Rel)
		}

		// Phase 1 always requires a verified container + marker + nonce; never
		// accept a missing marker as authorization to adopt or delete a child.
		if err := verifyContainerAndMarker(root, pw.Container, pw.Marker, expectedStorageKey, expectedTaskID, pw.Nonce); err != nil {
			return fmt.Errorf("quarantining pending worktree %q: %w", pw.Rel, err)
		}

		// Resume already-staged worktree or empty-reservation removal, or verify
		// and stage using the pre-reserved (Dev, Ino) without ever overwriting pw.Worktree.
		if pw.Worktree.StagedRel != "" {
			if pw.StagedAsEmptyDir {
				// StagedAsEmptyDir was durably persisted after verifying under
				// lockRepo that the reserved wt directory was never populated
				// as a Git checkout. Resume under lockRepo using verified
				// non-recursive rmdir with zero Git subprocess invocations.
				unlock := lockRepo(pw.RepoRoot)
				err := removeEmptyVerifiedDirWithID(ctx, root, canonBase, pw.Worktree, protected, persist)
				unlock()
				if err != nil {
					if pw.Worktree.StagedRel == "" && pw.StagedAsEmptyDir {
						pw.StagedAsEmptyDir = false
						if persist != nil {
							_ = persist()
						}
					}
					return err
				}
				pw.StagedAsEmptyDir = false
			} else {
				stagedAbs := filepath.Join(canonBase, filepath.FromSlash(pw.Worktree.StagedRel))
				resumeEmpty := false
				// For unflagged legacy staged states, conservatively verify
				// absence of .git and absence of Git worktree registration at
				// both original and staged paths before using non-recursive rmdir.
				if _, gerr := root.Lstat(pw.Worktree.StagedRel + "/.git"); os.IsNotExist(gerr) {
					unlock := lockRepo(pw.RepoRoot)
					regOrig, errOrig := worktreeRegistered(ctx, pw.RepoRoot, pw.AbsPath)
					regStaged, errStaged := worktreeRegistered(ctx, pw.RepoRoot, stagedAbs)
					if errOrig != nil {
						unlock()
						return errOrig
					}
					if errStaged != nil {
						unlock()
						return errStaged
					}
					if !regOrig && !regStaged {
						resumeEmpty = true
						err := removeEmptyVerifiedDirWithID(ctx, root, canonBase, pw.Worktree, protected, persist)
						unlock()
						if err != nil {
							return err
						}
					} else {
						unlock()
					}
				}
				if !resumeEmpty {
					if err := removeVerifiedWorktreeWithID(ctx, root, canonBase, pw.RepoRoot, pw.Worktree, protected, persist); err != nil {
						return err
					}
				}
			}
		} else {
			fi, lerr := root.Lstat(pw.Rel)
			if os.IsNotExist(lerr) {
				unlock := lockRepo(pw.RepoRoot)
				reg, rerr := worktreeRegistered(ctx, pw.RepoRoot, pw.AbsPath)
				if rerr == nil && reg {
					_, perr := git(ctx, pw.RepoRoot, "worktree", "prune")
					if perr != nil {
						unlock()
						return fmt.Errorf("git worktree prune: %w", perr)
					}
					reg, rerr = worktreeRegistered(ctx, pw.RepoRoot, pw.AbsPath)
				}
				unlock()
				if rerr != nil {
					return rerr
				}
				if reg {
					return fmt.Errorf("pending worktree %q is still registered in git after prune", pw.Rel)
				}
			} else if lerr != nil {
				return lerr
			} else {
				if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
					return fmt.Errorf("quarantining non-directory or symlinked pending worktree %q", pw.Rel)
				}
				// Verify whether Git populated the pre-reserved directory (has .git
				// or is registered) vs left it empty after failing before checkout.
				_, gitFileErr := root.Lstat(pw.Rel + "/.git")
				hasGitFile := gitFileErr == nil
				if gitFileErr != nil && !os.IsNotExist(gitFileErr) {
					return gitFileErr
				}
				unlock := lockRepo(pw.RepoRoot)
				reg, rerr := worktreeRegistered(ctx, pw.RepoRoot, pw.AbsPath)
				unlock()
				if rerr != nil {
					return rerr
				}
				if hasGitFile || reg {
					if err := verifyWorktreeBacklinkAndBranch(root, pw.Rel, pw.AbsPath, pw.RepoRoot, pw.Branch); err != nil {
						return fmt.Errorf("quarantining unverified pending worktree %q: %w", pw.Rel, err)
					}
					if err := removeVerifiedWorktreeWithID(ctx, root, canonBase, pw.RepoRoot, pw.Worktree, protected, persist); err != nil {
						return err
					}
				} else {
					// Pre-reserved empty directory was never populated by Git:
					// persist StagedAsEmptyDir before staging so an interrupted
					// retry resumes via verified non-recursive empty removal
					// without invoking git worktree repair/remove.
					pw.StagedAsEmptyDir = true
					if persist != nil {
						if perr := persist(); perr != nil {
							pw.StagedAsEmptyDir = false
							return perr
						}
					}
					if err := removeEmptyVerifiedDirWithID(ctx, root, canonBase, pw.Worktree, protected, persist); err != nil {
						if pw.Worktree.StagedRel == "" {
							pw.StagedAsEmptyDir = false
							if persist != nil {
								_ = persist()
							}
						}
						return err
					}
					pw.StagedAsEmptyDir = false
				}
			}
		}

		// Persist durable transition to Phase 2 before touching pw.Marker!
		pw.CheckoutCleaned = true
		pw.Worktree = nil
		if persist != nil {
			if perr := persist(); perr != nil {
				return perr
			}
		}
	}

	// Phase 2: remove verified marker file (resuming if staged), persist clear,
	// then remove empty verified container non-recursively.
	if pw.Marker != nil && (pw.Marker.Rel != "" || pw.Marker.StagedRel != "") {
		if err := removeVerifiedFileWithID(ctx, root, pw.Marker, persist); err != nil {
			return err
		}
		pw.Marker = nil
		if persist != nil {
			if perr := persist(); perr != nil {
				return perr
			}
		}
	}
	if pw.Container != nil && (pw.Container.Rel != "" || pw.Container.StagedRel != "") {
		if err := removeEmptyVerifiedDirWithID(ctx, root, canonBase, pw.Container, protected, persist); err != nil {
			return err
		}
		pw.Container = nil
	}
	return nil
}

// cleanupLedgerLocked removes verified artifacts recorded in rec in reverse
// dependency order, persisting staging paths and phase transitions before
// advancing, removing container directories strictly non-recursively (rmdir),
// and retaining any remaining entries on interruption or error.
func cleanupLedgerLocked(ctx context.Context, root *os.Root, canonBase string, rec *allocationLedger, op *models.WorkspaceOp, protected []string) error {
	if rec == nil {
		return nil
	}
	persist := func() error {
		if rec.StorageKey == "" {
			return nil
		}
		return writeAllocationLedgerForCleanup(root, rec.StorageKey, rec)
	}
	for len(rec.PendingWorktrees) > 0 {
		last := len(rec.PendingWorktrees) - 1
		if err := reconcilePendingWorktreeLocked(ctx, root, canonBase, &rec.PendingWorktrees[last], rec.StorageKey, rec.TaskID, protected, persist); err != nil {
			return err
		}
		rec.PendingWorktrees = rec.PendingWorktrees[:last]
		if err := persist(); err != nil {
			return err
		}
	}
	for len(rec.SecondaryWorktrees) > 0 {
		last := len(rec.SecondaryWorktrees) - 1
		sw := &rec.SecondaryWorktrees[last]
		if sw.Dir.Rel != "" || sw.Dir.StagedRel != "" {
			if err := removeVerifiedWorktreeWithID(ctx, root, canonBase, sw.RepoRoot, &sw.Dir, protected, persist); err != nil {
				return err
			}
			sw.Dir = dirIdentity{}
			if err := persist(); err != nil {
				return err
			}
		}
		if sw.Marker != nil && (sw.Marker.Rel != "" || sw.Marker.StagedRel != "") {
			if err := removeVerifiedFileWithID(ctx, root, sw.Marker, persist); err != nil {
				return err
			}
			sw.Marker = nil
			if err := persist(); err != nil {
				return err
			}
		}
		if sw.Container != nil && (sw.Container.Rel != "" || sw.Container.StagedRel != "") {
			if err := removeEmptyVerifiedDirWithID(ctx, root, canonBase, sw.Container, protected, persist); err != nil {
				return err
			}
			sw.Container = nil
		}
		rec.SecondaryWorktrees = rec.SecondaryWorktrees[:last]
		if err := persist(); err != nil {
			return err
		}
	}
	if rec.Secondary != nil {
		if err := removeEmptyVerifiedDirWithID(ctx, root, canonBase, rec.Secondary, protected, persist); err != nil {
			return err
		}
		rec.Secondary = nil
		if err := persist(); err != nil {
			return err
		}
	}
	if rec.MetaFile != nil {
		if err := removeVerifiedFileWithID(ctx, root, rec.MetaFile, persist); err != nil {
			return err
		}
		rec.MetaFile = nil
		if err := persist(); err != nil {
			return err
		}
	}
	if rec.Meta != nil {
		if err := removeEmptyVerifiedDirWithID(ctx, root, canonBase, rec.Meta, protected, persist); err != nil {
			return err
		}
		rec.Meta = nil
		if err := persist(); err != nil {
			return err
		}
	}
	recMode := rec.ExecutionMode
	if recMode == "" {
		recMode = models.ExecutionModeWorktree
	}
	if recMode != models.ExecutionModeInPlace {
		if rec.PrimaryWorktree != nil {
			repoRoot := rec.PrimaryRepoRoot
			if repoRoot == "" && op != nil {
				if r := expandHome(strings.TrimSpace(op.Root)); r != "" {
					repoRoot = canonicalRepoPath(r)
				} else if strings.TrimSpace(op.URL) != "" {
					repoRoot = clonePath(canonBase, op.URL)
				}
			}
			if err := removeVerifiedWorktreeWithID(ctx, root, canonBase, repoRoot, rec.PrimaryWorktree, protected, persist); err != nil {
				return err
			}
			rec.PrimaryWorktree = nil
			if err := persist(); err != nil {
				return err
			}
		}
		if rec.PrimaryMarker != nil {
			if err := removeVerifiedFileWithID(ctx, root, rec.PrimaryMarker, persist); err != nil {
				return err
			}
			rec.PrimaryMarker = nil
			if err := persist(); err != nil {
				return err
			}
		}
		if rec.PrimaryContainer != nil {
			if err := removeEmptyVerifiedDirWithID(ctx, root, canonBase, rec.PrimaryContainer, protected, persist); err != nil {
				return err
			}
			rec.PrimaryContainer = nil
			if err := persist(); err != nil {
				return err
			}
		}
		if rec.Scratch != nil {
			if err := removeVerifiedRelWithIDPersist(ctx, root, canonBase, rec.Scratch, protected, persist); err != nil {
				return err
			}
			rec.Scratch = nil
			if err := persist(); err != nil {
				return err
			}
		}
	}
	return nil
}

// provisionWorkspace creates the working directory of a task. Every allocation
// requires an explicit non-empty (TaskID, StorageKey), rejects reuse of any
// existing or tombstoned StorageKey, records (Dev, Ino) directory identity in
// atomic .allocations/<storageKey>.json ledgers, and uses verified ledger
// rollback on failure or cancellation (retaining the ledger if rollback fails).
func provisionWorkspace(ctx context.Context, op *models.WorkspaceOp) (res *workspaceResult, retErr error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if op == nil {
		return nil, fmt.Errorf("missing workspace operation")
	}
	canonBase, err := canonicalWorkspaceBase()
	if err != nil {
		return nil, err
	}
	taskID := strings.TrimSpace(op.TaskID)
	if taskID == "" {
		return nil, fmt.Errorf("workspace provision requires a non-empty taskId")
	}
	storageKey := safeName(op.StorageKey)
	if storageKey == "" {
		return nil, fmt.Errorf("workspace provision requires a non-empty storageKey")
	}
	displayName := safeName(op.Name)
	if displayName == "" {
		displayName = storageKey
	}
	mode := op.ExecutionMode
	if mode == "" {
		mode = models.ExecutionModeWorktree
	}
	if !models.ValidExecutionMode(mode) {
		return nil, fmt.Errorf("unsupported execution mode %q", mode)
	}
	if _, err := models.NormalizeSparsePaths(op.SparsePaths); err != nil {
		return nil, fmt.Errorf("sparse paths: %w", err)
	}
	if err := models.ValidateResourceExecutionModeSparsePaths(mode, op.SparsePaths); err != nil {
		return nil, err
	}

	origRoot := strings.TrimSpace(op.Root)
	if mode == models.ExecutionModeWorktree {
		origRoot = strings.TrimSpace(expandHome(origRoot))
	}
	origURL := strings.TrimSpace(op.URL)

	// Pre-flight validate all primary and secondary in_place paths and sparse rules
	// BEFORE creating any daemon directories or worktrees.
	var validatedPrimaryInPlace string
	if mode == models.ExecutionModeInPlace {
		if origRoot == "" {
			return nil, fmt.Errorf("in_place execution mode is only supported for local_directory resources")
		}
		validatedPrimaryInPlace, err = validateInPlaceDir(origRoot, canonBase, true)
		if err != nil {
			return nil, err
		}
	}
	for _, r := range op.Resources {
		rMode := r.ExecutionMode
		if rMode == "" {
			rMode = models.ExecutionModeWorktree
		}
		if !models.ValidExecutionMode(rMode) {
			return nil, fmt.Errorf("resource %q has unsupported execution mode %q", r.Name, rMode)
		}
		if _, err := models.NormalizeSparsePaths(r.SparsePaths); err != nil {
			return nil, fmt.Errorf("resource %q sparse paths: %w", r.Name, err)
		}
		if err := models.ValidateResourceExecutionModeSparsePaths(rMode, r.SparsePaths); err != nil {
			return nil, fmt.Errorf("resource %q: %w", r.Name, err)
		}
		if r.Kind == models.ResourceKindLocalDirectory && strings.TrimSpace(r.LocalPath) != "" {
			if _, err := validateInPlaceDir(r.LocalPath, canonBase, rMode == models.ExecutionModeInPlace); err != nil {
				return nil, fmt.Errorf("resource %q: %w", r.Name, err)
			}
		}
	}

	unlockAlloc := lockAlloc(storageKey)
	defer unlockAlloc()

	root, err := os.OpenRoot(canonBase)
	if err != nil {
		return nil, fmt.Errorf("open workspace base: %w", err)
	}
	defer root.Close()

	if tombstoned, terr := hasAllocationTombstone(root, storageKey); terr != nil {
		return nil, terr
	} else if tombstoned {
		return nil, fmt.Errorf("workspace allocation %q was already cleaned up", storageKey)
	}
	if _, exists, err := readAllocationLedger(root, storageKey); err != nil {
		return nil, err
	} else if exists {
		return nil, fmt.Errorf("workspace allocation %q already exists", storageKey)
	}

	ledger := &allocationLedger{
		StorageKey:    storageKey,
		TaskID:        taskID,
		ExecutionMode: mode,
	}
	if err := writeAllocationLedger(root, storageKey, ledger); err != nil {
		return nil, err
	}

	var created []createdArtifact
	protected := collectProtectedInPlacePaths(op)
	committed := false
	defer func() {
		if !committed {
			if uerr := cleanupLedgerLocked(context.Background(), root, canonBase, ledger, op, protected); uerr != nil {
				// Preserve the ledger with any remaining uncleaned artifacts so
				// a subsequent cleanupWorkspace retry finishes cleaning them.
				werr := writeAllocationLedgerForCleanup(root, storageKey, ledger)
				retErr = errors.Join(retErr, fmt.Errorf("rollback incomplete: %w", uerr), werr)
				return
			}
			if rerr := removeAllocationLedger(root, storageKey); rerr != nil {
				retErr = errors.Join(retErr, rerr)
			}
		}
	}()

	switch mode {
	case models.ExecutionModeInPlace:
		isGit := false
		curBranch := ""
		baseBranch := op.Base
		if _, gerr := git(ctx, validatedPrimaryInPlace, "rev-parse", "--git-dir"); gerr == nil {
			isGit = true
			if b, berr := git(ctx, validatedPrimaryInPlace, "rev-parse", "--abbrev-ref", "HEAD"); berr == nil && b != "HEAD" {
				curBranch = b
			}
			if baseBranch == "" {
				baseBranch = defaultBranch(ctx, validatedPrimaryInPlace)
			}
		}
		res = &workspaceResult{
			Path:          validatedPrimaryInPlace,
			Branch:        curBranch,
			Base:          baseBranch,
			Git:           isGit,
			ExecutionMode: models.ExecutionModeInPlace,
			StorageKey:    storageKey,
		}
	case models.ExecutionModeWorktree:
		repoRoot := origRoot
		if repoRoot == "" && origURL != "" {
			cloned, err := ensureClone(ctx, canonBase, origURL)
			if err != nil {
				return nil, err
			}
			repoRoot = cloned
		}
		if repoRoot == "" {
			scratchID, err := mkdirExclusiveNoFollow(root, 0o755, "scratch", storageKey)
			if err != nil {
				return nil, err
			}
			dir := filepath.Join(canonBase, "scratch", storageKey)
			created = append(created, createdArtifact{kind: "dir", dir: *scratchID})
			ledger.Scratch = scratchID
			if err := writeAllocationLedger(root, storageKey, ledger); err != nil {
				return nil, err
			}
			res = &workspaceResult{
				Path:          dir,
				ExecutionMode: models.ExecutionModeWorktree,
				StorageKey:    storageKey,
			}
		} else {
			canonRepoRoot := canonicalRepoPath(repoRoot)
			repoSlug := safeName(filepath.Base(canonRepoRoot))
			if repoSlug == "" {
				repoSlug = "repo"
			}
			containerRel := repoSlug + "/" + storageKey
			usedBranch, baseBranch, wtAbs, wtID, err := provisionWorktree(ctx, root, canonBase, canonRepoRoot, containerRel, op.Branch, op.Base, taskID, storageKey, op.SparsePaths, ledger, storageKey, true)
			if wtID != nil {
				created = append(created, createdArtifact{kind: "worktree", repoRoot: canonRepoRoot, dir: *wtID})
			}
			if err != nil {
				return nil, err
			}
			res = &workspaceResult{
				Path:          wtAbs,
				Branch:        usedBranch,
				Base:          baseBranch,
				Git:           true,
				ExecutionMode: models.ExecutionModeWorktree,
				StorageKey:    storageKey,
			}
		}
	}

	// Build resolved resources list and provision any secondary resources outside
	// the primary working tree.
	manifestResources, err := provisionSecondaryResources(ctx, root, canonBase, taskID, storageKey, displayName, op, origRoot, origURL, res, ledger, &created)
	if err != nil {
		return nil, err
	}
	res.Resources = manifestResources
	if len(manifestResources) > 0 {
		manifestPath, metaID, metaFileID, err := writeWorkspaceManifest(root, canonBase, storageKey, workspaceManifest{
			TaskName:      displayName,
			WorkspacePath: res.Path,
			ExecutionMode: res.ExecutionMode,
			Resources:     manifestResources,
		})
		if metaID != nil {
			created = append(created, createdArtifact{kind: "dir", dir: *metaID})
			ledger.Meta = metaID
			ledger.MetaFile = metaFileID
			if lerr := writeAllocationLedger(root, storageKey, ledger); lerr != nil {
				if err != nil {
					return nil, fmt.Errorf("%w (ledger update failed: %v)", err, lerr)
				}
				return nil, lerr
			}
		}
		if err != nil {
			return nil, err
		}
		res.ManifestPath = manifestPath
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := writeAllocationLedger(root, storageKey, ledger); err != nil {
		return nil, err
	}
	committed = true
	return res, nil
}

func provisionSecondaryResources(
	ctx context.Context,
	root *os.Root,
	canonBase, taskID, storageKey, displayName string,
	op *models.WorkspaceOp,
	origRoot, origURL string,
	primaryRes *workspaceResult,
	ledger *allocationLedger,
	created *[]createdArtifact,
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
	canonOrigRoot := ""
	if origRoot != "" {
		if resolved, err := filepath.EvalSymlinks(origRoot); err == nil {
			canonOrigRoot = filepath.Clean(resolved)
		} else if a, err := filepath.Abs(origRoot); err == nil {
			canonOrigRoot = filepath.Clean(a)
		}
	}
	for i, r := range op.Resources {
		if r.Kind == models.ResourceKindLocalDirectory && canonOrigRoot != "" {
			cand := strings.TrimSpace(r.LocalPath)
			if resolved, err := filepath.EvalSymlinks(cand); err == nil && filepath.Clean(resolved) == canonOrigRoot {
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

	secTaskDir, err := safeSubDir(filepath.Join(canonBase, ".secondary"), storageKey)
	if err != nil {
		return nil, err
	}
	secParentCreated := false
	ensureSecParent := func() error {
		if secParentCreated {
			return nil
		}
		secID, err := mkdirExclusiveNoFollow(root, 0o755, ".secondary", storageKey)
		if err != nil {
			return err
		}
		*created = append(*created, createdArtifact{kind: "dir", dir: *secID})
		ledger.Secondary = secID
		if err := writeAllocationLedger(root, storageKey, ledger); err != nil {
			return err
		}
		secParentCreated = true
		return nil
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
		secBranch = "cotask/" + strings.ToLower(displayName)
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
			if err := ensureSecParent(); err != nil {
				return nil, err
			}
			secRoot, err := ensureClone(ctx, canonBase, r.RepoURL)
			if err != nil {
				return nil, fmt.Errorf("secondary resource %q: %w", r.Name, err)
			}
			slug := nextSlug(r, i)
			secDir, err := safeSubDir(secTaskDir, slug)
			if err != nil {
				return nil, err
			}
			canonSecRoot := canonicalRepoPath(secRoot)
			secContainerRel := ".secondary/" + storageKey + "/" + slug
			usedBranch, secBase, secWtAbs, secWtID, err := provisionWorktree(ctx, root, canonBase, canonSecRoot, secContainerRel, secBranch, r.BaseBranch, taskID, storageKey+"-"+slug, r.SparsePaths, ledger, storageKey, false)
			if secWtID != nil {
				*created = append(*created, createdArtifact{kind: "worktree", repoRoot: canonSecRoot, dir: *secWtID})
			}
			if err != nil {
				return nil, fmt.Errorf("secondary resource %q: %w", r.Name, err)
			}
			_ = secDir
			out = append(out, provisionedResource{
				ID:            r.ID,
				Kind:          r.Kind,
				Name:          r.Name,
				Path:          secWtAbs,
				RepoURL:       r.RepoURL,
				BaseBranch:    secBase,
				Branch:        usedBranch,
				SparsePaths:   r.SparsePaths,
				ExecutionMode: models.ExecutionModeWorktree,
				IsPrimary:     false,
			})
		case models.ResourceKindLocalDirectory:
			if strings.TrimSpace(r.LocalPath) == "" {
				continue
			}
			secMode := r.ExecutionMode
			if secMode == "" {
				secMode = models.ExecutionModeWorktree
			}
			absSec, err := validateInPlaceDir(r.LocalPath, canonBase, secMode == models.ExecutionModeInPlace)
			if err != nil {
				return nil, fmt.Errorf("secondary local resource %q: %w", r.Name, err)
			}
			if secMode == models.ExecutionModeInPlace {
				out = append(out, provisionedResource{
					ID:            r.ID,
					Kind:          r.Kind,
					Name:          r.Name,
					Path:          absSec,
					BaseBranch:    r.BaseBranch,
					SparsePaths:   nil,
					ExecutionMode: models.ExecutionModeInPlace,
					IsPrimary:     false,
				})
			} else {
				if err := ensureSecParent(); err != nil {
					return nil, err
				}
				slug := nextSlug(r, i)
				secDir, err := safeSubDir(secTaskDir, slug)
				if err != nil {
					return nil, err
				}
				canonAbsSec := canonicalRepoPath(absSec)
				secContainerRel := ".secondary/" + storageKey + "/" + slug
				usedBranch, secBase, secWtAbs, secWtID, err := provisionWorktree(ctx, root, canonBase, canonAbsSec, secContainerRel, secBranch, r.BaseBranch, taskID, storageKey+"-"+slug, r.SparsePaths, ledger, storageKey, false)
				if secWtID != nil {
					*created = append(*created, createdArtifact{kind: "worktree", repoRoot: canonAbsSec, dir: *secWtID})
				}
				if err != nil {
					return nil, fmt.Errorf("secondary local resource %q: %w", r.Name, err)
				}
				_ = secDir
				out = append(out, provisionedResource{
					ID:            r.ID,
					Kind:          r.Kind,
					Name:          r.Name,
					Path:          secWtAbs,
					BaseBranch:    secBase,
					Branch:        usedBranch,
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

func collectProtectedInPlacePaths(op *models.WorkspaceOp) []string {
	var out []string
	add := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return
		}
		if resolved, err := filepath.EvalSymlinks(raw); err == nil {
			out = append(out, filepath.Clean(resolved))
		} else if abs, err := filepath.Abs(raw); err == nil {
			out = append(out, filepath.Clean(abs))
		}
	}
	if op.ExecutionMode == models.ExecutionModeInPlace {
		add(op.Path)
		add(op.Root)
	}
	for _, r := range op.Resources {
		if r.Kind == models.ResourceKindLocalDirectory && r.ExecutionMode == models.ExecutionModeInPlace {
			add(r.LocalPath)
		}
	}
	return out
}

func overlapsProtected(target string, protected []string) bool {
	if len(protected) == 0 {
		return false
	}
	cand := filepath.Clean(target)
	if resolved, err := filepath.EvalSymlinks(target); err == nil {
		cand = filepath.Clean(resolved)
	}
	for _, p := range protected {
		if pathsOverlap(cand, p) {
			return true
		}
	}
	return false
}

// cleanupWorkspace removes ONLY verified daemon-owned artifacts recorded in
// .allocations/<storageKey>.json whose OS (Dev, Ino) directory identity matches
// and whose TaskID owner matches. It performs two-phase Git + filesystem
// cleanup, keeps the ledger intact on any error or cancellation, and writes a
// permanent terminal tombstone before unlinking the ledger once cleanup
// succeeds. Keyless legacy requests never delete unverified directories.
func cleanupWorkspace(ctx context.Context, op *models.WorkspaceOp) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if op == nil {
		return fmt.Errorf("missing workspace operation")
	}
	canonBase, err := canonicalWorkspaceBase()
	if err != nil {
		return err
	}
	protected := collectProtectedInPlacePaths(op)
	for _, p := range protected {
		if pathsOverlap(p, canonBase) {
			return fmt.Errorf("refusing cleanup: in_place directory overlaps daemon workspace storage")
		}
	}
	root, err := os.OpenRoot(canonBase)
	if err != nil {
		return fmt.Errorf("open workspace base: %w", err)
	}
	defer root.Close()

	if _, err := verifyNoFollowExistingDir(root, ".meta"); err != nil {
		return err
	}
	if _, err := verifyNoFollowExistingDir(root, ".secondary"); err != nil {
		return err
	}

	storageKey := safeName(op.StorageKey)
	if storageKey == "" {
		if strings.TrimSpace(op.Path) != "" {
			if canonTarget, rerr := filepath.EvalSymlinks(op.Path); rerr == nil {
				if rel, relErr := filepath.Rel(canonBase, filepath.Clean(canonTarget)); relErr != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					return fmt.Errorf("workspace path is outside daemon storage")
				}
			}
		}
		return fmt.Errorf("refusing cleanup of unverified workspace without storageKey")
	}

	reqTaskID := strings.TrimSpace(op.TaskID)
	if reqTaskID == "" {
		return fmt.Errorf("workspace cleanup requires a non-empty taskId")
	}

	unlockAlloc := lockAlloc(storageKey)
	defer unlockAlloc()

	if err := ctx.Err(); err != nil {
		return err
	}

	rec, found, err := readAllocationLedger(root, storageKey)
	if err != nil {
		return err
	}
	if !found || rec == nil {
		tomb, tombFound, terr := readAllocationTombstone(root, storageKey)
		if terr != nil {
			return terr
		}
		if tombFound {
			tombOwner := strings.TrimSpace(tomb.TaskID)
			if tomb.StorageKey != storageKey || tombOwner == "" || tombOwner != reqTaskID {
				return fmt.Errorf("refusing cleanup replay: tombstone owner %q / key %q does not match taskId %q / key %q", tombOwner, tomb.StorageKey, reqTaskID, storageKey)
			}
			return nil
		}
		// Cleanup arrived before (or without) an allocation ledger: atomically
		// write a permanent tombstone carrying the owner taskId so any late
		// provisionWorkspace aborts.
		return writeAllocationTombstone(root, storageKey, reqTaskID)
	}

	ownerTaskID := strings.TrimSpace(rec.TaskID)
	if ownerTaskID == "" {
		return fmt.Errorf("refusing cleanup: allocation ledger %q has no owner taskId", storageKey)
	}
	if ownerTaskID != reqTaskID {
		return fmt.Errorf("refusing cleanup: taskId %q does not match allocation owner %q", reqTaskID, ownerTaskID)
	}
	recMode := rec.ExecutionMode
	if recMode == "" {
		recMode = models.ExecutionModeWorktree
	}
	if op.ExecutionMode != "" && op.ExecutionMode != recMode {
		return fmt.Errorf("refusing cleanup: executionMode %q does not match recorded mode %q", op.ExecutionMode, recMode)
	}

	if err := cleanupLedgerLocked(ctx, root, canonBase, rec, op, protected); err != nil {
		werr := writeAllocationLedgerForCleanup(root, storageKey, rec)
		return errors.Join(err, werr)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Persist terminal tombstone atomically BEFORE unlinking the ledger so the
	// storageKey can never be replayed or re-allocated after cleanup succeeds.
	if err := writeAllocationTombstone(root, storageKey, ownerTaskID); err != nil {
		return err
	}
	return removeAllocationLedger(root, storageKey)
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
