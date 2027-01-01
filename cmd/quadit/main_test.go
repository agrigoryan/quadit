package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// "restore" is a backup file on the server's machine, or a task in the
// trash: the binary has to send each to the right place.
func TestRestoreMeansTwoThings(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.WriteFile(filepath.Join(dir, "OLD-1"), []byte("an archive with an unlucky name"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args []string
		task bool
	}{
		{[]string{"restore", "SVA-12"}, true},
		{[]string{"restore", "sva-12", "--json"}, true},
		{[]string{"restore", "backup.tar.gz"}, false},
		{[]string{"restore", "/backups/quadit.tar.gz", "--workspace", "games", "--task", "SVA-12"}, false},
		{[]string{"restore", "SVA-12", "--workspace", "games"}, false}, // flags of the backup restore
		{[]string{"restore", "OLD-1"}, false},                          // a file of that name is here
		{[]string{"restore"}, false},
		{[]string{"backup", "SVA-12"}, false},
	} {
		if got := restoresTask(c.args); got != c.task {
			t.Errorf("%v: a task from the trash = %v, want %v", c.args, got, c.task)
		}
	}
}

// Inside a run the install's commands are refused at the top of the
// binary; a task restored from the trash is the client's, and is not.
func TestTheInstallSideIsToldApart(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, c := range []struct {
		args    []string
		install bool
	}{
		{[]string{"serve"}, true},
		{[]string{"admin", "token"}, true},
		{[]string{"backup"}, true},
		{[]string{"upgrade"}, true},
		{[]string{"restore", "backup.tar.gz"}, true},
		{[]string{"restore", "SVA-12"}, false},
		{[]string{"show", "SVA-12"}, false},
		{[]string{"version"}, false},
	} {
		if got := installSide(c.args); got != c.install {
			t.Errorf("%v: install side = %v, want %v", c.args, got, c.install)
		}
	}
}

// In a run, a quadit of another version has the server's own do what it
// was asked, and does it itself when that one is not there; a person's
// shell is never handed over.
func TestARunsQuaditIsTheServersOwn(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	build := func(version string) string {
		t.Helper()
		out := filepath.Join(dir, version)
		if runtime.GOOS == "windows" {
			out += ".exe"
		}
		if said, err := exec.Command("go", "build", "-ldflags", "-X main.version="+version, "-o", out, ".").CombinedOutput(); err != nil {
			t.Fatalf("build: %v\n%s", err, said)
		}
		return out
	}
	servers, installed := build("servers"), build("installed")
	for _, c := range []struct {
		name, run, bin, want string
	}{
		{"in a run", "r1", servers, "quadit servers "},
		{"the server's own", "r1", installed, "quadit installed "},
		{"gone", "r1", filepath.Join(dir, "gone"), "quadit installed "},
		{"no run", "", servers, "quadit installed "},
	} {
		cmd := exec.Command(installed, "version")
		cmd.Env = append(os.Environ(), "QUADIT_RUN="+c.run, "QUADIT_BIN="+c.bin)
		if said, err := cmd.CombinedOutput(); err != nil || !strings.HasPrefix(string(said), c.want) {
			t.Errorf("%s: %q, %v", c.name, said, err)
		}
	}
	cmd := exec.Command(installed, "serve") // refused in a run, with its own exit code
	cmd.Env = append(os.Environ(), "QUADIT_RUN=r1", "QUADIT_BIN="+servers)
	if err := cmd.Run(); cmd.ProcessState.ExitCode() != 2 {
		t.Errorf("its exit code: %v", err)
	}
}
