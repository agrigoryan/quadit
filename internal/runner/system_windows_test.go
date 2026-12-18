//go:build windows

package runner

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/system"
)

// alive reports whether a process lives.
func alive(pid int) bool {
	if pid <= 1 {
		return false
	}
	process, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer system.CloseHandle(process)
	event, err := windows.WaitForSingleObject(process, 0)
	return err == nil && event == uint32(windows.WAIT_TIMEOUT)
}

// isProcessInJob is kernel32's, which golang.org/x/sys/windows does not
// declare.
var isProcessInJob = windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob")

// groupSays is what the system says of a child and its program's job,
// for a failure's message: whether the child is in the job, and how many
// processes the job counts.
func groupSays(g *system.ProcessGroup, pid int) string {
	var in string
	if process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid)); err != nil {
		in = "not known: " + err.Error()
	} else {
		var result int32
		if ok, _, err := isProcessInJob.Call(uintptr(process), uintptr(g.Job), uintptr(unsafe.Pointer(&result))); ok == 0 {
			in = "not known: " + err.Error()
		} else {
			in = fmt.Sprint(result != 0)
		}
		system.CloseHandle(process)
	}
	var accounting system.JobAccounting
	err := windows.QueryInformationJobObject(g.Job, windows.JobObjectBasicAccountingInformation,
		uintptr(unsafe.Pointer(&accounting)), uint32(unsafe.Sizeof(accounting)), nil)
	return fmt.Sprintf("child %d in the job: %s; the job counts %d active of %d (%v)", pid, in, accounting.ActiveProcesses, accounting.TotalProcesses, err)
}

// groupLeft reports whether anything of the group of the program pid is
// left that a test can see: the program itself (its job is the runner's,
// and each grandchild a test starts is checked by its own pid).
func groupLeft(pid int) bool { return alive(pid) }

// killLeft kills what a failed test left, when pid is still the process
// started at start.
func killLeft(pid int, start string) {
	if pid <= 1 || start == "" { // never 0 (the caller's group) nor 1
		return
	}
	process, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return
	}
	defer system.CloseHandle(process)
	if now, err := system.CreationTime(process); err != nil || now != start {
		return
	}
	_ = windows.TerminateProcess(process, 1) // one already gone has nothing to end
}

func TestAProgramIsAnExeOrACmdStartedThroughCmdExeWithEveryArgumentQuoted(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"claude.exe", "codex.cmd", "run.bat", "claude.ps1", "claude"} {
		_ = os.WriteFile(filepath.Join(dir, name), nil, 0o600)
	}
	t.Run("an .exe is started as it is", func(t *testing.T) {
		cmd, err := system.ProgramCommand(t.Context(), filepath.Join(dir, "claude.exe"), []string{"-p", "two words"})
		if err != nil || cmd.Path != filepath.Join(dir, "claude.exe") || !slices.Equal(cmd.Args[1:], []string{"-p", "two words"}) || cmd.SysProcAttr != nil {
			t.Fatalf("%+v %v", cmd, err)
		}
	})
	t.Run("a .cmd goes through cmd.exe, every argument in double quotes", func(t *testing.T) {
		shim := filepath.Join(dir, "codex.cmd")
		cmd, err := system.ProgramCommand(t.Context(), shim, []string{"exec", "a&b", `C:\out\`, ""})
		if err != nil {
			t.Fatal(err)
		}
		shell := filepath.Join(system.SystemRoot(), "System32", "cmd.exe")
		want := `"` + shell + `" /d /v:off /s /c ""` + shim + `" "exec" "a&b" "C:\out\\" """`
		if cmd.Path != shell || cmd.SysProcAttr == nil || cmd.SysProcAttr.CmdLine != want {
			t.Fatalf("the line %q, want %q", cmd.SysProcAttr.CmdLine, want)
		}
	})
	t.Run("what cmd.exe reads even inside quotes is refused", func(t *testing.T) {
		for _, arg := range []string{"50%", `"`, "a\nb", "a\x00b"} {
			if _, err := system.ProgramCommand(t.Context(), filepath.Join(dir, "run.bat"), []string{arg}); err == nil {
				t.Fatalf("%q was let through", arg)
			}
		}
	})
	t.Run("anything else is not a program", func(t *testing.T) {
		for _, path := range []string{filepath.Join(dir, "claude.ps1"), filepath.Join(dir, "claude"), dir} {
			if _, err := system.ProgramCommand(t.Context(), path, nil); err == nil {
				t.Fatalf("%s taken as a program", path)
			}
		}
	})
}

func TestAProgramsJobEndsWhatItStartedWhenLetGo(t *testing.T) {
	dir := t.TempDir()
	record := filepath.Join(dir, "record.jsonl")
	scripts := filepath.Join(dir, "scripts.json")
	writeJSON(t, scripts, [][]fakeagent.Step{{{Child: true}, {SleepMS: 60_000}}})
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
	go func() { _ = cmd.Wait() }() // reaped as it ends; the test looks at its pid
	child := 0
	for deadline := time.Now().Add(10 * time.Second); child == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the program started no child")
		}
		for _, r := range fakeagent.Records(record) {
			child = max(child, r.Child)
		}
	}
	if !group.Alive() {
		t.Fatal("a group with two processes reads as gone")
	}
	// What a runner that dies does: its handle of the job closes.
	group.Release()
	for deadline := time.Now().Add(10 * time.Second); alive(cmd.Process.Pid) || alive(child); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the program or its child outlived its job")
		}
	}
}

func TestACmdProgramIsNotStartedInANetworkFolder(t *testing.T) {
	dir := t.TempDir()
	shim, exe := filepath.Join(dir, "claude.cmd"), filepath.Join(dir, "claude.exe")
	for _, f := range []string{shim, exe} {
		_ = os.WriteFile(f, nil, 0o600)
	}
	const refused = "is a .cmd file, and cmd.exe cannot start one in a network folder"
	if err := system.CanStartIn(shim, `\\server\share\game`); err == nil || !strings.Contains(err.Error(), refused) {
		t.Fatalf("a .cmd in a network folder: %v", err)
	}
	for _, c := range [][2]string{{exe, `\\server\share\game`}, {shim, `Z:\game`}, {shim, dir}} {
		if err := system.CanStartIn(c[0], c[1]); err != nil {
			t.Fatalf("%s in %s: %v", c[0], c[1], err)
		}
	}
}

// On Windows a file held by another so that none may share it is read
// once it is let go, and the runner's rewrite of a file that status holds
// open waits for it to be closed.
func TestAFileStatusHoldsOpenIsReadAndRewrittenOnceItIsLetGo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "record.json")
	if err := system.WriteFile(path, []byte(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(path); !system.FileBusy(err) {
		t.Fatalf("a file held unshared read as %v", err)
	}
	go func() { time.Sleep(system.BusyFor / 4); system.CloseHandle(h) }()
	if raw, err := system.ReadFile(path); err != nil || string(raw) != `{"a":1}` {
		t.Fatalf("read %q, %v", raw, err)
	}

	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	go func() { time.Sleep(100 * time.Millisecond); _ = held.Close() }()
	if err := system.WriteFile(path, []byte(`{"a":2}`)); err != nil {
		t.Fatal(err)
	}
	if raw, err := system.ReadFile(path); err != nil || string(raw) != `{"a":2}` {
		t.Fatalf("read after the rewrite %q, %v", raw, err)
	}
}
