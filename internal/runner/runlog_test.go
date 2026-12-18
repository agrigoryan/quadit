package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestARunsLogIsOneForAllItsAttemptsAndStopsWhenFull(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "runs")
	first := openRunLog(dir, "r1", nil)
	first.Line("attempt", "1")
	first.Line("out", "hello")
	first.Close()
	second := openRunLog(dir, "r1", nil)
	second.Line("err", "oops")
	second.Line("out", strings.Repeat("x", maxRunLog))
	second.Line("out", "after the end")
	second.Close()
	raw, err := os.ReadFile(filepath.Join(dir, "r1.log"))
	if err != nil {
		t.Fatal(err)
	}
	want := "attempt 1\nout hello\nerr oops\nlog (the rest of this run's output is not kept: the log is full)\n"
	if string(raw) != want {
		t.Fatalf("the log holds %.200q", raw)
	}
}

func TestARunWhoseLogCannotBeOpenedLogsNothing(t *testing.T) {
	t.Parallel()
	blocked := filepath.Join(t.TempDir(), "file")
	_ = os.WriteFile(blocked, nil, 0o600)
	l := openRunLog(blocked, "r1", nil) // a file where the folder should be
	l.Line("out", "lost")
	l.Close()
}
