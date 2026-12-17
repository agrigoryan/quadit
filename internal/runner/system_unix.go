//go:build unix

// What a runner needs of the system on macOS and Linux: process groups,
// so a program and everything it started can be stopped together; a
// launch that holds the program until its record is written; and a way
// to keep the computer from idle sleep while a program runs.

package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"syscall"
	"time"
)

// programCommand is the command that starts the program at path with
// args, each given as it is: a regular file the system may run.
func programCommand(ctx context.Context, path string, args []string) (*exec.Cmd, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0o111 == 0 {
		return nil, fmt.Errorf("%s is not a program", path)
	}
	return exec.CommandContext(ctx, path, args...), nil
}

// canStartIn says whether the program at path can be started in folder:
// on macOS and Linux it always can.
func canStartIn(string, string) error { return nil }

// processStart is the kernel's start of the process pid.
func processStart(pid int) (string, error) {
	start, _, err := processInfo(pid)
	return start, err
}

// processGroup is a program a runner started, with everything it started
// since: its process group, which the program leads. The leader is not
// reaped until the group is stopped, so its pid, and with it the group's
// id, cannot be another's meanwhile. The first signal goes only when the
// leader is checked to be the process recorded; from then on the group
// goes by its members (verified): while it has any, its id is theirs and
// no new process's, so the next signals go to it whether its leader still
// lives or not, until it has none.
type processGroup struct {
	pgid     int
	start    string   // the leader's start (processStart)
	gate     *os.File // the launcher's gate, until run lets the program go
	back     *os.File // what the launcher says back (launchSaid)
	verified bool     // the leader was the process recorded when the group was first signaled
}

// startGroup starts cmd at once as the leader of a group of its own.
func startGroup(cmd *exec.Cmd) (*processGroup, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	g := &processGroup{pgid: cmd.Process.Pid}
	start, err := processStart(g.pgid)
	if err != nil {
		_ = cmd.Process.Kill() // the runner's own child, not reaped: its pid is still its own
		_ = cmd.Wait()
		return nil, fmt.Errorf("the start of process %d cannot be read: %w", g.pgid, err)
	}
	g.start = start
	return g, nil
}

// launchArg is the first argument of a quadit that is a launcher (Launch);
// launchVersion the word after it, which a launcher must know, or it
// starts nothing (a quadit replaced while a runner serves may be another).
const (
	launchArg     = "__quadit-launch"
	launchVersion = "1"
)

// startHeld starts cmd as the leader of a group of its own, held: what
// runs is quadit itself as a launcher, which waits on a gate before it
// becomes the program (exec, which keeps the pid and the start), so the
// group can be written down before the program runs; run lets it. A
// runner that ends before then closes the gate, and the launcher ends
// without starting anything. lock, when given, is inherited by the
// program and everything it starts: the folder stays locked while any of
// them lives.
func startHeld(cmd *exec.Cmd, lock *os.File, identity string) (*processGroup, error) {
	launcher, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("quadit cannot find itself: %w", err)
	}
	image := launcher
	if runtime.GOOS == "linux" {
		image = "/proc/self/exe" // this very image, even once the file was replaced
	}
	gateRead, gateWrite, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer gateRead.Close() // the launcher holds its own end
	backRead, backWrite, err := os.Pipe()
	if err != nil {
		gateWrite.Close()
		return nil, err
	}
	defer backWrite.Close()
	cmd.Args = append([]string{launcher, launchArg, launchVersion, identity, cmd.Path}, cmd.Args[1:]...)
	cmd.Path = image
	cmd.ExtraFiles = []*os.File{gateRead, lock, backWrite} // fd 3, 4 (none: no lock), 5
	g, err := startGroup(cmd)
	if err != nil {
		gateWrite.Close()
		backRead.Close()
		return nil, err
	}
	g.gate, g.back = gateWrite, backRead
	return g, nil
}

// launchSaid is what the launcher said back once it was let go: nothing
// when it became the program (its end of the pipe closes then), else
// launchFolderMoved. It is asked once the group was let go, and waited
// for within at most, and no longer than cut stays open: launchStalled
// past that.
func (g *processGroup) launchSaid(within time.Duration, cut <-chan struct{}) string {
	if g.back == nil {
		return ""
	}
	back := g.back
	_ = back.SetReadDeadline(time.Now().Add(within)) // a pipe of os.Pipe takes one
	asked := make(chan struct{})
	defer close(asked)
	go func() {
		select {
		case <-cut:
			_ = back.SetReadDeadline(time.Now()) // after its close: an error, nothing more
		case <-asked:
		}
	}()
	said, err := io.ReadAll(io.LimitReader(back, 64))
	back.Close()
	g.back = nil
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return launchStalled
	}
	return string(said)
}

// run lets a group started held go: the launcher becomes the program.
func (g *processGroup) run() error {
	if g.gate == nil {
		return nil
	}
	_, err := g.gate.Write([]byte{1})
	g.gate.Close()
	g.gate = nil
	return err
}

// Launch is quadit as a launcher (startHeld): with its first argument
// launchArg it waits on its gate (fd 3), then becomes the program its
// next arguments name, and never returns; otherwise it returns at once.
// Its main calls it before anything else.
func Launch() {
	if len(os.Args) < 2 || os.Args[1] != launchArg {
		return
	}
	if len(os.Args) < 5 || os.Args[2] != launchVersion {
		fmt.Fprintln(os.Stderr, "quadit: a launcher of another version: nothing is started")
		os.Exit(126)
	}
	identity, program := os.Args[3], os.Args[4]
	gate, back := os.NewFile(3, "gate"), os.NewFile(5, "back")
	var b [1]byte
	if n, _ := gate.Read(b[:]); n != 1 {
		os.Exit(1) // the runner ended before the program was written down: nothing starts
	}
	gate.Close()
	// The folder it is in now, the very one it was given, or nothing.
	if here, err := FolderIdentity("."); err != nil || here != identity {
		if back != nil {
			_, _ = back.WriteString(launchFolderMoved)
		}
		os.Exit(1)
	}
	if back != nil {
		syscall.CloseOnExec(5) // closed as it becomes the program: the runner reads nothing
	}
	err := syscall.Exec(program, os.Args[4:], os.Environ())
	fmt.Fprintf(os.Stderr, "quadit could not start %s: %v\n", program, err)
	os.Exit(127)
}

// leftGroup is the group a runner recorded before it stopped: its id and
// its leader's start.
func leftGroup(pid int, start string) *processGroup {
	return &processGroup{pgid: pid, start: start}
}

// id is what a runner records of the group: its process group id, its
// leader's pid.
func (g *processGroup) id() int { return g.pgid }

// started is the leader's start, recorded with its id.
func (g *processGroup) started() string { return g.start }

// check is whose process the group's leader is now.
func (g *processGroup) check() processCheck { return checkProcess(g.pgid, g.start) }

// signal sends sig to every process of the group, when its leader is
// still the process recorded; it says whether it did.
func (g *processGroup) signal(sig groupSignal) bool {
	if g.verified {
		if n, err := groupLive(g.pgid); err != nil || n == 0 {
			return false // gone, or not to be told: alive says which
		}
	} else if g.check() != processOurs {
		return false
	}
	g.verified = true
	s := map[groupSignal]syscall.Signal{sigInterrupt: syscall.SIGINT, sigTerminate: syscall.SIGTERM, sigKill: syscall.SIGKILL}[sig]
	_ = syscall.Kill(-g.pgid, s) // a group already gone has nothing to stop
	return true
}

// stuckGroup is the group a stuck record names, for quadit runner forget
// --force, which a person asked after a fresh look: with its leader gone
// in this boot, it goes by its members (a group's id is no other's while
// it has any). A leader gone in another boot, or whose boot cannot be
// told, leaves a group never signaled.
func stuckGroup(pid int, start string) *processGroup {
	g := leftGroup(pid, start)
	same, err := sameBoot(start)
	g.verified = g.check() == processAbsent && err == nil && same
	return g
}

// alive reports whether any process of the group is left that has not
// ended. Before the first signal the group is the leader's: one that is
// no longer the process recorded is no group a runner can tell. After
// it, the group is its members; members that cannot be read are taken as
// left, never as gone.
func (g *processGroup) alive() bool {
	if !g.verified && g.check() != processOurs {
		return false
	}
	n, err := groupLive(g.pgid)
	return err != nil || n > 0 // not known: taken as left
}

// gone reports whether the group surely has nothing left: what a ladder
// whose signal could not go asks.
func (g *processGroup) gone() bool {
	if !g.verified {
		return g.check() == processAbsent
	}
	n, err := groupLive(g.pgid)
	return err == nil && n == 0
}

// exitPoll is how often the end of a group's leader is looked for.
const exitPoll = 20 * time.Millisecond

// leaderEnded closes once the group's leader ended, without reaping it:
// cmd.Wait reaps it once the group is stopped.
func (g *processGroup) leaderEnded() <-chan struct{} {
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		for {
			_, zombie, err := processInfo(g.pgid)
			if zombie || errors.Is(err, errNoProcess) {
				return
			}
			time.Sleep(exitPoll)
		}
	}()
	return ended
}

// release lets go of the group once nothing more is asked of it.
func (g *processGroup) release() {
	if g.gate != nil {
		g.gate.Close()
		g.gate = nil
	}
	if g.back != nil {
		g.back.Close()
		g.back = nil
	}
}

// keepAwake keeps the computer from idle sleep while pid runs, on macOS
// (`caffeinate -i -w`, which ends by itself with pid); a closed lid still
// sleeps. Elsewhere it does nothing. The caller calls done once the
// attempt is over: the helper is ended then, whether or not pid is (a
// program that survived its stop must not hold the attempt's end back),
// and reaped.
func keepAwake(ctx context.Context, pid int) (done func()) {
	const caffeinate = "/usr/bin/caffeinate"
	if runtime.GOOS != "darwin" {
		return func() {}
	}
	if _, err := os.Stat(caffeinate); err != nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(ctx, caffeinate, "-i", "-w", strconv.Itoa(pid))
	cmd.WaitDelay = time.Second
	if cmd.Start() != nil {
		cancel()
		return func() {}
	}
	return func() {
		cancel()       // killed, if pid did not end it already
		_ = cmd.Wait() // its status says nothing
	}
}

// fileBusy says whether err is a file being held by another so that it
// cannot be opened now. macOS and Linux have no such refusal.
func fileBusy(error) bool { return false }

// openRegular opens a file to read without following a link and without
// waiting on a pipe or a device: what it opens is checked a regular file
// by its caller.
func openRegular(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}

// gitGroup makes git, as the runner runs it, lead a session of its own:
// no terminal for it or what it starts (an ssh) to ask on, and its whole
// group stopped when its time is up.
func gitGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}

// openNoWait opens a file without waiting on a pipe or a device: what is
// opened is checked a regular file after.
const openNoWait = syscall.O_NONBLOCK

// setupCommand is the command that runs a worktree's .quadit/setup: the
// file itself, by its #! line. It is stopped by its group, never by a
// context.
func setupCommand(prep context.Context, _ []string, setup string) (*exec.Cmd, error) {
	return exec.CommandContext(context.WithoutCancel(prep), setup), nil
}
