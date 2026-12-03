package app

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// stdoutOf runs fn with standard output caught, and gives what it printed.
func stdoutOf(t *testing.T, fn func()) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stdout")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	was := os.Stdout
	os.Stdout = f
	fn()
	os.Stdout = was
	f.Close()
	out, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// setUpInstall makes an install with one person, t@example.com, and gives
// its data directory.
func setUpInstall(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	var code int
	stdoutOf(t, func() {
		code = Admin([]string{"setup", "--data", dir, "--name", "T O", "--email", "t@example.com", "--password", "a long password", "--workspace", "test"}, "test")
	})
	if code != 0 {
		t.Fatalf("setup: exit %d", code)
	}
	return dir
}

// refuseUserUpdates makes every change to the users table fail, as a
// database that refuses a write would.
func refuseUserUpdates(t *testing.T, dir string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "quadit.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(context.Background(), `CREATE TRIGGER refuse_user_updates BEFORE UPDATE ON users BEGIN SELECT RAISE(ABORT, 'refused by the test'); END`); err != nil {
		t.Fatal(err)
	}
}

func TestAdminSaysWhenItsWriteFails(t *testing.T) {
	for _, tc := range []struct {
		command string
		success string // what it prints when it worked
	}{
		{"reset-password", "new password for"},
		{"make-admin", "can now run the install"},
	} {
		t.Run(tc.command, func(t *testing.T) {
			dir := setUpInstall(t)
			refuseUserUpdates(t, dir)
			var code int
			out := stdoutOf(t, func() { code = Admin([]string{tc.command, "--data", dir, "t@example.com"}, "test") })
			if code == 0 {
				t.Fatalf("exit 0 when the write failed; printed %q", out)
			}
			if strings.Contains(out, tc.success) {
				t.Fatalf("printed success when the write failed: %q", out)
			}
		})
	}
}

func TestABrokenFilesSettingIsAnError(t *testing.T) {
	dir := setUpInstall(t)
	o := Options{Data: dir}
	st, sealer, err := o.Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	t.Setenv("QUADIT_SETTING_FILES", `{"kind": "s3",`)
	if _, err := OpenFiles(context.Background(), st, sealer, dir); err == nil {
		t.Fatal("a files setting that is not JSON was taken as the local disk")
	}
}

func TestASecretThatCannotBeReadIsNotReplaced(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file modes do not keep this user from reading")
	}
	t.Setenv("QUADIT_SECRET", "")
	dir := t.TempDir()
	path := filepath.Join(dir, "secret.key")
	secret := []byte("the install's own secret, 32 bytes")
	if err := os.WriteFile(path, secret, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o200); err != nil { // writable, not readable
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	o := Options{Data: dir}
	if _, err := o.secret(); err == nil {
		t.Fatal("no error for a secret that cannot be read")
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(secret) {
		t.Fatalf("the secret was replaced: %q, %v", got, err)
	}
}

// TestASecretTooShortIsNotReplaced: a secret.key shorter than a secret
// may be (cut short, or edited by hand) stops the start with an error that
// names it, and is left as it is: what it sealed would be lost with it.
func TestASecretTooShortIsNotReplaced(t *testing.T) {
	t.Setenv("QUADIT_SECRET", "")
	for name, short := range map[string]string{"empty": "", "short": "short-key-15by\n"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "secret.key")
			if err := os.WriteFile(path, []byte(short), 0o600); err != nil {
				t.Fatal(err)
			}
			o := Options{Data: dir}
			if _, err := o.secret(); err == nil || !strings.Contains(err.Error(), path) {
				t.Fatalf("got %v, want an error that names %s", err, path)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != short {
				t.Fatalf("the secret was replaced: %q, %v", got, err)
			}
		})
	}
}

// TestTheFirstSecretIsWrittenWhole: the secret made on the first start is
// in place whole, with nothing left beside it.
func TestTheFirstSecretIsWrittenWhole(t *testing.T) {
	t.Setenv("QUADIT_SECRET", "")
	dir := t.TempDir()
	o := Options{Data: dir}
	made, err := o.secret()
	if err != nil {
		t.Fatal(err)
	}
	again, err := o.secret()
	if err != nil || string(again) != string(made) || len(made) < 16 {
		t.Fatalf("read back %q (%v), made %q", again, err, made)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("the data folder holds %d files, want secret.key alone", len(entries))
	}
}

// TestTwoStartsOnANewFolderMakeOneSecret: servers started together on a
// new data folder (several on one Postgres, or a command beside a server)
// each take the secret the first of them wrote, not one of their own that
// another then writes over.
func TestTwoStartsOnANewFolderMakeOneSecret(t *testing.T) {
	t.Setenv("QUADIT_SECRET", "")
	t.Run("with links", func(t *testing.T) { startTogether(t) })
	t.Run("on a file system without links", func(t *testing.T) {
		linkFile = func(string, string) error { return &os.LinkError{Op: "link", Err: errors.ErrUnsupported} }
		t.Cleanup(func() { linkFile = os.Link })
		startTogether(t)
	})
}

// startTogether starts several on new data folders at once, and checks
// that each took the secret kept.
func startTogether(t *testing.T) {
	for range 50 {
		dir := t.TempDir()
		const starts = 8
		got := make([][]byte, starts)
		var wg sync.WaitGroup
		for i := range starts {
			wg.Go(func() {
				o := Options{Data: dir}
				secret, err := o.secret()
				if err != nil {
					t.Error(err)
				}
				got[i] = secret
			})
		}
		wg.Wait()
		kept, err := os.ReadFile(filepath.Join(dir, "secret.key"))
		if err != nil {
			t.Fatal(err)
		}
		for i, secret := range got {
			if string(secret) != string(kept) {
				t.Fatalf("start %d took a secret that is not the one kept", i)
			}
		}
		if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(left) > 0 {
			t.Fatalf("left behind: %v", left)
		}
	}
}
