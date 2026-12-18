package runner

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/locks"
	"github.com/agrigoryan/quadit/internal/runner/system"
)

// fakeInGroup starts the stand-in program in a group of its own, playing
// script; exited closes once it is reaped. The test's end kills what is
// left of it.
func fakeInGroup(t *testing.T, script []fakeagent.Step) (group *system.ProcessGroup, cmd *exec.Cmd, exited chan struct{}, record string) {
	t.Helper()
	dir := t.TempDir()
	scripts, record := filepath.Join(dir, "scripts.json"), filepath.Join(dir, "record.jsonl")
	writeJSON(t, scripts, [][]fakeagent.Step{script})
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command(exe)
	// Marked as Groups.Start marks a group's children, by the record's path.
	cmd.Env = append(os.Environ(), "FAKEAGENT=claude", "FAKEAGENT_SCRIPTS="+scripts, "FAKEAGENT_RECORD="+record, system.GroupMarker+"="+record)
	group, err = system.StartGroup(cmd, false)
	if err != nil {
		t.Fatal(err)
	}
	pid, start := group.ID(), group.Started()
	exited = make(chan struct{})
	go func() {
		_ = cmd.Wait() // the test looks at what is left, not at the status
		close(exited)
	}()
	t.Cleanup(func() {
		killRecorded(record)
		killLeft(pid, start)
		group.Release()
	})
	return group, cmd, exited, record
}

// identityOf is a folder's identity (FolderIdentity).
func identityOf(t *testing.T, dir string) string {
	t.Helper()
	identity, err := system.FolderIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	return identity
}

// eventually waits for ok, for ten seconds at most.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	eventuallyWithin(t, 10*time.Second, what, ok)
}

// eventuallyWithin waits for ok, d at most.
func eventuallyWithin(t *testing.T, d time.Duration, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(d); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no %s", what)
		}
	}
}

// child is the pid of the child the program started, once it did (0
// before): only to look at. A test that signals it uses childOf, with
// the start that tells it is still that process.
func child(record string) int {
	pid, _ := childOf(record)
	return pid
}

// endsWithin waits, d at most, for the process pid to be gone, and says
// how long it took. On Windows a job counts a process ended once its last
// thread exits, a moment before the process itself is: a child ended
// with its group may still be seen a moment after the ladder.
func endsWithin(pid int, d time.Duration) (time.Duration, bool) {
	began := time.Now()
	for alive(pid) {
		if time.Since(began) > d {
			return time.Since(began), false
		}
		time.Sleep(5 * time.Millisecond)
	}
	return time.Since(began), true
}

// childOf is the newest child the program started and the kernel's start
// of it.
func childOf(record string) (pid int, start string) {
	for _, r := range fakeagent.Records(record) {
		if r.Child > 1 && r.ChildStarted != "" {
			pid, start = r.Child, r.ChildStarted
		}
	}
	return pid, start
}

func TestALadderStopsTheWholeGroup(t *testing.T) {
	t.Parallel()
	// The program passes SIGINT over, starts a child, and waits to be ended.
	group, cmd, exited, record := fakeInGroup(t, []fakeagent.Step{{Ignore: "SIGINT"}, {Child: true}, {UntilSignal: []string{"{}"}}})
	eventually(t, "child", func() bool { return child(record) != 0 })
	if !group.Alive() {
		t.Fatal("a group with two processes reads as gone")
	}
	l := system.Ladders{Stop: []system.LadderStep{{Sig: system.SigInterrupt, Within: 300 * time.Millisecond}, {Sig: system.SigTerminate, Within: 300 * time.Millisecond}, {Sig: system.SigKill, Within: time.Second}},
		Infra: system.DefaultLadders().Infra, Poll: 10 * time.Millisecond}
	if !l.Ladder(group, l.Stop, exited) {
		t.Fatal("the ladder says the group is left")
	}
	<-exited
	// A process just ended can read as alive for an instant more (seen on Windows).
	eventually(t, "nothing of the program's group running", func() bool {
		return !alive(cmd.Process.Pid) && !alive(child(record)) && !groupLeft(cmd.Process.Pid)
	})
}

func TestACutLadderGivesWayToTheQuickOne(t *testing.T) {
	group, cmd, exited, _ := fakeInGroup(t, []fakeagent.Step{{Ignore: "SIGINT"}, {SleepMS: 60_000}})
	l := system.Ladders{Stop: []system.LadderStep{{Sig: system.SigInterrupt, Within: time.Minute}}, Infra: []system.LadderStep{{Sig: system.SigKill, Within: time.Second}}, Poll: 10 * time.Millisecond}
	cut, never := make(chan struct{}), make(chan struct{})
	go func() {
		time.Sleep(100 * time.Millisecond)
		close(cut) // a force stop, or the runner stopping
	}()
	began := time.Now()
	l.Ladder(group, l.Stop, exited, system.LadderCut{When: never, Steps: nil}, system.LadderCut{When: cut, Steps: l.Infra})
	<-exited
	if took := time.Since(began); took > 10*time.Second || groupLeft(cmd.Process.Pid) {
		t.Fatalf("the ladder took %s, and the group is left: %v", took, groupLeft(cmd.Process.Pid))
	}
}

func TestAGroupLeftBehindIsRecognizedByItsStartNotItsID(t *testing.T) {
	t.Parallel()
	group, cmd, exited, _ := fakeInGroup(t, []fakeagent.Step{{SleepMS: 60_000}})
	started, err := system.ProcessStart(group.ID())
	if err != nil || started != group.Started() || started == "" {
		t.Fatalf("the start %q, recorded %q: %v", started, group.Started(), err)
	}
	other := system.LeftGroup(group.ID(), started+"0")
	if other.Check() != system.ProcessOthers || other.Signal(system.SigKill) {
		t.Fatal("a program with another start was taken as the one left")
	}
	// Its id still has a process: never taken for gone, though not ours to signal.
	if !other.Alive() {
		t.Fatal("a group id with a live process was taken for gone")
	}
	if !alive(cmd.Process.Pid) {
		t.Fatal("a program with another start was signaled")
	}
	left := system.LeftGroup(group.ID(), started)
	if left.Check() != system.ProcessOurs {
		t.Fatal("the program left was not recognized")
	}
	defer left.Release()
	if !left.Signal(system.SigKill) {
		t.Fatal("the program left was not signaled")
	}
	<-exited
	eventually(t, "end of the group", func() bool { return !left.Alive() && !alive(cmd.Process.Pid) })
	if left.Check() != system.ProcessAbsent {
		t.Fatalf("a program gone reads as %s", left.Check())
	}
}

func TestNoPidButAProgramsIsEverTakenForOne(t *testing.T) {
	t.Parallel()
	self, err := system.ProcessStart(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if system.CheckProcess(os.Getpid(), self) != system.ProcessOurs {
		t.Fatal("this very process is not recognized")
	}
	for _, pid := range []int{0, 1, -1, -os.Getpid()} {
		if got := system.CheckProcess(pid, self); got != system.ProcessUnknown {
			t.Fatalf("pid %d reads as %s", pid, got)
		}
		if system.LeftGroup(pid, self).Signal(system.SigKill) {
			t.Fatalf("pid %d was signaled", pid)
		}
	}
	if got := system.CheckProcess(os.Getpid(), ""); got != system.ProcessUnknown {
		t.Fatalf("a record with no start reads as %s", got)
	}
}

func TestAGroupIsStoppedWholeAfterItsLeaderEnded(t *testing.T) {
	t.Parallel()
	// The program starts a child holding its output and ends: the child is
	// stopped through the group, whose leader is not reaped meanwhile.
	dir := t.TempDir()
	scripts, record := filepath.Join(dir, "scripts.json"), filepath.Join(dir, "record.jsonl")
	writeJSON(t, scripts, [][]fakeagent.Step{{{Child: true}}})
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), "FAKEAGENT=claude", "FAKEAGENT_SCRIPTS="+scripts, "FAKEAGENT_RECORD="+record)
	group, err := system.StartGroup(cmd, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		killRecorded(record)
		group.Release()
	})
	ended := group.LeaderEnded()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the leader's end was not seen")
	}
	kid := child(record)
	if kid == 0 || !alive(kid) || group.Check() != system.ProcessOurs || !group.Alive() {
		t.Fatalf("child %d alive %v; the group %s, alive %v", kid, alive(kid), group.Check(), group.Alive())
	}
	before := groupSays(group, kid)
	l := system.Ladders{Stop: system.DefaultLadders().Infra, Infra: system.DefaultLadders().Infra, Poll: 10 * time.Millisecond}
	if !l.Ladder(group, l.Infra, ended) {
		t.Fatalf("the ladder says the group is left: before it %s; after %s", before, groupSays(group, kid))
	}
	if took, gone := endsWithin(kid, 5*time.Second); !gone {
		t.Fatalf("the child outlived its group's ladder by %s: before it %s; after %s", took, before, groupSays(group, kid))
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestAProgramHeldRunsOnlyOnceLetGoAndIsTheProcessRecorded(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	scripts, record := filepath.Join(dir, "scripts.json"), filepath.Join(dir, "record.jsonl")
	writeJSON(t, scripts, [][]fakeagent.Step{{{Out: "{}"}}})
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	start := func() (*system.ProcessGroup, *exec.Cmd) {
		cmd := exec.Command(exe, "--print")
		cmd.Env = append(os.Environ(), "FAKEAGENT=claude", "FAKEAGENT_SCRIPTS="+scripts, "FAKEAGENT_RECORD="+record)
		cmd.Dir = dir
		group, err := system.StartHeld(cmd, nil, identityOf(t, dir), false)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			killLeft(group.ID(), group.Started())
			group.Release()
		})
		return group, cmd
	}

	// Let go of without run, as a runner that ends before the record is
	// written: the program never runs.
	group, cmd := start()
	time.Sleep(100 * time.Millisecond)
	if len(fakeagent.Records(record)) != 0 {
		t.Fatal("the program ran before it was let go")
	}
	group.Release()
	_ = cmd.Wait()
	if len(fakeagent.Records(record)) != 0 {
		t.Fatal("the program ran though it was never let go")
	}

	group, cmd = start()
	if err := group.Run(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	runs := fakeagent.Records(record)
	if len(runs) != 1 || runs[0].PID != group.ID() || runs[0].Started != group.Started() || runs[0].Argv[0] != "--print" {
		t.Fatalf("ran %+v, recorded pid %d started %q", runs, group.ID(), group.Started())
	}
}

func TestTheFolderStaysLockedWhileAnythingTheProgramStartedLives(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("on Windows the program's job, not an inherited lock, ends what it started")
	}
	dir := t.TempDir()
	scripts, record := filepath.Join(dir, "scripts.json"), filepath.Join(dir, "record.jsonl")
	writeJSON(t, scripts, [][]fakeagent.Step{{{Child: true}}}) // a child that outlives the program
	t.Cleanup(func() { killRecorded(record) })
	turn, _, err := locks.Folder(t.TempDir(), dir)
	if err != nil {
		t.Fatal(err)
	}
	mine := locks.NewTable()
	hold, err := mine.Acquire(t.Context(), 0, locks.Want{Path: turn, Mode: locks.Exclusive})
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), "FAKEAGENT=claude", "FAKEAGENT_SCRIPTS="+scripts, "FAKEAGENT_RECORD="+record)
	cmd.Dir = dir
	group, err := system.StartHeld(cmd, hold.Files(turn), identityOf(t, dir), false)
	if err != nil {
		t.Fatal(err)
	}
	defer group.Release()
	if err := group.Run(); err != nil {
		t.Fatal(err)
	}
	<-group.LeaderEnded()
	_ = cmd.Wait()
	hold.Release() // the runner lets go of its own
	if kid := child(record); kid == 0 || !alive(kid) {
		t.Fatal("no child outlived the program")
	}
	other := locks.NewTable() // another install's
	if _, err := other.Acquire(t.Context(), 0, locks.Want{Path: turn, Mode: locks.Exclusive}); !errors.Is(err, locks.ErrBusy) {
		t.Fatalf("the folder's lock with the program's child alive: %v", err)
	}
	killRecorded(record)
	eventually(t, "the folder let go", func() bool {
		h, err := other.Acquire(t.Context(), 0, locks.Want{Path: turn, Mode: locks.Exclusive})
		if err == nil {
			h.Release()
		}
		return err == nil
	})
}

// A group left by an earlier server is signaled only while its leader is
// the one recorded: once the leader is gone, what is left of its group is
// left (a quarantine), until a person looks (StuckGroup); then only the
// processes that carry its record's marker are signaled (R17: its id may
// be another group's by then).
func TestOnceALeftLeaderIsGoneItsGroupIsLeftUntilAPersonLooks(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("a job ends whole on Windows")
	}
	// The leader ends on SIGTERM and is reaped by another (as after a
	// runner's crash); its child passes SIGTERM over.
	group, cmd, exited, record := fakeInGroup(t, []fakeagent.Step{{Child: true, Stubborn: true}, {UntilSignal: []string{"{}"}}})
	eventually(t, "child", func() bool { return child(record) != 0 })
	left := system.LeftGroup(group.ID(), group.Started())
	l := system.Ladders{Infra: []system.LadderStep{{Sig: system.SigTerminate, Within: 300 * time.Millisecond}, {Sig: system.SigKill, Within: time.Second}}, Poll: 10 * time.Millisecond}
	if l.Ladder(left, l.Infra, nil) {
		t.Fatal("a group with its child left was taken for gone")
	}
	<-exited
	if !alive(child(record)) {
		t.Fatal("the child was signaled once the leader was gone")
	}
	if l.Ladder(system.StuckGroup(group.ID(), group.Started(), "another record"), l.Infra, nil) || !alive(child(record)) {
		t.Fatal("a member that does not carry the record's marker was signaled")
	}
	looked := system.StuckGroup(group.ID(), group.Started(), record)
	if !l.Ladder(looked, l.Infra, nil) {
		t.Fatal("the group a person looked at was not stopped by its members")
	}
	if alive(child(record)) || groupLeft(cmd.Process.Pid) {
		t.Fatal("the child that passed SIGTERM over still runs")
	}
}
