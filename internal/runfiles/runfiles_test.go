package runfiles

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

const run = "01a27e00-0000-7000-8000-000000000001"

func TestARunsFolderIsItsOwn(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	if runtime.GOOS == "windows" {
		t.Setenv("TMP", t.TempDir())
	}
	for _, not := range []string{"", "..", "../x", "run-1"} {
		if dir := Dir(not); dir != "" {
			t.Fatalf("%q, no run's id, has the folder %s", not, dir)
		}
	}
	dir := Dir(run)
	for range 2 { // made, then found made
		if err := Make(dir); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "boss.png"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Remove(run); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatalf("still there: %v", err)
	}
	if err := Remove(run); err != nil {
		t.Fatalf("none there: %v", err)
	}
}

func TestAFolderSomeoneElseMadeReadyIsNotTaken(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("each user has a temporary folder of their own")
	}
	t.Setenv("TMPDIR", t.TempDir())
	dir, elsewhere := Dir(run), t.TempDir()
	if err := os.Symlink(elsewhere, dir); err != nil {
		t.Fatal(err)
	}
	if err := Make(dir); err == nil {
		t.Fatal("a link was taken for the run's folder")
	}
	if err := Remove(run); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(elsewhere); err != nil {
		t.Fatalf("what the link led to was removed: %v", err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Make(dir); err == nil {
		t.Fatal("a folder others may read was taken")
	}
}
