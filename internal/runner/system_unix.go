//go:build unix

// What a runner needs of the system on macOS and Linux: process groups,
// so a program and everything it started can be stopped together, and a
// way to keep the computer from idle sleep while a program runs.

package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

// ProgramCommand is the command that starts the program at path with
// args, each given as it is: a regular file the system may run.
func ProgramCommand(ctx context.Context, path string, args []string) (*exec.Cmd, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0o111 == 0 {
		return nil, fmt.Errorf("%s is not a program", path)
	}
	return exec.CommandContext(ctx, path, args...), nil
}

// CanStartIn says whether the program at path can be started in folder:
// on macOS and Linux it always can.
func CanStartIn(string, string) error { return nil }

// ProcessGroup is a program a runner started, with everything it started
// since: its process group, which the program leads.
type ProcessGroup struct{ pgid int }

// StartInGroup starts cmd as the leader of a process group of its own.
func StartInGroup(cmd *exec.Cmd) (*ProcessGroup, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &ProcessGroup{pgid: cmd.Process.Pid}, nil
}

// LeftGroup is the group a runner recorded before it stopped (its id and
// its start as ProcessStart gave it), when it still runs: recognized by
// both, never by name.
func LeftGroup(ctx context.Context, id int, started string) (*ProcessGroup, bool) {
	if now, err := ProcessStart(ctx, id); err != nil || now != started {
		return nil, false
	}
	return &ProcessGroup{pgid: id}, true
}

// ID is what a runner records of the group, for LeftGroup: its process
// group id.
func (g *ProcessGroup) ID() int { return g.pgid }

// Signal sends sig to every process of the group. A group that is gone is
// not an error.
func (g *ProcessGroup) Signal(sig GroupSignal) {
	s := map[GroupSignal]syscall.Signal{SigInterrupt: syscall.SIGINT, SigTerminate: syscall.SIGTERM, SigKill: syscall.SIGKILL}[sig]
	_ = syscall.Kill(-g.pgid, s) // a group already gone has nothing to stop
}

// Alive reports whether any process of the group is left.
func (g *ProcessGroup) Alive() bool {
	err := syscall.Kill(-g.pgid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// Release lets go of the group once nothing more is asked of it; on macOS
// and Linux a process group holds nothing to let go.
func (*ProcessGroup) Release() {}

// ProcessStart is when the process pid started, as `ps -o lstart=` prints
// it: with the process group id, what recognizes a program a runner
// launched before it stopped, whatever its name.
func ProcessStart(ctx context.Context, pid int) (string, error) {
	out, err := exec.CommandContext(ctx, "ps", "-o", "lstart=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// KeepAwake keeps the computer from idle sleep while pid runs, on macOS
// (`caffeinate -i -w`, which ends by itself with pid); a closed lid still
// sleeps. Elsewhere it does nothing. The caller calls done once pid ended.
func KeepAwake(ctx context.Context, pid int) (done func()) {
	const caffeinate = "/usr/bin/caffeinate"
	if runtime.GOOS != "darwin" {
		return func() {}
	}
	if _, err := os.Stat(caffeinate); err != nil {
		return func() {}
	}
	cmd := exec.CommandContext(ctx, caffeinate, "-i", "-w", strconv.Itoa(pid))
	if cmd.Start() != nil {
		return func() {}
	}
	return func() { _ = cmd.Wait() } // it ends with pid; its status says nothing
}
