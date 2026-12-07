package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/gump/cotask/server/internal/daemon"
	"github.com/spf13/cobra"
)

// skipUpdateCheck marks commands after which no update notice is printed.
const skipUpdateCheck = "cotask/skip-update-check"

func newUpgradeCmd(st *appState) *cobra.Command {
	var checkOnly bool
	cmd := &cobra.Command{
		Use:     "upgrade",
		Aliases: []string{"update"},
		Short:   "Update cotask to the latest version",
		Long: "Checks for a newer cotask CLI. When cotask was installed with Homebrew, it runs " +
			"`brew upgrade " + brewFormula + "` and restarts the agent daemon if it was running.",
		Annotations: map[string]string{skipUpdateCheck: "true"},
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			current := cmd.Root().Version

			ctx, cancel := context.WithTimeout(cmd.Context(), 15*time.Second)
			latest, err := latestVersion(ctx, true)
			cancel()
			if err != nil {
				return fmt.Errorf("check for a new version: %w", err)
			}
			if compareVersions(latest, current) <= 0 {
				fmt.Fprintf(out, "cotask %s is the latest version.\n", current)
				return nil
			}
			fmt.Fprintf(out, "A new version of cotask is available: %s → %s\n", current, latest)
			if checkOnly {
				fmt.Fprintln(out, "Run `cotask upgrade` to update.")
				return nil
			}

			exe, err := os.Executable()
			if err != nil {
				return fmt.Errorf("locate executable: %w", err)
			}
			if !isHomebrewInstall(exe) {
				fmt.Fprintf(out, "This cotask was not installed with Homebrew. Install it with:\n\n  brew install %s\n\n", brewFormula)
				fmt.Fprintf(out, "or download the build for this machine from\nhttps://github.com/wanggang316/cotask/releases/tag/%s%s\n", releaseTagPrefix, latest)
				return nil
			}
			return brewUpgrade(cmd, st, exe)
		},
	}
	cmd.Flags().BoolVar(&checkOnly, "check", false, "only report whether a new version exists")
	return cmd
}

// brewUpgrade upgrades the formula, then restarts a running daemon on the new
// binary: the old process keeps running the old version until it restarts.
func brewUpgrade(cmd *cobra.Command, st *appState, exe string) error {
	resolved, err := filepath.EvalSymlinks(exe)
	if err != nil {
		resolved = exe
	}
	prefix := resolved[:strings.Index(filepath.ToSlash(resolved), "/Cellar/cotask/")]
	brew := filepath.Join(prefix, "bin", "brew")
	if _, err := os.Stat(brew); err != nil {
		if brew, err = exec.LookPath("brew"); err != nil {
			return fmt.Errorf("brew not found: run `brew upgrade %s`", brewFormula)
		}
	}

	healthCtx, cancel := context.WithTimeout(cmd.Context(), 2*time.Second)
	_, healthErr := daemon.QueryHealth(healthCtx)
	cancel()
	daemonRunning := healthErr == nil

	run := func(args ...string) error {
		c := exec.CommandContext(cmd.Context(), brew, args...)
		c.Stdout = cmd.OutOrStdout()
		c.Stderr = cmd.ErrOrStderr()
		c.Stdin = os.Stdin
		return c.Run()
	}
	// brew refreshes taps at most once a day by itself; the release may be
	// newer than that.
	if err := run("update", "--quiet"); err != nil {
		return fmt.Errorf("brew update: %w", err)
	}
	if err := run("upgrade", brewFormula); err != nil {
		return fmt.Errorf("brew upgrade: %w", err)
	}

	if !daemonRunning {
		return nil
	}
	fmt.Fprintln(cmd.OutOrStdout(), "Restarting the agent daemon on the new version…")
	stopDaemon(cmd.Context())
	args := []string{}
	if st.apiFlag != "" {
		args = append(args, "--api", st.apiFlag)
	}
	args = append(args, "daemon", "start")
	start := exec.CommandContext(cmd.Context(), filepath.Join(prefix, "bin", "cotask"), args...)
	start.Stdout = cmd.OutOrStdout()
	start.Stderr = cmd.ErrOrStderr()
	if err := start.Run(); err != nil {
		return fmt.Errorf("restart the daemon (run `cotask daemon start`): %w", err)
	}
	return nil
}

// printUpdateNotice runs after a command: at most once a day it asks GitHub
// for the newest release, and tells a person at a terminal when one is newer.
func printUpdateNotice(cmd *cobra.Command) {
	for c := cmd; c != nil; c = c.Parent() {
		if c.Annotations[skipUpdateCheck] != "" {
			return
		}
	}
	if strings.HasPrefix(cmd.Name(), "__complete") || cmd.Name() == "completion" ||
		(cmd.Parent() != nil && cmd.Parent().Name() == "completion") {
		return
	}
	current := cmd.Root().Version
	if !shouldCheckForUpdate(current) {
		return
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 2*time.Second)
	defer cancel()
	latest, _ := latestVersion(ctx, false)
	if notice := updateNotice(current, latest); notice != "" {
		fmt.Fprintln(cmd.ErrOrStderr(), "\n"+notice)
	}
}
