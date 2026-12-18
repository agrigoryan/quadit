//go:build windows

package system

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// TryLock takes f's lock for this process, or answers ErrLocked at once
// when another holder has it. A lock belongs to the handle that took it,
// so two opens of one file are two holders, even in one process, and a
// folder's lock keeps two runs of one runner apart. The system lets it go
// when f is closed or the process ends, however it ends. One byte far past
// anything written is locked: a lock on Windows keeps other handles from
// the bytes it covers.
func TryLock(f *os.File) error {
	at := windows.Overlapped{OffsetHigh: 0x7fffffff}
	err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &at)
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return ErrLocked
	}
	return err
}

// TryLockShared takes f's lock shared with other shared holders, or
// answers ErrLocked at once when an exclusive holder has it: the same
// byte as TryLock's.
func TryLockShared(f *os.File) error {
	at := windows.Overlapped{OffsetHigh: 0x7fffffff}
	err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &at)
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return ErrLocked
	}
	return err
}
