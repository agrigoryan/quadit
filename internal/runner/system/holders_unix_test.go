//go:build darwin || linux

package system

import (
	"os"
	"testing"
)

// A group's processes are listed with their starts and commands, and one
// is signaled only while it is still the process listed.
func TestAGroupsProcessesAreListedAndSignaledOnlyWhileTheSame(t *testing.T) {
	t.Parallel()
	if ProcessCommand(os.Getpid()) == "" {
		t.Fatal("this process's command is not read")
	}
	gs, err := OpenGroups(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := startGroup(t, gs, "exec /bin/sleep 60", GroupSpec{Kind: GroupProgram, Owner: "run/r/c"})
	procs, err := GroupProcesses(c.Record.Pgid)
	if err != nil || len(procs) == 0 || procs[0].PID != c.Record.Pgid || procs[0].Start != c.Record.LeaderStart || procs[0].Command == "" {
		t.Fatalf("the group's processes %+v, %v", procs, err)
	}
	stale := procs[0]
	stale.Start += "0"
	if stale.Signal(SigKill) {
		t.Fatal("a process not the one listed was signaled")
	}
	if !procs[0].Signal(SigKill) {
		t.Fatal("the process listed was not signaled")
	}
	if err := c.Cmd.Wait(); err == nil {
		t.Fatal("the leader was not killed")
	}
}
