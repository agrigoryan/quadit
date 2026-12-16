//go:build unix

package runner

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
)

func TestAProgramThatCannotBeStoppedEndsItsRunAndKeepsItsFolderClosedAcrossRestarts(t *testing.T) {
	// The program starts a child that passes SIGINT and SIGTERM over, and
	// fails before it took the task on; the ladders have no SIGKILL.
	w := newWorld(t, "claude", []fakeagent.Step{working[0], {Child: true, Stubborn: true}, {Exit: new(1)}},
		fixture("claude-fresh", 0, ""), fixture("claude-fresh", 0, ""))
	w.times.ladders = ladders{stop: []ladderStep{{sigInterrupt, 100 * time.Millisecond}, {sigTerminate, 100 * time.Millisecond}},
		infra: []ladderStep{{sigTerminate, 100 * time.Millisecond}}, poll: 10 * time.Millisecond}
	w.times.drain = 100 * time.Millisecond
	t.Cleanup(func() { killRecorded(w.record) })
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	end := w.srv.waitEnd(t, run)
	if end.State != StateFailed || end.Reason != ReasonInterrupted || !strings.Contains(end.Final, "may still run") || len(w.starts()) != 1 {
		t.Fatalf("the end %+v, %d starts", end, len(w.starts()))
	}
	stuck, _ := filepath.Glob(filepath.Join(w.dir, "locks", "*.stuck"))
	if len(stuck) != 1 {
		t.Fatalf("stuck records %v", stuck)
	}
	if looks := StuckFolders(w.dir); len(looks) != 1 || !strings.Contains(looks[0], run) || !strings.Contains(looks[0], "quadit runner clear") {
		t.Fatalf("status says %q", looks)
	}

	// Restarted, the folder is still closed.
	if err := w.stop(); err != nil {
		t.Fatal(err)
	}
	next := w.srv.request(w.claim("SVA-13"))
	w.serve()
	if end := w.srv.waitEnd(t, next); end.State != StateFailed || end.Reason != ReasonStartFailed || !strings.Contains(end.Final, "closed") || len(w.starts()) != 1 {
		t.Fatalf("the next end %+v, %d starts", end, len(w.starts()))
	}
	if !strings.Contains(w.out.String(), "stays closed") {
		t.Fatalf("not said at the start:\n%s", w.out.String())
	}

	// Once what was left is gone, the folder opens again.
	kid, start := childOf(w.record)
	if kid <= 1 {
		t.Fatalf("no child recorded: %d", kid)
	}
	killLeft(kid, start)
	eventually(t, "the child gone", func() bool { return !alive(child(w.record)) })
	last := w.srv.request(w.claim("SVA-14"))
	if end := w.srv.waitEnd(t, last); end.State != StateDone {
		t.Fatalf("the last end %+v", end)
	}
	if stuck, _ := filepath.Glob(filepath.Join(w.dir, "locks", "*.stuck")); len(stuck) != 0 {
		t.Fatalf("stuck records left %v", stuck)
	}
}

func TestClearingARunOpensTheFolderItKeptClosed(t *testing.T) {
	dir := t.TempDir()
	st := stuckRun{Host: hostName(), Folder: "dev:1", Label: "~/game", Run: "0199dddd-0000-7000-8000-000000000001", Task: "SVA-12", PID: os.Getpid()}
	st.Started, _ = processStart(os.Getpid()) // this very process: surely left
	if err := writeStuck(dir, st); err != nil {
		t.Fatal(err)
	}
	if looks := StuckFolders(dir); len(looks) != 1 {
		t.Fatalf("status says %q", looks)
	}
	if err := ClearRun(dir, st.Run, ""); err != nil {
		t.Fatal(err)
	}
	if looks := StuckFolders(dir); len(looks) != 0 {
		t.Fatalf("still closed: %q", looks)
	}
}

// Output closed by force (something it started held it past the drain)
// may have hidden a tool's call: the attempt is not made again.
func TestAnAttemptWhoseOutputWasClosedByForceIsNotMadeAgain(t *testing.T) {
	w := newWorld(t, "claude", []fakeagent.Step{working[0], {Child: true}, {Exit: new(1)}},
		fixture("claude-fresh", 0, ""))
	w.times.drain = 100 * time.Millisecond
	t.Cleanup(func() { killRecorded(w.record) })
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	end := w.srv.waitEnd(t, run)
	if end.State != StateFailed || len(w.starts()) != 1 {
		t.Fatalf("the end %+v, %d starts", end, len(w.starts()))
	}
}

// Clearing a claim opens only the folder that claim kept closed; a
// computer with a folder kept closed is not forgotten without --force.
func TestClearingAClaimOpensOnlyItsOwnFolder(t *testing.T) {
	dir := t.TempDir()
	run := "0199dddd-0000-7000-8000-000000000001"
	for i, claim := range []string{"0199eeee-0000-7000-8000-000000000001", "0199eeee-0000-7000-8000-000000000002"} {
		st := stuckRun{Host: hostName(), Folder: fmt.Sprintf("dev:%d", i), Label: "~/game", Run: run, Claim: claim, Task: "SVA-12", PID: os.Getpid()}
		st.Started, _ = processStart(os.Getpid()) // this very process: surely left
		if err := writeStuck(dir, st); err != nil {
			t.Fatal(err)
		}
	}
	if left, err := StuckLeft(dir); err != nil || len(left) != 2 {
		t.Fatalf("left %q, %v", left, err)
	}
	if err := ClearRun(dir, run, "0199eeee-0000-7000-8000-000000000002"); err != nil {
		t.Fatal(err)
	}
	all, _ := stuckRuns(dir)
	if len(all) != 1 || all[0].Claim != "0199eeee-0000-7000-8000-000000000001" {
		t.Fatalf("left %+v", all)
	}
}
