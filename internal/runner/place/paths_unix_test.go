//go:build unix

package place

import (
	"context"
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
