// Finding the agent programs on this computer and asking them, passively,
// their version and whether they are signed in; and the environment a
// program is started with.

package runner

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// findPrograms finds each program (paths: a test's own, by name; else on
// PATH) and probes it. A program not found is not listed.
func findPrograms(ctx context.Context, paths map[string]string, env []string, within time.Duration) []ProgramFound {
	found := []ProgramFound{} // none: an empty list, never null
	for _, name := range slices.Sorted(maps.Keys(knownPrograms)) {
		path, ok := paths[name]
		if paths == nil {
			p, err := exec.LookPath(name)
			path, ok = p, err == nil
		}
		if !ok || path == "" {
			continue
		}
		p := ProgramFound{Program: name, path: path}
		if v, err := programVersionOf(ctx, path, env, within); err == nil {
			p.Version = v
		}
		p.SignedIn, p.SignIn, _ = signedIn(ctx, knownPrograms[name], path, env, within) // a check that could not tell: not signed in
		found = append(found, p)
	}
	return found
}

// programVersionOf is what the program's --version says.
func programVersionOf(ctx context.Context, path string, env []string, within time.Duration) (string, error) {
	exit, out, err := probe(ctx, path, []string{"--version"}, env, within)
	if err == nil && exit != 0 {
		err = fmt.Errorf("it exited %d", exit)
	}
	if err != nil {
		return "", fmt.Errorf("%s --version did not answer: %w", path, err)
	}
	v := programVersion(out)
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
func signedIn(ctx context.Context, p agentProgram, path string, env []string, within time.Duration) (bool, string, error) {
	exit, out, err := probe(ctx, path, p.SignedIn(), env, within)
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
		if value != "" && slices.Contains(names, envName(name)) {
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
func probe(ctx context.Context, path string, args, env []string, within time.Duration) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, within)
	defer cancel()
	out := &capped{max: maxProbeOutput}
	cmd, err := programCommand(context.WithoutCancel(ctx), path, args)
	if err != nil {
		return -1, nil, err
	}
	cmd.Env, cmd.Stdout, cmd.Stderr = env, out, out
	cmd.WaitDelay = time.Second // what it left holding its output is stopped below
	group, err := startGroup(cmd)
	if err != nil {
		return -1, nil, err
	}
	select {
	case <-group.leaderEnded():
	case <-ctx.Done():
	}
	group.signal(sigKill) // what it left behind goes with it
	// Reaped within a bound: a probe the kill did not end (a process the
	// kernel holds) is reaped later, its group released only then, so its
	// number names nothing else meanwhile.
	waited := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		group.release()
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

// runVars are what a run's program is given of Quadit: the server, the
// workspace, the run's token, with which its quadit commands act for that
// run, the run's id (QUADIT_RUN), with which they know they work for one,
// and the runner's folder (QUADIT_RUNNER_DIR), where quadit runner merge
// finds the run (C8c). A probe is given none.
type runVars struct {
	URL, Workspace, Token, Run, Dir string
}

// claudeKept are the CLAUDE_CODE_ variables a run keeps: the person's
// choice of provider and its sign-in, and their own token of a plan. The
// others are of the Claude Code session the runner may have been started
// from (CLAUDE_CODE_ENTRYPOINT, CLAUDE_CODE_SSE_PORT, …): a run is a
// session of its own, never a child of that one.
var claudeKept = []string{"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY",
	"CLAUDE_CODE_SKIP_BEDROCK_AUTH", "CLAUDE_CODE_SKIP_VERTEX_AUTH", "CLAUDE_CODE_SKIP_FOUNDRY_AUTH", "CLAUDE_CODE_OAUTH_TOKEN"}

// programEnv is the environment of a program the runner starts: the
// runner's own, without the variables of another Claude Code session
// (but claudeKept), of any Quadit login, of Electron, or that point git
// at another repository (gitRepoVars); then the run's own (vars); and the
// folder of this quadit binary first in PATH, so that the quadit a
// program's shell runs is this one. Nothing else is removed: the
// programs' own sign-in and network settings come through the
// environment (ANTHROPIC_BASE_URL, a provider's key), and a list of what
// is allowed would break them.
func programEnv(base []string, quadit string, vars *runVars) []string {
	env := make([]string, 0, len(base)+4)
	pathSet := false
	for _, kv := range base {
		name, value, _ := strings.Cut(kv, "=")
		upper := envName(name)
		switch {
		case upper == "CLAUDECODE" || strings.HasPrefix(upper, "CLAUDE_CODE_") && !slices.Contains(claudeKept, upper) || strings.HasPrefix(upper, "QUADIT_") || strings.HasPrefix(upper, "ELECTRON_"):
			continue
		case gitRepoVar(upper):
			continue // its git works on its folder's repository, not one the runner was started in
		case upper == "PATH" && quadit != "" && !pathSet:
			pathSet = true
			kv = name + "=" + filepath.Dir(quadit) + string(os.PathListSeparator) + value
		}
		env = append(env, kv)
	}
	if !pathSet && quadit != "" {
		env = append(env, "PATH="+filepath.Dir(quadit))
	}
	if vars != nil {
		env = append(env, "QUADIT_URL="+vars.URL, "QUADIT_WORKSPACE="+vars.Workspace, "QUADIT_TOKEN="+vars.Token, "QUADIT_RUN="+vars.Run, "QUADIT_RUNNER_DIR="+vars.Dir)
	}
	return env
}

// envName is a variable's name as the system compares it: on Windows,
// whatever its case (Quadit_Url is QUADIT_URL).
func envName(name string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(name)
	}
	return name
}

// FindPrograms is the programs found on this computer, as Serve finds
// them (Config's Programs, Quadit and Env): their version, and whether
// they are signed in, by the same passive probes. No session is started.
func FindPrograms(ctx context.Context, cfg Config) []ProgramFound {
	env := cfg.Env
	if env == nil {
		env = os.Environ()
	}
	return findPrograms(ctx, cfg.Programs, programEnv(env, cfg.Quadit, nil), defaultTimings().probeWithin)
}
