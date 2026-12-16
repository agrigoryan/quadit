// Package privatefile writes files that hold a secret (a login's token, a
// computer's token) so that only the person running the program may read
// them, and so that a reader sees the old file or the new one, never half
// of either.
package privatefile

import (
	"os"
	"path/filepath"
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
