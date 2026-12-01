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

// cloneMu serializes the clones of the daemon: two tasks of one project
// that start together must not clone the repository twice.
var cloneMu sync.Mutex

// clonePath is where the daemon keeps its clone of a repository URL:
// <workspaces>/.repos/<host>/<owner>/<name>. The worktrees of the tasks come
// from this clone, as from the path of a repository on the machine.
func clonePath(base, url string) string {
	u := strings.TrimSuffix(strings.TrimSuffix(url, "/"), ".git")
	if i := strings.Index(u, "://"); i >= 0 {
		u = u[i+3:]
	}
	if at := strings.Index(u, "@"); at >= 0 && at < strings.IndexAny(u+"/", ":/") {
		u = u[at+1:]
	}
	u = strings.Replace(u, ":", "/", 1)
	parts := []string{base, ".repos"}
	for _, p := range strings.Split(u, "/") {
		if p = safeName(p); p != "" && p != "." && p != ".." {
			parts = append(parts, p)
		}
	}
	return filepath.Join(parts...)
}

// ensureClone returns the clone of a repository URL, and clones it the
// first time. The clone has no checkout of its own: the tasks work in
// worktrees. git uses the credentials of the machine (ssh keys, a credential
// helper such as gh) and never asks for a password, which nobody could type.
func ensureClone(ctx context.Context, base, url string) (string, error) {
	cloneMu.Lock()
	defer cloneMu.Unlock()
	dir := clonePath(base, url)
	if _, err := git(ctx, dir, "rev-parse", "--git-dir"); err == nil {
		// A clone from before keeps the URL of the project up to date.
		_, _ = git(ctx, dir, "remote", "set-url", "origin", url)
		return dir, nil
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return "", err
	}
	// A failed clone leaves nothing behind: it goes to a directory of its
	// own and moves into place only when it is complete.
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
	_ = os.RemoveAll(dir) // a directory that is not a repository
	if err := os.Rename(tmp, dir); err != nil {
		return "", err
	}
	return dir, nil
}
