//go:build unix

package system

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// escapeVar starts the test binary as a descendant that leaves its group:
// its value the file it writes its pid to.
const escapeVar = "SYSTEM_TEST_ESCAPE"

// escapeChildVar, set, has that descendant start /bin/sleep, its pid in
// escapeVar's file with .child after its name.
const escapeChildVar = "SYSTEM_TEST_ESCAPE_CHILD"

// escapeIfAsked, started with escapeVar, leaves the group it was started
// in (a session of its own), closes every descriptor it inherited, says
// its pid and waits to be killed (a minute at most).
func escapeIfAsked() {
	if os.Getenv(escapeVar) == "" {
		return
	}
	if _, err := syscall.Setsid(); err != nil {
		os.Exit(2)
	}
	for fd := 3; fd < 256; fd++ {
		_ = syscall.Close(fd)
	}
	_ = os.WriteFile(os.Getenv(escapeVar), []byte(strconv.Itoa(os.Getpid())), 0o600)
	if os.Getenv(escapeChildVar) != "" {
		c := exec.Command("/bin/sleep", "60")
		if c.Start() != nil {
			os.Exit(2)
		}
		_ = os.WriteFile(os.Getenv(escapeVar)+".child", []byte(strconv.Itoa(c.Process.Pid)), 0o600)
	}
	time.Sleep(time.Minute)
	os.Exit(0)
}

// R18: a descendant that left its group and closed what it inherited
// (the hold file among them) keeps its group from being gone: it carries
// the group's marker.
func TestADescendantThatLeftItsGroupIsFoundByItsMarker(t *testing.T) {
	t.Parallel()
	gs, err := OpenGroups(filepath.Join(t.TempDir(), "groups"))
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	said := filepath.Join(t.TempDir(), "pid")
	cmd := exec.Command("/bin/sh", "-c", `"$0" &`, self)
	cmd.Dir, cmd.Env = t.TempDir(), append(os.Environ(), escapeVar+"="+said)
	child, err := gs.Start(cmd, GroupSpec{Kind: GroupProgram})
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Run(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	child.Group.Release()
	var pid int
	for range 500 {
		if raw, err := os.ReadFile(said); err == nil && len(raw) > 0 {
			pid, _ = strconv.Atoi(string(raw))
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid <= 1 {
		t.Fatal("the descendant did not say it left")
	}
	start, err := ProcessStart(pid)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { HeldBy{PID: pid, Start: start}.Signal(SigKill) })
	if err := groupEmpty(child.Record); err != nil {
		t.Fatalf("the group is not empty: %v", err)
	}
	if err := holdFree(gs.HoldPath(child.Record.ID)); err != nil {
		t.Fatalf("the hold is not free: %v", err)
	}
	err = gs.Gone(child.Record)
	if !errors.Is(err, ErrNotGone) || !strings.Contains(err.Error(), "marker") {
		t.Fatalf("a descendant that left its group was not found: %v", err)
	}
	ps, err := MarkedProcesses(child.Record.ID)
	if err != nil || len(ps) != 1 || ps[0].PID != pid {
		t.Fatalf("%+v %v", ps, err)
	}
	if !ps[0].Signal(SigKill) {
		t.Fatal("not signaled")
	}
	for range 500 {
		if gs.Gone(child.Record) == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("still not gone: %v", gs.Gone(child.Record))
}

// The declared limit, pinned: macOS does not show the environment of
// Apple's own programs, even to their user, so one of those that carries
// a marker is not found by it; Linux shows every one of the user's. A
// change on either shows here (and the note's limit is to be read again).
func TestAnApplePlatformProgramsMarkerIsNotSeenOnMacOS(t *testing.T) {
	t.Parallel()
	id := "limit-" + strconv.Itoa(os.Getpid()) + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	cmd := exec.Command("/bin/sleep", "30")
	cmd.Env = append(os.Environ(), GroupMarker+"="+id)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	time.Sleep(100 * time.Millisecond) // exec'd
	ps, err := MarkedProcesses(id)
	if err != nil {
		t.Fatal(err)
	}
	switch runtime.GOOS {
	case "darwin":
		if len(ps) != 0 {
			t.Fatalf("macOS now shows the environment of /bin/sleep (%+v): the declared limit changed", ps)
		}
	case "linux":
		if len(ps) != 1 || ps[0].PID != cmd.Process.Pid {
			t.Fatalf("%+v", ps)
		}
	}
}

// Every child a group starts carries the group's marker, whatever its
// environment held of another.
func TestEveryChildOfAGroupCarriesItsMarker(t *testing.T) {
	t.Parallel()
	gs, err := OpenGroups(filepath.Join(t.TempDir(), "groups"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", "-c", "true")
	cmd.Dir, cmd.Env = t.TempDir(), []string{"PATH=/usr/bin:/bin", GroupMarker + "=another"}
	child, err := gs.Start(cmd, GroupSpec{Kind: GroupProgram})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		child.Group.Release()
		child.Group.Signal(SigKill)
		_ = cmd.Wait()
		_ = gs.Settle(child.Record)
	}()
	want := GroupMarker + "=" + child.Record.ID
	n := 0
	for _, kv := range cmd.Env {
		if strings.HasPrefix(kv, GroupMarker+"=") {
			n++
			if kv != want {
				t.Fatalf("%q", kv)
			}
		}
	}
	if n != 1 {
		t.Fatalf("%q", cmd.Env)
	}
}
