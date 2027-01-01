//go:build linux

package daemon

import (
	"fmt"
	"os"
	"path"
	"runtime"
	"strings"

	"golang.org/x/sys/unix"
)

// renameNoReplaceInRoot atomically renames fromRel to toRel under root using
// Linux renameat2(RENAME_NOREPLACE) on single-component basenames opened from
// verified non-symlink parent directories. It fails with EEXIST rather than
// overwriting any existing entry at toRel.
func renameNoReplaceInRoot(root *os.Root, fromRel, toRel string) error {
	fromParent, fromBase, err := splitVerifiedParent(root, fromRel)
	if err != nil {
		return err
	}
	toParent, toBase, err := splitVerifiedParent(root, toRel)
	if err != nil {
		return err
	}
	fromDir, err := root.Open(fromParent)
	if err != nil {
		return err
	}
	defer fromDir.Close()
	toDir, err := root.Open(toParent)
	if err != nil {
		return err
	}
	defer toDir.Close()
	err = unix.Renameat2(int(fromDir.Fd()), fromBase, int(toDir.Fd()), toBase, unix.RENAME_NOREPLACE)
	runtime.KeepAlive(fromDir)
	runtime.KeepAlive(toDir)
	return err
}

func splitVerifiedParent(root *os.Root, rel string) (parent, base string, err error) {
	parts := strings.Split(rel, "/")
	if len(parts) == 0 {
		return "", "", fmt.Errorf("empty relative path")
	}
	base = parts[len(parts)-1]
	if err := validDirSegment(base); err != nil {
		return "", "", err
	}
	if len(parts) == 1 {
		return ".", base, nil
	}
	ok, verr := verifyNoFollowExistingDir(root, parts[:len(parts)-1]...)
	if verr != nil {
		return "", "", verr
	}
	if !ok {
		return "", "", os.ErrNotExist
	}
	return path.Join(parts[:len(parts)-1]...), base, nil
}
