package runner

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/system"
)

// TestMain makes the test binary a launcher when started as one (as
// quadit's main does), and the stand-in program a test starts when
// FAKEAGENT says which (and the test's marker is set: fakeagent.Marker);
// otherwise it runs the tests, with nothing of the shell that runs them
// acting: every QUADIT_ and FAKEAGENT variable unset, and the programs'
// own folders never the person's (CLAUDE_CONFIG_DIR and CODEX_HOME are
// unset; a test gives a home of its own).
func TestMain(m *testing.M) {
	system.Launch()
	if AsQuadit != nil && AsQuadit() {
		return
	}
	if fakeagent.Main(system.ProcessStart) {
		return
	}
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "QUADIT_") && !strings.HasPrefix(name, "QUADIT_TEST_") || strings.HasPrefix(name, "FAKEAGENT") || name == "CLAUDE_CONFIG_DIR" || name == "CODEX_HOME" || providerVar(name) {
			if err := os.Unsetenv(name); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
	}
	// The race detector's runtime waits a second as a process exits, for
	// what other threads may still report; every program and quadit
	// command the tests start is this binary, so each would end a second
	// late. Theirs end at once (their races are still found while they
	// run); this process's own exit keeps the wait.
	if gorace := os.Getenv("GORACE"); !strings.Contains(gorace, "atexit_sleep_ms") {
		if err := os.Setenv("GORACE", strings.TrimSpace(gorace+" atexit_sleep_ms=0")); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	if err := fakeagent.Mark(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func writeJSON(t *testing.T, path string, v any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

// killRecorded kills what the stand-in program recorded and a failed test
// left: each process only while it is still the one recorded.
func killRecorded(record string) {
	for _, r := range fakeagent.Records(record) {
		killLeft(r.Child, r.ChildStarted)
		killLeft(r.PID, r.Started)
	}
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
