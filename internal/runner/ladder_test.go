package runner

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
)

// fakeInGroup starts the stand-in program in a group of its own, playing
// script; exited closes once it is reaped. The test's end kills what is
// left of it.
func fakeInGroup(t *testing.T, script []fakeagent.Step) (group *ProcessGroup, cmd *exec.Cmd, exited chan struct{}, record string) {
	t.Helper()
	dir := t.TempDir()
	scripts, record := filepath.Join(dir, "scripts.json"), filepath.Join(dir, "record.jsonl")
	writeJSON(t, scripts, [][]fakeagent.Step{script})
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command(exe)
	cmd.Env = append(os.Environ(), "FAKEAGENT=claude", "FAKEAGENT_SCRIPTS="+scripts, "FAKEAGENT_RECORD="+record)
	group, err = StartInGroup(cmd)
	if err != nil {
		t.Fatal(err)
	}
	exited = make(chan struct{})
	go func() {
		_ = cmd.Wait() // the test looks at what is left, not at the status
		close(exited)
	}()
	t.Cleanup(func() {
		for _, r := range fakeagent.Records(record) {
			killLeft(r.Child)
		}
		killLeft(cmd.Process.Pid)
		group.Release()
	})
	return group, cmd, exited, record
}

// eventually waits for ok, for ten seconds at most.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no %s", what)
		}
	}
}

// child is the pid of the child the program started, once it did.
func child(record string) int {
	pid := 0
	for _, r := range fakeagent.Records(record) {
		pid = max(pid, r.Child)
	}
	return pid
}

func TestALadderStopsTheWholeGroup(t *testing.T) {
	// The program passes SIGINT over, starts a child, and waits to be ended.
	group, cmd, exited, record := fakeInGroup(t, []fakeagent.Step{{Ignore: "SIGINT"}, {Child: true}, {UntilSignal: []string{"{}"}}})
	eventually(t, "child", func() bool { return child(record) != 0 })
	if !group.Alive() {
		t.Fatal("a group with two processes reads as gone")
	}
	ladders := Ladders{Stop: []LadderStep{{SigInterrupt, 300 * time.Millisecond}, {SigTerminate, 300 * time.Millisecond}, {SigKill, time.Second}},
		Infra: DefaultLadders().Infra, Poll: 10 * time.Millisecond}
	ladders.Ladder(group, ladders.Stop, exited, nil)
	<-exited
	if alive(cmd.Process.Pid) || alive(child(record)) || groupLeft(cmd.Process.Pid) {
		t.Fatal("something of the program's group still runs")
	}
}

func TestAHurriedLadderGivesWayToTheQuickOne(t *testing.T) {
	group, cmd, exited, _ := fakeInGroup(t, []fakeagent.Step{{Ignore: "SIGINT"}, {SleepMS: 60_000}})
	ladders := Ladders{Stop: []LadderStep{{SigInterrupt, time.Minute}}, Infra: []LadderStep{{SigKill, time.Second}}, Poll: 10 * time.Millisecond}
	hurry := make(chan struct{})
	close(hurry) // the runner is stopping
	began := time.Now()
	ladders.Ladder(group, ladders.Stop, exited, hurry)
	<-exited
	if took := time.Since(began); took > 10*time.Second || groupLeft(cmd.Process.Pid) {
		t.Fatalf("the ladder took %s, and the group is left: %v", took, groupLeft(cmd.Process.Pid))
	}
}

func TestAGroupLeftBehindIsRecognizedByItsStartNotItsID(t *testing.T) {
	group, cmd, exited, _ := fakeInGroup(t, []fakeagent.Step{{SleepMS: 60_000}})
	started, err := ProcessStart(t.Context(), group.ID())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := LeftGroup(t.Context(), group.ID(), started+"0"); ok {
		t.Fatal("a program with another start was taken as the one left")
	}
	left, ok := LeftGroup(t.Context(), group.ID(), started)
	if !ok {
		t.Fatal("the program left was not recognized")
	}
	defer left.Release()
	left.Signal(SigKill)
	<-exited
	eventually(t, "end of the group", func() bool { return !left.Alive() && !alive(cmd.Process.Pid) })
}
