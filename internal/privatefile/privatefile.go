// Package privatefile writes files that hold a secret (a login's token, a
// computer's token) so that only the person running the program may read
// them, and so that a reader sees the old file or the new one, never half
// of either.
package privatefile

import (
	"os"
	"path/filepath"
	"time"
)

// Write writes data to path whole: a temporary file beside it, made new
// and kept to the person running the program as it is made (createPrivate),
// written through the handle that made it (never opened again by its
// name, which another could have put something else under meanwhile),
// flushed, then renamed over it. A token is never in a file others may
// read.
func Write(path string, data []byte) error {
	tmp, err := createPrivate(filepath.Dir(path), "."+filepath.Base(path)+".")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = replaceFile(name, path)
	}
	if err != nil {
		_ = os.Remove(name) // the temporary file, when it is still there
		return err
	}
	return syncDir(filepath.Dir(path))
}

// replaceFor is how long a rename a reader holds back is tried again, and
// replacePause the pause between tries.
const (
	replaceFor   = 2 * time.Second
	replacePause = 10 * time.Millisecond
)

// replaceTrying renames from over to with rename, again while held says
// the error is a reader holding the file, until replaceFor is over.
func replaceTrying(from, to string, rename func(from, to string) error, held func(error) bool) error {
	until := time.Now().Add(replaceFor)
	for {
		err := rename(from, to)
		if err == nil || !held(err) || time.Now().After(until) {
			return err
		}
		time.Sleep(replacePause)
	}
}
