package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testCommandMark is the first argument of this test binary started as the
// quadit command, with the command's arguments after it.
const testCommandMark = "quadit-test-command"

// TestMain keeps every test of the command away from the login of whoever
// runs them: what the command reads or writes beside a login (the mark of
// the app's server) goes to a folder of the run's own, whatever QUADIT_
// variables the shell running the tests has, and the programs' own folders are never the person's
// (CLAUDE_CONFIG_DIR and CODEX_HOME are unset; a test gives a home of its
// own). First of all, the test binary started as the quadit command
// (testCommandMark) is that.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == testCommandMark {
		os.Exit(Run(os.Args[2:], os.Stdout, os.Stderr))
	}
	dir, err := os.MkdirTemp("", "quadit-cli-test")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// Nothing of the shell that runs the tests acts: every QUADIT_
	// variable (QUADIT_RUN and QUADIT_WORKSPACE among them) but a test's own
	// (QUADIT_TEST_) is unset.
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "QUADIT_") && !strings.HasPrefix(name, "QUADIT_TEST_") || strings.HasPrefix(name, "FAKEAGENT") || name == "CLAUDE_CONFIG_DIR" || name == "CODEX_HOME" || providerVar(name) {
			if err := os.Unsetenv(name); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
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

// providerVar says whether name is a variable that says what a program
// signs in with or is billed by (a key, a token, a provider chosen, another
// address): the shell that runs the tests may have any of them, and what
// a test sees of a program's sign-in must not change with it. A test sets
// its own.
func providerVar(name string) bool {
	for _, prefix := range []string{"ANTHROPIC_", "OPENAI_", "CODEX_", "CLAUDE_CODE_USE_", "CLAUDE_CODE_SKIP_", "CLAUDE_CODE_OAUTH_TOKEN", "AWS_BEARER_TOKEN_BEDROCK"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// quadit runs the command, giving its exit code and what it printed.
func quadit(args ...string) (int, string) {
	var out bytes.Buffer
	code := Run(args, &out, &out)
	return code, out.String()
}
