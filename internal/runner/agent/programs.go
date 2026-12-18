// Finding the agent programs on this computer and asking them, passively,
// their version and whether they are signed in; and the environment a
// program is started with.

package agent

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// FindPrograms finds each program (paths: explicit, by name; else on
// env's PATH) and probes it in dir (an empty folder of the runner's). A
// program not found is not listed.
func FindPrograms(ctx context.Context, paths map[string]string, env []string, dir string, within time.Duration) []wire.ProgramFound {
	found := []wire.ProgramFound{} // none: an empty list, never null
	for _, name := range slices.Sorted(maps.Keys(KnownPrograms)) {
		path, ok := paths[name]
		if paths == nil {
			p, err := system.LookPathIn(name, system.EnvironmentOf(env))
			path, ok = p, err == nil
		}
		if !ok || path == "" {
			continue
		}
		p := wire.ProgramFound{Program: name, Path: path}
		if v, err := programVersionOf(ctx, path, env, dir, within); err == nil {
			p.Version = v
		}
		p.SignedIn, p.SignIn, _ = signedIn(ctx, KnownPrograms[name], path, env, dir, within) // a check that could not tell: not signed in
		found = append(found, p)
	}
	return found
}

// programVersionOf is what the program's --version says.
func programVersionOf(ctx context.Context, path string, env []string, dir string, within time.Duration) (string, error) {
	exit, out, err := probe(ctx, path, []string{"--version"}, env, dir, within)
	if err == nil && exit != 0 {
		err = fmt.Errorf("it exited %d", exit)
	}
	if err != nil {
		return "", fmt.Errorf("%s --version did not answer: %w", path, err)
	}
	v := ProgramVersion(out)
	if v == "" {
		return "", fmt.Errorf("%s --version said no version", path)
	}
	return v, nil
}

// The kinds of sign-in a program works with, as its own sign-in check
// says: what its work is billed to.
const (
	SignInSubscription = "subscription" // the person's plan (Claude's, ChatGPT's)
	SignInAPIKey       = "api_key"      // an API key, billed by use
	SignInUnknown      = "unknown"      // not signed in, or not to be told
)

// signedIn asks the program, passively, whether it is signed in, and with
// what kind of sign-in: never by starting a session. The program is asked
// in the environment it is started with, so a key there is seen as the
// program itself sees it.
func signedIn(ctx context.Context, p Program, path string, env []string, dir string, within time.Duration) (bool, string, error) {
	exit, out, err := probe(ctx, path, p.SignedIn(), env, dir, within)
	if err != nil {
		return false, SignInUnknown, fmt.Errorf("%s could not check its sign-in: %w", p.Title(), err)
	}
	in, err := p.ReadSignedIn(exit, out)
	if !in {
		return in, SignInUnknown, err
	}
	if kind, decided := p.KeyInEnv(env); decided {
		return in, kind, err // never a subscription: a key, or not known
	}
	return in, p.SignInKind(out), err
}

// envSet says whether any of names is set, not empty, in env.
func envSet(env []string, names ...string) bool {
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		if value != "" && slices.Contains(names, system.EnvName(name)) {
			return true
		}
	}
	return false
}

// probeReap is how long a probe killed is waited for.
const probeReap = 5 * time.Second

// maxProbeOutput is the most of a probe's output kept.
const maxProbeOutput = 64 << 10

// probe runs a program briefly (its version, its sign-in) in a group of
// its own, for at most within: it gives the exit status and the start of
// what it printed. Once it exited, or past within, the whole group is
// stopped, its leader still unreaped, so the group is still its own.
func probe(ctx context.Context, path string, args, env []string, dir string, within time.Duration) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, within)
	defer cancel()
	out := &capped{max: maxProbeOutput}
	cmd, err := system.ProgramCommand(context.WithoutCancel(ctx), path, args)
	if err != nil {
		return -1, nil, err
	}
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = dir, env, out, out
	cmd.WaitDelay = time.Second // what it left holding its output is stopped below
	group, err := system.StartGroup(cmd, false)
	if err != nil {
		return -1, nil, err
	}
	select {
	case <-group.LeaderEnded():
	case <-ctx.Done():
	}
	group.Signal(system.SigKill) // what it left behind goes with it
	// Reaped within a bound: a probe the kill did not end (a process the
	// kernel holds) is reaped later, its group released only then, so its
	// number names nothing else meanwhile.
	waited := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		group.Release()
		waited <- err
	}()
	select {
	case err = <-waited:
	case <-time.After(probeReap):
		return -1, out.bytes(), fmt.Errorf("it did not end within %s of being killed", probeReap)
	}
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return -1, out.bytes(), err
	}
	if ctx.Err() != nil {
		return -1, out.bytes(), ctx.Err()
	}
	return cmd.ProcessState.ExitCode(), out.bytes(), nil
}

// capped keeps what is written to it up to max bytes, and takes the rest
// without keeping it.
type capped struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (c *capped) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.buf = append(c.buf, p[:min(len(p), max(c.max-len(c.buf), 0))]...)
	return len(p), nil
}

func (c *capped) bytes() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.buf...)
}

// RunVars are what a run's program is given of Quadit: the server, the
// workspace, the run's token, with which its quadit commands act for that
// run, the run's id (QUADIT_RUN), with which they know they work for one,
// and the worktree's slot (QUADIT_SLOT, "" none), which a setup script
// picks its ports by. A probe is given none; a setup script all of them.
type RunVars struct {
	URL, Workspace, Token, Run, Slot string
}

// Env is the run's variables as a program's, or a setup script's, are
// given them: none for nil.
func (v *RunVars) Env() []string {
	if v == nil {
		return nil
	}
	return []string{"QUADIT_URL=" + v.URL, "QUADIT_WORKSPACE=" + v.Workspace, "QUADIT_TOKEN=" + v.Token, "QUADIT_RUN=" + v.Run, "QUADIT_SLOT=" + v.Slot}
}
