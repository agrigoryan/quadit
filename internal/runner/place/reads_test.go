package place

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
	run := Ungrouped(GitRun{Exe: git, Reads: &Reads{Most: 2}})
	ctx := context.Background()
	for i := range 2 {
		if _, err := run.In(dir, nil).Run(ctx, "version"); err != nil {
			t.Fatalf("read %d: %v", i+1, err)
		}
	}
	if _, err := run.In(dir, nil).Run(ctx, "version"); !errors.Is(err, ErrTooManyReads) {
		t.Fatalf("the third read: %v", err)
	}
	if _, err := Ungrouped(GitRun{Exe: git}).In("", nil).Run(ctx, "version"); !errors.Is(err, errNoDir) {
		t.Fatalf("a call in no folder: %v", err)
	}
}

// R5: a grouped git whose context ended before its gate opened never
// runs: nothing it would do is done.
func TestAGroupedGitCutBeforeItsGateNeverRuns(t *testing.T) {
	t.Parallel()
	git, err := system.LookPathIn("git", system.SnapshotEnvironment())
	if err != nil {
		t.Skip("no git")
	}
	gs, err := system.OpenGroups(filepath.Join(t.TempDir(), "groups"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (GitRun{Exe: git, Groups: gs, Owner: "op/o1"}).In(dir, nil).Run(ctx, "init", "-q"); !errors.Is(err, context.Canceled) {
		t.Fatalf("a git cut before it ran answered %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("git ran after it was cut: %v", err)
	}
}

// R36: a git call with no groups to be written down in is refused: only a
// test runs one without (Ungrouped).
func TestAGitCallWithNoGroupsIsRefused(t *testing.T) {
	t.Parallel()
	git, err := system.LookPathIn("git", system.SnapshotEnvironment())
	if err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	if _, err := (GitRun{Exe: git}).In(dir, nil).Run(context.Background(), "init", "-q"); !errors.Is(err, errUngrouped) {
		t.Fatalf("a git call with no groups answered %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("it ran")
	}
}
