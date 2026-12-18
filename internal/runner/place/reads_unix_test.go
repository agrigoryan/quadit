//go:build unix

package place

import (
	"context"
	"errors"
	"testing"

	"github.com/agrigoryan/quadit/internal/runner/system"
)

// A GitRun's reads are counted when it has a bound: past it a call fails
// without running (a merge's 64, §6.5). A call that names no folder never
// runs.
func TestReadsPastTheirBoundAndCallsInNoFolderDoNotRun(t *testing.T) {
	t.Parallel()
	git, err := system.LookPathIn("git", system.SnapshotEnvironment())
	if err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	run := GitRun{Exe: git, Reads: &Reads{Most: 2}}
	ctx := context.Background()
	for i := range 2 {
		if _, err := run.In(dir, nil).Run(ctx, "version"); err != nil {
			t.Fatalf("read %d: %v", i+1, err)
		}
	}
	if _, err := run.In(dir, nil).Run(ctx, "version"); !errors.Is(err, ErrTooManyReads) {
		t.Fatalf("the third read: %v", err)
	}
	if _, err := (GitRun{Exe: git}).In("", nil).Run(ctx, "version"); !errors.Is(err, errNoDir) {
		t.Fatalf("a call in no folder: %v", err)
	}
}
