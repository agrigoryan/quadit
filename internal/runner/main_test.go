package runner

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
)

// TestMain makes the test binary a launcher when started as one (as
// quadit's main does), and the stand-in program a test starts when
// FAKEAGENT says which; otherwise it runs the tests, with the programs'
// own folders never the person's (CLAUDE_CONFIG_DIR and CODEX_HOME are
// unset; a test gives a home of its own).
func TestMain(m *testing.M) {
	Launch()
	if AsQuadit != nil && AsQuadit() {
		return
	}
	if fakeagent.Main(processStart) {
		return
	}
	for _, v := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME"} {
		if err := os.Unsetenv(v); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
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
