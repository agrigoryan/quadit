//go:build unix

package system

import (
	"errors"
	"os"
	"path/filepath"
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
