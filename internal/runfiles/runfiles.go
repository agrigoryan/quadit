// Package runfiles says where an agent's run keeps the files its quadit
// commands save for it to look at: a folder of the run's own among the
// temporary ones, outside every project, so that looking at a task's
// picture leaves nothing in the person's checkout, nor in the commit of a
// worktree. The command line writes there (quadit download, quadit render)
// and the runner removes it as the run ends. Both name it from the run's id
// alone, as the run's program is given the runner's own temporary folder;
// in a container it is in the container's, which goes with it.
package runfiles

import (
	"os"
	"path/filepath"

	"github.com/agrigoryan/quadit/internal/id"
)

// Dir is the folder of the run's files, "" for what is no run's id. It is
// made by who first writes in it.
func Dir(run string) string {
	if !id.Valid(run) {
		return ""
	}
	return filepath.Join(os.TempDir(), "quadit-run-"+run)
}

// Remove removes the run's files; none there is no error.
func Remove(run string) error {
	dir := Dir(run)
	if dir == "" {
		return nil
	}
	return os.RemoveAll(dir)
}
