package reposync

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/gitremote"
)

// TestReadFolder: the Markdown files under the folder are its pages; every
// other thing there that a page's file could be written over is taken.
func TestReadFolder(t *testing.T) {
	dir := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	docs := filepath.Join(dir, "docs")
	must(os.MkdirAll(filepath.Join(docs, "sub", "yy.md"), 0o755))
	must(os.MkdirAll(filepath.Join(docs, ".hidden"), 0o755))
	must(os.WriteFile(filepath.Join(docs, "a.md"), []byte("A.\n"), 0o644))
	must(os.WriteFile(filepath.Join(docs, "empty.md"), nil, 0o644))
	must(os.WriteFile(filepath.Join(docs, "sub", "b.MD"), []byte("B.\n"), 0o644))
	must(os.WriteFile(filepath.Join(docs, ".hidden", "c.md"), []byte("C.\n"), 0o644))
	must(os.WriteFile(filepath.Join(docs, "notes.txt"), []byte("text\n"), 0o644))
	must(os.WriteFile(filepath.Join(docs, "big.md"), []byte(strings.Repeat("x", maxPageFile)), 0o644))
	must(os.Symlink("a.md", filepath.Join(docs, "leak.md")))

	f, err := (&workingCopy{dir: dir, folder: "docs"}).read()
	if err != nil {
		t.Fatal(err)
	}
	if len(f.files) != 3 || f.files["a.md"] != "A.\n" || f.files["sub/b.MD"] != "B.\n" || f.files["empty.md"] != "" {
		t.Errorf("the pages' files: %q", f.files)
	}
	for _, p := range []string{"leak.md", "sub/yy.md", "big.md"} {
		if !f.taken[p] {
			t.Errorf("%s is not taken", p)
		}
	}
	if f.missing {
		t.Error("the folder is said to be missing")
	}
	if f, err := (&workingCopy{dir: dir, folder: "nowhere"}).read(); err != nil || !f.missing || len(f.files) != 0 {
		t.Errorf("a missing folder: %+v %v", f, err)
	}
}

// TestGitWorksOnTheWorkingCopyWhateverTheEnvironmentSays: git run for a
// sync works in the sync's own working copy even when the server was started
// from an environment that points git at another repository (GIT_DIR,
// GIT_WORK_TREE and the like), which a reset or a clean would otherwise
// change.
func TestGitWorksOnTheWorkingCopyWhateverTheEnvironmentSays(t *testing.T) {
	ctx := t.Context()
	own, other := t.TempDir(), t.TempDir()
	for _, dir := range []string{own, other} {
		if _, err := gitAt(ctx, dir, "init", "--quiet"); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(other, ".git", "index"))
	got, err := gitAt(ctx, own, "rev-parse", "--absolute-git-dir")
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(filepath.Join(own, ".git"))
	if resolved, _ := filepath.EvalSymlinks(got); resolved != want {
		t.Fatalf("git worked in %s, not in the working copy's %s", got, want)
	}
}

// TestTheWorkingCopyHoldsTheRepositorysBytes: a page's file is read as the
// repository holds it, whatever line endings the server's own git settings
// would turn it into (Git for Windows sets core.autocrlf for everyone).
func TestTheWorkingCopyHoldsTheRepositorysBytes(t *testing.T) {
	ctx := t.Context()
	settings := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(settings, []byte("[core]\n\tautocrlf = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", settings)
	origin := t.TempDir()
	if err := os.WriteFile(filepath.Join(origin, "a.md"), []byte("A.\nB.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "--quiet", "--initial-branch=main"}, {"add", "a.md"}, {"commit", "--quiet", "-m", "a"}} {
		if _, err := gitAt(ctx, origin, args...); err != nil {
			t.Fatal(err)
		}
	}
	w, err := openWorkingCopy(ctx, filepath.Join(t.TempDir(), "copy"), origin, "", gitremote.Reach{Local: true}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := w.checkout(ctx, "main", "main"); err != nil {
		t.Fatal(err)
	}
	f, err := w.read()
	if err != nil {
		t.Fatal(err)
	}
	if got := f.files["a.md"]; got != "A.\nB.\n" {
		t.Fatalf("a.md was read as %q", got)
	}
}

// gitAt runs git in dir as a sync of an install admin's source would.
func gitAt(ctx context.Context, dir string, args ...string) (string, error) {
	return (&workingCopy{reach: gitremote.Reach{Local: true}}).gitIn(ctx, dir, args...)
}
