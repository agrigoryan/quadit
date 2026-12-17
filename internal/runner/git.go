// Git, as the runner runs it itself: one hardened way for the files scan,
// the worktrees and the commands that add a folder. What an agent runs is
// its own business and runs as usual.

package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The bounds of a git command: its time (a folder git is slow in has
// nothing told, nothing worse), what it may print, and what is kept of
// what it says went wrong.
const (
	gitWithin    = 30 * time.Second
	maxGitOutput = 16 << 20
	maxGitError  = 4 << 10
)

// gitCall is how one git command runs: in dir, with the program's
// environment made safe (gitEnv). hooksOff keeps the person's hooks from
// running (a worktree made, a branch checked out); network keeps what
// reaching a remote needs (the person's ssh command) for a fetch.
type gitCall struct {
	dir      string
	env      []string
	hooksOff bool
	network  bool
	within   time.Duration // 0: gitWithin
}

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
	return fmt.Sprintf("git %s: %s", e.args[0], oneLine(said, 300))
}

func (e *gitError) Unwrap() error { return e.err }

// run runs git with args, nothing on its standard input, and gives what it
// printed: an error past maxGitOutput, past its time, or once ctx ends.
//
// What is turned off keeps git from hanging or asking (a file system
// monitor, a diff or text conversion helper, a password prompt, a lock,
// a hook): hardening, not a sandbox. The program runs in the same folders
// as the same person, with the same rights.
func (g gitCall) run(ctx context.Context, args ...string) ([]byte, error) {
	within := g.within
	if within == 0 {
		within = gitWithin
	}
	ctx, cancel := context.WithTimeout(ctx, within)
	defer cancel()
	pre := []string{"-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false"}
	if g.hooksOff {
		pre = append(pre, "-c", "core.hooksPath="+noHooks)
	}
	cmd := exec.CommandContext(ctx, "git", append(pre, args...)...)
	cmd.Dir, cmd.Env, cmd.Stdin = g.dir, gitEnvFor(g.env, g.network), strings.NewReader("")
	cmd.WaitDelay = time.Second // a helper that holds its output does not hold the runner
	out := &boundedBuffer{most: maxGitOutput, over: cancel}
	said := &tailBuffer{most: maxGitError}
	cmd.Stdout, cmd.Stderr = out, said
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil && !out.full {
			err = fmt.Errorf("%w (git took longer than %s)", err, within)
		}
		return nil, &gitError{args: args, err: err, said: said.String()}
	}
	if out.full {
		return nil, errors.New("git printed more than is read")
	}
	return out.b.Bytes(), nil
}

// line is run's output as one trimmed line.
func (g gitCall) line(ctx context.Context, args ...string) (string, error) {
	out, err := g.run(ctx, args...)
	return strings.TrimSpace(string(out)), err
}

// ok is whether git with args ended well (a question git answers by its
// status: an ancestor, a ref that is there).
func (g gitCall) ok(ctx context.Context, args ...string) bool {
	_, err := g.run(ctx, args...)
	return err == nil
}

// noHooks is a hooks folder with no hook in it, on every system.
const noHooks = "/dev/null"

// boundedBuffer keeps what is written up to most bytes; past it, over is
// called and the writes fail.
type boundedBuffer struct {
	b    bytes.Buffer
	most int
	over func()
	full bool
}

func (w *boundedBuffer) Write(p []byte) (int, error) {
	if w.full || w.b.Len()+len(p) > w.most {
		w.full = true
		w.over()
		return 0, errors.New("past what is read")
	}
	return w.b.Write(p)
}

// tailBuffer keeps the last most bytes written to it.
type tailBuffer struct {
	mu   sync.Mutex
	b    []byte
	most int
}

func (w *tailBuffer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.b = append(w.b, p...)
	if over := len(w.b) - w.most; over > 0 {
		w.b = append(w.b[:0], w.b[over:]...)
	}
	return len(p), nil
}

func (w *tailBuffer) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return string(w.b)
}

// gitEnv is the environment git runs in: the program's, without what
// would point git at another repository, index, object store or
// configuration than the folder's, taking no lock a program in the folder
// could find held, asking nothing, fetching nothing.
func gitEnv(env []string) []string { return gitEnvFor(env, false) }

// gitEnvFor is gitEnv; network keeps the person's ssh command, which a
// fetch needs to reach the remote as they do.
func gitEnvFor(env []string, network bool) []string {
	out := slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		if network && (name == "GIT_SSH" || name == "GIT_SSH_COMMAND") {
			return false
		}
		return slices.Contains(gitElsewhere, name) || strings.HasPrefix(name, "GIT_CONFIG")
	})
	out = append(out, "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "SSH_ASKPASS=")
	if !network {
		out = append(out, "GIT_NO_LAZY_FETCH=1")
	}
	return out
}

// gitElsewhere are the variables that point git at another repository,
// index or object store than the folder's, or that gitEnv sets.
var gitElsewhere = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
	"GIT_COMMON_DIR", "GIT_NAMESPACE", "GIT_PREFIX", "GIT_OPTIONAL_LOCKS", "GIT_TERMINAL_PROMPT", "GIT_ASKPASS", "SSH_ASKPASS", "GIT_NO_LAZY_FETCH",
	"GIT_EXTERNAL_DIFF", "GIT_DIFF_OPTS", "GIT_SSH", "GIT_SSH_COMMAND"}

// gitLeast is the oldest git the worktrees are made with: 2.17 has
// `git worktree add --lock` and `git worktree remove`.
var gitLeast = [2]int{2, 17}

var gitVersionForm = regexp.MustCompile(`^git version (\d+)\.(\d+)`)

// ErrOldGit is a git older than gitLeast, or none: no worktree is made
// with it.
var ErrOldGit = fmt.Errorf("worktrees need git %d.%d or later", gitLeast[0], gitLeast[1])

// checkGit says whether the git on PATH is new enough for worktrees.
func checkGit(ctx context.Context, env []string) error {
	v, err := gitCall{env: env}.line(ctx, "version")
	if err != nil {
		return fmt.Errorf("%w: git could not be run (%w)", ErrOldGit, err)
	}
	return gitVersionOK(v)
}

// gitVersionOK says whether what `git version` printed is gitLeast or
// later.
func gitVersionOK(v string) error {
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
