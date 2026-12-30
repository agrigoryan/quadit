// Package runfiles says where an agent's run keeps the files its quadit
// commands save for it to look at: a folder of the run's own among the
// temporary ones, outside every project, so that looking at a task's
// picture leaves nothing in the person's checkout, nor in the commit of a
// worktree. The command line writes there (quadit download)
// and the runner removes it as the run ends. Both name it from the run's id
// alone, as the run's program is given the runner's own temporary folder;
// in a container it is in the container's, which goes with it.
package runfiles

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"

	"github.com/agrigoryan/quadit/internal/id"
)

// Dir is the folder of the run's files, "" for what is no run's id. It is
// made by who first writes in it (Make).
func Dir(run string) string {
	if !id.Valid(run) {
		return ""
	}
	return filepath.Join(os.TempDir(), "quadit-run-"+run)
}

// Make makes the folder dir, or finds it made. The temporary folder may be
// one that other users of the machine write in, so what is there already
// is taken only when it is a folder of nobody else's to read: never a link.
func Make(dir string) error {
	err := os.Mkdir(dir, 0o700)
	if err == nil || !errors.Is(err, fs.ErrExist) {
		return err
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	// Windows gives each user a temporary folder of their own, and no such bits.
	if !st.IsDir() || runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s is not a folder of this run's alone: nothing was saved there", dir)
	}
	return nil
}

// Remove removes the run's files; none there is no error.
func Remove(run string) error {
	dir := Dir(run)
	if dir == "" {
		return nil
	}
	return os.RemoveAll(dir)
}
