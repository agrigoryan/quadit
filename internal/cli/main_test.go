package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
)

// testCommandMark is the first argument of this test binary started as the
// quadit command, with the command's arguments after it.
const testCommandMark = "quadit-test-command"

// TestMain keeps every test of the command away from the login of whoever
// runs them: what the command reads or writes beside a login (the mark of
// the app's server) goes to a folder of the run's own, whatever
// QUADIT_CONFIG, QUADIT_URL or QUADIT_TOKEN the shell running the tests
// has, and the programs' own folders are never the person's
// (CLAUDE_CONFIG_DIR and CODEX_HOME are unset; a test gives a home of its
// own). First of all, the test binary started as the quadit command
// (testCommandMark) is that, and one started as a stand-in program by the
// guard's tests (FAKEAGENT) is that program.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == testCommandMark {
		os.Exit(Run(os.Args[2:], os.Stdout, os.Stderr))
	}
	if fakeagent.Main() {
		return
	}
	dir, err := os.MkdirTemp("", "quadit-cli-test")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for _, v := range []string{"QUADIT_URL", "QUADIT_TOKEN", "CLAUDE_CONFIG_DIR", "CODEX_HOME"} {
		if err := os.Unsetenv(v); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	if err := os.Setenv("QUADIT_CONFIG", filepath.Join(dir, "config.json")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir) // a temporary folder of this run alone
	os.Exit(code)
}
