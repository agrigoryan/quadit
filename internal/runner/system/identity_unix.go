//go:build unix

// What a runner and the commands need of the file system on macOS and
// Linux: what names a file whatever its spelling.

package system

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// FolderIdentity is what names a file whatever its spelling: its device and
// inode, following links. Two paths to one folder have one identity, on a
// volume that does not tell case apart too.
func FolderIdentity(path string) (string, error) {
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

// FileIdentity is the identity of the file f holds open (its device and
// inode), whatever path it was opened by.
func FileIdentity(f *os.File) (string, error) {
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return "", errors.New("no identity for " + f.Name())
	}
	return fmt.Sprintf("%d:%d", sys.Dev, sys.Ino), nil
}
