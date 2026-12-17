//go:build windows

// What a runner needs of the system on Windows: a job object for each
// program, so a program and everything it started are counted and ended
// together, and end with the runner however it ends; and a way to keep
// the computer from idle sleep while a program runs.

package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unsafe"

	"golang.org/x/sys/windows"
)

// programCommand is the command that starts the program at path with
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
func programCommand(ctx context.Context, path string, args []string) (*exec.Cmd, error) {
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
	shell := filepath.Join(systemRoot(), "System32", "cmd.exe")
	cmd := exec.CommandContext(ctx, shell)
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: batchQuoted(shell) + " " + strings.Join(line, " ") + `"`}
	return cmd, nil
}

// canStartIn refuses a .cmd or .bat program in a network folder
// (\\server\share\…): cmd.exe cannot have such a folder as its current
// one, and starts in the Windows folder instead (Microsoft's KB 156276), so
// the program would work there, with full access. Its own .exe can start
// there, and so can a .cmd through a drive letter mapped to the share.
// folder "." is the current one.
func canStartIn(program, folder string) error {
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

// systemRoot is the folder Windows is installed in.
func systemRoot() string {
	if root := os.Getenv("SystemRoot"); root != "" {
		return root
	}
	return `C:\Windows`
}

// processGroup is a program the runner started, with everything it
// started since: the job object it was started in. The job ends what it
// holds when its last handle closes, so when the runner ends, however it
// ends, its programs end with it: nothing is left for a later runner to
// find (leftGroup is kept for the one process a runner recorded all the
// same). A group found by leftGroup has no job: its process alone,
// checked to be the one recorded before it is ended.
type processGroup struct {
	pid     int
	start   string
	process windows.Handle
	job     windows.Handle
	held    bool // started suspended: run lets it go
}

// startGroup starts cmd in a job object of its own, and lets it run.
func startGroup(cmd *exec.Cmd) (*processGroup, error) {
	g, err := startHeld(cmd, nil, "")
	if err == nil {
		err = g.run()
	}
	if err != nil {
		if g != nil {
			g.signal(sigKill)
			_ = cmd.Wait() // reaped here: the caller has no process to wait for
			g.release()
		}
		return nil, err
	}
	return g, nil
}

// startHeld starts cmd in a job object of its own, suspended: run lets it
// go, once it is written down. It is put in the job before it runs, so
// nothing it starts can be outside it; and it has a console of its own and
// no window, so a runner with no console of its own (the desktop app's)
// opens no window for it, and Ctrl-C in the terminal of a runner started
// by hand reaches the runner, which stops it, not the program. On Windows
// the job, not a lock it inherits, ends what it started: lock is not
// passed on.
func startHeld(cmd *exec.Cmd, _ *os.File, identity string) (*processGroup, error) {
	// The folder (when given), checked once more right before the process
	// is made in it, and held so from the check through the start: it can
	// be neither renamed nor removed meanwhile.
	if identity != "" {
		held, here, err := holdFolder(cmd.Dir)
		if err != nil || here != identity {
			if err == nil {
				closeHandle(held)
			}
			return nil, errFolderMoved
		}
		defer closeHandle(held)
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("a job object: %w", err)
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		closeHandle(job)
		return nil, fmt.Errorf("a job object: %w", err)
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED | windows.CREATE_NO_WINDOW
	if err := cmd.Start(); err != nil {
		closeHandle(job)
		return nil, err
	}
	g := &processGroup{pid: cmd.Process.Pid, job: job, held: true}
	// The process cannot go meanwhile: it is suspended, and os/exec holds
	// a handle of it until it is waited for, so its id names it.
	g.process, err = windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE,
		false, uint32(g.pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, g.process)
	}
	if err == nil {
		g.start, err = creationTime(g.process)
	}
	if err != nil {
		_ = cmd.Process.Kill() // suspended, it ran nothing
		_ = cmd.Wait()         // reaped here: the caller has no process to wait for
		g.release()
		return nil, fmt.Errorf("the program could not be put in a job of its own: %w", err)
	}
	return g, nil
}

// launchSaid is what a launcher said back: on Windows there is none.
func (g *processGroup) launchSaid(time.Duration, <-chan struct{}) string { return "" }

// run lets a group started held go.
func (g *processGroup) run() error {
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
	defer closeHandle(snap)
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
		closeHandle(thread)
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

// stuckGroup is the group a stuck record names: on Windows its process
// alone (its job ended with the runner that held it).
func stuckGroup(pid int, start string) *processGroup { return leftGroup(pid, start) }

// leftGroup is the program a runner recorded before it stopped: its id
// and its start. Its job ended with that runner, and so did what it
// started; it is its process alone.
func leftGroup(pid int, start string) *processGroup {
	return &processGroup{pid: pid, start: start}
}

// id is what a runner records of the group: its program's process id.
func (g *processGroup) id() int { return g.pid }

// started is the program's start, recorded with its id.
func (g *processGroup) started() string { return g.start }

// check is whose process the group's program is now. A group the runner
// started holds its job and its process: they name nothing else while
// held.
func (g *processGroup) check() processCheck {
	if g.job != 0 {
		return processOurs
	}
	return checkProcess(g.pid, g.start)
}

// signal ends every process of the group outright, whichever signal is
// asked: Windows has no request to stop that a program without a console
// shared with the runner hears (Claude Code and Codex hear none other), so
// every step of a ladder is its last. A process left by an earlier runner
// is opened, checked to be the one recorded and ended through that very
// handle. It says whether it ended anything.
func (g *processGroup) signal(groupSignal) bool {
	if g.job != 0 {
		_ = windows.TerminateJobObject(g.job, 1) // a job already empty has nothing to end
		return true
	}
	if g.pid <= 1 || g.start == "" {
		return false
	}
	process, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(g.pid))
	if err != nil {
		return false
	}
	defer closeHandle(process)
	if now, err := creationTime(process); err != nil || now != g.start {
		return false
	}
	_ = windows.TerminateProcess(process, 1) // a process already gone has nothing to end
	return true
}

// alive reports whether any process of the group is left.
func (g *processGroup) alive() bool {
	if g.job != 0 {
		var accounting jobAccounting
		err := windows.QueryInformationJobObject(g.job, windows.JobObjectBasicAccountingInformation,
			uintptr(unsafe.Pointer(&accounting)), uint32(unsafe.Sizeof(accounting)), nil)
		return err != nil || accounting.ActiveProcesses > 0 // not known: taken as left, so it is ended
	}
	return g.check() == processOurs
}

// groupMembers are the processes of a group by its id beside its
// program's: on Windows a group is its job, which ends whole when the
// runner that held it ends, so none is ever left without its program.
func groupMembers(int) ([]int, error) { return nil, nil }

// sameBoot: a group is never left on Windows, so what boot a start is of
// decides nothing; it is taken as this one.
func sameBoot(string) (bool, error) { return true, nil }

// gone reports whether the group surely has nothing left: what a ladder
// whose signal could not go asks.
func (g *processGroup) gone() bool {
	if g.job != 0 {
		return !g.alive()
	}
	return g.check() == processAbsent
}

// leaderEnded closes once the group's program ended.
func (g *processGroup) leaderEnded() <-chan struct{} {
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
			defer closeHandle(own)
			_, _ = windows.WaitForSingleObject(own, windows.INFINITE)
			return
		}
		// No handle of its own: the process is looked at until it is gone.
		for {
			now, err := processStart(pid)
			if errors.Is(err, errNoProcess) || err == nil && now != start {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}()
	return ended
}

// jobAccounting is JOBOBJECT_BASIC_ACCOUNTING_INFORMATION, which
// golang.org/x/sys/windows does not declare.
type jobAccounting struct {
	TotalUserTime, TotalKernelTime, ThisPeriodTotalUserTime, ThisPeriodTotalKernelTime int64
	TotalPageFaultCount, TotalProcesses, ActiveProcesses, TotalTerminatedProcesses     uint32
}

// release lets go of the group's handles; what is still in its job ends
// with it.
func (g *processGroup) release() {
	if g.job != 0 {
		closeHandle(g.job)
		g.job = 0
	}
	if g.process != 0 {
		closeHandle(g.process)
		g.process = 0
	}
}

// processStart is when the process pid started, as the system keeps it;
// errNoProcess when no process that has not ended has the pid.
func processStart(pid int) (string, error) {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return "", errNoProcess
	}
	if err != nil {
		return "", err
	}
	defer closeHandle(process)
	// Ended or not by its handle, never by its exit code: a process may
	// end with 259 (STILL_ACTIVE) itself.
	switch event, err := windows.WaitForSingleObject(process, 0); {
	case err != nil:
		return "", err
	case event == windows.WAIT_OBJECT_0:
		return "", errNoProcess
	}
	return creationTime(process)
}

// creationTime is when a process started, to the 100 ns Windows keeps.
func creationTime(process windows.Handle) (string, error) {
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(process, &created, &exited, &kernel, &user); err != nil {
		return "", err
	}
	return time.Unix(0, created.Nanoseconds()).UTC().Format(time.RFC3339Nano), nil
}

// setThreadExecutionState is kernel32's, which golang.org/x/sys/windows
// does not declare.
var setThreadExecutionState = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadExecutionState")

// keepAwake keeps the computer from idle sleep until done is called: a
// thread of its own asks the system to stay in the working state, which
// holds while that thread says so (SetThreadExecutionState); a closed lid
// or the power button still sleeps. The caller calls done once the
// program ended.
func keepAwake(context.Context, int) (done func()) {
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
	return func() {
		close(release)
		<-ended
	}
}

// closeHandle lets a handle go; one that cannot be closed has nothing more
// to give.
func closeHandle(h windows.Handle) { _ = windows.CloseHandle(h) }

// fileBusy says whether err is a file being held by another so that it
// cannot be opened now: a sharing or a lock violation.
func fileBusy(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}

// openRegular opens a file to read; its caller checks it is a regular
// file (os.Lstat named it one: Windows has no pipe in a folder to wait
// on).
func openRegular(path string) (*os.File, error) { return os.Open(path) }

// gitGroup: on Windows git is stopped by itself when its time is up.
func gitGroup(*exec.Cmd) {}

// openNoWait: Windows has no pipe or device to wait on in a folder.
const openNoWait = 0

// setupCommand is the command that runs a worktree's .quadit/setup:
// Windows starts no script by its #! line, so the sh of the Git for
// Windows whose git the runner runs (env is the runner's) runs it. It is
// stopped by its group, never by a context.
func setupCommand(prep context.Context, env []string, setup string) (*exec.Cmd, error) {
	sh, err := gitSh(prep, env)
	if err != nil {
		return nil, err
	}
	return exec.CommandContext(context.WithoutCancel(prep), sh, filepath.ToSlash(setup)), nil
}

// gitSh is the sh of the Git for Windows the runner's git is of: its exec
// path is <git>\mingw64\libexec\git-core, its sh <git>\bin\sh.exe (which
// puts its tools on the PATH) or <git>\usr\bin\sh.exe.
func gitSh(ctx context.Context, env []string) (string, error) {
	execPath, err := gitCall{env: env}.line(ctx, "--exec-path")
	if err != nil {
		return "", fmt.Errorf("git does not say where it is: %w", err)
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(filepath.FromSlash(execPath))))
	for _, sh := range []string{filepath.Join(root, "bin", "sh.exe"), filepath.Join(root, "usr", "bin", "sh.exe")} {
		if st, err := os.Stat(sh); err == nil && st.Mode().IsRegular() {
			return sh, nil
		}
	}
	return "", fmt.Errorf("on Windows the sh of Git for Windows runs it, and the git here (%s) has none: install Git for Windows (MinGit has no sh)", root)
}
