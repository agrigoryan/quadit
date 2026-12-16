package app

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/backup"
)

// oldBackup is the backup Quadit 0.12.1 made (internal/importold/testdata).
var oldBackup = filepath.Join("..", "importold", "testdata", "quadit-0.12.1.tar.gz")

// pipeAsStdout makes a pipe the process's standard output for the test;
// the function it returns gives back what was written to it.
func pipeAsStdout(t *testing.T) func() string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	t.Cleanup(func() {
		os.Stdout = old
		r.Close()
	})
	return func() string {
		os.Stdout = old
		w.Close()
		said, _ := io.ReadAll(r)
		return string(said)
	}
}

// importOld runs quadit import-old and gives its exit code and what it
// printed and said.
func importOld(t *testing.T, args ...string) (code int, printed, said string) {
	t.Helper()
	stdout, stderr := pipeAsStdout(t), pipeAsStderr(t)
	code = ImportOld(args, "test")
	return code, stdout(), stderr()
}

// TestImportOldSaysWhatComesThenBringsIt runs the command on a fresh data
// folder holding the old install's secret: --dry-run prints the report and
// writes nothing; the import prints it again and brings everything;
// running it again is refused, as the install is no longer empty.
func TestImportOldSaysWhatComesThenBringsIt(t *testing.T) {
	t.Setenv("QUADIT_SECRET", "")
	t.Setenv("QUADIT_DATA", "")
	t.Setenv("QUADIT_DB", "")
	ctx := context.Background()
	data := t.TempDir()
	secret, err := os.ReadFile(filepath.Join("..", "importold", "testdata", "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "secret.key"), secret, 0o600); err != nil {
		t.Fatal(err)
	}
	empty := func() error {
		st, _, err := (&Options{Data: data}).Open(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		return backup.Empty(ctx, st)
	}

	code, printed, said := importOld(t, oldBackup, "--dry-run", "--data", data)
	if code != 0 || !strings.Contains(printed, "A backup made by Quadit 0.12.1") || !strings.Contains(printed, "nothing was written") {
		t.Fatalf("exit %d: %s%s", code, printed, said)
	}
	if !strings.Contains(printed, "Sealed values (two-step sign-in, the vault, tokens, passwords of settings) come") {
		t.Errorf("the secret copied in does not open the sealed values: %s", printed)
	}
	if err := empty(); err != nil {
		t.Fatalf("the dry run wrote: %v", err)
	}

	code, printed, said = importOld(t, "--data", data, oldBackup)
	if code != 0 || !strings.Contains(printed, "games: members 4") || !strings.Contains(printed, "Imported.") {
		t.Fatalf("exit %d: %s%s", code, printed, said)
	}
	if empty() == nil {
		t.Fatal("nothing was imported")
	}
	if _, err := os.Stat(filepath.Join(data, "files")); err != nil {
		t.Errorf("no stored file was written: %v", err)
	}

	code, _, said = importOld(t, oldBackup, "--data", data)
	if code != 1 || !strings.Contains(said, "this database already has data") || !strings.Contains(said, "start this version on a new, empty data folder") {
		t.Fatalf("importing again: exit %d: %s", code, said)
	}

	t.Run("a workspace the backup does not have", func(t *testing.T) {
		code, _, said := importOld(t, oldBackup, "--workspace", "games", "--workspace", "films", "--data", t.TempDir())
		if code != 1 || !strings.Contains(said, `"films" (it has games, music)`) || !strings.Contains(said, "nothing was imported") {
			t.Fatalf("exit %d: %s", code, said)
		}
	})
	t.Run("no file", func(t *testing.T) {
		if code, _, said := importOld(t, "--dry-run"); code != 2 || !strings.Contains(said, "quadit import-old FILE") {
			t.Fatalf("exit %d: %s", code, said)
		}
	})
}
