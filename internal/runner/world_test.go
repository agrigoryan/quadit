package runner

import (
	"cmp"
	"context"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/fakeagent"
	"github.com/agrigoryan/quadit/internal/runner/masker"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/seam/seamtest"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// testTimings are the runner's times made short, so no test waits on the
// real ones; the idle watchdog's limit stays, driven by the test clock.
func testTimings() *timings {
	return &timings{
		round: 20 * time.Millisecond, items: 10 * time.Millisecond, retryFirst: 5 * time.Millisecond, retryMost: 20 * time.Millisecond, writesAfter: 5 * time.Second,
		idleStart: 5 * time.Minute, idle: 30 * time.Minute, idleInCall: 6 * time.Hour, quiet: defaultQuiet, watchdogTick: 5 * time.Millisecond,
		ladders: system.Ladders{Stop: []system.LadderStep{{Sig: system.SigInterrupt, Within: 2 * time.Second}, {Sig: system.SigTerminate, Within: time.Second}, {Sig: system.SigKill, Within: time.Second}},
			Infra: []system.LadderStep{{Sig: system.SigTerminate, Within: time.Second}, {Sig: system.SigKill, Within: time.Second}}, Force: []system.LadderStep{{Sig: system.SigKill, Within: time.Second}}, Poll: 2 * time.Millisecond},
		drain: 2 * time.Second, attemptWaits: []time.Duration{5 * time.Millisecond, 5 * time.Millisecond},
		sessionQuiet: 5 * time.Minute, sessionCheck: 10 * time.Millisecond, probeWithin: 10 * time.Second, modelsWithin: 10 * time.Second, planWithin: 10 * time.Second, signInWithin: time.Minute, modelsFirst: time.Hour, modelsEvery: time.Hour,
		setupWithin: 10 * time.Second, goneWithin: 2 * time.Second, asleep: true, opLockWait: 100 * time.Millisecond,
	}
}

// testClock is a clock a test moves: the wall clock is the real one; the
// time awake is the real one, or, once held, only what advance adds.
type testClock struct {
	mu        sync.Mutex
	start     time.Time
	held      bool
	awakeHeld time.Duration
}

func (c *testClock) Now() time.Time { return time.Now() }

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

// world is a host the runner works on: its <data>/agents, the projects'
// folders (plain folders, SVA and GAM), the fake engine that grants it
// claims, and one program played by fakeagent.
type world struct {
	t       *testing.T
	root    string
	dir     string // <data>/agents
	home    string
	folders map[string]string // project key → folder
	eng     *seamtest.Engine
	fence   seam.Fence
	program string
	scripts string
	record  string
	quadit  string
	clock   *testClock
	times   *timings
	env     []string // more of the runner's environment
	pass    []string // more of it the program gets (Deps.PassEnv)
	masker  *masker.Masker
	logs    *syncBuffer

	mu       sync.Mutex
	queued   []*seam.Grant
	granted  map[string]*seam.Grant // run → its grant, once granted
	ending   []seam.Ending
	parallel int
	leftDone map[string]chan struct{} // group record id → closed once leaveGroup's reaper released it
	// What Pending lists beside: operations until finished, requests until
	// answered, the others as they are.
	ops      []seam.QueuedOp
	due      []seam.DueTree
	requests []seam.Request
	sources  []string
	trees    []seam.TreeToSee
	written  map[string][]wire.Item // run → what its person wrote meanwhile, not given yet
	gave     int                    // the times some of it was given

	r      *Runner
	cancel context.CancelFunc
	done   chan error
}

// syncBuffer is what the runner logs, read while it logs more.
type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// newWorld makes a host with folders for SVA and GAM, whose program plays
// scripts, one per start.
func newWorld(t *testing.T, program string, scripts ...[]fakeagent.Step) *world {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, root: root, dir: filepath.Join(root, "data", "agents"), home: filepath.Join(root, "home"), program: program, fence: 7,
		scripts: filepath.Join(root, "scripts.json"), record: filepath.Join(root, "record.jsonl"), quadit: filepath.Join(root, "bin", "quadit"),
		clock: &testClock{start: time.Now()}, times: testTimings(), folders: map[string]string{}, masker: masker.New(), logs: &syncBuffer{},
		granted: map[string]*seam.Grant{}, parallel: 1}
	w.eng = &seamtest.Engine{Fence: w.fence, GrantFor: w.grantFor, Work: w.work, GiveFor: w.giveFor}
	for _, key := range []string{"SVA", "GAM"} {
		folder := filepath.Join(root, strings.ToLower(key))
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		w.folders[key] = folder
	}
	if _, err := system.LookPathIn("git", system.EnvironmentOf(testGitEnv())); err != nil {
		t.Skip("no git: ", err)
	}
	w.play(scripts...)
	t.Cleanup(func() {
		w.stop()
		killRecorded(w.record)
		// Abandon settles a grant of unknown result alone: never a claim
		// that was prepared or launched (the engine refuses it launched).
		started := map[string]bool{}
		batches := map[string]*seam.ItemsWrite{}
		for _, c := range w.eng.Calls() {
			// Every transcript write has its batch id, and one id is one
			// batch's, sent again as it was.
			if c.Method == "Items" && c.Items != nil {
				if was := batches[c.Items.Batch]; !id.Valid(c.Items.Batch) || was != nil && !reflect.DeepEqual(was, c.Items) {
					t.Errorf("the batch %q of %+v, before %+v", c.Items.Batch, c.Items, was)
				}
				batches[c.Items.Batch] = c.Items
			}
			switch {
			case c.Method == "Preparing" || c.Method == "Launched":
				started[c.Op] = true
			case c.Method == "Abandon" && started[c.Op]:
				t.Errorf("the claim %s was abandoned after it started", c.Op)
			}
		}
		if t.Failed() {
			t.Log(w.said())
		}
	})
	return w
}

// said is what the runner logged and each run's log, for a failure's
// message.
func (w *world) said() string {
	var b strings.Builder
	b.WriteString("\nthe runner logged:\n" + w.logs.String())
	logs, _ := os.ReadDir(filepath.Join(w.dir, dirLogs))
	for _, l := range logs {
		raw, _ := os.ReadFile(filepath.Join(w.dir, dirLogs, l.Name()))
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

func (w *world) deps() Deps {
	exe, err := os.Executable()
	if err != nil {
		w.t.Fatal(err)
	}
	env := append(testGitEnv(), "FAKEAGENT="+w.program, "FAKEAGENT_SCRIPTS="+w.scripts, "FAKEAGENT_RECORD="+w.record,
		"QUADIT_TOKEN=a-login-of-the-person", "CLAUDECODE=1")
	env = append(env, w.env...)
	return Deps{Engine: w.eng, Fence: w.fence, Dir: w.dir, Env: system.EnvironmentOf(env), Home: w.home, PassEnv: append([]string{"FAKEAGENT*"}, w.pass...),
		Programs: map[string]string{w.program: exe}, Quadit: w.quadit, RunURL: "http://127.0.0.1:1", Machine: "Test Mac", Masker: w.masker,
		Logger: slog.New(slog.NewTextHandler(w.logs, nil)), Clock: w.clock, Parallel: func() int {
			w.mu.Lock()
			defer w.mu.Unlock()
			return w.parallel
		}, times: w.times}
}

// serve starts the runner.
func (w *world) serve() {
	w.t.Helper()
	r, err := New(w.deps())
	if err != nil {
		w.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	w.mu.Lock()
	w.r, w.cancel, w.done = r, cancel, make(chan error, 1)
	w.mu.Unlock()
	go func() { w.done <- r.Run(ctx) }()
}

// stop stops the runner and gives what Run returned.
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

// grantFor is the fake engine's grant: the next queued, of the claim id
// reserved.
func (w *world) grantFor(claimID string) (*seam.Grant, seam.Wait, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.queued) == 0 {
		return nil, seam.Wait{Reasons: []string{"none_requested"}}, nil
	}
	g := w.queued[0]
	w.queued = w.queued[1:]
	g.Ref.ClaimID, g.Ref.Fence = claimID, w.fence
	w.granted[g.Ref.Run] = g
	return g, seam.Wait{}, nil
}

// work is the fake engine's Pending: the claims to end, the operations
// not finished, the requests not answered, the clean-ups due, the
// sources and trees as the test set them.
func (w *world) work() seam.Work {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := seam.Work{Ending: slices.Clone(w.ending), Sources: slices.Clone(w.sources), Trees: slices.Clone(w.trees)}
	for run := range w.written {
		if g := w.granted[run]; g != nil {
			out.Messages = append(out.Messages, g.Ref.ClaimID)
		}
	}
	cleaned := map[string]bool{}
	for _, c := range w.eng.Of("Start") {
		if o, ok := w.eng.Outcome(c.Op); ok && o.State == seam.OpDone {
			cleaned[c.Start.Tree] = true
		}
	}
	for _, d := range w.due {
		if !cleaned[d.Tree] {
			out.Cleanups = append(out.Cleanups, d)
		}
	}
	for _, q := range w.ops {
		if _, ended := w.eng.Outcome(q.ID); !ended {
			out.Operations = append(out.Operations, q)
		}
	}
	for _, r := range w.requests {
		if len(w.eng.Answers(r.ID)) == 0 {
			out.Requests = append(out.Requests, r)
		}
	}
	return out
}

// request queues a grant, and gives its run.
func (w *world) request(g *seam.Grant) string {
	w.mu.Lock()
	w.queued = append(w.queued, g)
	w.mu.Unlock()
	if w.r != nil {
		w.r.Wake()
	}
	return g.Ref.Run
}

// write is run's person writing text while it works: an item as the
// engine has it, which it gives the run once. It gives the item's id.
func (w *world) write(run, text string) string {
	it := wire.Item{ID: id.New(), Seq: 50, Type: "comment", Author: "@bea", Text: text}
	w.mu.Lock()
	if w.written == nil {
		w.written = map[string][]wire.Item{}
	}
	w.written[run] = append(w.written[run], it)
	w.mu.Unlock()
	w.r.Wake()
	return it.ID
}

// giveFor is the fake engine's Give: what was written and not given.
func (w *world) giveFor(ref seam.ClaimRef) []seam.Item {
	w.mu.Lock()
	defer w.mu.Unlock()
	items := w.written[ref.Run]
	delete(w.written, ref.Run)
	if len(items) > 0 {
		w.gave++
	}
	return items
}

// given is how many times what was written was given.
func (w *world) given() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.gave
}

// heard are the messages the program said it took, in order.
func (w *world) heard() []string {
	var out []string
	for _, r := range fakeagent.Records(w.record) {
		if r.Heard != "" {
			out = append(out, r.Heard)
		}
	}
	return out
}

// source is project key's folder as a grant gives it, worked in place.
func (w *world) source(key string, main bool) seam.GrantSource {
	w.t.Helper()
	identity, err := system.FolderIdentity(w.folders[key])
	if err != nil {
		w.t.Fatal(err)
	}
	return seam.GrantSource{ID: "s-" + key, Project: key, Path: w.folders[key], FolderID: identity, Mode: wire.ModeInPlace, Main: main}
}

// grant is a run of the world's agent on task key, in its project's
// folder, asked by @bea.
func (w *world) grant(key string, items ...wire.Item) *seam.Grant {
	w.t.Helper()
	token, _ := auth.NewAPIToken()
	project, _, _ := strings.Cut(key, "-")
	if len(items) == 0 {
		items = []wire.Item{{ID: id.New(), Seq: 41, Type: "assigned", Author: "@bea", Text: "Please add hello to the readme."}}
	}
	return &seam.Grant{Ref: seam.ClaimRef{Run: id.New()}, Token: token, Workspace: id.New(),
		Agent:   seam.GrantAgent{Handle: "@builder", Name: "Builder", Program: w.program},
		Task:    wire.ClaimOwner{ID: id.From("task", key), Key: key, Title: "A task", ProjectKey: project, ProjectID: "p-" + project},
		AskedBy: "@bea", NextOrdinal: 1, Items: items, Sources: []seam.GrantSource{w.source(project, true)}}
}

// chat is a run of the world's agent in chat key of no project (§9), with
// GAM's folder open to it.
func (w *world) chat(key string, items ...wire.Item) *seam.Grant {
	g := w.grant("SVA-1", items...)
	if len(items) == 0 {
		g.Items = []wire.Item{{ID: id.New(), Seq: 80, Type: "comment", Author: "@bea", Text: "Look around."}}
	}
	g.Task, g.Chat = wire.ClaimOwner{}, wire.ClaimOwner{ID: id.New(), Key: key, Title: "Look around", ThreadID: id.New()}
	g.Sources = []seam.GrantSource{w.source("GAM", false)}
	return g
}

// claimOf is the claim id run was granted under ("" before).
func (w *world) claimOf(run string) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if g := w.granted[run]; g != nil {
		return g.Ref.ClaimID
	}
	return ""
}

// waitFor waits for ok.
func (w *world) waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	eventuallyWithin(t, 20*time.Second, what, ok)
}

// ends are run's End calls committed.
func (w *world) ends(run string) []wire.Ended {
	var out []wire.Ended
	claim := w.claimOf(run)
	for _, c := range w.eng.Of("End") {
		if c.Op == claim && claim != "" && c.Err == nil {
			out = append(out, *c.End)
		}
	}
	return out
}

// waitEnd waits for run's End, and its Reaped.
func (w *world) waitEnd(t *testing.T, run string) wire.Ended {
	t.Helper()
	w.waitFor(t, "the run's end", func() bool { return len(w.ends(run)) > 0 })
	w.waitReaped(t, run)
	return w.ends(run)[0]
}

// reaped says whether run's claim was reaped.
func (w *world) reaped(run string) bool {
	claim := w.claimOf(run)
	return claim != "" && slices.ContainsFunc(w.eng.Of("Reaped"), func(c seamtest.Call) bool { return c.Op == claim && c.Err == nil })
}

func (w *world) waitReaped(t *testing.T, run string) {
	t.Helper()
	w.waitFor(t, "the claim reaped", func() bool { return w.reaped(run) })
}

// accepted is run's accept, once one committed.
func (w *world) accepted(run string) *wire.Accepted {
	claim := w.claimOf(run)
	for _, c := range w.eng.Of("Accept") {
		if c.Op == claim && claim != "" && c.Err == nil {
			return c.Accept
		}
	}
	return nil
}

// writes are run's Items writes committed, in order.
func (w *world) writes(run string) []wire.ItemsWrite {
	var out []wire.ItemsWrite
	claim := w.claimOf(run)
	for _, c := range w.eng.Of("Items") {
		if c.Op == claim && claim != "" && c.Err == nil {
			out = append(out, *c.Items)
		}
	}
	return out
}

// transcript is run's items as the engine holds them: each ordinal's last
// write.
func (w *world) transcript(run string) []wire.RunItem {
	items := map[int]wire.RunItem{}
	for _, write := range w.writes(run) {
		for _, it := range write.Items {
			items[it.Ordinal] = it
		}
	}
	var out []wire.RunItem
	for _, o := range slices.Sorted(maps.Keys(items)) {
		out = append(out, items[o])
	}
	return out
}

// stages are the stages run's writes said, in order.
func (w *world) stages(run string) []string {
	var out []string
	for _, write := range w.writes(run) {
		if write.Stage != "" && (len(out) == 0 || out[len(out)-1] != write.Stage) {
			out = append(out, write.Stage)
		}
	}
	return out
}

// askStop puts run's claim in Pending's endings, and wakes the runner.
func (w *world) askStop(run string, force bool) {
	w.mu.Lock()
	claim := ""
	if g := w.granted[run]; g != nil {
		claim = g.Ref.ClaimID
	}
	w.ending = append(w.ending, seam.Ending{Run: run, ClaimID: claim, Why: "stop", Force: force})
	w.mu.Unlock()
	w.r.Wake()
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

// itemsSaid are a transcript's items in short: kind, tool, state, and the
// title, else the body; each with its time.
func itemsSaid(items []wire.RunItem) []string {
	var out []string
	for _, it := range items {
		kind := it.Kind
		if it.Tool != "" {
			kind += ":" + it.Tool
		}
		line := kind + " " + it.State + " " + cmp.Or(it.Title, it.Body)
		if it.StartedAt == 0 {
			line += " (no time)"
		}
		out = append(out, line)
	}
	return out
}

// working is a program that says it started and works until stopped.
var working = []fakeagent.Step{
	{Out: `{"type":"system","subtype":"init","session_id":"{session}"}`},
	{Out: `{"type":"assistant","message":{"content":[{"type":"text","text":"Working."}]}}`},
	{UntilSignal: []string{"{}"}},
}
