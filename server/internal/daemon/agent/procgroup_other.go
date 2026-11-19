//go:build !unix

package agent

import (
	"os/exec"
	"time"
)

// Isolate bounds how long Wait blocks on the output pipes of a killed
// command. Process groups are not available on this platform.
func Isolate(cmd *exec.Cmd) {
	cmd.WaitDelay = 5 * time.Second
}

// KillGroup kills the command.
func KillGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}
