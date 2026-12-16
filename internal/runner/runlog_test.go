package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestARunsLogIsOneForAllItsAttemptsAndStopsWhenFull(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "runs")
	first := OpenRunLog(dir, "r1")
	first.Line("attempt", "1")
	first.Line("out", "hello")
	first.Close()
	second := OpenRunLog(dir, "r1")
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
	blocked := filepath.Join(t.TempDir(), "file")
	_ = os.WriteFile(blocked, nil, 0o600)
	l := OpenRunLog(blocked, "r1") // a file where the folder should be
	l.Line("out", "lost")
	l.Close()
}
