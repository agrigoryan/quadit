//go:build unix

package system

import (
	"errors"
	"os"
	"syscall"
)

// TryLock takes f's lock for this process, or answers ErrLocked at once
// when another holder has it. Two opens of one file are two holders, even
// in one process, so a folder's lock keeps two runs of one runner apart.
// The system lets it go when f is closed or the process ends, however it
// ends.
func TryLock(f *os.File) error {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return ErrLocked
	}
	return err
}

// TryLockShared takes f's lock shared with other shared holders, or
// answers ErrLocked at once when an exclusive holder has it.
func TryLockShared(f *os.File) error {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return ErrLocked
	}
	return err
}

// OpenLockFile opens the lock file at path to read and write, with flag's
// O_CREATE and O_EXCL: kept to its owner when made.
func OpenLockFile(path string, flag int) (*os.File, error) {
	return os.OpenFile(path, os.O_RDWR|flag, 0o600)
}
