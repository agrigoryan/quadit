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

// OpenLockFile opens the lock file at path to read and write, with flag's
// O_CREATE and O_EXCL, sharing its deletion as Unix does: a lock file in
// a folder that goes while it is held (a worktree's admin dir, which `git
// worktree remove` deletes; a group's hold file, removed once the group
// is proven gone) does not keep its folder from going. Windows takes such
// a file's name away at once where the file system deletes as POSIX does
// (NTFS since Windows 10 1809); elsewhere the name stays until the last
// handle closes, and its folder with it.
func OpenLockFile(path string, flag int) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	var disposition uint32 = windows.OPEN_EXISTING
	switch {
	case flag&os.O_CREATE != 0 && flag&os.O_EXCL != 0:
		disposition = windows.CREATE_NEW
	case flag&os.O_CREATE != 0:
		disposition = windows.OPEN_ALWAYS
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, disposition, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}
