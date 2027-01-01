package runner

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runfiles"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/seam/seamtest"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// leaveGroup starts a sleeper as a recorded group of claim, as a holder that
// ended without reaping it would leave it, and gives its record: let go
// of its gate and running (R42), not a launcher held.
func (w *world) leaveGroup(t *testing.T, claim string) system.GroupRecord {
	t.Helper()
	return w.leaveGroupOf(t, "r-"+claim, claim)
}

// leaveGroupOf is leaveGroup for a run by its id.
func (w *world) leaveGroupOf(t *testing.T, run, claim string) system.GroupRecord {
	t.Helper()
	gs, err := system.OpenGroups(filepath.Join(w.dir, dirGroups))
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "FAKEAGENT=sleep")
	c, err := gs.Start(cmd, system.GroupSpec{Kind: system.GroupProgram, Owner: "run/" + run + "/" + claim})
	if err != nil {
		t.Fatal(err)
	}
	waited := make(chan struct{})
	w.mu.Lock()
	if w.leftDone == nil {
		w.leftDone = map[string]chan struct{}{}
	}
	w.leftDone[c.Record.ID] = waited
	w.mu.Unlock()
	t.Cleanup(func() {
		_ = c.Cmd.Process.Kill()
		<-waited
	})
	if err := c.Run(); err != nil {
		c.Group.Release()
		close(waited)
		t.Fatal(err)
	}
	if said := c.Group.LaunchSaid(5*time.Second, nil); said != "" {
		_ = c.Cmd.Process.Kill()
		_ = cmd.Wait()
		c.Group.Release()
		close(waited)
		t.Fatalf("leaveGroup launch said %q", said)
	}
	go func() {
		_ = cmd.Wait()
		c.Group.Release()
		close(waited)
	}() // its parent reaps it, as launchd would
	return c.Record
}

// killGroup kills the group's leader and waits until it is gone (and on
// Windows, until the fake earlier runner releases its job and hold file).
func (w *world) killGroup(t *testing.T, rec system.GroupRecord) {
	t.Helper()
	p, err := os.FindProcess(rec.Pgid)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Kill(); err != nil {
		t.Fatal(err)
	}
	eventuallyWithin(t, 5*time.Second, "the leader gone", func() bool {
		return system.CheckProcess(rec.Pgid, rec.LeaderStart) == system.ProcessAbsent
	})
	w.mu.Lock()
	done := w.leftDone[rec.ID]
	w.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("the leader's reaper did not finish")
		}
	}
}

// calledBefore says whether first was called before then.
func calledBefore(e *seamtest.Engine, first, then string) bool {
	calls := e.Calls()
	a := slices.IndexFunc(calls, func(c seamtest.Call) bool { return c.Method == first })
	b := slices.IndexFunc(calls, func(c seamtest.Call) bool { return c.Method == then })
	return a >= 0 && b >= 0 && a < b
}

// A group an earlier holder left is stopped and proven gone before
// anything is admitted; after Settle its claim is Reaped and only then
// its record removed.
func TestTheRecoveryPassStopsWhatAHolderLeftAndReapsItsClaimAfterSettle(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	run := id.New()
	rec := w.leaveGroupOf(t, run, "c-left")
	write(t, filepath.Join(runfiles.Dir(run), "boss.png"), "a picture its agent looked at")
	w.ending = []seam.Ending{{Run: run, ClaimID: "c-left", Why: "give_up"}}
	w.serve()
	w.waitFor(t, "the probe", func() bool { return len(w.eng.Of("ProbeBegin")) > 0 })
	if system.CheckProcess(rec.Pgid, rec.LeaderStart) == system.ProcessOurs {
		t.Fatal("the group left still runs")
	}
	if !calledBefore(w.eng, "Settle", "Reaped") || !calledBefore(w.eng, "Reaped", "ProbeBegin") || !calledBefore(w.eng, "Unquarantined", "Reaped") {
		t.Fatalf("the calls %v", w.eng.Calls())
	}
	w.waitFor(t, "the record removed", func() bool { return len(w.groupRecords()) == 0 })
	if len(w.eng.Of("Quarantine")) != 0 {
		t.Fatal("a group proven gone was quarantined")
	}
	if _, err := os.Stat(runfiles.Dir(run)); !os.IsNotExist(err) {
		t.Fatalf("the files the run looked at are still there: %v", err)
	}
}

// A group not proven gone (something still holds its hold file) is
// quarantined: its claim is not reaped and keeps its place, so nothing
// more is admitted; once it is gone the claim is reaped and grants go
// on.
func TestAGroupLeftNotGoneIsQuarantinedAndKeepsItsClaimsPlace(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	w.times.goneWithin = 50 * time.Millisecond
	rec := w.leaveGroup(t, "c-held")
	// Its leader ended; something it started still holds its hold file,
	// as this test does.
	w.killGroup(t, rec)
	hold, err := system.OpenLockFile(filepath.Join(w.dir, dirGroups, rec.ID+".hold"), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Close()
	if err := system.TryLockShared(hold); err != nil {
		t.Fatal(err)
	}
	w.ending = []seam.Ending{{Run: "r-c-held", ClaimID: "c-held", Why: "give_up"}}
	w.request(w.grant("SVA-12"))
	w.serve()
	w.waitFor(t, "the quarantine", func() bool {
		return slices.ContainsFunc(w.eng.Of("Quarantine"), func(c seamtest.Call) bool { return c.Op == rec.ID })
	})
	w.waitFor(t, "a round", func() bool { return len(w.eng.Of("Pending")) >= 3 })
	if len(w.eng.Of("Reaped")) != 0 || len(w.eng.Of("Grant")) != 0 || !slices.Contains(w.reservedNow(), "c-held") {
		t.Fatalf("reaped %v, grants %v, reserved %v", w.eng.Of("Reaped"), w.eng.Of("Grant"), w.reservedNow())
	}
	if err := hold.Close(); err != nil {
		t.Fatal(err)
	}
	w.r.Wake()
	w.waitFor(t, "the claim reaped", func() bool {
		return slices.ContainsFunc(w.eng.Of("Reaped"), func(c seamtest.Call) bool { return c.Op == "c-held" }) && len(w.eng.Of("Grant")) > 0
	})
	// Its record is gone (the grant that followed may have a git of its
	// own recorded meanwhile).
	if !slices.ContainsFunc(w.eng.Of("Unquarantined"), func(c seamtest.Call) bool { return c.Op == rec.ID }) ||
		slices.ContainsFunc(w.groupRecords(), func(e system.GroupEntry) bool { return e.ID == rec.ID }) {
		t.Fatalf("unquarantined %v, records %v", w.eng.Of("Unquarantined"), w.groupRecords())
	}
}

// The pass checks each source due, classifies each operation left
// running and finishes it, and observes each tree listed, as nobody's;
// all before the probe.
func TestTheRecoveryPassChecksSourcesFinishesOperationsAndObservesTrees(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	src, treeID, branch, _ := w.doneTree("SVA-12")
	tree := seam.TreeToSee{Tree: treeID, Version: 4, Source: src, Branch: branch}
	w.sources = []string{src.ID}
	w.eng.SourceFor = func(string) seam.SourceRef {
		return seam.SourceRef{Path: src.Path, Mode: wire.ModeInPlace, Base: "main", AskedSeq: 9}
	}
	// op-2 was stopped in a folder of its own.
	apart := filepath.Join(w.dir, dirApart, "op-2")
	git(t, src.Path, "worktree", "add", "-q", "-b", "faster", apart)
	// And op-3 in one that is gone, but that git still notes.
	gone := filepath.Join(w.dir, dirApart, "op-3")
	git(t, src.Path, "worktree", "add", "-q", "-b", "smaller", gone)
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	pages := map[string]seam.RecoveryPage{
		"": {Operations: []seam.RunningOp{{ID: "op-1", Kind: seam.OpRemoval, Tree: tree.Tree, Source: tree.Source,
			Steps: []seam.StepRecord{{Name: seam.StepInspected}, {Name: seam.StepMovingBefore}}}}, Next: "2"},
		"2": {Operations: []seam.RunningOp{{ID: "op-2", Kind: seam.OpMerge, Source: tree.Source}, {ID: "op-3", Kind: seam.OpMerge, Source: tree.Source}}, Trees: []seam.TreeToSee{tree}},
	}
	w.eng.RecoveryFor = func(cursor string) seam.RecoveryPage { return pages[cursor] }
	w.serve()
	w.waitFor(t, "the probe", func() bool { return len(w.eng.Of("ProbeBegin")) > 0 })
	checked := w.eng.Of("SourceChecked")
	// The asking it answers goes back as it came (asked_seq).
	if len(checked) != 1 || checked[0].Source.State != "ready" || checked[0].SourceRef.AskedSeq != 9 {
		t.Fatalf("the source checks %+v", checked)
	}
	if o, _ := w.eng.Outcome("op-1"); o.State != seam.OpUnresolved || o.Reason != seam.ReasonInterrupted {
		t.Fatalf("op-1 %+v", o)
	}
	if o, _ := w.eng.Outcome("op-2"); o.State != seam.OpFailed || o.Reason != seam.ReasonInterrupted {
		t.Fatalf("op-2 %+v", o)
	}
	if dirThere(apart) || strings.Contains(gitOut(t, src.Path, "worktree", "list"), dirApart) {
		t.Fatal("a folder of an operation's own is left")
	}
	seen := w.eng.Of("Observed")
	if len(seen) != 1 || seen[0].Op != tree.Tree || seen[0].Name != "" || seen[0].Observed.HeadOnBranch == "" {
		t.Fatalf("observed %+v", seen)
	}
	for _, m := range []string{"SourceChecked", "Finish", "Observed"} {
		if !calledBefore(w.eng, m, "ProbeBegin") {
			t.Fatalf("%s after the probe: %v", m, w.eng.Calls())
		}
	}
}

// A hold lost in the pass stops the runner: nothing is probed or
// admitted, and Run gives the fence's error.
func TestAHoldLostInThePassStopsTheRunner(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	w.eng.Fence = w.fence + 1
	w.request(w.grant("SVA-12"))
	w.serve()
	select {
	case err := <-w.done:
		if !errors.Is(err, seam.ErrFence) {
			t.Fatalf("Run gave %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the runner did not stop")
	}
	w.cancel = nil
	if len(w.eng.Of("ProbeBegin")) != 0 || len(w.eng.Of("Grant")) != 0 {
		t.Fatalf("the calls %v", w.eng.Calls())
	}
}
