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
