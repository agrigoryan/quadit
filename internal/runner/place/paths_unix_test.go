//go:build unix

package place

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// R14: a FETCH_HEAD that is a pipe is not waited on, and one that is a
// link is not followed: the inventory refuses, at once.
func TestAnAdminFileThatIsAPipeOrALinkIsNotRead(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"pipe", "link"} {
		s := newScratch(t)
		path := filepath.Join(s.admin(), "FETCH_HEAD")
		switch kind {
		case "pipe":
			if err := syscall.Mkfifo(path, 0o600); err != nil {
				t.Fatal(err)
			}
		case "link":
			outside := filepath.Join(t.TempDir(), "elsewhere")
			s.write(filepath.Dir(outside), "elsewhere", s.git(s.main, "rev-parse", "HEAD")+"\n")
			if err := os.Symlink(outside, path); err != nil {
				t.Fatal(err)
			}
		}
		done := make(chan error, 1)
		go func() {
			_, err := s.inventory(Caps{Paths: 1000, Bytes: 1 << 20, Within: 20 * time.Second})
			done <- err
		}()
		select {
		case err := <-done:
			if _, ok := AsRefusal(err); !ok {
				t.Fatalf("%s: %v", kind, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the inventory waits on it", kind)
		}
	}
}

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

// R31: a path git prints, or keeps in a .git file, keeps a space at its
// end: only the framing newline goes.
func TestAPathEndingInASpaceIsKeptWhole(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	dir := filepath.Join(t.TempDir(), "repo ")
	s.git(filepath.Dir(dir), "init", "-q", dir)
	got, err := Ungrouped(GitRun{Exe: s.exe}).In(dir, s.env).Line(context.Background(), "rev-parse", "--show-toplevel")
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := filepath.EvalSymlinks(dir); got != want {
		t.Fatalf("%q, want %q", got, want)
	}
	folder := t.TempDir()
	s.write(folder, ".git", "gitdir: /x/admin \n")
	if named, err := GitFileNames(folder); err != nil || named != "/x/admin " {
		t.Fatalf("%q %v", named, err)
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
		t.Fatal(err)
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
		t.Fatal(err)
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
