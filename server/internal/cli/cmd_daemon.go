package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gump/cotask/server/internal/daemon"
	"github.com/spf13/cobra"
)

func newDaemonCmd(st *appState) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "daemon",
		Short: "Run the local agent daemon",
		Long: "The agent daemon discovers local agent CLIs (claude, codex, cursor-agent, " +
			"opencode), registers them with the server, and executes claimed tasks.",
	}
	cmd.AddCommand(newDaemonStartCmd(st), newDaemonStopCmd(st), newDaemonStatusCmd(st))
	return cmd
}

func newDaemonStartCmd(st *appState) *cobra.Command {
	var foreground bool
	cmd := &cobra.Command{
		Use:   "start",
		Short: "Start the agent daemon",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			if foreground {
				return runDaemonForeground(cmd, st)
			}
			return startDaemonDetached(cmd, st)
		},
	}
	cmd.Flags().BoolVar(&foreground, "foreground", false, "run in the foreground instead of detaching")
	return cmd
}

func runDaemonForeground(cmd *cobra.Command, st *appState) error {
	id, err := daemonInstanceID()
	if err != nil {
		return err
	}
	host := deviceName()
	logger := log.New(os.Stdout, "", log.LstdFlags)
	return daemon.Run(cmd.Context(), daemon.Options{
		APIURL:     st.client.BaseURL,
		Token:      st.client.Token,
		DaemonID:   id,
		DeviceName: host,
		CLIVersion: cmd.Root().Version,
		Log:        logger,
	})
}

// deviceName is the name of this machine in the list of runtimes.
// COTASK_DEVICE_NAME sets it. On macOS the default is the computer name from
// the system settings, because the host name there follows the network: a
// reverse DNS answer can make it "bogon".
func deviceName() string {
	if name := strings.TrimSpace(os.Getenv("COTASK_DEVICE_NAME")); name != "" {
		return name
	}
	if runtime.GOOS == "darwin" {
		if out, err := exec.Command("scutil", "--get", "ComputerName").Output(); err == nil {
			if name := strings.TrimSpace(string(out)); name != "" {
				return name
			}
		}
	}
	host, _ := os.Hostname()
	if host = strings.TrimSuffix(host, ".local"); host == "" {
		return "unknown"
	}
	return host
}

func startDaemonDetached(cmd *cobra.Command, st *appState) error {
	if info, err := daemon.QueryHealth(cmd.Context()); err == nil {
		fmt.Fprintf(cmd.OutOrStdout(), "daemon already running (pid %d)\n", info.PID)
		return nil
	}

	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate executable: %w", err)
	}
	home, err := cotaskHome()
	if err != nil {
		return err
	}

	logPath := filepath.Join(home, "daemon.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("open log %s: %w", logPath, err)
	}
	defer logFile.Close()
	logStart, _ := logFile.Seek(0, io.SeekEnd)

	var args []string
	if st.apiFlag != "" {
		args = append(args, "--api", st.apiFlag)
	}
	args = append(args, "daemon", "start", "--foreground")

	child := exec.Command(exe, args...)
	child.Stdout = logFile
	child.Stderr = logFile
	child.Stdin = nil
	child.SysProcAttr = sysProcAttrDetached()
	if err := child.Start(); err != nil {
		return fmt.Errorf("start daemon: %w", err)
	}
	pid := child.Process.Pid
	exited := make(chan struct{})
	go func() {
		_ = child.Wait()
		close(exited)
	}()

	if err := os.WriteFile(filepath.Join(home, "daemon.pid"), []byte(strconv.Itoa(pid)), 0o644); err != nil {
		fmt.Fprintf(cmd.ErrOrStderr(), "warning: write pid file: %v\n", err)
	}

	// The health endpoint answers before the daemon registers with the
	// server. The daemon is ready only when it reports its id.
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-exited:
			cleanupPidFile()
			return fmt.Errorf("the daemon stopped: %s", lastLogLine(logPath, logStart))
		case <-time.After(300 * time.Millisecond):
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		info, err := daemon.QueryHealth(ctx)
		cancel()
		if err == nil && info.DaemonID != "" {
			fmt.Fprintf(cmd.OutOrStdout(), "daemon started (pid %d, id %s)\n", info.PID, info.DaemonID)
			return nil
		}
	}
	return fmt.Errorf("daemon did not become healthy within 30s; see %s", logPath)
}

// lastLogLine returns the last line that the daemon wrote to its log after
// the offset. It tells the user why the daemon stopped.
func lastLogLine(path string, offset int64) string {
	data, err := os.ReadFile(path)
	if err != nil || int64(len(data)) <= offset {
		return "see " + path
	}
	lines := strings.Split(strings.TrimSpace(string(data[offset:])), "\n")
	return strings.TrimPrefix(lines[len(lines)-1], "error: ")
}

func newDaemonStatusCmd(_ *appState) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show the agent daemon status",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), 2*time.Second)
			defer cancel()
			info, err := daemon.QueryHealth(ctx)
			if err != nil {
				fmt.Fprintln(cmd.OutOrStdout(), "daemon: not running")
				return nil
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "daemon: %s (pid %d)\n", info.Status, info.PID)
			fmt.Fprintf(out, "id:     %s\n", info.DaemonID)
			fmt.Fprintf(out, "uptime: %s\n", info.Uptime)
			if len(info.Agents) == 0 {
				fmt.Fprintln(out, "agents: none")
			} else {
				fmt.Fprintf(out, "agents: %s\n", strings.Join(info.Agents, ", "))
			}
			return nil
		},
	}
}

func newDaemonStopCmd(_ *appState) *cobra.Command {
	return &cobra.Command{
		Use:   "stop",
		Short: "Stop the agent daemon",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), 3*time.Second)
			defer cancel()
			if err := daemon.RequestShutdown(ctx); err == nil {
				if waitDaemonGone(5 * time.Second) {
					cleanupPidFile()
					fmt.Fprintln(cmd.OutOrStdout(), "daemon stopped")
					return nil
				}
			}
			if killByPidFile() {
				cleanupPidFile()
				fmt.Fprintln(cmd.OutOrStdout(), "daemon stopped (via signal)")
				return nil
			}
			fmt.Fprintln(cmd.OutOrStdout(), "daemon not running")
			return nil
		},
	}
}

// cotaskHome returns the ~/.cotask directory, creating it if needed.
func cotaskHome() (string, error) {
	// COTASK_HOME moves the daemon's files (id, pid, log), so that a second
	// daemon does not share them with the usual one.
	dir := os.Getenv("COTASK_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".cotask")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

// daemonInstanceID reads (or generates and persists) a stable per-machine
// daemon id at ~/.cotask/daemon.id so runtimes upsert consistently.
func daemonInstanceID() (string, error) {
	home, err := cotaskHome()
	if err != nil {
		return "", err
	}
	path := filepath.Join(home, "daemon.id")
	if data, err := os.ReadFile(path); err == nil {
		if id := strings.TrimSpace(string(data)); id != "" {
			return id, nil
		}
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	id := hex.EncodeToString(buf)
	if err := os.WriteFile(path, []byte(id), 0o600); err != nil {
		return "", err
	}
	return id, nil
}

// waitDaemonGone polls the loopback health endpoint until it stops responding.
func waitDaemonGone(d time.Duration) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		_, err := daemon.QueryHealth(ctx)
		cancel()
		if err != nil {
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}
	return false
}

// killByPidFile sends SIGTERM to the pid recorded in ~/.cotask/daemon.pid.
func killByPidFile() bool {
	home, err := cotaskHome()
	if err != nil {
		return false
	}
	data, err := os.ReadFile(filepath.Join(home, "daemon.pid"))
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return false
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	if err := proc.Signal(syscall.SIGTERM); err != nil {
		_ = proc.Kill()
	}
	return true
}

func cleanupPidFile() {
	if home, err := cotaskHome(); err == nil {
		_ = os.Remove(filepath.Join(home, "daemon.pid"))
	}
}
