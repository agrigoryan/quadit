//go:build windows

package runner

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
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
	defer closeHandle(process)
	event, err := windows.WaitForSingleObject(process, 0)
	return err == nil && event == uint32(windows.WAIT_TIMEOUT)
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
	defer closeHandle(process)
	if now, err := creationTime(process); err != nil || now != start {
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
		cmd, err := programCommand(t.Context(), filepath.Join(dir, "claude.exe"), []string{"-p", "two words"})
		if err != nil || cmd.Path != filepath.Join(dir, "claude.exe") || !slices.Equal(cmd.Args[1:], []string{"-p", "two words"}) || cmd.SysProcAttr != nil {
			t.Fatalf("%+v %v", cmd, err)
		}
	})
	t.Run("a .cmd goes through cmd.exe, every argument in double quotes", func(t *testing.T) {
		shim := filepath.Join(dir, "codex.cmd")
		cmd, err := programCommand(t.Context(), shim, []string{"exec", "a&b", `C:\out\`, ""})
		if err != nil {
			t.Fatal(err)
		}
		shell := filepath.Join(systemRoot(), "System32", "cmd.exe")
		want := `"` + shell + `" /d /v:off /s /c ""` + shim + `" "exec" "a&b" "C:\out\\" """`
		if cmd.Path != shell || cmd.SysProcAttr == nil || cmd.SysProcAttr.CmdLine != want {
			t.Fatalf("the line %q, want %q", cmd.SysProcAttr.CmdLine, want)
		}
	})
	t.Run("what cmd.exe reads even inside quotes is refused", func(t *testing.T) {
		for _, arg := range []string{"50%", `"`, "a\nb", "a\x00b"} {
			if _, err := programCommand(t.Context(), filepath.Join(dir, "run.bat"), []string{arg}); err == nil {
				t.Fatalf("%q was let through", arg)
			}
		}
	})
	t.Run("anything else is not a program", func(t *testing.T) {
		for _, path := range []string{filepath.Join(dir, "claude.ps1"), filepath.Join(dir, "claude"), dir} {
			if _, err := programCommand(t.Context(), path, nil); err == nil {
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
	group, err := startGroup(cmd)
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
	if !group.alive() {
		t.Fatal("a group with two processes reads as gone")
	}
	// What a runner that dies does: its handle of the job closes.
	group.release()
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
	if err := canStartIn(shim, `\\server\share\game`); err == nil || !strings.Contains(err.Error(), refused) {
		t.Fatalf("a .cmd in a network folder: %v", err)
	}
	for _, c := range [][2]string{{exe, `\\server\share\game`}, {shim, `Z:\game`}, {shim, dir}} {
		if err := canStartIn(c[0], c[1]); err != nil {
			t.Fatalf("%s in %s: %v", c[0], c[1], err)
		}
	}
}
