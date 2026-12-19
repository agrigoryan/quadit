// Git, as the runner runs it itself: one hardened way for the files scan,
// the worktrees and the commands that add a folder. What an agent runs is
// its own business and runs as usual.

package place

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// The bounds of a git command: its time (a folder git is slow in has
// nothing told, nothing worse), what it may print, and what is kept of
// what it says went wrong.
const (
	GitWithin    = 30 * time.Second
	maxGitOutput = 16 << 20
	maxGitError  = 4 << 10
)

// GitCall is how one git command runs: in dir, with git's environment of
// env (GitEnv). hooks, when set, is an empty hooks folder of the runner's
// (NoHooksDir), which keeps the person's hooks from running (a worktree
// made, a branch checked out); network keeps what reaching a remote needs
// (the person's ssh command) for a fetch; person is the person's own git
// (a merge, a push): their hooks run, so env is taken as the caller built
// it (ScriptEnv), not cut to git's; stdin is what git reads, nothing when
// nil. With Groups, git starts through Groups.Start, held until its group
// is written down (Owner, Locks), in a session of its own, and its group
// is proven gone before the call returns: one that is not keeps its
// record, for the recovery pass to quarantine.
type GitCall struct {
	Exe       string // git, found once (Tools.Git): never looked up here
	Dir       string
	Env       []string
	Hooks     string
	Network   bool
	Person    bool
	AuthToken string        // HTTP(S) token for network git calls; passed via GIT_CONFIG_COUNT, never on disk or argv
	Within    time.Duration // 0: GitWithin
	Most      int           // what it may print; 0: maxGitOutput
	Groups    *system.Groups
	Owner     string            // the group's owner (run/<run>/<claim>, op/<op>)
	Locks     []system.HeldLock // the locks held while it runs, for its record
	Ladders   *system.Ladders   // how a git that outlives its time is stopped; nil: the defaults
	stdin     []byte
	reads     *Reads

	ungrouped bool // a test's (UngroupedCall): run without groups
}

// In is g in dir.
func (g GitCall) In(dir string) GitCall {
	g.Dir = dir
	return g
}

// GitRun is how the runner runs git: the git found once, and the groups
// each call is written down in, with its owner and the locks lent to it.
// Every call is made in a folder it names (In).
type GitRun struct {
	Exe     string
	Hooks   string // the hooks folder its calls run with (NoHooksDir); "": git's own
	Groups  *system.Groups
	Owner   string
	Locks   []system.HeldLock
	Ladders *system.Ladders
	// Reads, when set, bounds the calls made through it: past its Most,
	// a call fails without running.
	Reads *Reads

	ungrouped bool // a test's (Ungrouped): run without groups
}

// In is a call in dir, with env.
func (r GitRun) In(dir string, env []string) GitCall {
	return GitCall{Exe: r.Exe, Dir: dir, Env: env, Hooks: r.Hooks, Groups: r.Groups, Owner: r.Owner, Locks: r.Locks, Ladders: r.Ladders, reads: r.Reads,
		ungrouped: r.ungrouped}
}

// Reads counts the git calls of one piece of work (a merge's 64, §6.5).
type Reads struct {
	Most int
	mu   sync.Mutex
	made int
}

// take counts one call: false past Most.
func (r *Reads) take() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.made >= r.Most {
		return false
	}
	r.made++
	return true
}

// ErrTooManyReads is a call past its work's bound.
var ErrTooManyReads = errors.New("git was called more times than this work may call it")

// errNoDir is a call that names no folder: git never runs in whatever
// folder the runner happens to be in.
var errNoDir = errors.New("git is run in a folder it is given, and none was")

// errNoGit is a call with no git found.
var errNoGit = errors.New("git was not found (none on PATH, or older than Quadit needs)")

// gitError is a git command that failed, with the end of what it said.
type gitError struct {
	args []string
	err  error
	said string
}

func (e *gitError) Error() string {
	said := strings.TrimSpace(e.said)
	if said == "" {
		return fmt.Sprintf("git %s: %v", e.args[0], e.err)
	}
	return fmt.Sprintf("git %s: %s", e.args[0], wire.OneLine(said, 300))
}

func (e *gitError) Unwrap() error { return e.err }

// Run runs git with args, g.stdin on its standard input, and gives what
// it printed: an error past maxGitOutput, past its time, or once ctx
// ends. Past its time, or once ctx ends, what git started (an ssh, a
// helper) is stopped with it: on macOS and Linux git leads a session of
// its own (GitGroup), with no terminal to ask on.
//
// What is turned off keeps git from hanging or asking (a file system
// monitor, a diff or text conversion helper, a password prompt, a lock,
// a hook): hardening, not a sandbox. The program runs in the same folders
// as the same person, with the same rights.
func (g GitCall) Run(ctx context.Context, args ...string) ([]byte, error) {
	out, _, err := g.RunCode(ctx, args...)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RunCode is Run that keeps what git printed when it exits non-zero, with
// its exit code (-1 when it did not exit by itself): for a command whose
// exit 1 is an answer (merge-tree's conflict).
func (g GitCall) RunCode(ctx context.Context, args ...string) ([]byte, int, error) {
	within := g.Within
	if within == 0 {
		within = GitWithin
	}
	ctx, cancel := context.WithTimeout(ctx, within)
	defer cancel()
	// No maintenance after a command: git would start it detached, in
	// git's group, and a group that outlives its call is never proven
	// gone (an operation then ends unresolved).
	pre := []string{"-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false", "-c", "maintenance.auto=false", "-c", "gc.auto=0"}
	if runtime.GOOS == "windows" {
		// A worktree's files lie deeper than a checkout's: past Windows'
		// 260 characters git would refuse them.
		pre = append(pre, "-c", "core.longpaths=true")
	}
	if g.Hooks != "" {
		pre = append(pre, "-c", "core.hooksPath="+g.Hooks)
	}
	if err := ctx.Err(); err != nil {
		return nil, -1, err // ended before it began: it never runs
	}
	if g.Exe == "" {
		return nil, -1, errNoGit
	}
	if g.Dir == "" {
		return nil, -1, errNoDir
	}
	if g.Groups == nil && !g.ungrouped {
		return nil, -1, errUngrouped
	}
	if g.reads != nil && !g.reads.take() {
		return nil, -1, ErrTooManyReads
	}
	most := g.Most
	if most == 0 {
		most = maxGitOutput
	}
	out := &BoundedBuffer{Most: most, Over: cancel}
	said := &TailBuffer{Most: maxGitError}
	var err error
	if g.Groups != nil {
		cmd := exec.CommandContext(context.WithoutCancel(ctx), g.Exe, append(pre, args...)...) // stopped by its group's ladder, not by ctx
		cmd.Dir, cmd.Env, cmd.Stdin = g.Dir, gitCallEnv(g), bytes.NewReader(g.stdin)
		cmd.Stdout, cmd.Stderr = out, said
		cmd.WaitDelay = time.Second
		err = g.runGrouped(ctx, cmd)
		if errors.Is(err, errGitLeft) {
			// Its output is still being copied: neither buffer is read.
			return nil, -1, &gitError{args: args, err: err}
		}
	} else {
		cmd := exec.CommandContext(ctx, g.Exe, append(pre, args...)...)
		cmd.Dir, cmd.Env, cmd.Stdin = g.Dir, gitCallEnv(g), bytes.NewReader(g.stdin)
		system.GitGroup(cmd)
		cmd.WaitDelay = time.Second // a helper that holds its output does not hold the runner
		cmd.Stdout, cmd.Stderr = out, said
		err = cmd.Run()
	}
	if err != nil {
		code := -1
		if exit, ok := errors.AsType[*exec.ExitError](err); ok && ctx.Err() == nil && !out.Full {
			code = exit.ExitCode()
		}
		if ctx.Err() != nil && !out.Full {
			err = fmt.Errorf("%w (git took longer than %s)", err, within)
		}
		kept := out.b.Bytes()
		if code < 0 {
			kept = nil
		}
		return kept, code, &gitError{args: args, err: err, said: said.String()}
	}
	if out.Full {
		return nil, -1, errors.New("git printed more than is read")
	}
	return out.b.Bytes(), 0, nil
}

// gitCallEnv builds the process environment for g, appending transient
// HTTP Basic auth via GIT_CONFIG_COUNT only for network calls carrying a token.
// It also clears credential.helper so the host's personal credential manager
// never prompts or overrides Quadit's explicit token.
func gitCallEnv(g GitCall) []string {
	env := gitEnvFor(g.Env, g.Network, g.Person)
	if g.Network && g.AuthToken != "" {
		hdr := "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+g.AuthToken))
		env = append(env,
			"GIT_CONFIG_COUNT=2",
			"GIT_CONFIG_KEY_0=http.extraHeader",
			"GIT_CONFIG_VALUE_0="+hdr,
			"GIT_CONFIG_KEY_1=credential.helper",
			"GIT_CONFIG_VALUE_1=",
		)
	}
	return env
}

// errUngrouped is a git call with no groups to be written down in: every
// git the runner runs is (a test's alone runs without, Ungrouped).
var errUngrouped = errors.New("a git call is run through the runner's groups, and none were given")

// errGitLeft is a git whose group could not be proven gone: its record
// stays, and the recovery pass quarantines what it holds.
var errGitLeft = errors.New("something git started may still run: its group could not be proven gone")

// runGrouped runs cmd through g.Groups: started held, its group written
// down, let go, waited for until ctx ends (then the Infra ladder on its
// session), and its group proven gone (both proofs) before its record is
// removed.
func (g GitCall) runGrouped(ctx context.Context, cmd *exec.Cmd) error {
	child, err := g.Groups.Start(cmd, system.GroupSpec{Kind: system.GroupGit, Owner: g.Owner, Session: true, Locks: g.Locks,
		Folders: []system.GroupFolder{{Path: g.Dir}}})
	if err != nil {
		return err
	}
	group := child.Group
	defer group.Release()
	ladders := system.DefaultLadders()
	if g.Ladders != nil {
		ladders = *g.Ladders
	}
	run := ctx.Err() // cut before its gate opens: it never runs
	if run == nil {
		run = child.Run()
	}
	if err := run; err != nil {
		group.Release()
		group.Signal(system.SigKill)
		_ = cmd.Wait()
		_ = g.Groups.Settle(child.Record)
		return err
	}
	exited := group.LeaderEnded()
	select {
	case <-exited:
	case <-ctx.Done():
	}
	gone := true
	if system.ChanOpen(exited) || group.Alive() {
		gone = ladders.Ladder(group, ladders.Infra, exited)
	}
	if !gone {
		go func() { _ = cmd.Wait() }()
		return errGitLeft
	}
	err = cmd.Wait()
	if g.Groups.Settle(child.Record) != nil {
		// What it started may still hold its hold file: stopped as the
		// group, then proven once more.
		ladders.Ladder(group, ladders.Infra, nil)
		if g.Groups.Settle(child.Record) != nil {
			return errGitLeft
		}
	}
	if err == nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	return err
}

// Line is run's output as one line: only its framing newline taken off
// (a path git prints may end in a space).
func (g GitCall) Line(ctx context.Context, args ...string) (string, error) {
	out, err := g.Run(ctx, args...)
	return framed(out), err
}

// lineOK is line, and whether git ended well with a line to give.
func (g GitCall) lineOK(ctx context.Context, args ...string) (string, bool) {
	out, err := g.Line(ctx, args...)
	return out, err == nil && out != ""
}

// OK is whether git with args ended well (a question git answers by its
// status: an ancestor, a ref that is there).
func (g GitCall) OK(ctx context.Context, args ...string) bool {
	_, err := g.Run(ctx, args...)
	return err == nil
}

// Ancestor is whether a is in b's history: git's answer, exit 0 or 1;
// any other end (a timeout, an object missing) is no answer, an error.
func (g GitCall) Ancestor(ctx context.Context, a, b string) (bool, error) {
	if a == b {
		return true, nil
	}
	_, code, err := g.RunCode(ctx, "merge-base", "--is-ancestor", a, b)
	switch {
	case err == nil:
		return true, nil
	case code == 1:
		return false, nil
	}
	return false, err
}

// HistoryOverridden is why the history git reads in the repository at
// common is not its commits' own (a grafts file: replacement refs are
// never read, GIT_NO_REPLACE_OBJECTS), "" when it is: what a merge's or
// a push's proof cannot stand on.
func HistoryOverridden(common string) string {
	_, err := os.Lstat(filepath.Join(common, "info", "grafts"))
	switch {
	case IsGone(err):
		return ""
	case err != nil:
		return "its info/grafts cannot be looked at: " + err.Error()
	}
	return "its info/grafts rewrites the history"
}

// NoHooksDir is the runner's hooks folder with no hook in it, in its
// folder dir, made when it is not there: the hooks folder of the git that
// changes a repository's refs or trees, on every system. One that holds
// anything is not used.
func NoHooksDir(dir string) (string, error) {
	path := filepath.Join(dir, "no-hooks")
	if err := os.MkdirAll(path, 0o700); err != nil {
		return "", err
	}
	if st, err := os.Lstat(path); err != nil || !st.IsDir() {
		return "", fmt.Errorf("%s is not a folder", path)
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return "", err
	}
	if len(entries) > 0 {
		return "", fmt.Errorf("%s, which must be empty, holds %s: Quadit runs no git with hooks from it", path, entries[0].Name())
	}
	return path, nil
}

// IsGone is whether err says a path is not there at all: what cannot be
// read for another reason (a disk away, no right to read) is not gone.
func IsGone(err error) bool { return errors.Is(err, fs.ErrNotExist) }

// BoundedBuffer keeps what is written up to most bytes; past it, over is
// called and the writes fail.
type BoundedBuffer struct {
	b    bytes.Buffer
	Most int
	Over func()
	Full bool
}

func (w *BoundedBuffer) Write(p []byte) (int, error) {
	if w.Full || w.b.Len()+len(p) > w.Most {
		w.Full = true
		w.Over()
		return 0, errors.New("past what is read")
	}
	return w.b.Write(p)
}

// TailBuffer keeps the last most bytes written to it.
type TailBuffer struct {
	mu   sync.Mutex
	b    []byte
	Most int
	cut  bool // bytes before the tail kept were dropped
}

func (w *TailBuffer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.b = append(w.b, p...)
	if over := len(w.b) - w.Most; over > 0 {
		w.b = append(w.b[:0], w.b[over:]...)
		w.cut = true
	}
	return len(p), nil
}

func (w *TailBuffer) String() string {
	text, _ := w.Tail()
	return text
}

// Tail is what is kept, and whether anything before it was dropped.
func (w *TailBuffer) Tail() (string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return string(w.b), w.cut
}

// GitEnv is the environment the runner's git runs in: of env, only what
// git is allowed (GitAllowed), without what would point it at another
// repository, index, object store or configuration than the folder's,
// taking no lock a program in the folder could find held, asking nothing,
// fetching nothing.
func GitEnv(env []string) []string { return gitEnvFor(env, false, false) }

// gitEnvFor is GitEnv; network keeps the person's ssh command, which a
// fetch needs to reach the remote as they do; person takes env as it is
// (the person's own git: ScriptEnv), not cut to what git is allowed. Git
// speaks English to the runner, which tells "not a repository" from other
// failures by its words.
func gitEnvFor(env []string, network, person bool) []string {
	if !person {
		env = GitAllowed(env)
	}
	out := slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		name = system.EnvName(name)
		if network && (name == "GIT_SSH" || name == "GIT_SSH_COMMAND") {
			return false
		}
		return slices.Contains(gitElsewhere, name) || strings.HasPrefix(name, "GIT_CONFIG")
	})
	out = slices.DeleteFunc(out, func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains([]string{"LC_ALL", "LANGUAGE", "LC_MESSAGES"}, system.EnvName(name))
	})
	// Replacement refs never stand in for a commit (§16 #13): a merge's
	// evidence, a push's range and a recovery's proof read the commits.
	out = append(out, "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "SSH_ASKPASS=", "LC_MESSAGES=C", "GIT_NO_REPLACE_OBJECTS=1")
	if !network {
		out = append(out, "GIT_NO_LAZY_FETCH=1")
	}
	return out
}

// gitElsewhere are the variables that point git at another repository,
// index or object store than the folder's, or that GitEnv sets.
var gitElsewhere = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
	"GIT_COMMON_DIR", "GIT_NAMESPACE", "GIT_PREFIX", "GIT_OPTIONAL_LOCKS", "GIT_TERMINAL_PROMPT", "GIT_ASKPASS", "SSH_ASKPASS", "GIT_NO_LAZY_FETCH",
	"GIT_EXTERNAL_DIFF", "GIT_DIFF_OPTS", "GIT_SSH", "GIT_SSH_COMMAND", "GIT_NO_REPLACE_OBJECTS", "GIT_REPLACE_REF_BASE", "GIT_GRAFT_FILE"}

// gitRepoVars point a program's git at another repository, index or
// object store than its folder's, or carry configuration a git command
// line gave (git -c): no program the runner starts inherits them, in
// either mode. The person's own configuration files stay theirs.
var gitRepoVars = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
	"GIT_COMMON_DIR", "GIT_NAMESPACE", "GIT_PREFIX", "GIT_CONFIG", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT"}

// GitRepoVar is whether the variable name (EnvName) is one of gitRepoVars.
func GitRepoVar(name string) bool {
	return slices.Contains(gitRepoVars, name) || strings.HasPrefix(name, "GIT_CONFIG_KEY_") || strings.HasPrefix(name, "GIT_CONFIG_VALUE_")
}

// gitLeast is the oldest git the worktrees are made with: 2.20 makes a
// worktree again at the path of one registered and missing (`worktree add
// -f`) without registering the path twice, and 2.29 fetches without
// writing FETCH_HEAD.
var gitLeast = [2]int{2, 29}

var gitVersionForm = regexp.MustCompile(`^git version (\d+)\.(\d+)`)

// ErrOldGit is a git older than gitLeast, or none: no worktree is made
// with it.
var ErrOldGit = fmt.Errorf("worktrees need git %d.%d or later", gitLeast[0], gitLeast[1])

// GitVersionOK says whether what `git version` printed is gitLeast or
// later.
func GitVersionOK(v string) error {
	m := gitVersionForm.FindStringSubmatch(v)
	if m == nil {
		return fmt.Errorf("%w: %q is not a version git gives", ErrOldGit, v)
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	if major < gitLeast[0] || major == gitLeast[0] && minor < gitLeast[1] {
		return fmt.Errorf("%w: this computer has %s", ErrOldGit, strings.TrimPrefix(v, "git version "))
	}
	return nil
}
