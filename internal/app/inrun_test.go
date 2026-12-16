package app

import (
	"os"
	"path/filepath"
	"testing"
)

// Inside a run (QUADIT_RUN) each of the install's commands refuses before
// it reads or writes anything.
func TestTheInstallsCommandsRefuseInsideARun(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("QUADIT_RUN", "01a27e00-0000-7000-8000-000000000001")
	data := filepath.Join(dir, "data")
	for name, run := range map[string]func() int{
		// A serve that went on would stop at once at its flags.
		"serve":   func() int { return Serve([]string{"--data", data, "--tls-cert", "x"}, "test") },
		"admin":   func() int { return Admin([]string{"setup", "--data", data}, "test") },
		"backup":  func() int { return Backup([]string{"--data", data}, "test") },
		"restore": func() int { return Restore([]string{"--data", data, filepath.Join(dir, "backup.tar.gz")}, "test") },
		"upgrade": func() int { return Upgrade([]string{"--data", data}, "test") },
	} {
		if code := run(); code != 2 {
			t.Errorf("%s inside a run: exit %d", name, code)
		}
		if _, err := os.Stat(data); err == nil {
			t.Fatalf("%s inside a run made %s", name, data)
		}
	}
}
