package place

import (
	"path/filepath"
	"testing"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/system"
)

// B3, B4: a worktree's folder is named by the opaque id it is given, and
// its record must name that id: a record that names another is not read,
// so a folder is never opened as another worktree's.
func TestAWorktreeIsKeptByTheIDItIsGiven(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	mine, other := id.New(), id.New()
	path := WorktreePath(dir, mine)
	if path != filepath.Join(dir, "work", mine) {
		t.Fatalf("the worktree's folder: %s", path)
	}
	write := func(w WorktreeRecord) {
		t.Helper()
		if err := system.WriteJSONFile(RecordOf(path), w); err != nil {
			t.Fatal(err)
		}
	}
	write(WorktreeRecord{Format: WorktreeFormat, ID: mine, Task: other, Path: path})
	if w, err := ReadWorktree(path); err != nil || w.ID != mine {
		t.Fatalf("its own record: %+v %v", w, err)
	}
	if got := WorktreeRecords(dir); len(got) != 1 || got[0].ID != mine {
		t.Fatalf("listed: %+v", got)
	}
	write(WorktreeRecord{Format: WorktreeFormat, ID: other, Path: path})
	if _, err := ReadWorktree(path); err == nil {
		t.Fatal("a record naming another worktree was read")
	}
	if got := WorktreeRecords(dir); len(got) != 0 {
		t.Fatalf("listed: %+v", got)
	}
}
