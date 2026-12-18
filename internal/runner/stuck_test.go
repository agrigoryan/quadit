//go:build unix

package runner

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

func TestAProgramThatCannotBeStoppedEndsItsRunAndKeepsItsFolderClosedAcrossRestarts(t *testing.T) {
	t.Parallel()
	// The program starts a child that passes SIGINT and SIGTERM over, and
	// fails before it took the task on; the ladders have no SIGKILL.
	w := newWorld(t, "claude", []fakeagent.Step{working[0], {Child: true, Stubborn: true}, {Exit: new(1)}},
		fixture("claude-fresh", 0, ""), fixture("claude-fresh", 0, ""))
	w.times.ladders = system.Ladders{Stop: []system.LadderStep{{Sig: system.SigInterrupt, Within: 100 * time.Millisecond}, {Sig: system.SigTerminate, Within: 100 * time.Millisecond}},
		Infra: []system.LadderStep{{Sig: system.SigTerminate, Within: 100 * time.Millisecond}}, Poll: 10 * time.Millisecond}
	w.times.drain = 100 * time.Millisecond
	t.Cleanup(func() { killRecorded(w.record) })
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	end := w.srv.waitEnd(t, run)
	if end.State != wire.StateFailed || end.Reason != wire.ReasonInterrupted || !strings.Contains(end.Final, "may still run") || len(w.starts()) != 1 {
		t.Fatalf("the end %+v, %d starts", end, len(w.starts()))
	}
	stuck, _ := filepath.Glob(filepath.Join(w.dir, "locks", "*.stuck"))
	if len(stuck) != 1 {
		t.Fatalf("stuck records %v", stuck)
	}
	if looks := StuckFolders(w.dir); len(looks) != 1 || !strings.Contains(looks[0], run) || !strings.Contains(looks[0], "quadit runner clear") {
		t.Fatalf("status says %q", looks)
	}
	if st, err := ReadStatus(t.Context(), w.config(), false); err != nil || !slices.ContainsFunc(st.Closed, func(c StatusClosed) bool {
		return c.Why == ClosedStuck && c.Run == run && c.Folder == "~/sva" && strings.Contains(c.Words, "quadit runner clear")
	}) {
		t.Fatalf("status --json says %+v, %v", st.Closed, err)
	}

	// Restarted, the folder is still closed.
	if err := w.stop(); err != nil {
		t.Fatal(err)
	}
	next := w.srv.request(w.claim("SVA-13"))
	w.serve()
	if end := w.srv.waitEnd(t, next); end.State != wire.StateFailed || end.Reason != wire.ReasonStartFailed || !strings.Contains(end.Final, "closed") || len(w.starts()) != 1 {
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
	if end := w.srv.waitEnd(t, last); end.State != wire.StateDone {
		t.Fatalf("the last end %+v", end)
	}
	if stuck, _ := filepath.Glob(filepath.Join(w.dir, "locks", "*.stuck")); len(stuck) != 0 {
		t.Fatalf("stuck records left %v", stuck)
	}
}

func TestClearingARunOpensTheFolderItKeptClosed(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st := stuckRun{Host: hostName(), Folder: "dev:1", Label: "~/game", Run: "0199dddd-0000-7000-8000-000000000001", Key: "SVA-12", PID: os.Getpid()}
	st.Started, _ = system.ProcessStart(os.Getpid()) // this very process: surely left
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
	t.Parallel()
	w := newWorld(t, "claude", []fakeagent.Step{working[0], {Child: true}, {Exit: new(1)}},
		fixture("claude-fresh", 0, ""))
	w.times.drain = 100 * time.Millisecond
	t.Cleanup(func() { killRecorded(w.record) })
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	end := w.srv.waitEnd(t, run)
	if end.State != wire.StateFailed || len(w.starts()) != 1 {
		t.Fatalf("the end %+v, %d starts", end, len(w.starts()))
	}
}

// Clearing a claim opens only the folder that claim kept closed; a
// computer with a folder kept closed is not forgotten without --force.
func TestClearingAClaimOpensOnlyItsOwnFolder(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	run := "0199dddd-0000-7000-8000-000000000001"
	for i, claim := range []string{"0199eeee-0000-7000-8000-000000000001", "0199eeee-0000-7000-8000-000000000002"} {
		st := stuckRun{Host: hostName(), Folder: fmt.Sprintf("dev:%d", i), Label: "~/game", Run: run, Claim: claim, Key: "SVA-12", PID: os.Getpid()}
		st.Started, _ = system.ProcessStart(os.Getpid()) // this very process: surely left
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

// A group whose leader is gone: in another boot it is gone; in this one,
// with members left, it cannot be told to be the program's, so its run is
// closed with their pids said, and nothing is signaled.
func TestAGroupWhoseLeaderIsGoneIsNeverTakenForTheProgramsUnlooked(t *testing.T) {
	t.Parallel()
	otherBoot := map[string]string{"darwin": "darwin:1.000000", "linux": "linux:00000000-0000-0000-0000-000000000000:pid:[1]:1"}[runtime.GOOS]
	if otherBoot == "" {
		t.Skip("no start of another boot to write here")
	}
	gone := stuckRun{Host: hostName(), Folder: "dev:1", Run: id.New(), PID: 99998, Started: otherBoot}
	if gone.left() {
		t.Fatal("a group of another boot is taken as left")
	}
	if g := system.StuckGroup(gone.PID, gone.Started); g.Verified {
		t.Fatal("a group of another boot is taken for the program's")
	}

	// The leader (sh) ends; its child (sleep) stays in its group.
	sh := exec.Command("sh", "-c", "sleep 60 & read x")
	sh.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	in, err := sh.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := sh.Start(); err != nil {
		t.Fatal(err)
	}
	pgid := sh.Process.Pid
	t.Cleanup(func() { _ = syscall.Kill(-pgid, syscall.SIGKILL) })
	started, err := system.ProcessStart(pgid)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the child started", func() bool { n, _ := system.GroupLive(pgid); return n == 2 })
	in.Close()
	_ = sh.Wait()

	w := newWorld(t, "claude", fixture("claude-fresh", 0, ""))
	c := w.claim("SVA-12")
	c.Run.ClaimID = id.New()
	w.srv.claimed(c)
	w.leave(c, pgid, started)
	w.serve()
	eventually(t, "the run closed with the pids", func() bool {
		return strings.Contains(w.out.String(), "processes of its group are left (pids ") && strings.Contains(w.out.String(), "quadit runner clear "+c.Run.ID)
	})
	if n, err := system.GroupLive(pgid); err != nil || n != 1 {
		t.Fatalf("the group's child was signaled: %d, %v", n, err)
	}
	if w.srv.run(c.Run.ID).end != nil {
		t.Fatal("the run was ended as if nothing were left")
	}
}

// A stuck mark that cannot be written closes its run instead, its files
// kept and its end not sent; when neither can be written, serving stops.
func TestAStuckMarkNotWrittenClosesTheRunOrStopsServing(t *testing.T) {
	t.Parallel()
	for _, both := range []bool{false, true} {
		t.Run(fmt.Sprint("both=", both), func(t *testing.T) {
			barrier := filepath.Join(t.TempDir(), "go")
			w := newWorld(t, "claude", []fakeagent.Step{working[0], {Child: true, Stubborn: true}, {WaitFor: barrier}, {Exit: new(1)}})
			w.times.ladders = system.Ladders{Stop: []system.LadderStep{{Sig: system.SigInterrupt, Within: 100 * time.Millisecond}, {Sig: system.SigTerminate, Within: 100 * time.Millisecond}},
				Infra: []system.LadderStep{{Sig: system.SigTerminate, Within: 100 * time.Millisecond}}, Poll: 10 * time.Millisecond}
			w.times.drain = 100 * time.Millisecond
			t.Cleanup(func() { killRecorded(w.record) })
			c := w.claim("SVA-12")
			run := w.srv.request(c)
			w.serve()
			eventually(t, "the program started", func() bool { return len(w.starts()) == 1 })
			locks := filepath.Join(w.dir, "locks")
			if err := os.Chmod(locks, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(locks, 0o700) })
			dirs, _ := filepath.Glob(filepath.Join(w.dir, "runs", "*_*"))
			if len(dirs) != 1 {
				t.Fatalf("run folders %v", dirs)
			}
			if both {
				if err := os.Chmod(dirs[0], 0o500); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(dirs[0], 0o700) })
			}
			if err := os.WriteFile(barrier, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if both {
				select {
				case err := <-w.done:
					w.cancel = nil
					if !errors.Is(err, wire.ErrNotKeptClosed) {
						t.Fatalf("serving ended with %v", err)
					}
				case <-time.After(20 * time.Second):
					t.Fatalf("serving did not stop:\n%s", w.out.String())
				}
				return
			}
			eventually(t, "the run closed", func() bool { return fileThere(filepath.Join(dirs[0], closedName)) })
			time.Sleep(200 * time.Millisecond)
			if w.srv.run(run).end != nil {
				t.Fatal("the end of a run closed was sent")
			}
			if _, err := os.Stat(filepath.Join(dirs[0], recordName)); err != nil {
				t.Fatalf("its record: %v", err)
			}
		})
	}
}

// A folder this runner kept closed opens, while it serves on, once what
// was left there is gone: its lock is let go then, not when serving ends.
func TestAFolderKeptClosedOpensOnceWhatWasLeftIsGone(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", []fakeagent.Step{working[0], {Child: true, Stubborn: true}, {Exit: new(1)}},
		fixture("claude-fresh", 0, ""))
	w.times.ladders = system.Ladders{Stop: []system.LadderStep{{Sig: system.SigInterrupt, Within: 100 * time.Millisecond}, {Sig: system.SigTerminate, Within: 100 * time.Millisecond}},
		Infra: []system.LadderStep{{Sig: system.SigTerminate, Within: 100 * time.Millisecond}}, Poll: 10 * time.Millisecond}
	w.times.drain = 100 * time.Millisecond
	t.Cleanup(func() { killRecorded(w.record) })
	run := w.srv.request(w.claim("SVA-12"))
	w.serve()
	if end := w.srv.waitEnd(t, run); end.State != wire.StateFailed {
		t.Fatalf("the end %+v", end)
	}
	kid, start := childOf(w.record)
	if kid <= 1 {
		t.Fatalf("no child recorded: %d", kid)
	}
	killLeft(kid, start)
	eventually(t, "the child gone", func() bool { return !alive(child(w.record)) })
	next := w.srv.request(w.claim("SVA-13"))
	if end := w.srv.waitEnd(t, next); end.State != wire.StateDone {
		t.Fatalf("the next end %+v\n%s", end, w.out.String())
	}
}
