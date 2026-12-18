// The environment the runner is given: a snapshot taken once, and the
// programs found on its PATH, never on this process's own.

package system

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// EnvName is a variable's name as the system compares it: on Windows,
// whatever its case (Quadit_Url is QUADIT_URL).
func EnvName(name string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(name)
	}
	return name
}

// Environment is the environment the runner is given (Config.Env): a
// snapshot taken once, at start, and never read again from the process.
// Every environment the runner builds is made from it.
type Environment struct {
	vars []string
}

// SnapshotEnvironment takes this process's environment, once.
func SnapshotEnvironment() Environment { return EnvironmentOf(os.Environ()) }

// EnvironmentOf is vars as the runner's environment (a login shell's, a
// test's): copied, so a later change to vars changes nothing.
func EnvironmentOf(vars []string) Environment { return Environment{vars: slices.Clone(vars)} }

// Vars is the environment as NAME=value lines: a copy.
func (e Environment) Vars() []string { return slices.Clone(e.vars) }

// Get is the value of name (EnvName compares it), the last one given
// winning as the system's own lookup has it.
func (e Environment) Get(name string) (string, bool) {
	want := EnvName(name)
	value, found := "", false
	for _, kv := range e.vars {
		n, v, ok := strings.Cut(kv, "=")
		if ok && EnvName(n) == want {
			value, found = v, true
		}
	}
	return value, found
}

// ErrNotFound is a program not on the environment's PATH.
var ErrNotFound = errors.New("not found on PATH")

// LookPathIn finds the program name on the PATH of env, not of this
// process: the first absolute folder of it holding a file the system
// runs (on Windows, with one of PATHEXT's extensions). A relative folder
// on PATH (".", "") is never searched. A name with a separator is taken
// as it is, when it is absolute and runnable.
func LookPathIn(name string, env Environment) (string, error) {
	if strings.ContainsAny(name, `/\`) {
		if filepath.IsAbs(name) && runnable(name) {
			return name, nil
		}
		return "", &os.PathError{Op: "look", Path: name, Err: ErrNotFound}
	}
	path, _ := env.Get("PATH")
	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) {
			continue
		}
		for _, candidate := range programNames(filepath.Join(dir, name), env) {
			if runnable(candidate) {
				return candidate, nil
			}
		}
	}
	return "", &os.PathError{Op: "look", Path: name, Err: ErrNotFound}
}
