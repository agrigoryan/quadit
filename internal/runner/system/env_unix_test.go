//go:build unix

package system

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestAProgramIsFoundOnlyOnTheGivenPathsAbsoluteFolders(t *testing.T) {
	dir, plain := t.TempDir(), t.TempDir()
	for _, f := range []struct {
		dir  string
		mode os.FileMode
	}{{dir, 0o755}, {plain, 0o644}} {
		if err := os.WriteFile(filepath.Join(f.dir, "tool"), []byte("#!/bin/sh\n"), f.mode); err != nil {
			t.Fatal(err)
		}
	}
	env := EnvironmentOf([]string{"PATH=" + plain + string(os.PathListSeparator) + dir})
	if got, err := LookPathIn("tool", env); err != nil || got != filepath.Join(dir, "tool") {
		t.Fatalf("%q, %v: not the executable one", got, err)
	}
	t.Chdir(dir)
	if _, err := LookPathIn("tool", EnvironmentOf([]string{"PATH=.:"})); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a relative folder was searched: %v", err)
	}
	if _, err := LookPathIn("tool", EnvironmentOf(nil)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("this process's PATH was searched: %v", err)
	}
	if got, err := LookPathIn(filepath.Join(dir, "tool"), EnvironmentOf(nil)); err != nil || got != filepath.Join(dir, "tool") {
		t.Fatalf("a full path: %q, %v", got, err)
	}
}

func TestTheEnvironmentIsASnapshot(t *testing.T) {
	t.Parallel()
	vars := []string{"A=1", "B=2", "A=3"}
	env := EnvironmentOf(vars)
	vars[1] = "B=changed"
	if v, _ := env.Get("B"); v != "2" {
		t.Fatalf("B is %q after the caller changed its slice", v)
	}
	if v, _ := env.Get("A"); v != "3" {
		t.Fatalf("A is %q, not the last given", v)
	}
	if _, ok := env.Get("C"); ok {
		t.Fatal("C found")
	}
}

// R38: the awake helper is given awakeEnv alone, never nil (os/exec would
// give it the server's whole environment), nothing of the server's. The
// helper is one of the test's own (no system has to have caffeinate).
func TestTheAwakeHelperGetsNoneOfTheServersEnvironment(t *testing.T) {
	t.Parallel()
	helper := filepath.Join(t.TempDir(), "caffeinate")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd, err := awakeCommand(t.Context(), Awake{Caffeinate: helper, Dir: t.TempDir()}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Env == nil || !slices.Equal(cmd.Env, []string{"PATH=/usr/bin:/bin"}) || !slices.Equal(cmd.Args[1:], []string{"-i", "-w", "1"}) {
		t.Fatalf("the helper's command %q, environment %q", cmd.Args, cmd.Env)
	}
}

// What keeps the machine awake while a program works, on each system: on
// macOS caffeinate, started as a group of its own and recorded; elsewhere
// nothing (Linux has no helper the runner starts; Windows asks the system
// itself: system_windows.go), so nothing is started and no record written,
// whatever helper is named.
func TestOnlyMacOSStartsAnAwakeHelper(t *testing.T) {
	t.Parallel()
	helper := filepath.Join(t.TempDir(), "caffeinate")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\nsleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	groups, err := OpenGroups(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	done := KeepAwake(t.Context(), Awake{Groups: groups, Caffeinate: helper, Dir: t.TempDir(), Owner: "run/r/c"}, os.Getpid())
	entries, _, err := groups.List()
	if err != nil {
		t.Fatal(err)
	}
	if started := len(entries) == 1 && entries[0].Record.Kind == GroupAwake; started != (runtime.GOOS == "darwin") || len(entries) > 1 {
		t.Fatalf("on %s the helper's records %+v", runtime.GOOS, entries)
	}
	done()
	if entries, _, _ := groups.List(); len(entries) != 0 {
		t.Fatalf("left after done: %+v", entries)
	}
}

// R35: a program is started by its full path only: a relative one would
// be found by the server's own folder here, by another's where it runs.
func TestAProgramIsStartedByItsFullPathOnly(t *testing.T) {
	t.Parallel()
	agent := filepath.Join(t.TempDir(), "agent")
	if err := os.WriteFile(agent, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(here, agent)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ProgramCommand(t.Context(), rel, nil); err == nil {
		t.Fatal("a relative path was taken")
	}
	if _, err := ProgramCommand(t.Context(), "sh", nil); err == nil {
		t.Fatal("a bare name was taken")
	}
	if _, err := ProgramCommand(t.Context(), "/bin/sh", nil); err != nil {
		t.Fatal(err)
	}
}
