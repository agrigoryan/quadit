//go:build unix

package runner

import (
	"errors"
	"os"
	"syscall"
)

// tryLock takes f's lock for this process, or answers errLocked at once
// when another holder has it. Two opens of one file are two holders, even
// in one process, so a folder's lock keeps two runs of one runner apart.
// The system lets it go when f is closed or the process ends, however it
// ends.
func tryLock(f *os.File) error {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return errLocked
	}
	return err
}

// removeFreeLock removes the lock file at path unless something holds it:
// taken here first, then removed while held, so nothing takes the file
// being removed meanwhile. A file that cannot be opened is left as it is.
func removeFreeLock(path string) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return
	}
	defer f.Close()
	if tryLock(f) == nil {
		_ = os.Remove(path)
	}
}
