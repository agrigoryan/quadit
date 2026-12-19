//go:build unix

package place

import (
	"cmp"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// #3: a clean filter that hides a change from git diff; the smudged
// comparison sees it.
func TestAChangeACleanFilterHidesIsSeen(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	s.git(s.tree, "config", "filter.drop.clean", "grep -v SECRET")
	s.git(s.tree, "config", "filter.drop.smudge", "cat")
	s.write(s.tree, ".gitattributes", "f.txt filter=drop\n")
	s.write(s.tree, "f.txt", "a\n")
	s.git(s.tree, "add", "-A")
	s.git(s.tree, "commit", "-q", "-m", "f")
	s.write(s.tree, "f.txt", "a\nSECRET\n")
	if out := s.git(s.tree, "diff", "--name-only"); out != "" {
		t.Fatalf("git diff saw it after all: %q", out)
	}
	if c, ok := change(s.take(), "f.txt"); !ok || !c.Content {
		t.Fatalf("the hidden change was missed: %+v", c)
	}
}

// #5: the executable bit is compared whatever core.fileMode says.
func TestTheModeIsComparedWhateverCoreFileModeSays(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	s.git(s.tree, "config", "core.fileMode", "false")
	if err := os.Chmod(filepath.Join(s.tree, "base.txt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out := s.git(s.tree, "diff", "--name-only"); out != "" {
		t.Fatalf("git diff saw it after all: %q", out)
	}
	c, ok := change(s.take(), "base.txt")
	if !ok || !c.Mode || c.Content || c.Type {
		t.Fatalf("the mode change: %+v", c)
	}
}

// Links are never followed: a link at an inner component is a type change
// there; an ignored folder's link is listed, not gone through; a pipe in
// a file's place is a type change, never opened.
func TestLinksAreNeverFollowed(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	s.write(s.tree, "d/f.txt", "f\n")
	s.write(s.tree, ".gitignore", "build/\n")
	s.git(s.tree, "add", "-A")
	s.git(s.tree, "commit", "-q", "-m", "d")
	elsewhere := t.TempDir()
	s.write(elsewhere, "f.txt", "f\n")
	if err := os.RemoveAll(filepath.Join(s.tree, "d")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(s.tree, "d")); err != nil {
		t.Fatal(err)
	}
	s.write(s.tree, "build/out.bin", "12345")
	if err := os.Symlink(elsewhere, filepath.Join(s.tree, "build", "away")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(s.tree, "base.txt")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(s.tree, "base.txt"), 0o644); err != nil {
		t.Fatal(err)
	}
	inv := s.take()
	c, ok := change(inv, "d/f.txt")
	if !ok || !c.Type || c.Fact.Kind != KindBlocked || c.Fact.BlockedAt != "d" {
		t.Fatalf("the file behind a link: %+v", c)
	}
	var kinds []string
	for _, f := range inv.Ignored {
		kinds = append(kinds, f.Path+":"+f.Kind)
	}
	if !slices.Equal(kinds, []string{"build:dir", "build/away:link", "build/out.bin:file"}) {
		t.Fatalf("ignored %v", kinds)
	}
	if inv.IgnoredFiles != 2 || inv.IgnoredBytes != 5+int64(len(elsewhere)) {
		t.Fatalf("ignored %d files, %d bytes", inv.IgnoredFiles, inv.IgnoredBytes)
	}
	if c, ok := change(inv, "base.txt"); !ok || !c.Type || c.Fact.Kind != KindOther {
		t.Fatalf("a pipe in a file's place: %+v", c)
	}
	if len(inv.Untracked) != 1 || inv.Untracked[0].Path != "d" || inv.Untracked[0].Kind != KindLink {
		t.Fatalf("untracked %+v", inv.Untracked)
	}
}

// editor writes an editor script that runs body on the message file ($1),
// and gives its path.
func (s *scratch) editor(name, body string) string {
	s.t.Helper()
	path := filepath.Join(filepath.Dir(s.main), name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		s.t.Fatal(err)
	}
	return path
}

// commitWith commits a new file in the tree with args, the editor given
// (none: ""); it says whether git made the commit.
func (s *scratch) commitWith(editor string, args ...string) bool {
	s.t.Helper()
	s.write(s.tree, "f"+strconv.Itoa(len(s.git(s.tree, "rev-list", "--all")))+".txt", "x\n")
	s.git(s.tree, "add", "-A")
	cmd := exec.Command("git", append([]string{"commit", "-q"}, args...)...)
	cmd.Dir, cmd.Env = s.tree, append(slices.Clone(s.env), "GIT_EDITOR="+cmp.Or(editor, "false"))
	return cmd.Run() == nil
}

// H2: COMMIT_EDITMSG is git's when, cleaned as git cleans a message, it
// is the message of a commit it was written for: with -m, with -F, with
// an editor that left its comment lines, and after more commits on top.
// An aborted commit's draft stays a person's; one aborted empty holds
// nothing.
func TestACommitsOwnMessageIsGitsAndADraftIsAPersons(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	msgFile := filepath.Join(filepath.Dir(s.main), "msg")
	if err := os.WriteFile(msgFile, []byte("from a file\n\nits body\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	edited := s.editor("edit.sh", `{ printf 'edited subject\n\nedited body\n'; cat "$1"; } > "$1.new" && mv "$1.new" "$1"`)
	steps := []struct {
		what   string
		commit func() bool
	}{
		{"-m", func() bool { return s.commitWith("", "-m", "with -m") }},
		{"-F", func() bool { return s.commitWith("", "-F", msgFile) }},
		{"an editor", func() bool { return s.commitWith(edited) }},
	}
	for _, st := range steps {
		if !st.commit() {
			t.Fatalf("%s: no commit", st.what)
		}
		if got := s.personal(); len(got) != 0 {
			t.Fatalf("%s: a commit's own message taken for a person's: %v", st.what, got)
		}
	}
	if raw, _ := os.ReadFile(filepath.Join(s.admin(), "COMMIT_EDITMSG")); !strings.Contains(string(raw), "# ") {
		t.Fatalf("the editor's message kept no comment lines: %q", raw)
	}
	// The message of a commit further back, as a commit amended away
	// leaves it: its reflog names it.
	s.git(s.tree, "commit", "-q", "--amend", "-m", "amended")
	s.write(s.admin(), "COMMIT_EDITMSG", "edited subject\n\nedited body\n# a comment\n")
	if got := s.personal(); len(got) != 0 {
		t.Fatalf("an earlier commit's message taken for a person's: %v", got)
	}
	if s.commitWith(s.editor("draft.sh", `printf 'a draft never committed\n' > "$1"; exit 1`)) {
		t.Fatal("the aborted commit was made")
	}
	if got := s.personal(); !slices.Equal(got, []string{"COMMIT_EDITMSG"}) || !s.take().AtRiskAnything() {
		t.Fatalf("a draft not at risk: %v", got)
	}
	if s.commitWith(s.editor("empty.sh", "exit 0")) {
		t.Fatal("the commit aborted empty was made")
	}
	if got := s.personal(); len(got) != 0 {
		t.Fatalf("a message aborted empty taken for a person's: %v", got)
	}
}
