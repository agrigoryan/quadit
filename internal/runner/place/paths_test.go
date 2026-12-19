package place

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// R14: a reflog is read within the bytes left of the caps: one past
// them is refused, never read whole.
func TestAReflogPastTheCapsIsRefused(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	s.commit("one")
	big := make([]byte, 2<<20)
	for i := range big {
		big[i] = '\n'
	}
	if err := os.WriteFile(filepath.Join(s.admin(), "logs", "HEAD"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := s.inventory(Caps{Paths: 1000, Bytes: 1 << 20, Within: 20 * time.Second})
	if r, ok := AsRefusal(err); !ok || r.Reason != RefusedOverCaps {
		t.Fatalf("refused %v", err)
	}
}

// R15: a link put at <common>/worktrees redirects nothing: the admin dir
// it leads to is not taken for the tree's registration.
func TestALinkAtTheWorktreesFolderRedirectsNothing(t *testing.T) {
	t.Parallel()
	x := newInspected(t)
	worktrees := filepath.Join(x.in.Common, "worktrees")
	elsewhere := filepath.Join(t.TempDir(), "worktrees")
	if err := os.Rename(worktrees, elsewhere); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, worktrees); err != nil {
		t.Skipf("symlinks unavailable on this system: %v", err)
	}
	ins, _ := Inspect(context.Background(), x.in)
	if ins.Facts.AdminDir == Present || ins.Facts.Registration == Present {
		t.Fatalf("a registration found through a link: %+v", ins.Facts)
	}
}

// R15: what lies beneath a root is removed only with no link on the way.
func TestBeneathRemovesNothingThroughALink(t *testing.T) {
	t.Parallel()
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(outside, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "worktrees")); err != nil {
		t.Skipf("symlinks unavailable on this system: %v", err)
	}
	b, err := OpenBeneath(root)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err := b.RemoveAll(filepath.Join("worktrees", "x")); !errors.Is(err, errLinkOnTheWay) {
		t.Fatalf("removed through a link: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "x")); err != nil {
		t.Fatal("what the link names was removed")
	}
}

// R29: copying what .worktreeinclude names leaves alone a person's file
// whose name is the copy's working name: its part file is its own.
func TestACopyLeavesAPersonsFileOfItsWorkingNameAlone(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	s.write(s.main, ".gitignore", "config\nconfig.*\n")
	s.write(s.tree, ".gitignore", "config\nconfig.*\n")
	s.write(s.main, ".worktreeinclude", "config\n")
	s.write(s.main, "config", "the person's settings\n")
	s.write(s.tree, "config.quadit-copy", "a file of the person's\n")
	inc, err := CopyIncluded(context.Background(), Ungrouped(GitRun{Exe: s.exe}).In(s.main, s.env), s.main, s.tree, MaxIncludeFiles)
	if err != nil || inc.Copied != 1 {
		t.Fatalf("%+v %v", inc, err)
	}
	if b, err := os.ReadFile(filepath.Join(s.tree, "config.quadit-copy")); err != nil || string(b) != "a file of the person's\n" {
		t.Fatalf("the person's file: %q %v", b, err)
	}
	if b, _ := os.ReadFile(filepath.Join(s.tree, "config")); string(b) != "the person's settings\n" {
		t.Fatalf("the copy: %q", b)
	}
}
