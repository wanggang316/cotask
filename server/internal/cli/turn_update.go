package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// turnWarning checks the binary on the turn's PATH, which can differ from
// the running daemon. A release check also catches an old CLI and daemon
// installed together. Neither check can fail the turn.
func turnWarning(ctx context.Context, path, daemonVersion string) string {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	current := installedVersion(ctx, path)
	if current == "" {
		return ""
	}
	target := daemonVersion
	if os.Getenv("COTASK_NO_UPDATE_CHECK") == "" && os.Getenv("CI") == "" {
		latest, _ := latestVersion(ctx, false)
		if compareVersions(latest, target) > 0 {
			target = latest
		}
	}
	if compareVersions(target, current) <= 0 {
		return ""
	}
	return fmt.Sprintf("Warning: installed cotask %s is older than %s. Continue this turn without updating. After active turns finish, the operator can run `cotask upgrade` (Homebrew) or replace the cotask binary on PATH with the latest release.", current, numericVersion(target))
}

func installedVersion(ctx context.Context, path string) string {
	for _, dir := range filepath.SplitList(path) {
		// Never run a probe from the task workspace via a relative PATH.
		if !filepath.IsAbs(dir) {
			return ""
		}
		bin, err := exec.LookPath(filepath.Join(dir, "cotask"))
		if err != nil {
			continue
		}
		// A job can set PATH. Do not let it select an arbitrary program
		// to run outside the agent sandbox.
		exe, _ := os.Executable()
		if dir != filepath.Dir(exe) && !slices.Contains(filepath.SplitList(os.Getenv("PATH")), dir) {
			return ""
		}
		cmd := exec.CommandContext(ctx, bin, "--version")
		cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
		cmd.WaitDelay = 100 * time.Millisecond
		out, err := cmd.Output()
		if err != nil {
			return ""
		}
		version, ok := strings.CutPrefix(strings.TrimSpace(string(out)), "cotask ")
		if !ok {
			return ""
		}
		return numericVersion(version)
	}
	return ""
}

// Only put numbers from the probe or release metadata in the prompt.
func numericVersion(raw string) string {
	v, ok := parseVersion(raw)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2])
}
