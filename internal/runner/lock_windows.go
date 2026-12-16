//go:build windows

package runner

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// tryLock takes f's lock for this process, or answers errLocked at once
// when another holder has it. A lock belongs to the handle that took it,
// so two opens of one file are two holders, even in one process, and a
// folder's lock keeps two runs of one runner apart. The system lets it go
// when f is closed or the process ends, however it ends. One byte far past
// anything written is locked: a lock on Windows keeps other handles from
// the bytes it covers.
func tryLock(f *os.File) error {
	at := windows.Overlapped{OffsetHigh: 0x7fffffff}
	err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &at)
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return errLocked
	}
	return err
}

// removeFreeLock removes the lock file at path unless something holds it.
// A file open anywhere cannot be removed on Windows (every opener here
// opens it without FILE_SHARE_DELETE), and whatever holds its lock holds
// it open: the removal fails then, and the file stays.
func removeFreeLock(path string) { _ = os.Remove(path) }
