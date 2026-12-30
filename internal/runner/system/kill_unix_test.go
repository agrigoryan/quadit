//go:build unix

package system

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// startEscaping starts a group whose shell runs script, "$0" the test
// binary as a descendant that leaves the group (escapeIfAsked) and then
// starts /bin/sleep, whose marker macOS hides. It gives the group and the
// two processes outside it.
func startEscaping(t *testing.T, script string) (*Groups, *Child, []HeldBy) {
	t.Helper()
	gs, err := OpenGroups(filepath.Join(t.TempDir(), "groups"))
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	said := filepath.Join(t.TempDir(), "pid")
	cmd := exec.Command("/bin/sh", "-c", script, self)
	cmd.Dir, cmd.Env = t.TempDir(), append(os.Environ(), escapeVar+"="+said, escapeChildVar+"=1")
	child, err := gs.Start(cmd, GroupSpec{Kind: GroupProgram})
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Run(); err != nil {
		t.Fatal(err)
	}
	var out []HeldBy
	for _, path := range []string{said, said + ".child"} {
		var pid int
		within(t, "a descendant said its pid", func() bool {
			raw, _ := os.ReadFile(path)
			pid, _ = strconv.Atoi(string(raw))
			return pid > 1
		})
		start, err := ProcessStart(pid)
		if err != nil {
			t.Fatal(err)
		}
		p := HeldBy{PID: pid, Start: start}
		t.Cleanup(func() { p.Signal(SigKill) })
		out = append(out, p)
	}
	return gs, child, out
}

// A force stop ends what the program started in groups of their own, as
// the agent programs start each command, one macOS hides the marker of
// among them; and nothing of another group.
func TestAForceStopEndsWhatTheProgramStartedOutsideItsGroup(t *testing.T) {
	t.Parallel()
	gs, child, outside := startEscaping(t, `"$0"; :`)
	other := exec.Command("/bin/sleep", "30")
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Process.Kill(); _ = other.Wait() }()
	otherStart, err := ProcessStart(other.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}

	l := DefaultLadders()
	if !l.Ladder(child.Group, l.Force, child.Group.LeaderEnded()) {
		t.Fatal("the force stop did not end the group")
	}
	_ = child.Cmd.Wait()
	for _, p := range outside {
		if _, ended, err := ProcessInfo(p.PID); err == nil && !ended && CheckProcess(p.PID, p.Start) == ProcessOurs {
			t.Fatalf("process %d outlived the force stop", p.PID)
		}
	}
	within(t, "the group proven gone", func() bool { return gs.Gone(child.Record) == nil })
	if _, ended, err := ProcessInfo(other.Process.Pid); err != nil || ended || CheckProcess(other.Process.Pid, otherStart) != ProcessOurs {
		t.Fatal("a process of no group of ours was ended")
	}
}

// What was left to init by the shell that started it is ended too, found
// by its marker, with what it started.
func TestAForceStopEndsWhatItsStarterLeftBehind(t *testing.T) {
	t.Parallel()
	gs, child, outside := startEscaping(t, `( "$0" & ); exec sleep 30`)
	l := DefaultLadders()
	if !l.Ladder(child.Group, l.Force, child.Group.LeaderEnded()) {
		t.Fatal("the force stop did not end the group")
	}
	_ = child.Cmd.Wait()
	for _, p := range outside {
		within(t, "a process left behind ended", func() bool {
			_, ended, err := ProcessInfo(p.PID)
			return err != nil || ended
		})
	}
	within(t, "the group proven gone", func() bool { return gs.Gone(child.Record) == nil })
}

// A program asked to stop that ends without ending what it started, as
// some leave the command they were running, leaves nothing behind: the
// work that goes on in its folder would meet it there.
func TestAGentleStopEndsWhatTheProgramLeftRunning(t *testing.T) {
	t.Parallel()
	for name, steps := range map[string][]LadderStep{"stop": DefaultLadders().Stop, "infra": DefaultLadders().Infra} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			gs, child, outside := startEscaping(t, `trap 'exit 0' INT TERM; "$0" & wait`)
			began := time.Now()
			if !DefaultLadders().Ladder(child.Group, steps, child.Group.LeaderEnded()) {
				t.Fatal("the stop did not end the group")
			}
			if took := time.Since(began); took > steps[0].Within {
				t.Fatalf("it waited %s for what no one was left to end", took)
			}
			_ = child.Cmd.Wait()
			for _, p := range outside {
				if _, ended, err := ProcessInfo(p.PID); err == nil && !ended && CheckProcess(p.PID, p.Start) == ProcessOurs {
					t.Fatalf("process %d outlived the program", p.PID)
				}
			}
			within(t, "the group proven gone", func() bool { return gs.Gone(child.Record) == nil })
		})
	}
}

// The gentler signals go to the group alone: the program ends what it
// started itself.
func TestAGentleSignalGoesToTheGroupAlone(t *testing.T) {
	t.Parallel()
	_, child, outside := startEscaping(t, `"$0"; :`)
	if !child.Group.Signal(SigTerminate) {
		t.Fatal("not signaled")
	}
	_ = child.Cmd.Wait()
	time.Sleep(100 * time.Millisecond)
	for _, p := range outside {
		if CheckProcess(p.PID, p.Start) != ProcessOurs {
			t.Fatalf("process %d was signaled", p.PID)
		}
	}
}
