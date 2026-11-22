//go:build unix

package agent

import (
	"os/exec"
	"syscall"
	"time"
)

// Isolate puts the command in a process group of its own and makes a cancel
// of its context kill the whole group. An agent CLI starts child processes
// (shells, test runners); without this they survive a stopped turn, keep the
// output pipe open, and block the daemon.
func Isolate(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return KillGroup(cmd) }
	cmd.WaitDelay = 5 * time.Second
}

// KillGroup kills the command and every process in its group.
func KillGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}
