//go:build unix

// What a runner needs of the system on macOS and Linux: process groups,
// so a program and everything it started can be stopped together; a
// launch that holds the program until its record is written; and a way
// to keep the computer from idle sleep while a program runs.

package system

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"
)

// ProgramCommand is the command that starts the program at path with
// args, each given as it is: a regular file the system may run.
func ProgramCommand(ctx context.Context, path string, args []string) (*exec.Cmd, error) {
	if !filepath.IsAbs(path) {
		// Relative, it would be found by the server's own folder or PATH
		// here, and by another's where it starts.
		return nil, fmt.Errorf("%s is no full path: a program is started by its full path", path)
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0o111 == 0 {
		return nil, fmt.Errorf("%s is not a program", path)
	}
	return exec.CommandContext(ctx, path, args...), nil
}

// NoWindow keeps cmd from opening a window of its own: here none does.
func NoWindow(*exec.Cmd) {}

// CanStartIn says whether the program at path can be started in folder:
// on macOS and Linux it always can.
func CanStartIn(string, string) error { return nil }

// ProcessStart is the kernel's start of the process pid.
func ProcessStart(pid int) (string, error) {
	start, _, err := ProcessInfo(pid)
	return start, err
}

// ProcessGroup is a program a runner started, with everything it started
// since: its process group, which the program leads. The leader is not
// reaped until the group is stopped, so its pid, and with it the group's
// id, cannot be another's meanwhile. The first signal goes only when the
// leader is checked to be the process recorded; from then on the group
// goes by its members (verified): while it has any, its id is theirs and
// no new process's, so the next signals go to it whether its leader still
// lives or not, until it has none.
type ProcessGroup struct {
	Pgid     int
	start    string   // the leader's start (ProcessStart)
	gate     *os.File // the launcher's gate, until run lets the program go
	Back     *os.File // what the launcher says back (LaunchSaid)
	Verified bool     // the leader was the process recorded when the group was first signaled
	own      bool     // this process's child, not reaped yet: its pid, and so the group's id, is its own
	// marker is, for a group whose leader is gone (StuckGroup), the
	// record's id: only the processes that carry it are signaled.
	marker  string
	id      string   // its record's id, which everything it started carries (GroupMarker); "" when not recorded
	outside []HeldBy // what it started outside the group, found as it was signaled (noteOutside, killAll)
	untrack func()   // its Groups' (track): it is no longer this process's
}

// recordedAs tells the group its record's id.
func (g *ProcessGroup) recordedAs(id string) { g.id = id }

// keepHold: the group holds its own copy of its hold file (inherited);
// this process keeps none.
func (g *ProcessGroup) keepHold(*os.File) bool { return false }

// jobProof: Unix has no job; the files prove a group gone (Gone).
func (g *ProcessGroup) jobProof() (bool, error) { return false, nil }

// StartGroup starts cmd at once as the leader of a group of its own; with
// session, of a session of its own (git's: no terminal to ask on), which
// is a group of its own too. The caller says which: one replaces the
// other.
func StartGroup(cmd *exec.Cmd, session bool) (*ProcessGroup, error) {
	if session {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	} else {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	g := &ProcessGroup{Pgid: cmd.Process.Pid, own: true}
	start, err := ProcessStart(g.Pgid)
	if err != nil {
		_ = cmd.Process.Kill() // the runner's own child, not reaped: its pid is still its own
		_ = cmd.Wait()
		return nil, fmt.Errorf("the start of process %d cannot be read: %w", g.Pgid, err)
	}
	g.start = start
	return g, nil
}

// LaunchArg is the first argument of a quadit that is a launcher (Launch);
// LaunchVersion the word after it, which a launcher must know, or it
// starts nothing (a quadit replaced while a runner serves may be another).
const (
	LaunchArg     = "__quadit-launch"
	LaunchVersion = "2"
)

// StartHeld starts cmd as the leader of a group of its own, held: what
// runs is quadit itself as a launcher, which waits on a gate before it
// becomes the program (exec, which keeps the pid and the start), so the
// group can be written down before the program runs; run lets it. A
// runner that ends before then closes the gate, and the launcher ends
// without starting anything. inherit (lock files, a group's hold file) is
// inherited by the program and everything it starts, from fd 5 on: what
// it locks stays locked while any of them keeps it. session is
// StartGroup's.
func StartHeld(cmd *exec.Cmd, inherit []*os.File, identity string, session bool) (*ProcessGroup, error) {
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
	cmd.Args = append([]string{launcher, LaunchArg, LaunchVersion, identity, cmd.Path}, cmd.Args[1:]...)
	cmd.Path = image
	cmd.ExtraFiles = append([]*os.File{gateRead, backWrite}, inherit...) // fd 3, 4, then 5 on
	g, err := StartGroup(cmd, session)
	if err != nil {
		gateWrite.Close()
		backRead.Close()
		return nil, err
	}
	g.gate, g.Back = gateWrite, backRead
	return g, nil
}

// LaunchSaid is what the launcher said back once it was let go: nothing
// when it became the program (its end of the pipe closes then), else
// LaunchFolderMoved. It is asked once the group was let go, and waited
// for within at most, and no longer than cut stays open: LaunchStalled
// past that.
func (g *ProcessGroup) LaunchSaid(within time.Duration, cut <-chan struct{}) string {
	if g.Back == nil {
		return ""
	}
	back := g.Back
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
	g.Back = nil
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return LaunchStalled
	}
	return string(said)
}

// Run lets a group started held go: the launcher becomes the program.
func (g *ProcessGroup) Run() error {
	if g.gate == nil {
		return nil
	}
	_, err := g.gate.Write([]byte{1})
	g.gate.Close()
	g.gate = nil
	return err
}

// Launch is quadit as a launcher (StartHeld): with its first argument
// LaunchArg it waits on its gate (fd 3), then becomes the program its
// next arguments name, and never returns; otherwise it returns at once.
// What it says back goes to fd 4; fd 5 on are the program's to inherit.
// Its main calls it before anything else.
func Launch() {
	if len(os.Args) < 2 || os.Args[1] != LaunchArg {
		return
	}
	if len(os.Args) < 5 || os.Args[2] != LaunchVersion {
		fmt.Fprintln(os.Stderr, "quadit: a launcher of another version: nothing is started")
		os.Exit(126)
	}
	identity, program := os.Args[3], os.Args[4]
	gate, back := os.NewFile(3, "gate"), os.NewFile(4, "back")
	var b [1]byte
	if n, _ := gate.Read(b[:]); n != 1 {
		os.Exit(1) // the runner ended before the program was written down: nothing starts
	}
	gate.Close()
	// The folder it is in now, the very one it was given, or nothing.
	if here, err := FolderIdentity("."); err != nil || here != identity {
		if back != nil {
			_, _ = back.WriteString(LaunchFolderMoved)
		}
		os.Exit(1)
	}
	if back != nil {
		syscall.CloseOnExec(4) // closed as it becomes the program: the runner reads nothing
	}
	err := syscall.Exec(program, os.Args[4:], os.Environ())
	fmt.Fprintf(os.Stderr, "quadit could not start %s: %v\n", program, err)
	os.Exit(127)
}

// become is the system's part of Become: the process turns into program.
func become(program string) {
	_ = syscall.Exec(program, append([]string{program}, os.Args[1:]...), os.Environ())
}

// LeftGroup is the group a runner recorded before it stopped: its id and
// its leader's start.
func LeftGroup(pid int, start string) *ProcessGroup {
	return &ProcessGroup{Pgid: pid, start: start}
}

// ID is what a runner records of the group: its process group id, its
// leader's pid.
func (g *ProcessGroup) ID() int { return g.Pgid }

// Started is the leader's start, recorded with its id.
func (g *ProcessGroup) Started() string { return g.start }

// Check is whose process the group's leader is now.
func (g *ProcessGroup) Check() ProcessCheck { return CheckProcess(g.Pgid, g.start) }

// Signal sends sig to every process of the group, when the group can be
// told to be the one recorded; it says whether it did. SigKill ends what
// they started outside the group too (killAll); a gentler one leaves that
// to the program, and Ladder ends what it leaves (endLeft). A group this
// process started and has not reaped is its own: once its leader was
// checked, it goes by its members (its id is no other's while the leader
// is unreaped). A group a person looked at (StuckGroup) whose leader is
// gone has its id no longer proven its own (another group may have taken
// it): only the processes that carry its marker are signaled, each
// checked by its start right before; one whose environment the system
// does not show is not, and keeps the group from being gone. Any other
// (LeftGroup) is checked by its leader's pid and start right before
// every signal, and is never signaled once its leader is gone: its
// members are then left, never taken for gone (Gone).
func (g *ProcessGroup) Signal(sig groupSignal) bool {
	if g.marker != "" {
		ps, err := MarkedProcesses(g.marker)
		if err != nil {
			return false
		}
		sent := false
		for _, p := range ps {
			sent = p.Signal(sig) || sent
		}
		return sent
	}
	switch {
	case g.Verified:
		if n, err := GroupLive(g.Pgid); err != nil || n == 0 {
			return false // gone, or not to be told: alive says which
		}
	case g.Check() != ProcessOurs:
		return false
	case g.own:
		g.Verified = true
	}
	if sig == SigKill {
		g.killAll()
		return true
	}
	g.noteOutside()
	_ = syscall.Kill(-g.Pgid, unixSignal(sig)) // a group already gone has nothing to stop
	return true
}

// StuckGroup is the group a stuck record (of id) names, for quadit runner
// forget --force, which a person asked after a fresh look: with its
// leader the process recorded, it is signaled as LeftGroup; with its
// leader gone, only the processes that carry the record's marker are
// (Signal), wherever they are.
func StuckGroup(pid int, start, id string) *ProcessGroup {
	g := LeftGroup(pid, start)
	if g.Check() == ProcessAbsent {
		g.marker = id
	}
	return g
}

// IDOurs is whether the group's leader is still the process recorded:
// only then are its members its own.
func (g *ProcessGroup) IDOurs() bool { return g.Check() == ProcessOurs }

// Alive reports whether any process is left in the group's id, or of what
// was found outside it, that has not ended. Members that cannot be read are taken as left, never as
// gone; so is a group whose id another group has taken since (it is not
// empty either way).
func (g *ProcessGroup) Alive() bool { return !g.gone() }

// gone reports whether the group surely has nothing left: no process of
// its id that has not ended, whatever its leader is now, nor any that was
// found outside it.
func (g *ProcessGroup) gone() bool {
	n, err := GroupLive(g.Pgid)
	return err == nil && n == 0 && g.outsideGone()
}

// exitPoll is how often the end of a group's leader is looked for.
const exitPoll = 20 * time.Millisecond

// LeaderEnded closes once the group's leader ended, without reaping it:
// cmd.Wait reaps it once the group is stopped.
func (g *ProcessGroup) LeaderEnded() <-chan struct{} {
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		for {
			_, zombie, err := ProcessInfo(g.Pgid)
			if zombie || errors.Is(err, ErrNoProcess) {
				return
			}
			time.Sleep(exitPoll)
		}
	}()
	return ended
}

// Release lets go of the group once nothing more is asked of it.
func (g *ProcessGroup) Release() {
	if g.untrack != nil {
		g.untrack()
		g.untrack = nil
	}
	if g.gate != nil {
		g.gate.Close()
		g.gate = nil
	}
	if g.Back != nil {
		g.Back.Close()
		g.Back = nil
	}
}

// Awake is how a program's attempt keeps the computer awake: caffeinate
// (the one found once on the runner's PATH; "": none, nothing done),
// started through Groups like every child, in Dir, with Env, recorded
// with Owner (the claim's: the recovery pass reaps it with the claim's).
type Awake struct {
	Groups     *Groups
	Caffeinate string
	Dir        string
	Owner      string
}

// awakeEnv is the helper's whole environment: caffeinate needs nothing
// of the server's (its path is absolute), so it is given none.
var awakeEnv = []string{"PATH=/usr/bin:/bin"}

// awakeCommand is the helper's command: in a.Dir, with awakeEnv alone
// (never nil: os/exec would give it the server's).
func awakeCommand(ctx context.Context, a Awake, pid int) (*exec.Cmd, error) {
	cmd, err := ProgramCommand(context.WithoutCancel(ctx), a.Caffeinate, []string{"-i", "-w", strconv.Itoa(pid)})
	if err != nil {
		return nil, err
	}
	cmd.Dir, cmd.Env = a.Dir, slices.Clone(awakeEnv)
	cmd.WaitDelay = time.Second
	return cmd, nil
}

// KeepAwake keeps the computer from idle sleep while pid runs, on macOS
// (`caffeinate -i -w`, which ends by itself with pid); a closed lid
// still sleeps. Elsewhere it does nothing. The caller calls done once the
// attempt is over: the helper's group is killed then, whether or not pid
// ended it (a program that survived its stop must not hold the attempt's
// end back), reaped, and its record removed once proven gone (else it
// stays, for the next pass to quarantine). It ends with done only, not
// with ctx.
func KeepAwake(ctx context.Context, a Awake, pid int) (done func()) {
	nothing := func() {}
	if runtime.GOOS != "darwin" || a.Caffeinate == "" || a.Groups == nil {
		return nothing
	}
	cmd, err := awakeCommand(ctx, a, pid)
	if err != nil {
		return nothing
	}
	child, err := a.Groups.Start(cmd, GroupSpec{Kind: GroupAwake, Owner: a.Owner, Folders: []GroupFolder{{Path: a.Dir}}})
	if err != nil {
		return nothing
	}
	stop := func() {
		child.Group.Signal(SigKill)
		_ = cmd.Wait() // its status says nothing
		child.Group.Release()
		// A forked sibling in this process can briefly hold an inherited
		// copy of the hold file descriptor before exec closes it; retry
		// Settle briefly so a transient hold never leaves a stray record.
		for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			if err := a.Groups.Settle(child.Record); !errors.Is(err, ErrNotGone) || time.Now().After(deadline) {
				return
			}
		}
	}
	if child.Run() != nil {
		stop()
		return nothing
	}
	return sync.OnceFunc(stop)
}

// FileBusy says whether err is a file being held by another so that it
// cannot be opened now. macOS and Linux have no such refusal.
func FileBusy(error) bool { return false }

// OpenRegular opens a file to read without following a link and without
// waiting on a pipe or a device: what it opens is checked a regular file
// by its caller.
func OpenRegular(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}

// GitGroup makes git, as the runner runs it, lead a session of its own:
// no terminal for it or what it starts (an ssh) to ask on, and its whole
// group stopped when its time is up.
func GitGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}

// OpenNoWait opens a file without waiting on a pipe or a device: what is
// opened is checked a regular file after.
const OpenNoWait = syscall.O_NONBLOCK
