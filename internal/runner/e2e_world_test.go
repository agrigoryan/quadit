//go:build unix

package runner

// The end-to-end tests' world: the real server in process
// (realserver_test.go), the real Serve against it over HTTP, fakeagent as
// both programs (links named claude and codex to the test binary), and the
// test binary as quadit (e2e_quadit_test.go), in folders of the test's own.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
)

// e2e is one test's world.
type e2e struct {
	t       *testing.T
	rs      *realServer
	root    string
	bin     string            // quadit, claude and codex: links to the test binary
	folders map[string]string // project key → its folder
	ids     map[string]string // project key → its id
	scripts string
	record  string
	home    string
}

// newE2E starts the server with the projects given (a folder made for
// each) and the agents given (handle: program).
func newE2E(t *testing.T, projects []string, agents map[string]string) *e2e {
	t.Helper()
	return newE2EOn(t, startRealServer(t), projects, agents)
}

// newE2EOn is newE2E on the real server given.
func newE2EOn(t *testing.T, rs *realServer, projects []string, agents map[string]string) *e2e {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &e2e{t: t, rs: rs, root: root, bin: filepath.Join(root, "bin"), folders: map[string]string{}, ids: map[string]string{},
		scripts: filepath.Join(root, "scripts.json"), record: filepath.Join(root, "record.jsonl"), home: filepath.Join(root, "home")}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{e.bin, e.home} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"quadit", "quadit-app", "claude", "codex"} {
		if err := os.Symlink(exe, filepath.Join(e.bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range projects {
		e.ids[key] = e.rs.project(key)
		e.folders[key] = filepath.Join(root, "projects", strings.ToLower(key))
		if err := os.MkdirAll(e.folders[key], 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for handle, program := range agents {
		e.rs.agent(handle, program)
	}
	t.Cleanup(func() { killRecorded(e.record) })
	return e
}

// play gives the programs their scripts, one per start from now on.
func (e *e2e) play(scripts ...[]fakeagent.Step) {
	writeJSON(e.t, e.scripts, scripts)
	marks, _ := filepath.Glob(e.scripts + ".start-*")
	for _, m := range marks {
		_ = os.Remove(m)
	}
}

// env is the environment of the runner and its programs: the test's,
// with no QUADIT_ variable, a home of the world's own, the world's bin
// alone on PATH (no real program is ever found), the test's marker and
// the fake's files.
func (e *e2e) env() []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "QUADIT_") || strings.HasPrefix(name, "FAKEAGENT") || name == "HOME" || name == "PATH" ||
			name == "CLAUDE_CONFIG_DIR" || name == "CODEX_HOME" || name == "XDG_CONFIG_HOME" {
			continue
		}
		env = append(env, kv)
	}
	// The test's own folder alone on PATH: a program not there is not
	// found, never one of the system's.
	return append(env, "HOME="+e.home, "PATH="+e.bin, fakeagent.Marker+"=1",
		"FAKEAGENT_SCRIPTS="+e.scripts, "FAKEAGENT_RECORD="+e.record, "QUADIT_RUNNER_PASS_ENV=FAKEAGENT*")
}

// e2eComputer is a computer of the owner's, its runner served in process.
type e2eComputer struct {
	e       *e2e
	id      string
	dir     string // its runner folder
	out     *syncBuffer
	times   *timings
	clock   clock
	cancel  context.CancelFunc
	done    chan error
	stopped bool
}

// computer makes a computer of the owner's with a folder for each
// project given, set up as quadit runner add leaves it, not yet served.
func (e *e2e) computer(name, machine string, projects ...string) *e2eComputer {
	e.t.Helper()
	computerID, token := e.rs.computer(name)
	c := &e2eComputer{e: e, id: computerID, dir: filepath.Join(filepath.Dir(e.settings(machine[:4])), "runner"), out: &syncBuffer{}, times: e2eTimings()}
	setup := Setup{Server: e.rs.url, Workspace: SetupWorkspace{ID: e.rs.workspaceID(), Slug: "games", Name: "Games"}, Computer: computerID,
		Name: name, MachineID: machine, Token: token}
	for _, key := range projects {
		identity, err := FolderIdentity(e.folders[key])
		if err != nil {
			e.t.Fatal(err)
		}
		setup.Folders = append(setup.Folders, LocalFolder{ProjectID: e.ids[key], Project: key, Path: e.folders[key], Label: "~/" + strings.ToLower(key), Identity: identity})
	}
	if err := WriteSetup(c.dir, setup); err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { c.stop() })
	return c
}

// e2eTimings are the runner's times for a real server: long polls of a
// second or two (the server waits whole seconds), the rest short.
func e2eTimings() *timings {
	t := testTimings()
	t.claimWait, t.watchWait, t.renew, t.items = 2*time.Second, 2*time.Second, 500*time.Millisecond, 50*time.Millisecond
	t.awayFirst, t.awayMax = 50*time.Millisecond, 200*time.Millisecond
	// A run's last words reach a real server that many tests load at once:
	// the time a runner really gives them, not a test's short one (seen on
	// CI: a run ended with its transcript unsent within two seconds).
	t.lastSends = 10 * time.Second
	return t
}

// serve starts the computer's runner, in process.
func (c *e2eComputer) serve() {
	c.e.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel, c.done, c.stopped = cancel, make(chan error, 1), false
	cfg := Config{Dir: c.dir, Version: "1.0.0-test", Quadit: filepath.Join(c.e.bin, "quadit"), Out: c.out,
		Programs: map[string]string{"claude": filepath.Join(c.e.bin, "claude"), "codex": filepath.Join(c.e.bin, "codex")},
		Home:     c.e.home, Env: c.e.env(), PassEnv: []string{"FAKEAGENT*"}, times: c.times, clock: c.clock}
	go func() { c.done <- Serve(ctx, cfg) }()
}

// stop stops the runner, as SIGINT to serve does, and gives what Serve
// returned.
func (c *e2eComputer) stop() error {
	if c.cancel == nil || c.stopped {
		return nil
	}
	c.cancel()
	c.stopped = true
	select {
	case err := <-c.done:
		return err
	case <-time.After(30 * time.Second):
		c.e.t.Fatal("the runner did not stop")
		return nil
	}
}

// ended waits for Serve to end by itself and gives what it returned.
func (c *e2eComputer) ended() error {
	c.e.t.Helper()
	select {
	case err := <-c.done:
		c.stopped = true
		return err
	case <-time.After(30 * time.Second):
		c.e.t.Fatal("the runner did not end")
		return nil
	}
}

// quadit runs the test binary as quadit with args and the environment
// given on top of the world's, and gives what it printed and its exit
// status.
func (e *e2e) quadit(env []string, args ...string) (string, int) {
	e.t.Helper()
	return e.quaditIn("", env, args...)
}

// quaditIn is quadit with stdin given on its standard input.
func (e *e2e) quaditIn(stdin string, env []string, args ...string) (string, int) {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute) // bounded, as no poll can
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(e.bin, "quadit"), args...)
	cmd.Env = append(e.env(), env...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil && cmd.ProcessState == nil {
		e.t.Fatal(err)
	}
	return string(out), cmd.ProcessState.ExitCode()
}

// settings is a fresh settings folder for the quadit command: its login
// file, and the computer's runner folder beside it.
func (e *e2e) settings(name string) (config string) {
	return filepath.Join(e.root, "settings-"+name, "config.json")
}

// cli is `quadit runner serve`, started as a process of its own with the
// settings given (QUADIT_CONFIG), and what it printed.
type cli struct {
	cmd  *exec.Cmd
	out  *syncBuffer
	done chan struct{}
}

// serveCLI starts `quadit runner serve --name NAME` with config.
func (e *e2e) serveCLI(config, name string) *cli {
	e.t.Helper()
	return e.serveCLIWith(config, nil, "--name", name)
}

// serveCLIWith starts `quadit runner serve ARGS…` with config and stdin
// (nil: none, so its end at once).
func (e *e2e) serveCLIWith(config string, stdin io.Reader, args ...string) *cli {
	e.t.Helper()
	c := &cli{cmd: exec.Command(filepath.Join(e.bin, "quadit"), append([]string{"runner", "serve"}, args...)...), out: &syncBuffer{}, done: make(chan struct{})}
	c.cmd.Env = append(e.env(), "QUADIT_CONFIG="+config)
	c.cmd.Stdin, c.cmd.Stdout, c.cmd.Stderr = stdin, c.out, c.out
	if err := c.cmd.Start(); err != nil {
		e.t.Fatal(err)
	}
	go func() {
		_ = c.cmd.Wait()
		close(c.done)
	}()
	e.t.Cleanup(func() {
		_ = c.cmd.Process.Signal(os.Interrupt)
		select {
		case <-c.done:
		case <-time.After(30 * time.Second):
			_ = c.cmd.Process.Kill()
			<-c.done
		}
	})
	return c
}

// ended waits for the process to end, and gives its exit status.
func (c *cli) ended(t *testing.T) int {
	t.Helper()
	select {
	case <-c.done:
		return c.cmd.ProcessState.ExitCode()
	case <-time.After(60 * time.Second):
		t.Fatalf("quadit runner serve did not end:\n%s", c.out.String())
		return 0
	}
}

// records are what the programs recorded so far.
func (e *e2e) records() []fakeagent.Record { return fakeagent.Records(e.record) }

// starts are the programs' starts so far.
func (e *e2e) starts() []fakeagent.Record {
	return slices.DeleteFunc(e.records(), func(r fakeagent.Record) bool { return r.PID == 0 || r.Argv == nil })
}

// ready waits for n programs to have their handler of a stop in place.
func (e *e2e) ready(n int) {
	e.t.Helper()
	e.rs.waitFor(fmt.Sprintf("%d programs ready", n), func() bool {
		return len(slices.DeleteFunc(e.records(), func(r fakeagent.Record) bool { return !r.Ready })) >= n
	})
}

// running is the programs of the starts given still running: an ended
// one not reaped yet is not; one that cannot be looked at fails the test,
// never counts as ended.
func running(t *testing.T, starts []fakeagent.Record) int {
	t.Helper()
	n := 0
	for _, s := range starts {
		start, ended, err := processInfo(s.PID)
		switch {
		case errors.Is(err, errNoProcess):
		case err != nil:
			t.Fatalf("whether program %d runs cannot be told: %v", s.PID, err)
		case start == s.Started && !ended:
			n++
		}
	}
	return n
}

// claimCycle waits for one whole claim of a computer's, asked from now on
// and answered: what the server would hand out by then, it handed out.
func (e *e2e) claimCycle() {
	e.t.Helper()
	seen := e.rs.see("/runner/claim")
	for _, ch := range []chan struct{}{seen.entered, seen.exited} {
		select {
		case <-ch:
		case <-time.After(15 * time.Second):
			e.t.Fatal("no whole claim")
		}
	}
}

// touch makes a file: the barrier a program's wait_for step waits on.
func touch(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// waiting is a program's work that waits for barrier before its last
// words.
func waiting(barrier, final string) []fakeagent.Step {
	s := steps(final)
	return slices.Insert(s, 8, fakeagent.Step{WaitFor: barrier}) // before the last words of either
}

// steps are a few steps of a program's work, as Claude Code or Codex
// says them: its start, what it says, a command it runs, and its last
// word (the last step). It accepts at its first line.
func steps(final string) []fakeagent.Step {
	return []fakeagent.Step{
		{For: "claude", Out: `{"type":"system","subtype":"init","session_id":"{session}"}`},
		{For: "claude", Out: `{"type":"assistant","message":{"content":[{"type":"text","text":"Looking at it."}]}}`},
		{For: "claude", Out: `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"ls"}}]}}`},
		{For: "claude", Out: `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"README.md"}]}}`},
		{For: "codex", Out: `{"type":"thread.started","thread_id":"{thread}"}`},
		{For: "codex", Out: `{"type":"turn.started"}`},
		{For: "codex", Out: `{"type":"item.completed","item":{"id":"item_0","type":"reasoning","text":"Looking at it."}}`},
		{For: "codex", Out: `{"type":"item.completed","item":{"id":"item_1","type":"command_execution","command":"ls","aggregated_output":"README.md","exit_code":0,"status":"completed"}}`},
		{For: "codex", Out: fmt.Sprintf(`{"type":"item.completed","item":{"id":"item_2","type":"agent_message","text":%q}}`, final)},
		{For: "codex", Out: `{"type":"turn.completed","usage":{"input_tokens":1200,"cached_input_tokens":0,"output_tokens":40}}`},
		{For: "claude", Out: fmt.Sprintf(`{"type":"result","subtype":"success","is_error":false,"result":%q}`, final)},
	}
}

// workspaceID is the workspace's id.
func (rs *realServer) workspaceID() string {
	rs.t.Helper()
	var me struct {
		Workspace struct{ ID string } `json:"workspace"`
	}
	raw := rs.do(nil, rs.owner, "GET", ws+"/me", nil, 200, nil)
	if err := json.Unmarshal([]byte(raw), &me); err != nil || me.Workspace.ID == "" {
		rs.t.Fatalf("no workspace in %s: %v", raw, err)
	}
	return me.Workspace.ID
}

// comment is a comment of the owner's on a task.
func (rs *realServer) comment(key, body string) {
	rs.t.Helper()
	rs.change("message.create", map[string]any{"task": key, "body": body})
}

// waitFor waits until ok holds, for twenty seconds at most.
func (rs *realServer) waitFor(what string, ok func() bool) {
	rs.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			rs.t.Fatalf("no %s", what)
		}
		time.Sleep(rs.poll)
	}
}
