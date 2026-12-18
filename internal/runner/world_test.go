package runner

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// testTimings are the runner's times made short, so no test waits on the
// real ones; the idle watchdog's limit stays, driven by the test clock.
func testTimings() *timings {
	return &timings{
		claimWait: 200 * time.Millisecond, watchWait: 200 * time.Millisecond, renew: 20 * time.Millisecond, unrenewed: 5 * time.Minute, items: 10 * time.Millisecond, forceWatch: 20 * time.Millisecond,
		idle: 30 * time.Minute, watchdogTick: 5 * time.Millisecond,
		ladders: system.Ladders{Stop: []system.LadderStep{{Sig: system.SigInterrupt, Within: 2 * time.Second}, {Sig: system.SigTerminate, Within: time.Second}, {Sig: system.SigKill, Within: time.Second}},
			Infra: []system.LadderStep{{Sig: system.SigTerminate, Within: time.Second}, {Sig: system.SigKill, Within: time.Second}}, Force: []system.LadderStep{{Sig: system.SigKill, Within: time.Second}}, Poll: 2 * time.Millisecond},
		drain: 2 * time.Second, attemptWaits: []time.Duration{5 * time.Millisecond, 5 * time.Millisecond},
		sessionQuiet: 5 * time.Minute, sessionCheck: 10 * time.Millisecond, folderPoll: 5 * time.Millisecond,
		probe: time.Hour, probeWithin: 10 * time.Second, awayFirst: 5 * time.Millisecond, awayMax: 20 * time.Millisecond,
		endOnStop: time.Second, lastSends: 2 * time.Second, syncFolders: 5 * time.Second, promptWrite: 5 * time.Second,
		setupWithin: 10 * time.Second, sweepEvery: time.Hour, fetchEvery: time.Hour,
	}
}

// testClock is a clock a test moves: the wall clock is the real one; the
// time awake is the real one, or, once held, only what advance adds.
type testClock struct {
	mu        sync.Mutex
	start     time.Time
	held      bool
	awakeHeld time.Duration
	ahead     time.Duration // the wall clock moved, as by a sleep
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Add(c.ahead)
}

// jump moves the wall clock d ahead, as a computer that slept sees it.
func (c *testClock) jump(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ahead += d
}

func (c *testClock) Awake() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.held {
		return c.awakeHeld
	}
	return time.Since(c.start)
}

// holdAwake stops the time awake where it is; advance moves it.
func (c *testClock) holdAwake() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.awakeHeld, c.held = time.Since(c.start), true
}

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.awakeHeld += d
}

// syncBuffer is what the runner says, read while it says more.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// world is a computer a runner serves: its runner folder and setup, the
// project folders, the fake server, and one program played by fakeagent.
type world struct {
	t       *testing.T
	dir     string // the runner's folder
	home    string
	folders map[string]string // project key → folder
	srv     *fakeServer
	program string
	scripts string
	record  string
	quadit  string
	out     *syncBuffer
	clock   *testClock
	times   *timings
	env     []string // more of the runner's environment
	pass    []string // more of it the program gets (Config.PassEnv)

	cancel context.CancelFunc
	done   chan error
}

// newWorld makes a computer with folders for SVA and GAM, whose program
// plays scripts, one per start.
func newWorld(t *testing.T, program string, scripts ...[]fakeagent.Step) *world {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, dir: filepath.Join(root, "config", "runner"), home: filepath.Join(root, "home"), srv: newFakeServer(), program: program,
		scripts: filepath.Join(root, "scripts.json"), record: filepath.Join(root, "record.jsonl"), quadit: filepath.Join(root, "bin", "quadit"),
		out: &syncBuffer{}, clock: &testClock{start: time.Now()}, times: testTimings(), folders: map[string]string{}}
	w.srv.now = w.clock.Now
	w.srv.said = w.said
	setup := Setup{Server: "https://quadit.test", Workspace: wire.SetupWorkspace{ID: id.New(), Slug: "acme", Name: "Acme"}, Computer: "computer-1",
		Name: "Test Mac", MachineID: "3f9c0a7d5e21b864", Token: "qrunner_test"}
	for _, key := range []string{"SVA", "GAM"} {
		folder := filepath.Join(root, strings.ToLower(key))
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		w.folders[key] = folder
		identity, err := system.FolderIdentity(folder)
		if err != nil {
			t.Fatal(err)
		}
		setup.Folders = append(setup.Folders, LocalFolder{ProjectID: "p-" + key, Project: key, Path: folder, Label: "~/" + strings.ToLower(key), Identity: identity})
	}
	if err := WriteSetup(w.dir, setup); err != nil {
		t.Fatal(err)
	}
	w.play(scripts...)
	t.Cleanup(func() {
		w.stop()
		killRecorded(w.record)
	})
	return w
}

// said is what the runner said and each run's log, for a failure's
// message.
func (w *world) said() string {
	var b strings.Builder
	b.WriteString("\nthe runner said:\n" + w.out.String())
	logs, _ := os.ReadDir(filepath.Join(w.dir, "logs"))
	for _, l := range logs {
		raw, _ := os.ReadFile(filepath.Join(w.dir, "logs", l.Name()))
		b.WriteString("\n" + l.Name() + ":\n" + string(raw))
	}
	return b.String()
}

// play gives the program its scripts, one per start from now on.
func (w *world) play(scripts ...[]fakeagent.Step) {
	writeJSON(w.t, w.scripts, scripts)
	marks, _ := filepath.Glob(w.scripts + ".start-*")
	for _, m := range marks {
		_ = os.Remove(m)
	}
}

func (w *world) config() Config {
	exe, err := os.Executable()
	if err != nil {
		w.t.Fatal(err)
	}
	env := append(os.Environ(), "FAKEAGENT="+w.program, "FAKEAGENT_SCRIPTS="+w.scripts, "FAKEAGENT_RECORD="+w.record,
		"QUADIT_TOKEN=a-login-of-the-person", "CLAUDECODE=1")
	env = append(env, w.env...)
	return Config{Dir: w.dir, Server: w.srv, Version: "1.0.0-test", Quadit: w.quadit, Out: w.out,
		Programs: map[string]string{w.program: exe}, Home: w.home, Env: env, PassEnv: append([]string{"FAKEAGENT*"}, w.pass...), clock: w.clock, times: w.times}
}

// serve starts the runner.
func (w *world) serve() { w.serveAs("") }

// serveAs starts the runner, renaming the computer name when given.
func (w *world) serveAs(name string) {
	w.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	w.cancel, w.done = cancel, make(chan error, 1)
	cfg := w.config()
	cfg.Name = name
	go func() {
		// A runner started again at once may find its serve lock still
		// held a moment: by a child another test forked from this process
		// and not yet started its program in, which holds every file the
		// process had open until then. Not another runner: tried again.
		for until := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			err := Serve(ctx, cfg)
			if !errors.Is(err, ErrAnotherServes) || time.Now().After(until) {
				w.done <- err
				return
			}
		}
	}()
}

// stop stops the runner, as SIGINT to serve does, and gives what Serve
// returned.
func (w *world) stop() error {
	if w.cancel == nil {
		return nil
	}
	w.cancel()
	w.cancel = nil
	select {
	case err := <-w.done:
		return err
	case <-time.After(30 * time.Second):
		w.t.Fatal("the runner did not stop")
		return nil
	}
}

// claim is a run of the world's agent on task key, asked by @bea.
func (w *world) claim(key string, items ...wire.Item) wire.Claim {
	var c wire.Claim
	c.Run.ID = id.New()
	c.Agent.Handle, c.Agent.Name, c.Agent.Program = "@builder", "Builder", w.program // handles as the real route gives them
	c.Task.ID, c.Task.Key, c.Task.Title = taskID(key), key, "A task"
	c.Task.ProjectKey, _, _ = strings.Cut(key, "-")
	c.Task.ProjectID = "p-" + c.Task.ProjectKey
	c.FolderLabel = "~/" + strings.ToLower(c.Task.ProjectKey)
	c.AskedBy = "@bea"
	if len(items) == 0 {
		items = []wire.Item{{ID: id.New(), Seq: 41, Type: "assigned", Author: "@bea", Text: "Please add hello to the readme."}}
	}
	c.Items = items
	return c
}

// taskID is the id of the task of key in the tests: the same every time.
func taskID(key string) string { return id.From("task", key) }

// chat is a run of the world's agent in chat key (C-N) of project SVA,
// asked by @bea: a chat's claim, with the project's work in progress.
func (w *world) chat(key string, items ...wire.Item) wire.Claim {
	if len(items) == 0 {
		items = []wire.Item{{ID: id.New(), Seq: 80, Type: "comment", Author: "@bea", Text: "Add a settings page; split it up."}}
	}
	c := w.claim("SVA-1", items...)
	c.Task, c.Chat = wire.ClaimOwner{}, wire.ClaimOwner{ID: "c-" + key, ThreadID: "t-" + key, Key: key, Title: "Add a settings page", ProjectKey: "SVA", ProjectID: "p-SVA"}
	c.Work = []wire.WorkItem{{Key: "SVA-1", Title: "A task", Assignee: "@builder", State: "working", Branch: "quadit/SVA-1-a-task", FromChat: true}}
	return c
}

// anywhere is a run in chat key of no project (C18f): its claim says
// neither project nor folder.
func (w *world) anywhere(key string, items ...wire.Item) wire.Claim {
	c := w.chat(key, items...)
	c.Chat = wire.ClaimOwner{ID: id.New(), ThreadID: id.New(), Key: key, Title: "Look around"}
	c.FolderLabel, c.Work = "", nil
	return c
}

// starts are the program's starts so far.
func (w *world) starts() []fakeagent.Record {
	var out []fakeagent.Record
	for _, r := range fakeagent.Records(w.record) {
		if r.PID != 0 && r.Argv != nil {
			out = append(out, r)
		}
	}
	return out
}

// ready waits for the program's handler of a stop to be in place: a stop
// sent before it would find the system's own.
func (w *world) ready(t *testing.T) {
	t.Helper()
	eventually(t, "the program's handler of a stop", func() bool {
		return slices.ContainsFunc(fakeagent.Records(w.record), func(r fakeagent.Record) bool { return r.Ready })
	})
}

// fixture plays a fixture of the program's output, then exits as its
// header says.
func fixture(name string, exit int, stderr string) []fakeagent.Step {
	path, _ := filepath.Abs(filepath.Join("testdata", "programs", name+".jsonl")) // the program runs in its folder
	steps := []fakeagent.Step{{LinesFrom: path}}
	if stderr != "" {
		steps = append(steps, fakeagent.Step{Err: stderr})
	}
	return append(steps, fakeagent.Step{Exit: &exit})
}

// pacedFixture is a recorded fixture played at the pace it was recorded
// at: its lines as far apart as they came.
func pacedFixture(name string, exit int) []fakeagent.Step {
	steps := fixture(name, exit, "")
	steps[0].Paced = true
	return steps
}
