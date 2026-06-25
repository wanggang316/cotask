//go:build unix

package cli

import "syscall"

// sysProcAttrDetached starts the daemon child in a new session so it survives
// the parent shell's exit.
func sysProcAttrDetached() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}
