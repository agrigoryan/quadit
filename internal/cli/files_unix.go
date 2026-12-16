//go:build unix

// What the command needs of the file system on macOS and Linux: what names
// a file whatever its spelling, and a file replaced whole.

package cli

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// fileIdentity is what names a file whatever its spelling: its device and
// inode, following links. Two paths to one folder have one identity, on a
// volume that does not tell case apart too.
func fileIdentity(path string) (string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return "", errors.New("no identity for " + path)
	}
	// Printed, not converted: the device number is a different integer type on each system.
	return fmt.Sprintf("%d:%d", sys.Dev, sys.Ino), nil
}

// replaceFile renames from over to, which may exist. Whether the rename
// reaches the disk at once is syncDir's.
func replaceFile(from, to string) error { return os.Rename(from, to) }

// syncDir flushes a folder's entries to the disk: the renames and
// removals the crash boundaries rely on survive a power loss.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
