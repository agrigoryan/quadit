package place

import (
	"os"
	"path/filepath"
	"testing"
)

// The admin dir a .git file names is the runner's own path form, as git
// for Windows writes it (D:/…, forward slashes) or not: a lock taken by
// it and one taken by the path the runner made are one path.
func TestTheAdminDirAGitFileNamesIsCleaned(t *testing.T) {
	t.Parallel()
	folder, common := t.TempDir(), t.TempDir()
	want := filepath.Join(common, "worktrees", "t1")
	if err := os.WriteFile(filepath.Join(folder, ".git"), []byte("gitdir: "+filepath.ToSlash(common)+"/worktrees//t1/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if named, err := GitFileNames(folder); err != nil || named != want {
		t.Fatalf("%q, %v: want %q", named, err, want)
	}
}
