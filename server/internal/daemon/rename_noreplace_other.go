//go:build !darwin && !linux

package daemon

import (
	"errors"
	"os"
)

var errRenameNoReplaceUnsupported = errors.New("atomic no-replace rename is not supported on this platform")

// renameNoReplaceInRoot fails closed on platforms without an atomic no-replace
// rename syscall so callers retain staged entries quarantined in .trash/ rather
// than risking an overwrite of any replacement at toRel.
func renameNoReplaceInRoot(_ *os.Root, _, _ string) error {
	return errRenameNoReplaceUnsupported
}
