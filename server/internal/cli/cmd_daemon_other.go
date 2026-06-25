//go:build !unix

package cli

import "syscall"

// sysProcAttrDetached is a no-op on platforms without Setsid.
func sysProcAttrDetached() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{}
}
