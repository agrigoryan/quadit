// The runner commands (quadit runner …): this computer set up to run the
// agents a person gives work, its folders, and serving it. The runner
// itself is internal/runner; these commands read what was typed, ask the
// person's login for what only a person may do (adding, pausing and
// removing the computer), and keep the computer's setup.

package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"unicode/utf8"

	"github.com/agrigoryan/quadit/internal/auth"
	agentrunner "github.com/agrigoryan/quadit/internal/runner"
)

// Version is this quadit's version, which the computer registers with;
// main sets it.
var Version = "dev"

// runnerFolderRules are the rules a folder quadit runner add takes is
// checked by: this computer's. A test's folders, made in the system's
// temporary folder, take rules of the test's own.
var runnerFolderRules = systemFolderRules

// programPaths are where the agent programs are, by name; nil: on the
// PATH. Tests give their own, so that no test ever starts the person's.
var programPaths map[string]string

// The runner commands' exit codes past 0 (done) and 1 (anything else),
// stable: the desktop app reads them.
const (
	exitAnotherServes = 3 // another runner serves this computer already
	exitWorktreeHolds = 3 // worktree remove: it holds what exists nowhere else, removed only with --discard
	exitComputerGone  = 4 // the computer is no longer set up on the server (removed, or its token replaced)
	exitNotReached    = 5 // forget: the server not reached, or its answer not read; nothing was removed
)

// runnerLimits are what a person must know before tying a folder: said
// in the help and when this computer is set up.
const runnerLimits = `  An agent works in its folder with your own rights (there is no sandbox yet), so tie only
  folders you trust. A process that detaches itself from the program can outlive a stop, and
  a program that closes the files it was given can release its folder early.`

const runnerUsage = `usage: quadit runner [--computer ID] COMMAND
  --computer ID           act only if this computer is set up as computer ID (never set it up)
  serve [--name NAME] [--stop-on-stdin-close]
                          serve this computer: run the agents given work by you, until stopped
  join SERVER --workspace SLUG
                          set this computer up as one made for it there: {"computer", "name", "token"} on standard input
  add PROJECT FOLDER [--mode worktree|in_place] [--base BRANCH] [--merge auto|ask] [--push after_merge|never]
                          the folder an agent works in for a project's tasks: in a git repository,
                          each task in a worktree of its own made from BRANCH (origin's default);
                          elsewhere, or with --mode in_place, in the folder itself, one run at a time.
                          In worktree mode a chat's agent merges a finished task's branch into
                          BRANCH in your checkout without asking (--merge ask: once you approve),
                          then pushes BRANCH to origin (--push never: you push). Added again at
                          the same path, a flag left out keeps what the folder has (--base= is
                          origin's default again)
  merge KEY [--ask]       inside a chat's run in the main checkout only: merge the task's work into
                          the base and push it as the folder says, or (--ask) ask the person first
  remove PROJECT          no folder for that project any more
  worktrees               the tasks' worktrees on this computer: branch, state and size
  worktree remove TASK [--discard]
                          remove a task's worktree and branch (TASK: its key or id); --discard
                          loses what exists only there, refused without it (exit 3)
  status [--json [--probe]]
                          this computer, its folders, the programs found and the runs open
  pause | resume          stop taking new runs, and take them again
  clear RUN [CLAIM]       drop the files of a run left closed, once you looked at it
  forget [--force] [--local]
                          remove this computer from Quadit (with its own token) and from here`

// runnerDir is the folder the computer's setup and runs are kept in,
// beside the person's login.
func runnerDir() (string, error) {
	// The runner's state is the same wherever a command runs: never read
	// against the folder it runs in.
	if p := os.Getenv("QUADIT_CONFIG"); p != "" && !filepath.IsAbs(p) {
		return "", fmt.Errorf("QUADIT_CONFIG is %s, not an absolute path: quadit runner keeps its state only beside an absolute one", p)
	}
	base, err := configPath()
	if err == nil && !filepath.IsAbs(base) {
		err = fmt.Errorf("the folder for Quadit's settings (%s) is not an absolute path", base)
	}
	return filepath.Join(filepath.Dir(base), "runner"), err
}

// runnerCmd runs quadit runner ….
func runnerCmd(ctx context.Context, args []string, sw switches, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, runnerUsage)
		return 2
	}
	dir, err := runnerDir()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	rc := &runnerCommand{ctx: ctx, dir: dir, sw: sw, in: stdin, out: stdout}
	// --computer ID before the command: the computer it is for.
	if expect, more, ok := computerArg(args); ok {
		rc.expect, args = expect, more
	} else if len(args) > 0 && strings.HasPrefix(args[0], "--computer") {
		fmt.Fprintln(stderr, runnerUsage)
		return 2
	}
	if len(args) == 0 || rc.expect != "" && args[0] == "join" {
		fmt.Fprintln(stderr, runnerUsage) // join makes a setup: it is for no computer yet
		return 2
	}
	if sw.dry && args[0] != "status" {
		// Each of them changes something: none pretends to try.
		fmt.Fprintf(stderr, "quadit runner %s does not take --dry-run: it changes this computer's setup or what the server holds of it\n", args[0])
		return 2
	}
	cmd, rest := args[0], args[1:]
	opts, serveOK := serveOptions(rest)
	server, slug, joinOK := joinArgs(rest, sw)
	adding, addOK := addArgs(rest)
	switch {
	case cmd == "serve" && serveOK:
		err = rc.serve(ctx, opts)
	case cmd == "join" && joinOK:
		err = rc.join(server, slug)
	case cmd == "add" && addOK:
		err = rc.add(adding)
	case cmd == "worktrees" && len(rest) == 0:
		err = rc.worktrees()
	case cmd == "worktree" && len(rest) >= 2 && rest[0] == "remove" && (len(rest) == 2 || len(rest) == 3 && rest[2] == "--discard"):
		err = rc.removeWorktree(rest[1], len(rest) == 3)
	case cmd == "remove" && len(rest) == 1:
		err = rc.remove(rest[0])
	case cmd == "status" && sw.json && (len(rest) == 0 || len(rest) == 1 && rest[0] == "--probe"):
		err = rc.statusJSON(len(rest) == 1)
	case cmd == "status" && len(rest) == 0:
		err = rc.status()
	case (cmd == "pause" || cmd == "resume") && len(rest) == 0:
		err = rc.pause(cmd == "pause")
	case cmd == "clear" && (len(rest) == 1 || len(rest) == 2):
		claim := ""
		if len(rest) == 2 {
			claim = rest[1]
		}
		err = rc.clear(rest[0], claim)
	case cmd == "forget" && forgetOK(rest):
		err = rc.forget(slices.Contains(rest, "--force"), slices.Contains(rest, "--local"))
	default:
		fmt.Fprintln(stderr, runnerUsage)
		return 2
	}
	switch {
	case errors.Is(err, agentrunner.ErrAnotherServes):
		fmt.Fprintln(stderr, "another quadit runner serves this computer already; stop it first (quadit runner status says so)")
		return exitAnotherServes
	case cmd == "worktree" && errors.Is(err, agentrunner.ErrWorktreeHolds):
		fmt.Fprintln(stderr, err)
		return exitWorktreeHolds
	case cmd == "forget" && errors.Is(err, errNotReached):
		fmt.Fprintln(stderr, err)
		return exitNotReached
	case cmd == "serve" && (errors.Is(err, agentrunner.ErrComputerGone) || errors.Is(err, agentrunner.ErrNotThatComputer)):
		fmt.Fprintln(stderr, err)
		return exitComputerGone
	case err != nil:
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

// runnerCommand is one runner command as it runs.
type runnerCommand struct {
	ctx context.Context
	dir string
	sw  switches
	in  io.Reader // what serve --stop-on-stdin-close reads to its end
	out io.Writer
	// login is the person's own client, opened when needed (person).
	login *Client
	// expect is the computer the command is for (--computer ID): any other
	// setup, or none, is ErrNotThatComputer, and none is ever made.
	expect string
}

// setup is the computer's setup; errNotSetUp when there is none.
func (rc *runnerCommand) setup() (agentrunner.Setup, error) {
	s, err := agentrunner.ReadSetup(rc.dir)
	if errors.Is(err, fs.ErrNotExist) {
		err = errNotSetUp
	}
	// The computer the command is for (--computer): read where the
	// command reads its setup, under its lock when it takes it, and never
	// made when it is not there.
	switch {
	case rc.expect == "":
	case errors.Is(err, errNotSetUp):
		return s, fmt.Errorf("%w (computer %s): it is not set up at all; nothing was done", agentrunner.ErrNotThatComputer, rc.expect)
	case (err == nil || errors.Is(err, agentrunner.ErrIncompleteSetup)) && s.Computer != rc.expect:
		return s, fmt.Errorf("%w (computer %s): it is set up as %s (%s); nothing was done", agentrunner.ErrNotThatComputer, rc.expect, cmp.Or(s.Name, "another"), cmp.Or(s.Computer, "no id"))
	}
	return s, err
}

var errNotSetUp = errors.New("this computer is not set up to run agents: quadit runner add PROJECT FOLDER, or quadit runner serve, sets it up")

// personFor is the person's own login for the computer of setup s: of
// its very server (the same origin) and its workspace, or none. A login of
// another install that happens to name a workspace alike never acts for
// this computer.
func (rc *runnerCommand) personFor(s agentrunner.Setup) (*Client, error) {
	c, err := rc.person(s.Workspace.ID)
	if err != nil {
		return nil, err
	}
	login, lerr := url.Parse(c.URL)
	setup, serr := url.Parse(s.Server)
	if lerr != nil || serr != nil || !sameServer(login, setup) {
		return nil, fmt.Errorf("your login is for %s, and this computer is set up on %s: log in there (quadit login %s TOKEN)", serverHost(c.URL), serverHost(s.Server), s.Server)
	}
	ws, err := c.workspace(rc.ctx)
	if err != nil {
		return nil, err
	}
	if ws.ID != s.Workspace.ID {
		return nil, fmt.Errorf("your login is for %s, and this computer is set up in %s: log in to %s", ws.Name, s.Workspace.Name, s.Workspace.Name)
	}
	return c, nil
}

// person is the person's own login, in the computer's workspace once it
// is set up (else in the one the command works in).
func (rc *runnerCommand) person(workspace string) (*Client, error) {
	if rc.login != nil {
		return rc.login, nil
	}
	c, _, err := openLogin(rc.ctx, cmp.Or(workspace, namedWorkspace(rc.sw)))
	if err != nil {
		return nil, err
	}
	rc.login = c
	return c, nil
}

// ensureSetup is the computer's setup, made when there is none: the
// person's login adds the computer (POST /runners) and its token is kept
// here, then the computer registers, binding it to this machine.
func (rc *runnerCommand) ensureSetup(name string) (agentrunner.Setup, error) {
	held, err := agentrunner.HoldSetupUntil(rc.ctx, rc.dir)
	if err != nil {
		return agentrunner.Setup{}, err
	}
	defer held.Close()
	return rc.makeSetup(name)
}

// makeSetup is ensureSetup with the setup's lock held already.
func (rc *runnerCommand) makeSetup(name string) (agentrunner.Setup, error) {
	s, err := rc.setup()
	if !errors.Is(err, errNotSetUp) {
		return s, err
	}
	c, err := rc.person("")
	if err != nil {
		return s, err
	}
	ws, err := c.workspace(rc.ctx)
	if err == nil && ws.ID == "" {
		err = errNoWorkspaceID
	}
	if err != nil {
		return s, fmt.Errorf("cannot tell which workspace your login is in: %w", err)
	}
	if name == "" {
		name = computerName()
	}
	var made struct {
		Runner struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"runner"`
		Token string `json:"token"`
	}
	if err := c.sendJSON(rc.ctx, http.MethodPost, "/runners", map[string]string{"name": name}, &made); err != nil {
		return s, fmt.Errorf("cannot add this computer to %s: %w", ws.Name, err)
	}
	s = agentrunner.Setup{Server: c.URL, Workspace: agentrunner.SetupWorkspace{ID: ws.ID, Slug: ws.Slug, Name: ws.Name},
		Computer: made.Runner.ID, Name: made.Runner.Name, MachineID: agentrunner.NewMachineID(), Token: made.Token}
	if err := agentrunner.WriteSetup(rc.dir, s); err != nil {
		return s, fmt.Errorf("this computer was added to %s, but its setup could not be written (%w): remove it there, then try again", ws.Name, err)
	}
	fmt.Fprintf(rc.out, "this computer is now %s in %s\n%s\n", s.Name, ws.Name, runnerLimits)
	reg := agentrunner.Registration{MachineID: s.MachineID, Version: Version, Programs: agentrunner.FindPrograms(rc.ctx, agentrunner.Config{Quadit: executable(), Programs: programPaths, PassEnv: passEnv()})}
	if _, err := rc.computer(s).Register(rc.ctx, reg); err != nil {
		fmt.Fprintf(rc.out, "it registers when it serves (%v)\n", err)
	}
	return s, nil
}

// computer is the Server the computer's own token calls.
func (rc *runnerCommand) computer(s agentrunner.Setup) agentrunner.Server {
	return agentrunner.NewHTTPServer(s.Server, s.Token, &http.Client{CheckRedirect: onlyToTheSameServer})
}

// computerName is the name a computer gets when none is given: its host
// name, without .local, cut to what the server takes.
func computerName() string {
	name, err := os.Hostname()
	name = strings.TrimSuffix(strings.TrimSpace(name), ".local")
	if err != nil || name == "" {
		return "My computer"
	}
	for utf8.RuneCountInString(name) > 64 {
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	return name
}

// passEnv are the variables of the runner's environment its programs get
// beyond those it passes on its own: QUADIT_RUNNER_PASS_ENV, names (or
// NAME* for every one starting so) between commas, such as the variable a
// Codex provider of the person's own reads its key from (its env_key).
func passEnv() []string {
	var out []string
	for name := range strings.SplitSeq(os.Getenv("QUADIT_RUNNER_PASS_ENV"), ",") {
		if name = strings.TrimSpace(name); name != "" {
			out = append(out, name)
		}
	}
	return out
}

// executable is this quadit binary, put first on the programs' PATH.
func executable() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if target, err := filepath.EvalSymlinks(exe); err == nil {
		return target
	}
	return exe
}

// serveOpts are what quadit runner serve was given.
type serveOpts struct {
	name string
	// stopOnStdinClose stops serving, as SIGTERM does, once standard
	// input reaches its end: how the desktop app stops the runner it
	// started, on every system, and how the runner never outlives it.
	// Without it standard input is never read.
	stopOnStdinClose bool
}

// serveOptions reads serve's arguments: --name NAME and
// --stop-on-stdin-close, each at most once, in any order.
func serveOptions(args []string) (serveOpts, bool) {
	var o serveOpts
	named := false
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--name" && i+1 < len(args) && !named && !strings.HasPrefix(args[i+1], "--"):
			// A flag after --name is a name left out, never the name.
			o.name, named = args[i+1], true
			i++
		case args[i] == "--stop-on-stdin-close" && !o.stopOnStdinClose:
			o.stopOnStdinClose = true
		default:
			return o, false
		}
	}
	return o, true
}

// untilEnd is ctx, ended too once in reaches its end or cannot be read
// (whoever started serve is gone): the stop SIGTERM makes, the signals
// still heard meanwhile.
func untilEnd(ctx context.Context, in io.Reader) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		_, _ = io.Copy(io.Discard, in)
		cancel()
	}()
	return ctx, cancel
}

// dropOnFail writes to w until a write fails, and drops everything after.
type dropOnFail struct {
	mu     sync.Mutex
	w      io.Writer
	failed bool
}

func (d *dropOnFail) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.failed {
		if _, err := d.w.Write(p); err != nil {
			d.failed = true
		}
	}
	return len(p), nil
}

// serve serves the computer until SIGINT or SIGTERM (or, when asked, the
// end of standard input), setting it up first when it is not.
func (rc *runnerCommand) serve(ctx context.Context, opts serveOpts) error {
	if opts.stopOnStdinClose {
		// Whoever holds standard input holds standard output and error
		// too, and dies with them: what the runner prints then must never
		// end it before it stopped its programs and wrote their ends (its
		// run logs keep what it says). A write to a broken pipe fails
		// instead of killing the process, and the output is dropped from
		// then on.
		signal.Ignore(syscall.SIGPIPE)
		rc.out = &dropOnFail{w: rc.out}
	}
	// The stop is listened for from the start: one asked while the
	// computer is being set up (the person's login read, the computer made
	// and registered) ends that too.
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	if opts.stopOnStdinClose {
		var closed context.CancelFunc
		ctx, closed = untilEnd(ctx, rc.in)
		defer closed()
	}
	rc.ctx = ctx
	if _, err := rc.ensureSetup(opts.name); err != nil {
		if ctx.Err() != nil {
			return nil // stopped while it was set up: nothing to finish
		}
		return err
	}
	// The login is the setup's that Serve reads under its lock: never an
	// older one read here.
	err := agentrunner.Serve(ctx, agentrunner.Config{Dir: rc.dir, Connect: rc.computer, Name: opts.name, Computer: rc.expect, Version: Version, Quadit: executable(), Out: rc.out, Programs: programPaths, PassEnv: passEnv()})
	if errors.Is(err, agentrunner.ErrComputerGone) {
		return fmt.Errorf("%w\nthis computer is no longer set up on the server: quadit runner forget, then quadit runner serve sets it up again", err)
	}
	return err
}

// adding is what quadit runner add was asked: the project, the folder,
// and the mode and base when given.
type adding struct {
	project, folder, mode, base, merge, push string
	// baseSet is whether --base was given: --base= asks for origin's
	// default again, where a base not given is kept.
	baseSet bool
}

// addArgs reads add's arguments: PROJECT FOLDER, then --mode, --base,
// --merge and --push, each at most once; only --base may be empty.
func addArgs(args []string) (adding, bool) {
	var a adding
	var plain []string
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		name, value, eq := strings.Cut(args[i], "=")
		target := map[string]*string{"--mode": &a.mode, "--base": &a.base, "--merge": &a.merge, "--push": &a.push}[name]
		if target == nil {
			plain = append(plain, args[i])
			continue
		}
		if !eq {
			if i+1 == len(args) {
				return a, false
			}
			i++
			value = args[i]
		}
		if seen[name] || value == "" && name != "--base" {
			return a, false
		}
		seen[name], *target = true, value
	}
	a.baseSet = seen["--base"]
	if len(plain) != 2 || a.mode != "" && a.mode != agentrunner.ModeWorktree && a.mode != agentrunner.ModeInPlace ||
		a.merge != "" && a.merge != agentrunner.MergeAuto && a.merge != agentrunner.MergeAsk ||
		a.push != "" && a.push != agentrunner.PushAfterMerge && a.push != agentrunner.PushNever {
		return a, false
	}
	a.project, a.folder = plain[0], plain[1]
	return a, true
}

// add sets the folder of a project, setting the computer up first when it
// is not.
func (rc *runnerCommand) add(a adding) error {
	rules, err := runnerFolderRules()
	if err != nil {
		return err
	}
	return rc.addWith(rules, a)
}

func (rc *runnerCommand) addWith(rules folderRules, a adding) error {
	project, folder := a.project, a.folder
	if abs, err := filepath.Abs(expandHome(folder, rules.home)); err == nil {
		folder = abs
	}
	canon, label, identity, err := rules.approve(folder)
	if err != nil {
		return errors.New(strings.Replace(err.Error(), "folder= must be", "the folder must be", 1))
	}
	a, kept := rc.keeping(a, canon)
	place, err := rc.placeOf(a, canon, label)
	if err != nil {
		return err
	}
	held, err := agentrunner.HoldSetup(rc.dir)
	if err != nil {
		return err
	}
	defer held.Close()
	s, err := rc.makeSetup("")
	if err != nil {
		return err
	}
	if err := rc.apart(s, project, "", canon, label, identity, place); err != nil {
		return err
	}
	told := agentrunner.LocalFolder{Label: label, Mode: place.mode, Base: a.base, Merge: a.merge, Push: a.push}
	// The project's folder changed in place is written here first: what a
	// run here does is what this computer holds, whatever the server was
	// told (C8b).
	changed := false
	if i := sameFolder(s, project, canon); i >= 0 && s.Folders[i].Identity == identity {
		f := &s.Folders[i]
		f.Label, f.Mode, f.Base, f.Repo, f.Sub, f.Merge, f.Push = label, place.mode, a.base, place.repo.Root, place.repo.Sub, a.merge, a.push
		if err := agentrunner.WriteSetup(rc.dir, s); err != nil {
			return err
		}
		changed = true
	}
	f, err := rc.computer(s).SetFolder(rc.ctx, project, told.Spec())
	if err != nil && changed {
		return fmt.Errorf("the folder of %s is changed on this computer, but the server could not be told (%w): quadit runner serve tells it", project, err)
	}
	if err != nil {
		return fmt.Errorf("cannot set the folder of %s: %w", project, err)
	}
	if f.ProjectID == "" {
		return fmt.Errorf("the server did not say which project %s is", project)
	}
	key := cmp.Or(f.ProjectKey, strings.ToUpper(project))
	// The project's own folder is the one of its id: a key this computer
	// knows may name another project since.
	if err := rc.apart(s, "", f.ProjectID, canon, label, identity, place); err != nil {
		return fmt.Errorf("%w. The server has %s for %s already: its runs fail to start until this computer agrees", err, label, key)
	}
	// The folder kept is the one the rules approved: looked at once more
	// before it is saved.
	if now, err := fileIdentity(canon); err != nil || now != identity {
		return fmt.Errorf("%s changed while it was added (moved or replaced): nothing was saved here; add it again", label)
	}
	s.Folders = slices.DeleteFunc(s.Folders, func(l agentrunner.LocalFolder) bool { return l.ProjectID == f.ProjectID })
	s.Folders = append(s.Folders, agentrunner.LocalFolder{ProjectID: f.ProjectID, Project: key, Path: canon, Label: label, Identity: identity,
		Mode: place.mode, Base: a.base, Repo: place.repo.Root, Sub: place.repo.Sub, Merge: a.merge, Push: a.push})
	if err := agentrunner.WriteSetup(rc.dir, s); err != nil {
		return err
	}
	switch {
	case place.mode == agentrunner.ModeWorktree:
		from := "origin's default branch (or, with no remote, the branch the checkout is on)"
		if a.base != "" {
			from = a.base
		}
		fmt.Fprintf(rc.out, "agents work on %s's tasks from %s on this computer, each task in a worktree of its own made from %s; %s%s\n", key, label, from, settingsWords(told), kept.words(told))
	case kept.mode:
		fmt.Fprintf(rc.out, "agents work on %s's tasks in %s on this computer, one run at a time (in place kept as it was: --mode worktree changes it)\n", key, label)
	case place.why != "":
		fmt.Fprintf(rc.out, "agents work on %s's tasks in %s on this computer, one run at a time (%s)\n", key, label, place.why)
	default:
		fmt.Fprintf(rc.out, "agents work on %s's tasks in %s on this computer, one run at a time\n", key, label)
	}
	return nil
}

// sameFolder is the index of the project's folder at path in the setup,
// -1 when it has none there.
func sameFolder(s agentrunner.Setup, project, path string) int {
	return slices.IndexFunc(s.Folders, func(f agentrunner.LocalFolder) bool {
		return (strings.EqualFold(f.Project, project) || f.ProjectID == project) && samePath(f.Path, path)
	})
}

// keptSettings are what an add kept of the folder it changes, as it was:
// what was not asked again.
type keptSettings struct {
	mode, base, merge, push bool
}

// keeping is the add with what it does not ask kept as the folder has it,
// when the project's folder is that same folder already: its mode (unless
// a worktree flag is given), base, merge and push, so a flag left out
// never turns pushing on again. A new folder, or one at another path,
// takes the defaults.
func (rc *runnerCommand) keeping(a adding, canon string) (adding, keptSettings) {
	var k keptSettings
	s, err := agentrunner.ReadSetup(rc.dir)
	if err != nil {
		return a, k
	}
	i := sameFolder(s, a.project, canon)
	if i < 0 {
		return a, k
	}
	// A worktree flag given asks for worktree mode, as on a new folder.
	was := s.Folders[i]
	a.baseSet = a.baseSet || a.base != ""
	if a.mode == "" && !a.baseSet && a.merge == "" && a.push == "" {
		a.mode, k.mode = cmp.Or(was.Mode, agentrunner.ModeInPlace), true
	}
	if a.mode == agentrunner.ModeInPlace {
		return a, k
	}
	if !a.baseSet && was.Base != "" {
		a.base, k.base = was.Base, true
	}
	// Kept only from a folder of worktree mode: one in place had none.
	if cmp.Or(was.Mode, agentrunner.ModeInPlace) == agentrunner.ModeWorktree {
		if a.merge == "" {
			a.merge, k.merge = was.Merge, true
		}
		if a.push == "" {
			a.push, k.push = was.Push, true
		}
	}
	return a, k
}

// words say what an add kept, after the folder's settings: "" when it
// kept nothing a person would not see.
func (k keptSettings) words(f agentrunner.LocalFolder) string {
	spec := f.Spec()
	merge := "merges without asking"
	if spec.Merge == agentrunner.MergeAsk {
		merge = "asks first"
	}
	push := "pushes after"
	if spec.Push == agentrunner.PushNever {
		push = "never pushes"
	}
	var out string
	switch {
	case k.merge && k.push:
		out = "; merging and pushing kept as they were: " + merge + ", " + push
	case k.merge:
		out = "; merging kept as it was: " + merge
	case k.push:
		out = "; pushing kept as it was: " + push
	}
	if k.base {
		out += "; the base " + f.Base + " kept as it was (--base= for origin's default)"
	}
	return out
}

// settingsWords say how a chat merges and pushes in a folder of worktree
// mode (C8b).
func settingsWords(f agentrunner.LocalFolder) string {
	spec := f.Spec()
	words := "a chat's agent merges a finished task's branch into the base in your checkout without asking"
	if spec.Merge == agentrunner.MergeAsk {
		words = "a chat's agent merges a task's branch into the base in your checkout once you approve it"
	}
	if spec.Push == agentrunner.PushNever {
		return words + " and never pushes (--merge, --push change it)"
	}
	return words + ", then pushes the base to origin (--merge, --push change it)"
}

// folderPlace is how a folder added is worked in: its mode, its
// repository in worktree mode, and why it is in place when that was not
// asked.
type folderPlace struct {
	mode string
	repo agentrunner.RepoFolder
	why  string
}

// placeOf decides a folder's mode (W1): worktree when it is in a git
// repository with a commit, is in that commit and git makes worktrees,
// unless in place is asked; worktree asked of any other folder is
// refused, with why.
func (rc *runnerCommand) placeOf(a adding, canon, label string) (folderPlace, error) {
	if a.mode == agentrunner.ModeInPlace {
		if a.base != "" {
			return folderPlace{}, errors.New("--base is for worktree mode: a folder in place works on what it has checked out")
		}
		if err := agentrunner.CheckFolderSettings(a.mode, a.merge, a.push); err != nil {
			return folderPlace{}, err
		}
		return folderPlace{mode: agentrunner.ModeInPlace}, nil
	}
	asked := a.mode == agentrunner.ModeWorktree || a.base != "" || a.merge != "" || a.push != ""
	repo, err := agentrunner.FolderRepo(rc.ctx, canon)
	switch {
	case errors.Is(err, agentrunner.ErrNoRepository) && !asked:
		return folderPlace{mode: agentrunner.ModeInPlace}, nil
	case err != nil && !errors.Is(err, agentrunner.ErrNoRepository):
		// Only git saying it is no repository works in place: what else
		// went wrong is said, and nothing is added.
		return folderPlace{}, fmt.Errorf("git could not look at %s (%w): nothing was added; quadit runner add %s %s --mode in_place adds it to work in place", label, err, a.project, a.folder)
	}
	if err == nil && !repo.Committed {
		// A worktree made from the commit would not hold it: never a
		// folder for worktrees.
		if asked {
			return folderPlace{}, fmt.Errorf("%s cannot work in worktrees: it is not in the repository's commit (ignored or not committed yet), so no worktree made from it holds it; nothing was added. Commit it, or add it with --mode in_place", label)
		}
		return folderPlace{mode: agentrunner.ModeInPlace, why: "it is not in the repository's commit (ignored or not committed yet): agents work in the folder itself"}, nil
	}
	if err == nil {
		err = agentrunner.CheckGit(rc.ctx)
	}
	if err == nil && a.base != "" {
		err = agentrunner.CheckBase(rc.ctx, repo.Root, a.base)
	}
	switch {
	case err == nil:
		return folderPlace{mode: agentrunner.ModeWorktree, repo: repo}, nil
	case asked:
		return folderPlace{}, fmt.Errorf("%s cannot work in worktrees: %w", label, err)
	}
	return folderPlace{mode: agentrunner.ModeInPlace, why: err.Error()}, nil
}

// apart refuses a folder that is, holds or lies inside another folder of
// this computer, or the runner's own, or one repository through two
// folders of worktree mode, or whose checkout holds the runner's own
// folder, where its worktrees would be made (W2). The project's own
// folder, replaced, is no other: by its key (project) before the server
// said its id, by its id (projectID) after.
func (rc *runnerCommand) apart(s agentrunner.Setup, project, projectID, canon, label, identity string, place folderPlace) error {
	up := identitiesUp(canon)
	ownUp := identitiesUp(realDir(rc.dir))
	if own, err := fileIdentity(rc.dir); err == nil && (slices.Contains(up, own) || slices.Contains(ownUp, identity)) {
		return fmt.Errorf("%s is, holds or lies inside Quadit's own runner folder: pick the project's own folder", label)
	}
	if place.mode == agentrunner.ModeWorktree {
		if root, err := fileIdentity(place.repo.Root); err != nil || slices.Contains(ownUp, root) {
			return fmt.Errorf("the runner's own folder %s lies inside the checkout %s, where its worktrees would be made: pick another runner folder, or add %s with --mode in_place", rc.dir, place.repo.Root, label)
		}
	}
	for _, f := range s.Folders {
		if project != "" && strings.EqualFold(f.Project, project) || f.ProjectID != "" && (f.ProjectID == project || f.ProjectID == projectID) {
			continue
		}
		switch {
		case f.Identity == identity:
			return fmt.Errorf("%s is the folder of %s already: one folder works for one project", label, f.Project)
		case slices.Contains(up, f.Identity):
			return fmt.Errorf("%s lies inside %s, the folder of %s: two projects' runs would share files", label, f.Label, f.Project)
		case slices.Contains(identitiesUp(f.Path), identity):
			return fmt.Errorf("%s holds %s, the folder of %s: two projects' runs would share files", label, f.Label, f.Project)
		}
		if place.mode != agentrunner.ModeWorktree || f.Mode != agentrunner.ModeWorktree {
			continue
		}
		other, err := agentrunner.FolderRepo(rc.ctx, f.Path)
		switch {
		case errors.Is(err, agentrunner.ErrNoRepository):
			continue
		case err != nil:
			return fmt.Errorf("the repository of %s, the folder of %s, cannot be looked at (%w): whether it is the same as %s's is not known, so nothing was added", f.Label, f.Project, err, label)
		}
		if a, err := fileIdentity(other.Common); err == nil && a == mustIdentity(place.repo.Common) {
			return fmt.Errorf("%s is in the same repository as %s, the folder of %s, and both work in worktrees: one repository works for one project", label, f.Label, f.Project)
		}
	}
	return nil
}

// realDir is dir with its symlinks resolved, or dir when it cannot be.
func realDir(dir string) string {
	if p, err := filepath.EvalSymlinks(dir); err == nil {
		return p
	}
	return dir
}

// mustIdentity is a folder's identity, or one no folder has when it cannot
// be read.
func mustIdentity(path string) string {
	if id, err := fileIdentity(path); err == nil {
		return id
	}
	return "\x00unread"
}

// expandHome is path with a leading ~ written out as the home folder.
func expandHome(path, home string) string {
	if path == "~" {
		return home
	}
	if rest, ok := strings.CutPrefix(path, "~"+string(filepath.Separator)); ok {
		return filepath.Join(home, rest)
	}
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		return filepath.Join(home, rest)
	}
	return path
}

// remove takes a project's folder away.
func (rc *runnerCommand) remove(project string) error {
	held, err := agentrunner.HoldSetup(rc.dir)
	if err != nil {
		return err
	}
	defer held.Close()
	s, err := rc.setup()
	if err != nil {
		return err
	}
	// The project as this computer saved it is the one removed, by its id,
	// here and on the server alike: a key may since name another project,
	// so a key this computer does not know removes nothing anywhere.
	local, ok := s.FolderFor(project)
	if !ok || local.ProjectID == "" {
		return fmt.Errorf("this computer has no folder for %s: nothing was removed, here or on the server (quadit runner status lists its folders; one the server alone holds is removed from the computer's page in Quadit)", project)
	}
	switch err := rc.computer(s).RemoveFolder(rc.ctx, local.ProjectID); {
	case errors.Is(err, agentrunner.ErrComputerGone):
		return fmt.Errorf("this computer is no longer set up on the server (%w): quadit runner forget, then add its folders again", err)
	case err != nil && !errors.Is(err, agentrunner.ErrNotYours):
		return fmt.Errorf("cannot remove the folder of %s: %w", project, err)
	}
	s.Folders = slices.DeleteFunc(s.Folders, func(l agentrunner.LocalFolder) bool { return l == local })
	if err := agentrunner.WriteSetup(rc.dir, s); err != nil {
		return err
	}
	fmt.Fprintf(rc.out, "no folder for %s on this computer any more (%s itself is left as it is)\n", local.Project, local.Label)
	return nil
}

// computerView is what GET /runners says of a computer.
type computerView struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Parallel int    `json:"parallel"`
	Paused   bool   `json:"paused"`
	Online   bool   `json:"online"`
	Folders  []struct {
		ProjectID string `json:"project_id"`
		Label     string `json:"label"`
		Mode      string `json:"mode"`
		Base      string `json:"base"`
		Merge     string `json:"merge"`
		Push      string `json:"push"`
	} `json:"folders"`
}

// folderOnServer says, after a folder, when the server holds it otherwise:
// a run there fails to start until the two agree again (quadit runner add
// sets it on both).
func folderOnServer(f agentrunner.LocalFolder, view computerView, asked bool) string {
	if !asked {
		return ""
	}
	for _, there := range view.Folders {
		if there.ProjectID == f.ProjectID {
			switch {
			case there.Label != f.Label:
				return fmt.Sprintf(" (the server has %s: runs there fail to start until quadit runner add %s sets it again)", there.Label, f.Project)
			case there.Mode != "" && there.Mode != cmp.Or(f.Mode, agentrunner.ModeInPlace):
				return fmt.Sprintf(" (the server has it %s, this computer %s: runs there fail to start until quadit runner add %s sets it again)", there.Mode, cmp.Or(f.Mode, agentrunner.ModeInPlace), f.Project)
			case there.Mode == agentrunner.ModeWorktree && there.Base != f.Base:
				return fmt.Sprintf(" (the server has its base %q, this computer %q: runs there fail to start until quadit runner add %s sets it again)", there.Base, f.Base, f.Project)
			case there.Mode == agentrunner.ModeWorktree && (cmp.Or(there.Merge, agentrunner.MergeAuto) != f.Spec().Merge || cmp.Or(there.Push, agentrunner.PushAfterMerge) != f.Spec().Push):
				return fmt.Sprintf(" (the server has merge %s, push %s: quadit runner serve sets it again)", cmp.Or(there.Merge, agentrunner.MergeAuto), cmp.Or(there.Push, agentrunner.PushAfterMerge))
			}
			return ""
		}
	}
	return fmt.Sprintf(" (not on the server: quadit runner serve sets it, or quadit runner add %s)", f.Project)
}

// onServer is the computer as the server holds it: found false when the
// server no longer has it (removed).
func (rc *runnerCommand) onServer(s agentrunner.Setup) (view computerView, found bool, err error) {
	c, err := rc.personFor(s)
	if err != nil {
		return view, false, err
	}
	raw, err := c.JSON(rc.ctx, "/runners", nil)
	if err != nil {
		return view, false, err
	}
	var list struct {
		Runners []computerView `json:"runners"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return view, false, err
	}
	for _, r := range list.Runners {
		if r.ID == s.Computer {
			return r, true, nil
		}
	}
	return view, false, nil
}

// status says what this computer is, here and on the server.
func (rc *runnerCommand) status() error {
	s, err := rc.setup()
	if err != nil {
		return err
	}
	w := rc.out
	fmt.Fprintf(w, "computer   %s, in %s (%s)\n", s.Name, s.Workspace.Name, serverHost(s.Server))
	view, found, err := rc.onServer(s)
	asked := err == nil && found
	switch {
	case err != nil:
		fmt.Fprintf(w, "server     not asked: %v\n", err)
	case !found:
		fmt.Fprintln(w, "server     this computer is no longer set up on the server (it was removed): quadit runner forget, then quadit runner serve")
	default:
		state := "offline"
		if view.Online {
			state = "online"
		}
		taking := "taking work"
		if view.Paused {
			taking = "paused"
		}
		fmt.Fprintf(w, "server     %s, %s, %d runs at once\n", state, taking, view.Parallel)
	}
	serving := "no runner serves it now: quadit runner serve"
	if now, err := agentrunner.ServingNow(rc.dir); err != nil {
		serving = "whether a runner serves it cannot be told: " + err.Error()
	} else if now {
		serving = "a runner serves it now"
	}
	fmt.Fprintf(w, "here       %s\n", serving)
	if len(s.Folders) == 0 {
		fmt.Fprintln(w, "folders    none: quadit runner add PROJECT FOLDER")
	}
	for i, f := range s.Folders {
		head := "folders"
		if i > 0 {
			head = ""
		}
		mode := cmp.Or(f.Mode, agentrunner.ModeInPlace)
		if f.Base != "" {
			mode += ", base " + f.Base
		}
		if set := f.Settings(); set != "" {
			mode += ", " + set
		}
		fmt.Fprintf(w, "%-10s %-8s %s (%s)%s\n", head, f.Project, f.Label, mode, folderOnServer(f, view, asked))
	}
	found2 := agentrunner.FindPrograms(rc.ctx, agentrunner.Config{Quadit: executable(), Programs: programPaths, PassEnv: passEnv()})
	if len(found2) == 0 {
		fmt.Fprintln(w, "programs   none found: Claude Code (claude) or Codex (codex) on the PATH")
	}
	for i, p := range found2 {
		head := "programs"
		if i > 0 {
			head = ""
		}
		signed := "not signed in"
		if p.SignedIn {
			signed = "signed in, " + signInWords[p.SignIn]
		}
		fmt.Fprintf(w, "%-10s %-8s %s, %s\n", head, p.Program, cmp.Or(p.Version, "version unknown"), signed)
	}
	for _, words := range agentrunner.StuckFolders(rc.dir) {
		fmt.Fprintf(w, "closed     %s\n", words)
	}
	looks, err := agentrunner.LookAtRuns(rc.dir, s.MachineID)
	switch {
	case err != nil:
		fmt.Fprintf(w, "runs open  %v\n", err)
	case len(looks) == 0:
		fmt.Fprintln(w, "runs open  none")
	}
	for i, l := range looks {
		head := "runs open"
		if i > 0 {
			head = ""
		}
		about := strings.TrimSpace(l.Key + " " + l.Label)
		if about != "" {
			about = " (" + about + ")"
		}
		fmt.Fprintf(w, "%-10s %s%s: %s\n", head, l.Run, about, l.State)
		if l.Closed {
			fmt.Fprintf(w, "%-10s   its folder stays closed; once you looked: quadit runner clear %s\n", "", l.Run)
		}
	}
	return nil
}

// signInWords say a program's kind of sign-in in status.
var signInWords = map[string]string{
	agentrunner.SignInSubscription: "with a subscription",
	agentrunner.SignInAPIKey:       "with an API key (billed by use)",
	agentrunner.SignInUnknown:      "how is not known",
}

// statusJSON prints the runner's status as the desktop app reads it
// (agentrunner.Status): what is here only, with no server asked and no
// sign-in needed, the programs as last probed; with probe (--probe) they
// are probed now, and written down. A computer not set up is no error:
// its setup is null.
func (rc *runnerCommand) statusJSON(probe bool) error {
	if rc.expect != "" {
		if _, err := rc.setup(); err != nil {
			return err
		}
	}
	st, err := agentrunner.ReadStatus(rc.ctx, agentrunner.Config{Dir: rc.dir, Version: Version, Quadit: executable(), Programs: programPaths, PassEnv: passEnv()}, probe)
	if err != nil {
		return err
	}
	if rc.expect != "" && (st.Setup == nil || st.Setup.Computer.ID != rc.expect) {
		return fmt.Errorf("%w (computer %s): its setup changed while it was read; nothing was done", agentrunner.ErrNotThatComputer, rc.expect)
	}
	enc := json.NewEncoder(rc.out)
	enc.SetIndent("", "  ")
	return enc.Encode(st)
}

// clear drops the files of a run left closed, which the person looked at.
func (rc *runnerCommand) clear(run, claim string) error {
	if _, err := rc.setup(); err != nil {
		return err
	}
	if err := agentrunner.ClearRun(rc.dir, run, claim); err != nil {
		return err
	}
	fmt.Fprintf(rc.out, "run %s is cleared from this computer; its folder is open again\n", run)
	return nil
}

// pause pauses the computer, or resumes it.
func (rc *runnerCommand) pause(paused bool) error {
	s, err := rc.setup()
	if err != nil {
		return err
	}
	c, err := rc.personFor(s)
	if err != nil {
		return err
	}
	if err := c.sendJSON(rc.ctx, http.MethodPatch, "/runners/"+s.Computer, map[string]bool{"paused": paused}, nil); err != nil {
		return err
	}
	if paused {
		fmt.Fprintf(rc.out, "%s is paused: it takes no new runs (those running go on); quadit runner resume\n", s.Name)
	} else {
		fmt.Fprintf(rc.out, "%s takes runs again\n", s.Name)
	}
	return nil
}

// forget removes the computer on the server, with its own token, and
// here; with local, here alone. It refuses while a runner serves it, and
// while runs are open unless forced.
func (rc *runnerCommand) forget(force, local bool) error {
	setupHeld, err := agentrunner.HoldSetup(rc.dir)
	if err != nil {
		return err
	}
	defer setupHeld.Close()
	s, err := rc.setup()
	switch {
	case errors.Is(err, agentrunner.ErrIncompleteSetup) && local && (!force || s.MachineID != ""):
		// Not whole: forgotten here all the same, as asked (the programs
		// of its runs are told by its machine id, which --force needs).
	case errors.Is(err, agentrunner.ErrIncompleteSetup) && local:
		return fmt.Errorf("%w; it has no machine id either, so --force cannot tell which programs are this computer's: nothing was forgotten", err)
	case err != nil:
		return err
	}
	held, err := agentrunner.HoldServe(rc.dir)
	if err != nil {
		return err
	}
	defer held.Close()
	open, err := agentrunner.OpenRuns(rc.dir)
	if err != nil && !force {
		return fmt.Errorf("%w: --force forgets the runs unreported", err)
	}
	if len(open) > 0 && !force {
		return fmt.Errorf("%d runs are open on this computer (%s): quadit runner serve finishes them; --force forgets them unreported", len(open), strings.Join(open, ", "))
	}
	if !force {
		// A folder kept closed, by a run whose files are gone, is open
		// state too.
		stuck, err := agentrunner.StuckLeft(rc.dir)
		if err != nil {
			return fmt.Errorf("%w: --force forgets it", err)
		}
		if len(stuck) > 0 {
			return fmt.Errorf("nothing was forgotten: %s; --force stops what it can and forgets it", strings.Join(stuck, "; "))
		}
	}
	if force {
		// What still runs of them, surely theirs, is stopped first; what
		// could not be stopped, or not told, keeps everything as it is.
		if left := agentrunner.StopLeftPrograms(rc.dir, s.MachineID); len(left) > 0 {
			return fmt.Errorf("nothing was forgotten: %s", strings.Join(left, "; "))
		}
	}
	// The computer removes itself, with its own token: no person's login
	// is needed, and none is used. Removed already, or no longer set up
	// there: the same. A server not reached, or an answer not read, leaves
	// everything as it is.
	where := serverHost(s.Server)
	if !local {
		err := rc.computer(s).Remove(rc.ctx)
		var refused *agentrunner.RefusedError
		switch {
		case errors.Is(err, agentrunner.ErrComputerGone):
			fmt.Fprintf(rc.out, "%s had this computer removed already\n", where)
		case err != nil && (errors.As(err, &refused) || errors.Is(err, agentrunner.ErrNotYours)):
			return fmt.Errorf("%s refused to remove this computer from %s, so nothing was forgotten (%s)", where, s.Workspace.Name, auth.BlankTokens(err.Error()))
		case err != nil:
			return fmt.Errorf("%w: %s could not be reached, or its answer could not be read (%s), so nothing was forgotten; quadit runner forget --local forgets it here alone, and it stays on the server until removed in Settings, Computers",
				errNotReached, where, auth.BlankTokens(err.Error()))
		}
	}
	if err := agentrunner.ForgetSetup(rc.dir); err != nil {
		return err
	}
	if local {
		fmt.Fprintf(rc.out, "%s is forgotten here; it stays in %s on %s until removed there, in Settings, Computers\n",
			cmp.Or(s.Name, "this computer"), cmp.Or(s.Workspace.Name, "its workspace"), cmp.Or(where, "its server"))
		return nil
	}
	fmt.Fprintf(rc.out, "%s is removed from %s and forgotten here\n", s.Name, s.Workspace.Name)
	return nil
}

// errNotReached is forget not reaching the server, or not reading its
// answer: nothing was removed (exit 5).
var errNotReached = errors.New("the server was not reached")

// computerArg reads --computer ID (or --computer=ID) before the command:
// the computer id and the arguments after it; ok false when it is not
// there, or has no id.
func computerArg(args []string) (id string, rest []string, ok bool) {
	switch {
	case len(args) >= 2 && args[0] == "--computer" && args[1] != "" && !strings.HasPrefix(args[1], "-"):
		return args[1], args[2:], true
	case len(args) >= 1 && strings.HasPrefix(args[0], "--computer=") && len(args[0]) > len("--computer="):
		return strings.TrimPrefix(args[0], "--computer="), args[1:], true
	}
	return "", args, false
}

// forgetOK says whether forget's arguments are --force and --local, each
// at most once.
func forgetOK(args []string) bool {
	seen := map[string]bool{}
	for _, a := range args {
		if a != "--force" && a != "--local" || seen[a] {
			return false
		}
		seen[a] = true
	}
	return true
}

// sendJSON sends body (nil: none) as JSON with method to a path in the
// workspace, and reads the answer into out (nil: not read).
func (c *Client) sendJSON(ctx context.Context, method, path string, body, out any) error {
	r := apiRequest{method: method, path: path}
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r.body, r.contentType = bytes.NewReader(raw), "application/json"
	}
	raw, err := c.workspaceRequest(ctx, r)
	if err != nil || out == nil {
		return err
	}
	return json.Unmarshal(raw, out)
}
