// Finding the agent programs on this computer and asking them, passively,
// their version and whether they are signed in; and the environment a
// program is started with.

package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// Prober is how a program is probed: in Dir (an empty folder of the
// runner's), with Env's environment of that program, for at most Within, each probe a group written
// down in Groups (kind probe, owned by Owner) before it runs.
type Prober struct {
	Env    func(prog Program) []string
	Dir    string
	Within time.Duration
	Groups *system.Groups
	Owner  string
	// Failed, when set, is told of each probe that did not answer (its
	// version, or its sign-in), for the server's log.
	Failed func(program string, err error)
}

// FindPrograms finds each program (paths: explicit, by name; else on
// p.Env's PATH) and probes it. A program not found is not listed.
func FindPrograms(ctx context.Context, paths map[string]string, p Prober) []wire.ProgramFound {
	found := []wire.ProgramFound{} // none: an empty list, never null
	for _, name := range KnownNames() {
		prog := knownPrograms[name]
		path, ok := paths[name]
		if paths == nil {
			lp, err := system.LookPathIn(name, system.EnvironmentOf(p.Env(prog)))
			path, ok = lp, err == nil
		}
		if !ok || path == "" {
			continue
		}
		f := wire.ProgramFound{Program: name, Path: path, SignInCommand: SignInCommand(prog, path, p.Env(prog))}
		v, err := programVersionOf(ctx, prog, path, p)
		if err == nil {
			f.Version = v
		} else if p.Failed != nil {
			p.Failed(name, err)
		}
		var signErr error
		f.SignedIn, f.SignIn, signErr = signedIn(ctx, prog, path, p) // a check that could not tell: not signed in
		if signErr != nil && p.Failed != nil {
			p.Failed(name, signErr)
		}
		found = append(found, f)
	}
	return found
}

// programVersionOf is what the program's --version says.
func programVersionOf(ctx context.Context, prog Program, path string, p Prober) (string, error) {
	exit, out, err := p.probe(ctx, prog, path, []string{"--version"})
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
func signedIn(ctx context.Context, prog Program, path string, p Prober) (bool, string, error) {
	exit, out, err := p.probe(ctx, prog, path, prog.SignedIn())
	if err != nil {
		return false, SignInUnknown, fmt.Errorf("%s could not check its sign-in: %w", prog.Title(), err)
	}
	in, err := prog.ReadSignedIn(exit, out)
	if !in {
		return in, SignInUnknown, err
	}
	if kind, decided := prog.KeyInEnv(p.Env(prog)); decided {
		return in, kind, err // never a subscription: a key, or not known
	}
	return in, prog.SignInKind(out), err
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

// probe runs a program briefly (its version, its sign-in): it gives the
// exit status and the start of what it printed.
func (p Prober) probe(ctx context.Context, prog Program, path string, args []string) (int, []byte, error) {
	out := &capped{max: maxProbeOutput}
	exit, err := p.start(ctx, prog, path, args, streams{out: out, err: out})
	return exit, out.bytes(), err
}

// streams are a probe's input and outputs. A program that is talked with
// has a talk, which runs beside it: started is told once the program has
// its ends of the pipes, the program is stopped once the talk is over, and
// hangUp bounds a talk whose program has gone.
type streams struct {
	in       io.Reader
	out, err io.Writer
	started  func()
	talk     func()
	hangUp   func()
}

// start runs a program in a group of its own, written down in p.Groups
// before it runs, for at most p.Within, and gives its exit status. Once it
// exited, or its talk is over, or past Within, the whole group is stopped,
// its leader still unreaped, so the group is still its own; its record is
// removed once both proofs hold, and stays otherwise, for the next pass to
// quarantine.
func (p Prober) start(ctx context.Context, prog Program, path string, args []string, s streams) (int, error) {
	if p.Groups == nil {
		return -1, errors.New("a probe runs through the runner's groups, and none were given")
	}
	ctx, cancel := context.WithTimeout(ctx, p.Within)
	defer cancel()
	cmd, err := system.ProgramCommand(context.WithoutCancel(ctx), path, args)
	if err != nil {
		return -1, err
	}
	cmd.Dir, cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = p.Dir, p.Env(prog), s.in, s.out, s.err
	cmd.WaitDelay = time.Second // what it left holding its output is stopped below
	child, err := p.Groups.Start(cmd, system.GroupSpec{Kind: system.GroupProbe, Owner: p.Owner, Folders: []system.GroupFolder{{Path: p.Dir}}})
	if err != nil {
		return -1, err
	}
	if s.started != nil {
		s.started()
	}
	group := child.Group
	if err := child.Run(); err != nil {
		group.Release()
		group.Signal(system.SigKill)
		_ = cmd.Wait()
		_ = p.Groups.Settle(child.Record)
		return -1, err
	}
	var talked chan struct{} // nil, never ready: no talk
	if s.talk != nil {
		talked = make(chan struct{})
		go func() {
			defer close(talked)
			s.talk()
		}()
	}
	over := false
	select {
	case <-group.LeaderEnded():
	case <-talked:
		over = true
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
		_ = p.Groups.Settle(child.Record) // not proven gone: the record stays
		waited <- err
	}()
	if s.talk != nil {
		s.hangUp()
		<-talked // what it read is whole, and nobody else's now
	}
	select {
	case err = <-waited:
	case <-time.After(probeReap):
		return -1, fmt.Errorf("it did not end within %s of being killed", probeReap)
	}
	var exitErr *exec.ExitError
	switch {
	case over:
		return 0, nil // stopped, having answered
	case ctx.Err() != nil:
		return -1, ctx.Err()
	case err != nil && !errors.As(err, &exitErr):
		return -1, err
	}
	return cmd.ProcessState.ExitCode(), nil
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
// picks its ports by; and the quadit binary that started it (QUADIT_BIN,
// core.RunsQuadit). A probe is given none; a setup script all of them.
type RunVars struct {
	URL, Workspace, Token, Run, Slot, Quadit string
}

// Env is the run's variables as a program's, or a setup script's, are
// given them: none for nil.
func (v *RunVars) Env() []string {
	if v == nil {
		return nil
	}
	return []string{"QUADIT_URL=" + v.URL, "QUADIT_WORKSPACE=" + v.Workspace, "QUADIT_TOKEN=" + v.Token, "QUADIT_RUN=" + v.Run, "QUADIT_SLOT=" + v.Slot,
		"QUADIT_BIN=" + v.Quadit}
}
