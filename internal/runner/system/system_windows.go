//go:build windows

// What a runner needs of the system on Windows: a job object for each
// program, so a program and everything it started are counted and ended
// together, and end with the runner however it ends; and a way to keep
// the computer from idle sleep while a program runs.

package system

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ProgramCommand is the command that starts the program at path with
// args, each given as it is: an .exe (or .com), or a .cmd or .bat, which
// is what npm installs a program as (claude.cmd, codex.cmd).
//
// A .cmd or .bat runs in cmd.exe, which reads its command line by rules of
// its own: %NAME% is expanded even inside double quotes, and outside them
// & | < > ^ ( ) are its own. Go quotes an argument only when it holds a
// space, and by the rules programs read their arguments by, not cmd.exe's
// (os/exec's documentation says so), so text in an argument could run as
// a command. The rule here: such a file is started through cmd.exe with a
// command line built for it, every argument in double quotes, where cmd.exe
// takes & | < > ^ ( ) as they are, delayed expansion off (!NAME! stays as
// it is) and the registry's AutoRun commands left out; and a path or an
// argument that holds what cmd.exe reads even inside quotes (a double
// quote, a % or a control character) is refused, never escaped. The
// runner's own arguments are fixed flags, UUIDs, a task's key and a file
// path of its own, so only such a character in the person's folder names
// can refuse a start. The guard applies the same rule to what it starts.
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
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a program", path)
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".exe", ".com":
		return exec.CommandContext(ctx, path, args...), nil
	case ".cmd", ".bat":
	default:
		return nil, fmt.Errorf("%s is not a program Windows starts: give its .exe or its .cmd", path)
	}
	line := []string{`/d /v:off /s /c "` + batchQuoted(path)}
	for i, a := range append([]string{path}, args...) {
		if strings.ContainsFunc(a, func(r rune) bool { return r == '"' || r == '%' || unicode.IsControl(r) }) {
			return nil, fmt.Errorf("%s cannot be started with %q: a .cmd file's line may not hold a double quote, a %% or a control character", path, a)
		}
		if i > 0 {
			line = append(line, batchQuoted(a))
		}
	}
	shell := filepath.Join(SystemRoot(), "System32", "cmd.exe")
	cmd := exec.CommandContext(ctx, shell)
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: batchQuoted(shell) + " " + strings.Join(line, " ") + `"`}
	return cmd, nil
}

// NoWindow keeps cmd from opening a console window of its own.
func NoWindow(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
}

// CanStartIn refuses a .cmd or .bat program in a network folder
// (\\server\share\…): cmd.exe cannot have such a folder as its current
// one, and starts in the Windows folder instead (Microsoft's KB 156276), so
// the program would work there, with full access. Its own .exe can start
// there, and so can a .cmd through a drive letter mapped to the share.
// folder "." is the current one.
func CanStartIn(program, folder string) error {
	if ext := strings.ToLower(filepath.Ext(program)); ext != ".cmd" && ext != ".bat" {
		return nil
	}
	if abs, err := filepath.Abs(folder); err == nil {
		folder = abs
	}
	if !strings.HasPrefix(folder, `\\`) {
		return nil
	}
	return fmt.Errorf("%s is a .cmd file, and cmd.exe cannot start one in a network folder (%s): give the program's own .exe, or map a drive letter to the share and use the folder through it",
		program, folder)
}

// batchQuoted is an argument with no double quote in it, in double quotes,
// read back as it is both by cmd.exe and by the program the .cmd starts:
// backslashes before the closing quote are doubled, so it is not read as
// a quote of the argument's own.
func batchQuoted(a string) string {
	trailing := len(a) - len(strings.TrimRight(a, `\`))
	return `"` + a + strings.Repeat(`\`, trailing) + `"`
}

// SystemRoot is the folder Windows is installed in.
func SystemRoot() string {
	if root := os.Getenv("SystemRoot"); root != "" {
		return root
	}
	return `C:\Windows`
}

// ProcessGroup is a program the runner started, with everything it
// started since: the job object it was started in. The job ends what it
// holds when its last handle closes, so when the runner ends, however it
// ends, its programs end with it: nothing is left for a later runner to
// find (LeftGroup is kept for the one process a runner recorded all the
// same). A group found by LeftGroup has no job: its process alone,
// checked to be the one recorded before it is ended.
type ProcessGroup struct {
	pid     int
	start   string
	process windows.Handle
	Job     windows.Handle
	held    bool     // started suspended: run lets it go
	hold    *os.File // its hold file, locked, kept with the job (keepHold)
	untrack func()   // its Groups' (track): it is no longer this process's
}

// keepHold keeps the group's hold file, locked, with its job: a process
// on Windows does not inherit it (StartHeld), and the job is what holds
// the group; so the hold is the runner's that has the job, let go only
// after the job (Release). Its lock free then proves the job closed,
// by Release or by the runner's end: what the job held was ended with it
// (JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE), whatever its leader started.
func (g *ProcessGroup) keepHold(hold *os.File) bool {
	g.hold = hold
	return true
}

// recordedAs: Windows has no use for the record's id, the job holds
// everything the group started.
func (g *ProcessGroup) recordedAs(string) {}

// endLeft: the job holds everything the group started, so nothing of it
// is ever outside.
func (g *ProcessGroup) endLeft() {}

// jobProof is, for a group this process holds the job of, whether its
// job counts no process: the hold file is this process's own meanwhile,
// and proves nothing.
func (g *ProcessGroup) jobProof() (bool, error) {
	if g.Job == 0 {
		return false, nil
	}
	if g.Alive() {
		return true, fmt.Errorf("%w: its job still has a process", ErrNotGone)
	}
	return true, nil
}

// StartGroup starts cmd in a job object of its own, and lets it run.
// session (git's on macOS and Linux) changes nothing here: a child of the
// runner has no console of its own to ask on either way.
func StartGroup(cmd *exec.Cmd, session bool) (*ProcessGroup, error) {
	g, err := StartHeld(cmd, nil, "", session)
	if err == nil {
		err = g.Run()
	}
	if err != nil {
		if g != nil {
			g.Signal(SigKill)
			_ = cmd.Wait() // reaped here: the caller has no process to wait for
			g.Release()
		}
		return nil, err
	}
	return g, nil
}

// StartHeld starts cmd in a job object of its own, suspended: run lets it
// go, once it is written down. It is put in the job before it runs, so
// nothing it starts can be outside it; and it has a console of its own and
// no window, so a runner with no console of its own (the desktop app's)
// opens no window for it, and Ctrl-C in the terminal of a runner started
// by hand reaches the runner, which stops it, not the program. On Windows
// the job, not a file it inherits, holds what it started: inherit is not
// passed on (a lock on Windows is its handle's in the process that took
// it), and the runner keeps the group's hold with the job (keepHold).
func StartHeld(cmd *exec.Cmd, _ []*os.File, identity string, _ bool) (*ProcessGroup, error) {
	// The folder (when given), checked once more right before the process
	// is made in it, and held so from the check through the start: it can
	// be neither renamed nor removed meanwhile.
	if identity != "" {
		held, here, err := holdFolder(cmd.Dir)
		if err != nil || here != identity {
			if err == nil {
				CloseHandle(held)
			}
			return nil, ErrFolderMoved
		}
		defer CloseHandle(held)
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("a job object: %w", err)
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		CloseHandle(job)
		return nil, fmt.Errorf("a job object: %w", err)
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED | windows.CREATE_NO_WINDOW
	if err := cmd.Start(); err != nil {
		CloseHandle(job)
		return nil, err
	}
	g := &ProcessGroup{pid: cmd.Process.Pid, Job: job, held: true}
	// The process cannot go meanwhile: it is suspended, and os/exec holds
	// a handle of it until it is waited for, so its id names it.
	g.process, err = windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE,
		false, uint32(g.pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, g.process)
	}
	if err == nil {
		g.start, err = CreationTime(g.process)
	}
	if err != nil {
		_ = cmd.Process.Kill() // suspended, it ran nothing
		_ = cmd.Wait()         // reaped here: the caller has no process to wait for
		g.Release()
		return nil, fmt.Errorf("the program could not be put in a job of its own: %w", err)
	}
	return g, nil
}

// LaunchSaid is what a launcher said back: on Windows there is none.
func (g *ProcessGroup) LaunchSaid(time.Duration, <-chan struct{}) string { return "" }

// Run lets a group started held go.
func (g *ProcessGroup) Run() error {
	if !g.held {
		return nil
	}
	g.held = false
	return resumeProcess(g.pid)
}

// Launch is quadit as a launcher: on Windows a program is held suspended
// instead, so it returns at once.
func Launch() {}

// resumeProcess lets the first thread of a process started suspended run:
// the one it was made with, the only one there is (a thread another
// process put in it since is not let go by this).
func resumeProcess(pid int) error {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return err
	}
	defer CloseHandle(snap)
	entry := windows.ThreadEntry32{Size: uint32(unsafe.Sizeof(windows.ThreadEntry32{}))}
	resumed := false
	for err = windows.Thread32First(snap, &entry); err == nil; err = windows.Thread32Next(snap, &entry) {
		if entry.OwnerProcessID != uint32(pid) {
			continue
		}
		thread, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, entry.ThreadID)
		if err != nil {
			return err
		}
		_, err = windows.ResumeThread(thread)
		CloseHandle(thread)
		if err != nil {
			return err
		}
		resumed = true
		break
	}
	if !resumed {
		return fmt.Errorf("process %d has no thread", pid)
	}
	return nil
}

// StuckGroup is the group a stuck record names: on Windows its process
// alone (its job ended with the runner that held it).
func StuckGroup(pid int, start, _ string) *ProcessGroup { return LeftGroup(pid, start) }

// IDOurs is whether the group's leader is still the process recorded.
func (g *ProcessGroup) IDOurs() bool { return g.Check() == ProcessOurs }

// LeftGroup is the program a runner recorded before it stopped: its id
// and its start. Its job ended with that runner, and so did what it
// started; it is its process alone.
func LeftGroup(pid int, start string) *ProcessGroup {
	return &ProcessGroup{pid: pid, start: start}
}

// ID is what a runner records of the group: its program's process id.
func (g *ProcessGroup) ID() int { return g.pid }

// Started is the program's start, recorded with its id.
func (g *ProcessGroup) Started() string { return g.start }

// Check is whose process the group's program is now. A group the runner
// started holds its job and its process: they name nothing else while
// held.
func (g *ProcessGroup) Check() ProcessCheck {
	if g.Job != 0 {
		return ProcessOurs
	}
	return CheckProcess(g.pid, g.start)
}

// Signal ends every process of the group outright, whichever signal is
// asked: Windows has no request to stop that a program without a console
// shared with the runner hears (Claude Code and Codex hear none other), so
// every step of a ladder is its last. A process left by an earlier runner
// is opened, checked to be the one recorded and ended through that very
// handle. It says whether it ended anything.
func (g *ProcessGroup) Signal(groupSignal) bool {
	if g.Job != 0 {
		_ = windows.TerminateJobObject(g.Job, 1) // a job already empty has nothing to end
		return true
	}
	if g.pid <= 1 || g.start == "" {
		return false
	}
	process, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(g.pid))
	if err != nil {
		return false
	}
	defer CloseHandle(process)
	if now, err := CreationTime(process); err != nil || now != g.start {
		return false
	}
	_ = windows.TerminateProcess(process, 1) // a process already gone has nothing to end
	return true
}

// Alive reports whether any process of the group is left: one its job
// counts, or not known (taken as left, so it is ended). A group found by
// LeftGroup is alive while any process has its id, the one recorded or
// another that took the id since (never gone either way, as on Unix).
func (g *ProcessGroup) Alive() bool { return !g.gone() }

// gone reports whether the group surely has nothing left: what a ladder
// whose signal could not go asks.
func (g *ProcessGroup) gone() bool {
	if g.Job != 0 {
		var accounting JobAccounting
		err := windows.QueryInformationJobObject(g.Job, windows.JobObjectBasicAccountingInformation,
			uintptr(unsafe.Pointer(&accounting)), uint32(unsafe.Sizeof(accounting)), nil)
		return err == nil && accounting.ActiveProcesses == 0
	}
	return g.Check() == ProcessAbsent
}

// LeaderEnded closes once the group's program ended.
func (g *ProcessGroup) LeaderEnded() <-chan struct{} {
	ended := make(chan struct{})
	// The waiter has a handle of its own: release, after a ladder that
	// did not finish, closes the group's while the waiter still waits.
	var own windows.Handle
	if g.process != 0 {
		self := windows.CurrentProcess()
		if windows.DuplicateHandle(self, g.process, self, &own, windows.SYNCHRONIZE, false, 0) != nil {
			own = 0
		}
	}
	pid, start := g.pid, g.start
	go func() {
		defer close(ended)
		if own != 0 {
			defer CloseHandle(own)
			_, _ = windows.WaitForSingleObject(own, windows.INFINITE)
			return
		}
		// No handle of its own: the process is looked at until it is gone.
		for {
			now, err := ProcessStart(pid)
			if errors.Is(err, ErrNoProcess) || err == nil && now != start {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}()
	return ended
}

// JobAccounting is JOBOBJECT_BASIC_ACCOUNTING_INFORMATION, which
// golang.org/x/sys/windows does not declare.
type JobAccounting struct {
	TotalUserTime, TotalKernelTime, ThisPeriodTotalUserTime, ThisPeriodTotalKernelTime int64
	TotalPageFaultCount, TotalProcesses, ActiveProcesses, TotalTerminatedProcesses     uint32
}

// Release lets go of the group's handles; what is still in its job ends
// with it. Its hold is let go last.
func (g *ProcessGroup) Release() {
	if g.untrack != nil {
		g.untrack()
		g.untrack = nil
	}
	if g.Job != 0 {
		CloseHandle(g.Job)
		g.Job = 0
	}
	if g.process != 0 {
		CloseHandle(g.process)
		g.process = 0
	}
	if g.hold != nil {
		g.hold.Close() // after the job: its lock free proves the job closed
		g.hold = nil
	}
}

// ProcessStart is when the process pid started, as the system keeps it;
// ErrNoProcess when no process that has not ended has the pid.
func ProcessStart(pid int) (string, error) {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return "", ErrNoProcess
	}
	if err != nil {
		return "", err
	}
	defer CloseHandle(process)
	// Ended or not by its handle, never by its exit code: a process may
	// end with 259 (STILL_ACTIVE) itself.
	switch event, err := windows.WaitForSingleObject(process, 0); {
	case err != nil:
		return "", err
	case event == windows.WAIT_OBJECT_0:
		return "", ErrNoProcess
	}
	return CreationTime(process)
}

// CreationTime is when a process started, to the 100 ns Windows keeps.
func CreationTime(process windows.Handle) (string, error) {
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(process, &created, &exited, &kernel, &user); err != nil {
		return "", err
	}
	return time.Unix(0, created.Nanoseconds()).UTC().Format(time.RFC3339Nano), nil
}

// Awake is what macOS's caffeinate is started with; Windows asks the
// system itself (KeepAwake).
type Awake struct {
	Groups     *Groups
	Caffeinate string
	Dir        string
	Owner      string
}

// setThreadExecutionState is kernel32's, which golang.org/x/sys/windows
// does not declare.
var setThreadExecutionState = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadExecutionState")

// KeepAwake keeps the computer from idle sleep until done is called: a
// thread of its own asks the system to stay in the working state, which
// holds while that thread says so (SetThreadExecutionState); a closed lid
// or the power button still sleeps. The caller calls done once the
// program ended. Nothing of Awake is used here.
func KeepAwake(context.Context, Awake, int) (done func()) {
	const continuous, systemRequired = 0x80000000, 0x00000001
	if setThreadExecutionState.Find() != nil {
		return func() {}
	}
	release, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		runtime.LockOSThread() // the state is the thread's: this one holds it, then lets it go
		defer runtime.UnlockOSThread()
		if ok, _, _ := setThreadExecutionState.Call(continuous | systemRequired); ok == 0 {
			<-release
			return
		}
		<-release
		_, _, _ = setThreadExecutionState.Call(continuous) // back to what the system decides; nothing to do if refused
	}()
	return sync.OnceFunc(func() {
		close(release)
		<-ended
	})
}

// CloseHandle lets a handle go; one that cannot be closed has nothing more
// to give.
func CloseHandle(h windows.Handle) { _ = windows.CloseHandle(h) }

// FileBusy says whether err is a file being held by another so that it
// cannot be opened or removed now: a sharing or a lock violation, or a
// file being deleted, which Windows refuses as access denied until the
// last handle on it closes (where it does not delete as POSIX does). A
// denial that stays is given once BusyFor is over.
func FileBusy(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED)
}

// OpenRegular opens a file to read; its caller checks it is a regular
// file (os.Lstat named it one: Windows has no pipe in a folder to wait
// on).
func OpenRegular(path string) (*os.File, error) { return os.Open(path) }

// GitGroup does nothing on Windows: git is stopped by itself when its
// time is up.
func GitGroup(*exec.Cmd) {}

// OpenNoWait is no flag on Windows: it has no pipe or device to wait on
// in a folder.
const OpenNoWait = 0

// become is the system's part of Become: Windows cannot turn a process
// into another, so program runs under this one, which ends as it does.
func become(program string) {
	cmd := exec.Command(program, os.Args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	if cmd.ProcessState == nil {
		return // it did not start
	}
	if code := cmd.ProcessState.ExitCode(); err != nil && code > 0 {
		os.Exit(code)
	} else if err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}
