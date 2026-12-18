//go:build unix

package system

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// startGroup starts sh -c script as a recorded group in a folder of its
// own, and lets it go.
func startGroup(t *testing.T, gs *Groups, script string, spec GroupSpec) *Child {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.Dir = t.TempDir()
	c, err := gs.Start(cmd, spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-c.Record.Pgid, syscall.SIGKILL)
		_ = c.Cmd.Wait()
	})
	return c
}

// within waits up to 5 s for ok.
func within(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("not within 5 s: %s", what)
}

func TestAGroupIsWrittenDownBeforeItRunsWithEveryLockAndFolder(t *testing.T) {
	t.Parallel()
	gs, err := OpenGroups(filepath.Join(t.TempDir(), "groups"))
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "ran")
	spec := GroupSpec{
		Kind: GroupProgram, Owner: "run/r1/c1",
		Locks:   []HeldLock{{Path: "/x/.git/quadit-present.lock", Mode: LockShared, Place: Place{Source: "s1"}}},
		Folders: []GroupFolder{{Path: "/x", Place: Place{Source: "s1", Run: "r1"}}},
	}
	cmd := exec.Command("/bin/sh", "-c", "touch "+marker)
	cmd.Dir = t.TempDir()
	c, err := gs.Start(cmd, spec)
	if err != nil {
		t.Fatal(err)
	}
	// Held: written down, and nothing ran yet.
	entries, _, err := gs.List()
	if err != nil || len(entries) != 1 || entries[0].Err != nil {
		t.Fatalf("records %+v, %v", entries, err)
	}
	rec := entries[0].Record
	if rec.Pgid != c.Group.ID() || rec.LeaderStart == "" || rec.Kind != GroupProgram || rec.Owner != "run/r1/c1" ||
		len(rec.Locks) != 1 || rec.Locks[0].Mode != LockShared || len(rec.Folders) != 1 || rec.Folders[0].Place.Run != "r1" {
		t.Fatalf("record %+v", rec)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the program ran before it was let go")
	}
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	if err := c.Cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("the program did not run once let go")
	}
	if err := gs.Settle(rec); err != nil {
		t.Fatalf("a group that ended is not settled: %v", err)
	}
	if entries, holds, _ := gs.List(); len(entries) != 0 || len(holds) != 0 {
		t.Fatalf("left after settling: %+v, holds %v", entries, holds)
	}
}

// G5: a member that stays in the group but closed every inherited file is
// found by the group's members, though the hold file is free.
func TestAGroupIsNotGoneWhileAMemberStaysThoughItClosedTheHoldFile(t *testing.T) {
	t.Parallel()
	gs, err := OpenGroups(filepath.Join(t.TempDir(), "groups"))
	if err != nil {
		t.Fatal(err)
	}
	script := `( for fd in 3 4 5 6 7 8 9; do eval "exec $fd>&-"; done; exec sleep 30 ) & exit 0`
	c := startGroup(t, gs, script, GroupSpec{Kind: GroupProgram, Owner: "run/r/c"})
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	_ = c.Cmd.Wait() // the leader ended; its member did not
	within(t, "the hold file free", func() bool { return holdFree(gs.HoldPath(c.Record.ID)) == nil })
	if err := gs.Gone(c.Record); !errors.Is(err, ErrNotGone) {
		t.Fatalf("a group with a member left was taken for gone: %v", err)
	}
	_ = syscall.Kill(-c.Record.Pgid, syscall.SIGKILL)
	within(t, "the group gone", func() bool { return gs.Gone(c.Record) == nil })
}

// The hold file keeps a group from being taken for gone while any process
// that inherited it lives, in its group or not.
func TestAGroupIsNotGoneWhileAProcessHoldsItsHoldFile(t *testing.T) {
	t.Parallel()
	gs, err := OpenGroups(filepath.Join(t.TempDir(), "groups"))
	if err != nil {
		t.Fatal(err)
	}
	c := startGroup(t, gs, "exec sleep 30", GroupSpec{Kind: GroupSetup, Owner: "run/r/c"})
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	if err := holdFree(gs.HoldPath(c.Record.ID)); !errors.Is(err, ErrNotGone) {
		t.Fatalf("the hold file of a running group is free: %v", err)
	}
	if err := gs.Settle(c.Record); !errors.Is(err, ErrNotGone) {
		t.Fatalf("a running group was settled: %v", err)
	}
	if !DefaultLadders().Ladder(c.Group, DefaultLadders().Infra, c.Group.LeaderEnded()) {
		t.Fatal("the ladder did not stop the group")
	}
	_ = c.Cmd.Wait()
	if err := gs.Settle(c.Record); err != nil {
		t.Fatalf("a stopped group is not settled: %v", err)
	}
}

// Git leads a session of its own: no terminal to ask on.
func TestAGitGroupLeadsASessionOfItsOwn(t *testing.T) {
	t.Parallel()
	gs, err := OpenGroups(filepath.Join(t.TempDir(), "groups"))
	if err != nil {
		t.Fatal(err)
	}
	c := startGroup(t, gs, "exec sleep 30", GroupSpec{Kind: GroupGit, Owner: "op/o", Session: true})
	sid, err := unix.Getsid(c.Record.Pgid)
	if err != nil || sid != c.Record.Pgid {
		t.Fatalf("session %d of %d: %v", sid, c.Record.Pgid, err)
	}
	p := startGroup(t, gs, "exec sleep 30", GroupSpec{Kind: GroupProgram, Owner: "run/r/c"})
	if sid, _ := unix.Getsid(p.Record.Pgid); sid == p.Record.Pgid {
		t.Fatal("a program leads a session")
	}
}

// A group left by an earlier server is signaled only while its leader is
// the process recorded, checked before every signal.
func TestALeftGroupIsSignaledOnlyWhileItsLeaderIsTheOneRecorded(t *testing.T) {
	t.Parallel()
	gs, err := OpenGroups(filepath.Join(t.TempDir(), "groups"))
	if err != nil {
		t.Fatal(err)
	}
	c := startGroup(t, gs, "exec sleep 30", GroupSpec{Kind: GroupProgram, Owner: "run/r/c"})
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	if LeftGroup(c.Record.Pgid, c.Record.LeaderStart+"0").Signal(SigKill) {
		t.Fatal("a group whose leader has another start was signaled")
	}
	if !c.Group.Alive() {
		t.Fatal("the group ended")
	}
	left := LeftGroup(c.Record.Pgid, c.Record.LeaderStart)
	if !left.Signal(SigTerminate) {
		t.Fatal("the group of the very leader recorded was not signaled")
	}
	_ = c.Cmd.Wait()
	if left.Signal(SigKill) {
		t.Fatal("a group whose leader is gone was signaled")
	}
}

// A record that cannot be written leaves nothing started, and no hold file.
func TestAGroupThatCannotBeWrittenDownNeverRuns(t *testing.T) {
	gs, err := OpenGroups(filepath.Join(t.TempDir(), "groups"))
	if err != nil {
		t.Fatal(err)
	}
	gs.writeFault = func(path string) bool { return filepath.Dir(path) == gs.Dir() }
	marker := filepath.Join(t.TempDir(), "ran")
	cmd := exec.Command("/bin/sh", "-c", "touch "+marker)
	cmd.Dir = t.TempDir()
	if _, err := gs.Start(cmd, GroupSpec{Kind: GroupProgram}); err == nil {
		t.Fatal("started without its record")
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the program ran without its record")
	}
	if entries, holds, _ := gs.List(); len(entries) != 0 || len(holds) != 0 {
		t.Fatalf("left: %+v, holds %v", entries, holds)
	}
}

// An unreadable record is listed as such, never skipped.
func TestAnUnreadableRecordIsListed(t *testing.T) {
	t.Parallel()
	gs, err := OpenGroups(filepath.Join(t.TempDir(), "groups"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gs.Dir(), "abc.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	entries, _, err := gs.List()
	if err != nil || len(entries) != 1 || entries[0].Err == nil {
		t.Fatalf("%+v, %v", entries, err)
	}
}

// R5: a group whose Admit refuses, as the hold lost does, never runs: its
// gate stays shut.
func TestAGroupRefusedByAdmitNeverRuns(t *testing.T) {
	t.Parallel()
	gs, err := OpenGroups(filepath.Join(t.TempDir(), "groups"))
	if err != nil {
		t.Fatal(err)
	}
	lost := errors.New("the hold is lost")
	gs.Admit = func() error { return lost }
	marker := filepath.Join(t.TempDir(), "ran")
	c := startGroup(t, gs, "touch "+marker, GroupSpec{Kind: GroupGit, Owner: "op/o1"})
	if err := c.Run(); !errors.Is(err, lost) {
		t.Fatalf("Run answered %v", err)
	}
	c.Group.Release()
	_ = syscall.Kill(-c.Record.Pgid, syscall.SIGKILL)
	_ = c.Cmd.Wait()
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a group refused by Admit ran")
	}
}

// R39: a fault set on one folder of groups is that folder's alone: the
// records of another are written down meanwhile.
func TestAWriteFaultIsOneGroupsFoldersAlone(t *testing.T) {
	t.Parallel()
	faulty, err := OpenGroups(filepath.Join(t.TempDir(), "groups"))
	if err != nil {
		t.Fatal(err)
	}
	faulty.writeFault = func(string) bool { return true }
	other, err := OpenGroups(filepath.Join(t.TempDir(), "groups"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := faulty.Start(exec.Command("/usr/bin/true"), GroupSpec{Kind: GroupProgram}); err == nil {
		t.Fatal("the faulty folder wrote a record")
	}
	cmd := exec.Command("/usr/bin/true")
	cmd.Dir = t.TempDir()
	child, err := other.Start(cmd, GroupSpec{Kind: GroupProgram})
	if err != nil {
		t.Fatalf("another folder's record: %v", err)
	}
	child.Group.Release()
	child.Group.Signal(SigKill)
	_ = cmd.Wait()
	_ = other.Settle(child.Record)
}
