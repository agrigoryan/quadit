package app

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/backup"
)

// oldBackup is the backup Quadit 0.12.1 made (internal/importold/testdata).
var oldBackup = filepath.Join("..", "importold", "testdata", "quadit-0.12.1.tar.gz")

// oldSecret is the secret of the install that made oldBackup.
func oldSecret(t *testing.T) []byte {
	t.Helper()
	secret, err := os.ReadFile(filepath.Join("..", "importold", "testdata", "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	return secret
}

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

// folder is every file under dir and what it holds.
func folder(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		out[path] = string(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// noEnv clears what would point the command elsewhere.
func noEnv(t *testing.T) {
	t.Setenv("QUADIT_SECRET", "")
	t.Setenv("QUADIT_DATA", "")
	t.Setenv("QUADIT_DB", "")
}

// TestADryRunMakesAndChangesNothing: --dry-run on a data folder that is
// not there leaves it not there (no folder, database or secret made), and
// on an empty install's folder leaves every byte of it as it was; it
// prints the report either way.
func TestADryRunMakesAndChangesNothing(t *testing.T) {
	noEnv(t)
	ctx := context.Background()

	absent := filepath.Join(t.TempDir(), "new-data")
	code, printed, said := importOld(t, oldBackup, "--dry-run", "--data", absent)
	if code != 0 || !strings.Contains(printed, "A backup made by Quadit 0.12.1") || !strings.Contains(printed, "nothing was written") {
		t.Fatalf("exit %d: %s%s", code, printed, said)
	}
	if !strings.Contains(printed, "This install has no secret yet") || !strings.Contains(printed, "--without-secrets") {
		t.Errorf("the dry run does not say the sealed values would not come: %s", printed)
	}
	if _, err := os.Stat(absent); !os.IsNotExist(err) {
		t.Fatalf("the dry run made the data folder: %v", err)
	}

	empty := t.TempDir()
	if err := os.WriteFile(filepath.Join(empty, "secret.key"), oldSecret(t), 0o600); err != nil {
		t.Fatal(err)
	}
	st, _, err := (&Options{Data: empty}).Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	before := folder(t, empty)
	code, printed, said = importOld(t, oldBackup, "--dry-run", "--data", empty)
	if code != 0 || !strings.Contains(printed, "that come, as this install's secret opens them: 4") || strings.Contains(printed, "refused") {
		t.Fatalf("exit %d: %s%s", code, printed, said)
	}
	if after := folder(t, empty); !maps.Equal(before, after) {
		t.Fatalf("the dry run changed the folder:\nbefore %v\nafter  %v", slices.Sorted(maps.Keys(before)), slices.Sorted(maps.Keys(after)))
	}
}

// TestImportOldBringsItAndOnlyOnce runs the command on a fresh data folder
// holding the old install's secret: it prints the report and brings
// everything; running it again is refused, as the install is no longer
// empty, and the dry run says it would be.
func TestImportOldBringsItAndOnlyOnce(t *testing.T) {
	noEnv(t)
	ctx := context.Background()
	data := t.TempDir()
	if err := os.WriteFile(filepath.Join(data, "secret.key"), oldSecret(t), 0o600); err != nil {
		t.Fatal(err)
	}
	code, printed, said := importOld(t, "--data", data, oldBackup)
	if code != 0 || !strings.Contains(printed, "games: members 5") || !strings.Contains(printed, "Imported.") {
		t.Fatalf("exit %d: %s%s", code, printed, said)
	}
	st, _, err := (&Options{Data: data}).Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if backup.Empty(ctx, st) == nil {
		t.Fatal("nothing was imported")
	}
	st.Close()
	if _, err := os.Stat(filepath.Join(data, "files")); err != nil {
		t.Errorf("no stored file was written: %v", err)
	}

	code, _, said = importOld(t, oldBackup, "--data", data)
	if code != 1 || !strings.Contains(said, "this database already has data") || !strings.Contains(said, "start this version on a new, empty data folder") {
		t.Fatalf("importing again: exit %d: %s", code, said)
	}
	code, printed, _ = importOld(t, oldBackup, "--dry-run", "--data", data)
	if code != 0 || !strings.Contains(printed, "The import would be refused: this database already has data") {
		t.Fatalf("the dry run on it: exit %d: %s", code, printed)
	}

	t.Run("a workspace the backup does not have", func(t *testing.T) {
		code, _, said := importOld(t, oldBackup, "--workspace", "games", "--workspace", "films", "--data", t.TempDir())
		if code != 1 || !strings.Contains(said, `"films" (its workspaces in use are games, music, arcade;`) || !strings.Contains(said, "nothing was imported") {
			t.Fatalf("exit %d: %s", code, said)
		}
	})
	t.Run("no file", func(t *testing.T) {
		if code, _, said := importOld(t, "--dry-run"); code != 2 || !strings.Contains(said, "quadit import-old FILE") {
			t.Fatalf("exit %d: %s", code, said)
		}
	})
}

// TestImportOldIntoAnInstallWithoutASecretAsks: into a data folder with no
// secret, the backup's sealed values would not come: the import is
// refused before anything is made, saying where to put the old secret,
// and goes on with --without-secrets.
func TestImportOldIntoAnInstallWithoutASecretAsks(t *testing.T) {
	noEnv(t)
	data := filepath.Join(t.TempDir(), "data")
	code, _, said := importOld(t, oldBackup, "--data", data)
	if code != 1 || !strings.Contains(said, "this install has no secret yet") || !strings.Contains(said, filepath.Join(data, "secret.key")) {
		t.Fatalf("exit %d: %s", code, said)
	}
	if _, err := os.Stat(data); !os.IsNotExist(err) {
		t.Fatalf("the refusal made the data folder: %v", err)
	}
	code, printed, said := importOld(t, oldBackup, "--data", data, "--without-secrets")
	if code != 0 || !strings.Contains(printed, "Imported.") {
		t.Fatalf("exit %d: %s%s", code, printed, said)
	}
	if _, err := os.Stat(filepath.Join(data, "secret.key")); err != nil {
		t.Errorf("the install has no secret of its own: %v", err)
	}
}

// TestImportOldWaitsForTheServerToStop: a server running on the data
// folder holds it, and the import is refused, telling to stop it first.
func TestImportOldWaitsForTheServerToStop(t *testing.T) {
	noEnv(t)
	data := t.TempDir()
	if err := os.WriteFile(filepath.Join(data, "secret.key"), oldSecret(t), 0o600); err != nil {
		t.Fatal(err)
	}
	release, err := lockData(data)
	if err != nil {
		t.Fatal(err)
	}
	code, _, said := importOld(t, oldBackup, "--data", data)
	release()
	if code != 1 || !strings.Contains(said, "a server is running on "+data+"; stop it first") || !strings.Contains(said, "nothing was imported") {
		t.Fatalf("exit %d: %s", code, said)
	}
	if _, err := os.Stat(filepath.Join(data, "quadit.sqlite")); !os.IsNotExist(err) {
		t.Fatalf("a database was made: %v", err)
	}
}

// TestImportOldWithAnotherSecretAsks: an install whose secret does not open
// the backup's sealed values refuses the import and names each; the dry
// run lists them and says --without-secrets would be needed; with it, the
// import goes on without them.
func TestImportOldWithAnotherSecretAsks(t *testing.T) {
	noEnv(t)
	data := t.TempDir()
	if err := os.WriteFile(filepath.Join(data, "secret.key"), bytes.Repeat([]byte{7}, 32), 0o600); err != nil {
		t.Fatal(err)
	}
	code, printed, _ := importOld(t, oldBackup, "--dry-run", "--data", data)
	if code != 0 || !strings.Contains(printed, "the vault secret DEPLOY_TOKEN in games") || !strings.Contains(printed, "would need --without-secrets") {
		t.Fatalf("the dry run, exit %d: %s", code, printed)
	}
	code, _, said := importOld(t, oldBackup, "--data", data)
	if code != 1 || !strings.Contains(said, "this install's secret does not open") || !strings.Contains(said, "the two-step sign-in of Bea") ||
		!strings.Contains(said, "--without-secrets") || !strings.Contains(said, "Nothing was imported") {
		t.Fatalf("exit %d: %s", code, said)
	}
	if _, err := os.Stat(filepath.Join(data, "quadit.sqlite")); !os.IsNotExist(err) {
		t.Fatalf("a database was made: %v", err)
	}
	code, printed, said = importOld(t, oldBackup, "--data", data, "--without-secrets")
	if code != 0 || !strings.Contains(printed, "Imported.") || !strings.Contains(printed, "the vault secret DEPLOY_TOKEN in games") {
		t.Fatalf("exit %d: %s%s", code, printed, said)
	}
}
