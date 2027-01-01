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

// dirIdentity records the relative path and OS file identity (Dev, Ino) of a
// daemon-created directory or file so cleanup verifies identity before deletion
// and quarantines any swapped replacement without deleting it.
type dirIdentity struct {
	Rel string `json:"rel"`
	Dev uint64 `json:"dev"`
	Ino uint64 `json:"ino"`
}

func captureDirIdentity(root *os.Root, rel string) (*dirIdentity, error) {
	fi, err := root.Lstat(rel)
	if err != nil {
		return nil, err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return nil, fmt.Errorf("refusing symlinked or non-directory path %q", rel)
	}
	dev, ino, _ := fileIdentityFunc(fi)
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
	dev, ino, _ := fileIdentityFunc(fi)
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
	RepoRoot string      `json:"repoRoot"`
	Dir      dirIdentity `json:"dir"`
}

type pendingWorktreeRecord struct {
	RepoRoot string `json:"repoRoot"`
	Rel      string `json:"rel"`
	AbsPath  string `json:"absPath"`
	Branch   string `json:"branch"`
	Primary  bool   `json:"primary,omitempty"`
}

type allocationLedger struct {
	StorageKey         string                    `json:"storageKey"`
	TaskID             string                    `json:"taskId"`
	ExecutionMode      string                    `json:"executionMode,omitempty"`
	PrimaryRepoRoot    string                    `json:"primaryRepoRoot,omitempty"`
	PrimaryWorktree    *dirIdentity              `json:"primaryWorktree,omitempty"`
	Scratch            *dirIdentity              `json:"scratch,omitempty"`
	Secondary          *dirIdentity              `json:"secondary,omitempty"`
	SecondaryWorktrees []secondaryWorktreeRecord `json:"secondaryWorktrees,omitempty"`
	PendingWorktrees   []pendingWorktreeRecord   `json:"pendingWorktrees,omitempty"`
	Meta               *dirIdentity              `json:"meta,omitempty"`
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
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, false, err
	}
	var rec allocationLedger
	if err := json.Unmarshal(data, &rec); err != nil {
		return nil, false, fmt.Errorf("decode allocation ledger: %w", err)
	}
	return &rec, true, nil
}

func writeAllocationLedger(root *os.Root, storageKey string, rec *allocationLedger) error {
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
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := writeAtomicRootFile(root, rel, data, 0o600); err != nil {
		return fmt.Errorf("write allocation ledger: %w", err)
	}
	return nil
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
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, true, err
	}
	var tomb allocationTombstone
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&tomb); err != nil {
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

// worktreeOwnedByRepo reports whether relDir under root is a real non-symlink
// directory whose .git file points inside <canonRepoRoot>/.git/worktrees/.
// This proves Git created the checkout for repoRoot and prevents adopting an
// unverified foreign directory on failed or canceled worktree creation.
func worktreeOwnedByRepo(root *os.Root, relDir, repoRoot string) bool {
	if root == nil || relDir == "" || strings.TrimSpace(repoRoot) == "" {
		return false
	}
	fi, err := root.Lstat(relDir)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return false
	}
	gitFileRel := relDir + "/.git"
	gfi, err := root.Lstat(gitFileRel)
	if err != nil || gfi.Mode()&os.ModeSymlink != 0 || !gfi.Mode().IsRegular() {
		return false
	}
	f, err := root.Open(gitFileRel)
	if err != nil {
		return false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 8192))
	if err != nil {
		return false
	}
	line := strings.TrimSpace(string(raw))
	gitDir, ok := strings.CutPrefix(line, "gitdir:")
	if !ok {
		return false
	}
	gitDir = strings.TrimSpace(gitDir)
	if gitDir == "" || !filepath.IsAbs(gitDir) {
		return false
	}
	canonGitDir := filepath.Clean(gitDir)
	if resolved, rerr := filepath.EvalSymlinks(gitDir); rerr == nil {
		canonGitDir = filepath.Clean(resolved)
	}
	canonRepo := canonicalRepoPath(repoRoot)
	wantPrefix := filepath.Join(canonRepo, ".git", "worktrees") + string(filepath.Separator)
	if strings.HasPrefix(canonGitDir, wantPrefix) {
		return true
	}
	// Bare/mirror clone stores worktrees directly under <canonRepo>/worktrees/.
	wantBarePrefix := filepath.Join(canonRepo, "worktrees") + string(filepath.Separator)
	return strings.HasPrefix(canonGitDir, wantBarePrefix)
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

func provisionWorktree(ctx context.Context, root *os.Root, canonBase, repoRoot, relDir, branch, baseBranch, taskID, storageKey string, sparsePaths []string, ledger *allocationLedger, ledgerKey string, isPrimary bool) (usedBranch, usedBase string, dirID *dirIdentity, err error) {
	if err := ctx.Err(); err != nil {
		return "", "", nil, err
	}
	unlock := lockRepo(repoRoot)
	defer unlock()
	if err := ctx.Err(); err != nil {
		return "", "", nil, err
	}
	if _, err := git(ctx, repoRoot, "rev-parse", "--git-dir"); err != nil {
		return "", "", nil, fmt.Errorf("repository root is not a git repository")
	}
	parts := strings.Split(relDir, "/")
	if len(parts) < 2 {
		return "", "", nil, fmt.Errorf("invalid worktree relative path %q", relDir)
	}
	if _, err := ensureNoFollowSubDir(root, 0o755, parts[:len(parts)-1]...); err != nil {
		return "", "", nil, err
	}
	leaf := parts[len(parts)-1]
	if err := validDirSegment(leaf); err != nil {
		return "", "", nil, err
	}
	dir := filepath.Join(append([]string{canonBase}, parts...)...)

	if baseBranch == "" {
		baseBranch = defaultBranch(ctx, repoRoot)
	}
	candidate := branch
	if candidate == "" {
		candidate = "cotask/" + shortKeySuffix(storageKey)
	}
	ownerID := strings.TrimSpace(taskID)
	if ownerID == "" {
		return "", "", nil, fmt.Errorf("taskId is required for git worktree allocation")
	}

	if fi, lerr := root.Lstat(relDir); lerr == nil {
		if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			return "", "", nil, fmt.Errorf("refusing symlinked or non-directory worktree leaf %q", relDir)
		}
		return "", "", nil, fmt.Errorf("refusing pre-existing directory at worktree leaf %q", relDir)
	} else if !os.IsNotExist(lerr) {
		return "", "", nil, lerr
	}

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
		if branchOwner(usedBranch) == ownerID && !branchCheckedOutElsewhere(ctx, repoRoot, usedBranch, dir) {
			reuseExisting = true
		} else {
			usedBranch = candidate + "-" + shortKeySuffix(ownerID)
			if branchExists(usedBranch) {
				if branchOwner(usedBranch) == ownerID && !branchCheckedOutElsewhere(ctx, repoRoot, usedBranch, dir) {
					reuseExisting = true
				} else {
					usedBranch = candidate + "-" + shortKeySuffix(storageKey)
				}
			}
		}
	}

	// Persist pending worktree intent BEFORE invoking git worktree add so any
	// crash, cancellation, or failing hook (e.g. post-checkout) leaves a durable
	// record for reconciliation and cleanup.
	if ledger != nil && ledgerKey != "" {
		ledger.PendingWorktrees = append(ledger.PendingWorktrees, pendingWorktreeRecord{
			RepoRoot: repoRoot,
			Rel:      relDir,
			AbsPath:  dir,
			Branch:   usedBranch,
			Primary:  isPrimary,
		})
		if werr := writeAllocationLedger(root, ledgerKey, ledger); werr != nil {
			removePendingWorktree(ledger, repoRoot, relDir)
			return "", "", nil, fmt.Errorf("persist pending worktree intent: %w", werr)
		}
	}

	var gitErr error
	if reuseExisting {
		_, gitErr = git(ctx, repoRoot, "worktree", "add", dir, usedBranch)
	} else {
		sp := startPoint(ctx, repoRoot, baseBranch)
		_, gitErr = git(ctx, repoRoot, "worktree", "add", "--no-track", "-b", usedBranch, dir, sp)
		if gitErr == nil {
			_, _ = git(ctx, repoRoot, "config", "branch."+usedBranch+".cotaskTaskId", ownerID)
		}
	}

	if gitErr != nil {
		// Reconcile partial checkout or Git registration on failure/cancellation.
		if worktreeOwnedByRepo(root, relDir, repoRoot) {
			if captured, cerr := captureDirIdentity(root, relDir); cerr == nil && captured != nil {
				if ledger != nil && ledgerKey != "" {
					removePendingWorktree(ledger, repoRoot, relDir)
					if isPrimary {
						ledger.PrimaryRepoRoot = repoRoot
						ledger.PrimaryWorktree = captured
					} else {
						ledger.SecondaryWorktrees = append(ledger.SecondaryWorktrees, secondaryWorktreeRecord{
							RepoRoot: repoRoot,
							Dir:      *captured,
						})
					}
					if werr := writeAllocationLedger(root, ledgerKey, ledger); werr != nil {
						return usedBranch, baseBranch, captured, errors.Join(gitErr, werr)
					}
				}
				return usedBranch, baseBranch, captured, gitErr
			}
			// Keep pending intent in ledger for retry/quarantine.
			return usedBranch, baseBranch, nil, gitErr
		}
		if _, lerr := root.Lstat(relDir); os.IsNotExist(lerr) {
			if reg, rerr := worktreeRegistered(context.Background(), repoRoot, dir); rerr == nil && reg {
				_, _ = git(context.Background(), repoRoot, "worktree", "prune")
			}
			if reg, rerr := worktreeRegistered(context.Background(), repoRoot, dir); rerr == nil && !reg {
				if ledger != nil && ledgerKey != "" {
					removePendingWorktree(ledger, repoRoot, relDir)
					if werr := writeAllocationLedger(root, ledgerKey, ledger); werr != nil {
						return "", "", nil, errors.Join(gitErr, werr)
					}
				}
			}
		}
		return "", "", nil, gitErr
	}

	dirID, aerr := captureDirIdentity(root, relDir)
	if aerr != nil {
		return usedBranch, baseBranch, nil, fmt.Errorf("worktree leaf %q is not a real directory after creation: %w", relDir, aerr)
	}
	if ledger != nil && ledgerKey != "" {
		removePendingWorktree(ledger, repoRoot, relDir)
		if isPrimary {
			ledger.PrimaryRepoRoot = repoRoot
			ledger.PrimaryWorktree = dirID
		} else {
			ledger.SecondaryWorktrees = append(ledger.SecondaryWorktrees, secondaryWorktreeRecord{
				RepoRoot: repoRoot,
				Dir:      *dirID,
			})
		}
		if werr := writeAllocationLedger(root, ledgerKey, ledger); werr != nil {
			return usedBranch, baseBranch, dirID, fmt.Errorf("persist worktree ledger: %w", werr)
		}
	}
	if err := ctx.Err(); err != nil {
		return usedBranch, baseBranch, dirID, err
	}
	if err := applySparseCheckout(ctx, dir, sparsePaths); err != nil {
		return usedBranch, baseBranch, dirID, err
	}
	if err := ctx.Err(); err != nil {
		return usedBranch, baseBranch, dirID, err
	}
	return usedBranch, baseBranch, dirID, nil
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

// stageForVerifiedDeletion eliminates the TOCTOU window between Lstat/identity
// verification and removal:
//  1. Verifies parent components and checks that id.Rel is a non-symlink entry
//     of the expected type (without calling fileIdentityFunc yet).
//  2. Atomically renames id.Rel into an exclusive daemon-owned staging directory
//     (.trash/op-<rand>/target) under root.
//  3. Calls root.Lstat + fileIdentityFunc on the already-staged entry.
//  4. On identity mismatch or unavailable OS identity, restores stagedRel back
//     to id.Rel only if id.Rel does not exist (otherwise leaves it quarantined
//     in .trash/) and returns an error without deleting anything.
func stageForVerifiedDeletion(root *os.Root, id *dirIdentity, expectDir bool) (opRel, stagedRel string, staged bool, err error) {
	if root == nil || id == nil || id.Rel == "" {
		return "", "", false, nil
	}
	parts := strings.Split(id.Rel, "/")
	if len(parts) > 1 {
		ok, verr := verifyNoFollowExistingDir(root, parts[:len(parts)-1]...)
		if verr != nil || !ok {
			return "", "", false, verr
		}
	}
	if err := validDirSegment(parts[len(parts)-1]); err != nil {
		return "", "", false, err
	}
	fi, lerr := root.Lstat(id.Rel)
	if os.IsNotExist(lerr) {
		return "", "", false, nil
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

	if rerr := root.Rename(id.Rel, stagedRel); rerr != nil {
		_ = root.Remove(opRel)
		if os.IsNotExist(rerr) {
			return "", "", false, nil
		}
		return "", "", false, rerr
	}

	restoreIfAbsent := func() {
		if _, checkErr := root.Lstat(id.Rel); os.IsNotExist(checkErr) {
			if root.Rename(stagedRel, id.Rel) == nil {
				_ = root.Remove(opRel)
			}
		}
	}

	sfi, serr := root.Lstat(stagedRel)
	if serr != nil {
		restoreIfAbsent()
		return "", "", false, serr
	}
	if sfi.Mode()&os.ModeSymlink != 0 || (expectDir && !sfi.IsDir()) || (!expectDir && !sfi.Mode().IsRegular()) {
		restoreIfAbsent()
		return "", "", false, fmt.Errorf("refusing unexpected staged entry type for %q", id.Rel)
	}
	dev, ino, ok := fileIdentityFunc(sfi)
	if !ok {
		restoreIfAbsent()
		return "", "", false, fmt.Errorf("quarantining path %q: OS file identity unavailable", id.Rel)
	}
	if id.Dev == 0 && id.Ino == 0 {
		restoreIfAbsent()
		return "", "", false, fmt.Errorf("quarantining path %q: missing recorded allocation identity", id.Rel)
	}
	if dev != id.Dev || ino != id.Ino {
		restoreIfAbsent()
		if expectDir {
			return "", "", false, fmt.Errorf("quarantining replaced directory %q: directory identity mismatch", id.Rel)
		}
		return "", "", false, fmt.Errorf("quarantining replaced file %q: file identity mismatch", id.Rel)
	}
	return opRel, stagedRel, true, nil
}

// cleanupVerifiedManifest removes only the verified fallback manifest file and
// its empty verified meta directory via atomic stage-then-verify and anchored
// root.Remove, quarantining any replacement or foreign files untouched.
func cleanupVerifiedManifest(root *os.Root, dirID, fileID *dirIdentity) error {
	if root == nil || dirID == nil || dirID.Rel == "" {
		return nil
	}
	if fileID != nil && fileID.Rel != "" {
		fOpRel, _, fStaged, ferr := stageForVerifiedDeletion(root, fileID, false)
		if ferr != nil {
			return ferr
		}
		if fStaged {
			stagedRoot, oerr := root.OpenRoot(fOpRel)
			if oerr != nil {
				return oerr
			}
			rerr := stagedRoot.Remove("target")
			_ = stagedRoot.Close()
			if rerr != nil && !os.IsNotExist(rerr) {
				return rerr
			}
			_ = root.Remove(fOpRel)
		}
	}
	dOpRel, dStagedRel, dStaged, derr := stageForVerifiedDeletion(root, dirID, true)
	if derr != nil {
		return derr
	}
	if !dStaged {
		return nil
	}
	stagedRoot, oerr := root.OpenRoot(dOpRel)
	if oerr != nil {
		return oerr
	}
	rerr := stagedRoot.Remove("target")
	_ = stagedRoot.Close()
	if rerr != nil && !os.IsNotExist(rerr) {
		// Directory was not empty (e.g., foreign file added): restore if absent
		// and fail closed without deleting foreign contents.
		if _, checkErr := root.Lstat(dirID.Rel); os.IsNotExist(checkErr) {
			if root.Rename(dStagedRel, dirID.Rel) == nil {
				_ = root.Remove(dOpRel)
			}
		}
		return rerr
	}
	_ = root.Remove(dOpRel)
	return nil
}

type createdArtifact struct {
	kind     string // "worktree" | "dir"
	repoRoot string
	dir      dirIdentity
}

func removeVerifiedRelWithID(ctx context.Context, root *os.Root, canonBase string, id *dirIdentity, protected []string) error {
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
	opRel, _, staged, err := stageForVerifiedDeletion(root, id, true)
	if err != nil {
		return err
	}
	if !staged {
		return nil
	}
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
	return ctx.Err()
}

// removeVerifiedWorktreeWithID removes a recorded git worktree using atomic
// stage-then-verify under lockRepo:
//  1. Moves the worktree atomically into .trash/op-<rand>/target and verifies
//     its (Dev, Ino) identity inside the private staging directory.
//  2. Repairs Git's worktree pointer to the staged path and runs
//     git worktree remove --force against the staged path ONLY, so Git never
//     touches origAbsPath even if a replacement directory was swapped in there.
//  3. Requires both !worktreeRegistered(origAbsPath) and
//     !worktreeRegistered(stagedAbsPath) with ctx.Err() == nil.
func removeVerifiedWorktreeWithID(ctx context.Context, root *os.Root, canonBase, repoRoot string, id *dirIdentity, protected []string) error {
	if id == nil || id.Rel == "" {
		return nil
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

	opRel, stagedRel, staged, serr := stageForVerifiedDeletion(root, id, true)
	if serr != nil {
		return serr
	}
	if staged {
		stagedAbs := filepath.Join(canonBase, filepath.FromSlash(stagedRel))
		_, _ = git(ctx, repoRoot, "worktree", "repair", stagedAbs)
		if _, gerr := git(ctx, repoRoot, "worktree", "remove", "--force", stagedAbs); gerr != nil {
			// Restore staged worktree back to original location if vacant so a
			// subsequent retry finds it cleanly with matching (Dev, Ino).
			if _, checkErr := root.Lstat(id.Rel); os.IsNotExist(checkErr) {
				if root.Rename(stagedRel, id.Rel) == nil {
					_, _ = git(context.Background(), repoRoot, "worktree", "repair", full)
					_ = root.Remove(opRel)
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
		reg, rerr := worktreeRegistered(ctx, repoRoot, full)
		if rerr != nil {
			return rerr
		}
		if reg {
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
	reg, rerr := worktreeRegistered(ctx, repoRoot, full)
	if rerr != nil {
		return rerr
	}
	if reg {
		return fmt.Errorf("worktree %q is still registered in git after cleanup", id.Rel)
	}
	return nil
}

// reconcilePendingWorktreeLocked cleans up a pending worktree intent recorded
// prior to git worktree add (e.g., after a crash, cancel, or hook failure).
// It ONLY removes a directory on disk if worktreeOwnedByRepo proves Git created
// it for pw.RepoRoot; otherwise it quarantines any foreign directory.
func reconcilePendingWorktreeLocked(ctx context.Context, root *os.Root, canonBase string, pw pendingWorktreeRecord, protected []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if pw.Rel == "" || pw.RepoRoot == "" {
		return nil
	}
	fi, lerr := root.Lstat(pw.Rel)
	if os.IsNotExist(lerr) {
		unlock := lockRepo(pw.RepoRoot)
		defer unlock()
		reg, rerr := worktreeRegistered(ctx, pw.RepoRoot, pw.AbsPath)
		if rerr != nil {
			return rerr
		}
		if reg {
			if _, perr := git(ctx, pw.RepoRoot, "worktree", "prune"); perr != nil {
				return fmt.Errorf("git worktree prune: %w", perr)
			}
		}
		reg, rerr = worktreeRegistered(ctx, pw.RepoRoot, pw.AbsPath)
		if rerr != nil {
			return rerr
		}
		if reg {
			return fmt.Errorf("pending worktree %q is still registered in git after prune", pw.Rel)
		}
		return nil
	}
	if lerr != nil {
		return lerr
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() || !worktreeOwnedByRepo(root, pw.Rel, pw.RepoRoot) {
		return fmt.Errorf("quarantining unverified directory %q for pending worktree", pw.Rel)
	}
	dirID, cerr := captureDirIdentity(root, pw.Rel)
	if cerr != nil {
		return cerr
	}
	return removeVerifiedWorktreeWithID(ctx, root, canonBase, pw.RepoRoot, dirID, protected)
}

// cleanupLedgerLocked removes verified artifacts recorded in rec in reverse
// dependency order, updating rec in memory as each entry succeeds so any failed
// cleanup (including provision rollback) retains only the uncleaned entries in
// the ledger and never deletes a parent container whose child cleanup failed.
func cleanupLedgerLocked(ctx context.Context, root *os.Root, canonBase string, rec *allocationLedger, op *models.WorkspaceOp, protected []string) error {
	if rec == nil {
		return nil
	}
	for len(rec.PendingWorktrees) > 0 {
		last := len(rec.PendingWorktrees) - 1
		pw := rec.PendingWorktrees[last]
		if err := reconcilePendingWorktreeLocked(ctx, root, canonBase, pw, protected); err != nil {
			return err
		}
		rec.PendingWorktrees = rec.PendingWorktrees[:last]
	}
	for len(rec.SecondaryWorktrees) > 0 {
		last := len(rec.SecondaryWorktrees) - 1
		sw := rec.SecondaryWorktrees[last]
		dirID := sw.Dir
		if err := removeVerifiedWorktreeWithID(ctx, root, canonBase, sw.RepoRoot, &dirID, protected); err != nil {
			return err
		}
		rec.SecondaryWorktrees = rec.SecondaryWorktrees[:last]
	}
	if rec.Secondary != nil {
		if err := removeVerifiedRelWithID(ctx, root, canonBase, rec.Secondary, protected); err != nil {
			return err
		}
		rec.Secondary = nil
	}
	if rec.Meta != nil {
		if err := removeVerifiedRelWithID(ctx, root, canonBase, rec.Meta, protected); err != nil {
			return err
		}
		rec.Meta = nil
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
			if err := removeVerifiedWorktreeWithID(ctx, root, canonBase, repoRoot, rec.PrimaryWorktree, protected); err != nil {
				return err
			}
			rec.PrimaryWorktree = nil
		}
		if rec.Scratch != nil {
			if err := removeVerifiedRelWithID(ctx, root, canonBase, rec.Scratch, protected); err != nil {
				return err
			}
			rec.Scratch = nil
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
				werr := writeAllocationLedger(root, storageKey, ledger)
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
			wtRel := repoSlug + "/" + storageKey
			dir := filepath.Join(canonBase, repoSlug, storageKey)
			usedBranch, baseBranch, wtID, err := provisionWorktree(ctx, root, canonBase, canonRepoRoot, wtRel, op.Branch, op.Base, taskID, storageKey, op.SparsePaths, ledger, storageKey, true)
			if wtID != nil {
				created = append(created, createdArtifact{kind: "worktree", repoRoot: canonRepoRoot, dir: *wtID})
			}
			if err != nil {
				return nil, err
			}
			res = &workspaceResult{
				Path:          dir,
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
		manifestPath, metaID, _, err := writeWorkspaceManifest(root, canonBase, storageKey, workspaceManifest{
			TaskName:      displayName,
			WorkspacePath: res.Path,
			ExecutionMode: res.ExecutionMode,
			Resources:     manifestResources,
		})
		if metaID != nil {
			created = append(created, createdArtifact{kind: "dir", dir: *metaID})
			ledger.Meta = metaID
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
			secWorktreeRel := ".secondary/" + storageKey + "/" + slug
			usedBranch, secBase, secWtID, err := provisionWorktree(ctx, root, canonBase, canonSecRoot, secWorktreeRel, secBranch, r.BaseBranch, taskID, storageKey+"-"+slug, r.SparsePaths, ledger, storageKey, false)
			if secWtID != nil {
				*created = append(*created, createdArtifact{kind: "worktree", repoRoot: canonSecRoot, dir: *secWtID})
			}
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
				secWorktreeRel := ".secondary/" + storageKey + "/" + slug
				usedBranch, secBase, secWtID, err := provisionWorktree(ctx, root, canonBase, canonAbsSec, secWorktreeRel, secBranch, r.BaseBranch, taskID, storageKey+"-"+slug, r.SparsePaths, ledger, storageKey, false)
				if secWtID != nil {
					*created = append(*created, createdArtifact{kind: "worktree", repoRoot: canonAbsSec, dir: *secWtID})
				}
				if err != nil {
					return nil, fmt.Errorf("secondary local resource %q: %w", r.Name, err)
				}
				out = append(out, provisionedResource{
					ID:            r.ID,
					Kind:          r.Kind,
					Name:          r.Name,
					Path:          secDir,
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
		werr := writeAllocationLedger(root, storageKey, rec)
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
