package daemon

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

const managedCloneMarker = ".cotask-managed-clone"

// cloneMu serializes the clones of the daemon: two tasks of one project
// that start together must not clone the repository twice.
var cloneMu sync.Mutex

func cloneRelParts(url string) []string {
	u := strings.TrimSuffix(strings.TrimSuffix(url, "/"), ".git")
	if i := strings.Index(u, "://"); i >= 0 {
		u = u[i+3:]
	}
	if at := strings.Index(u, "@"); at >= 0 && at < strings.IndexAny(u+"/", ":/") {
		u = u[at+1:]
	}
	u = strings.Replace(u, ":", "/", 1)
	parts := []string{".repos"}
	for _, p := range strings.Split(u, "/") {
		if p = safeName(p); p != "" && p != "." && p != ".." {
			parts = append(parts, p)
		}
	}
	return parts
}

// clonePath is where the daemon keeps its clone of a repository URL:
// <workspaces>/.repos/<host>/<owner>/<name>. The worktrees of the tasks come
// from this clone, as from the path of a repository on the machine.
func clonePath(base, url string) string {
	parts := append([]string{base}, cloneRelParts(url)...)
	return filepath.Join(parts...)
}

// ensureClone returns the clone of a repository URL, and clones it the
// first time. Every path component under <base>/.repos is validated through
// os.OpenRoot to reject symlinks, and managed clones carry an internal
// .cotask-managed-clone marker so pre-existing unmanaged directories are never
// overwritten, deleted, or mutated.
func ensureClone(ctx context.Context, base, url string) (string, error) {
	cloneMu.Lock()
	defer cloneMu.Unlock()

	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		return "", fmt.Errorf("prepare workspace base: %w", err)
	}
	baseFI, err := os.Lstat(base)
	if err != nil {
		return "", fmt.Errorf("stat workspace base: %w", err)
	}
	if baseFI.Mode()&os.ModeSymlink != 0 || !baseFI.IsDir() {
		return "", fmt.Errorf("workspace base must be a real directory")
	}
	canonBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		return "", fmt.Errorf("resolve workspace base: %w", err)
	}
	canonBase = filepath.Clean(canonBase)

	relParts := cloneRelParts(url)
	if len(relParts) < 2 {
		return "", fmt.Errorf("invalid repository clone URL")
	}
	root, err := os.OpenRoot(canonBase)
	if err != nil {
		return "", fmt.Errorf("open workspace base: %w", err)
	}
	defer root.Close()

	parentParts := relParts[:len(relParts)-1]
	if _, err := ensureNoFollowSubDir(root, 0o755, parentParts...); err != nil {
		return "", fmt.Errorf("prepare clone parent: %w", err)
	}
	relDir := strings.Join(relParts, "/")
	dir := filepath.Join(append([]string{canonBase}, relParts...)...)

	fi, lerr := root.Lstat(relDir)
	if lerr == nil {
		if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			return "", fmt.Errorf("refusing symlinked or non-directory clone path")
		}
		markerRel := relDir + "/.git/" + managedCloneMarker
		mfi, merr := root.Lstat(markerRel)
		if merr != nil || mfi.Mode()&os.ModeSymlink != 0 || !mfi.Mode().IsRegular() {
			return "", fmt.Errorf("refusing unmanaged directory at clone target")
		}
		unlock := lockRepo(dir)
		defer unlock()
		if _, gerr := git(ctx, dir, "rev-parse", "--git-dir"); gerr != nil {
			return "", fmt.Errorf("managed clone directory is corrupted: %w", gerr)
		}
		// Keep the remote URL of this daemon-owned clone up to date.
		_, _ = git(ctx, dir, "remote", "set-url", "origin", url)
		return dir, nil
	}
	if !os.IsNotExist(lerr) {
		return "", lerr
	}

	// A failed clone leaves nothing behind: it goes to a directory of its
	// own and moves into place only when it is complete and stamped.
	tmp, err := os.MkdirTemp(filepath.Dir(dir), ".clone-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	cmd := exec.CommandContext(ctx, "git", "clone", "--quiet", "--no-checkout", "--", url, tmp)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never")
	if out, err := cmd.CombinedOutput(); err != nil {
		reason := lastNonEmptyLine(string(out))
		if reason == "" {
			reason = err.Error()
		}
		return "", fmt.Errorf("git clone %s: %s", url, reason)
	}
	markerPath := filepath.Join(tmp, ".git", managedCloneMarker)
	if err := os.WriteFile(markerPath, []byte("cotask-managed-clone\n"), 0o600); err != nil {
		return "", fmt.Errorf("write managed clone marker: %w", err)
	}
	// Re-check that target leaf does not exist before renaming into place.
	if _, serr := root.Lstat(relDir); !os.IsNotExist(serr) {
		return "", fmt.Errorf("refusing to overwrite existing clone target")
	}
	if err := os.Rename(tmp, dir); err != nil {
		return "", err
	}
	// Verify the final clone leaf is a real non-symlink directory.
	afterFI, aerr := root.Lstat(relDir)
	if aerr != nil || afterFI.Mode()&os.ModeSymlink != 0 || !afterFI.IsDir() {
		return "", fmt.Errorf("clone target is not a real directory")
	}
	return dir, nil
}
