//go:build unix

package runner

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// alive reports whether a process lives (a zombie not reaped counts as gone).
func alive(pid int) bool {
	if pid <= 1 {
		return false
	}
	_, zombie, err := system.ProcessInfo(pid)
	return err == nil && !zombie
}

// groupLeft reports whether anything of the process group pid leads is
// left that has not ended.
func groupLeft(pid int) bool {
	n, err := system.GroupLive(pid)
	return err == nil && n > 0
}

// killLeft kills what a failed test left, a process and its group, when
// pid is still the process started at start.
func killLeft(pid int, start string) {
	if pid <= 1 || start == "" || system.CheckProcess(pid, start) != system.ProcessOurs {
		return
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL) // the group, when it leads one
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

// launch runs this binary as a launcher with args after LaunchArg, in
// folder, the gate opened at once; it gives what the launcher said back
// and whether the program (touch marker) ran.
func launch(t *testing.T, folder string, args ...string) (said string, ran bool) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "ran")
	gateRead, gateWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	backRead, backWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, append(append([]string{system.LaunchArg}, args...), "/usr/bin/touch", marker)...)
	cmd.Dir = folder
	cmd.ExtraFiles = []*os.File{gateRead, backWrite} // fd 3, 4
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	gateRead.Close()
	backWrite.Close()
	_, _ = gateWrite.Write([]byte{1})
	gateWrite.Close()
	back, _ := io.ReadAll(backRead)
	_ = cmd.Wait()
	_, err = os.Stat(marker)
	return string(back), err == nil
}

func TestTheLauncherStartsNothingInAFolderNotTheOneGivenNorOfAnotherVersion(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	identity, err := system.FolderIdentity(folder)
	if err != nil {
		t.Fatal(err)
	}
	if said, ran := launch(t, folder, system.LaunchVersion, identity); !ran || said != "" {
		t.Fatalf("the very folder: ran %v, said %q", ran, said)
	}
	if said, ran := launch(t, folder, system.LaunchVersion, identity+"0"); ran || said != system.LaunchFolderMoved {
		t.Fatalf("another folder: ran %v, said %q", ran, said)
	}
	if _, ran := launch(t, folder, "0", identity); ran {
		t.Fatal("a launcher of another version started the program")
	}
}

// Keeping awake goes through the groups, recorded with the claim's
// owner, and never holds the attempt back: the helper ends when told,
// though the program it watches still runs, and its record goes.
func TestKeepingAwakeIsAGroupThatEndsWhenToldThoughTheProgramRuns(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("caffeinate is macOS's")
	}
	sleeper := exec.Command("sleep", "60")
	if err := sleeper.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sleeper.Process.Kill(); _ = sleeper.Wait() }()
	gs, err := system.OpenGroups(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	done := system.KeepAwake(t.Context(), system.Awake{Groups: gs, Caffeinate: "/usr/bin/caffeinate", Dir: t.TempDir(), Owner: "run/r1/c1"}, sleeper.Process.Pid)
	entries, _, err := gs.List()
	if err != nil || len(entries) != 1 || entries[0].Record.Kind != system.GroupAwake || entries[0].Record.Owner != "run/r1/c1" {
		t.Fatalf("the records %+v, %v", entries, err)
	}
	ended := make(chan struct{})
	go func() { done(); close(ended) }()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("keeping awake waited on the program")
	}
	if entries, _, _ := gs.List(); len(entries) != 0 {
		t.Fatalf("the helper's record stayed: %+v", entries)
	}
}

// A launcher that says nothing is waited for a bounded while.
func TestALauncherThatSaysNothingIsWaitedForABoundedWhile(t *testing.T) {
	back, keep, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer keep.Close()
	g := &system.ProcessGroup{Back: back}
	began := time.Now()
	if said := g.LaunchSaid(100*time.Millisecond, nil); said != system.LaunchStalled || time.Since(began) > 5*time.Second {
		t.Fatalf("said %q after %s", said, time.Since(began))
	}
}

// A log whose disk does not take what is written holds nothing up: its
// lines are left out, and its flush and its close are bounded.
func TestALogThatCannotBeWrittenHoldsNothingUp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "r1.log")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	reader, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0) // opened, never read
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	l := openRunLog(dir, "r1", nil)
	began := time.Now()
	for range 2 * logQueued {
		l.Line("out", strings.Repeat("x", 4096))
	}
	l.flush(100 * time.Millisecond)
	l.Close()
	if took := time.Since(began); took > logFlush+3*time.Second {
		t.Fatalf("the log held the run up for %s", took)
	}
}

// groupSays is what the system says of a child and its program's group,
// for a failure's message.
func groupSays(g *system.ProcessGroup, pid int) string {
	pgid, err := syscall.Getpgid(pid)
	live, liveErr := system.GroupLive(g.Pgid)
	return fmt.Sprintf("child %d in group %d (%v), the program's %d with %d live (%v)", pid, pgid, err, g.Pgid, live, liveErr)
}

// An untracked link is not followed, nor a pipe waited on: neither is
// told as a file the run changed.
func TestTheFilesOfARunFollowNoLinkAndWaitOnNoPipe(t *testing.T) {
	t.Parallel()
	dir := gitRepo(t, map[string]string{"a.txt": "a\n"})
	st := place.GitNow(context.Background(), testGit(t, dir, testGitEnv()))
	outside := filepath.Join(t.TempDir(), "secret.txt")
	write(t, outside, "x\ny\n")
	if err := os.Symlink(outside, filepath.Join(dir, "link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "new.txt"), "n\n")
	done := make(chan []wire.FileChange, 1)
	go func() { files, _ := st.Changed(context.Background()); done <- files }()
	select {
	case files := <-done:
		if !reflect.DeepEqual(files, []wire.FileChange{{Path: "new.txt", Added: 1}}) {
			t.Fatalf("changed %+v", files)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the scan waited on a pipe")
	}
	left := int64(place.MaxNewFileRead)
	if n := place.LinesOf(filepath.Join(dir, "link.txt"), &left); n != 0 {
		t.Fatalf("a link followed: %d lines", n)
	}
}
