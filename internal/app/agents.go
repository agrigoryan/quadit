package app

// The install's agents in this process (runners design v3.2, 3.1): this
// machine's host id, the hold taken at the start whatever agents on or
// off says, and while it is held the runner, which does the recovery pass
// and opens admission after it and the quiet. A hold lost is taken again;
// "run agents here" rebinds it. At the end, the runner closes admission,
// stops every claim and has the writes' share of the one deadline.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner"
	"github.com/agrigoryan/quadit/internal/runner/masker"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/store"
)

// agentsOff keeps every server of this process from holding the agents:
// a test's.
var agentsOff bool

// agentsRetry is how long a take waits before it tries again: the lock
// busy, the hold another machine's, a database that did not answer.
const agentsRetry = 5 * time.Second

// agentsDeadline is D, the whole time the runner has to stop at the end
// (3.1: its last 5 s kept for the writes).
const agentsDeadline = 30 * time.Second

// agents is this process's part in the install's agents (server.AgentsHost).
type agents struct {
	e       *engine.Engine
	log     *slog.Logger
	dir     string // <data>/agents
	host    string
	canHold bool
	deps    runner.Deps // all but Engine and Fence

	mu      sync.Mutex
	closed  bool           // the loop ended: a rebind is taken no more
	heres   sync.WaitGroup // the rebinds under way
	hold    *engine.Hold
	runner  *runner.Runner    // the one running under hold, while one does
	rebound chan *engine.Hold // a hold the rebind took, for the loop
	done    chan struct{}
}

// hostID reads <data>/agents/host, or makes it: a random id, made once,
// readable by this user alone.
func hostID(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "host")
	raw, err := createWhole(path, []byte(id.New()+"\n"))
	if err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	host := strings.TrimSpace(string(raw))
	if !id.Valid(host) {
		return "", fmt.Errorf("%s does not hold a host id; put back the file from a backup of this folder, or remove it to make this machine a new host", path)
	}
	return host, nil
}

// newAgents makes the agents' part of a server that may hold them; its
// engine is set before it runs.
func newAgents(log *slog.Logger, data string, deps runner.Deps) (*agents, error) {
	dir := filepath.Join(data, "agents")
	host, err := hostID(dir)
	if err != nil {
		return nil, err
	}
	a := &agents{log: log, dir: dir, host: host, canHold: true, rebound: make(chan *engine.Hold, 1), done: make(chan struct{})}
	deps.Dir = dir
	deps.Logger = log
	deps.Parallel = func() int {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		var s core.AgentSettings
		if _, err := store.Find(ctx, a.e.Store().In(""), &s, store.Eq("id", 1)); err != nil || s.Parallel < 1 {
			return 1
		}
		return s.Parallel
	}
	a.deps = deps
	return a, nil
}

func (a *agents) HostID() string { return a.host }
func (a *agents) CanHold() bool  { return a.canHold }

func (a *agents) Holding() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.hold != nil && a.hold.Why() == nil
}

// errNoRunner is Await's answer while no runner runs here: the caller
// reads the operation's row instead.
var errNoRunner = errors.New("no runner runs in this process")

// Wake tells the runner, if one runs here, that something changed.
func (a *agents) Wake() {
	a.mu.Lock()
	r := a.runner
	a.mu.Unlock()
	if r != nil {
		r.Wake()
	}
}

// Await waits for an operation's outcome from the runner running here.
func (a *agents) Await(ctx context.Context, op string) (seam.Outcome, error) {
	a.mu.Lock()
	r := a.runner
	a.mu.Unlock()
	if r == nil {
		return seam.Outcome{}, errNoRunner
	}
	return r.Await(ctx, op)
}

// Here is "run agents here": the rebind, then the runner under the new
// hold.
func (a *agents) Here(ctx context.Context, seenHost string, seenFence int64) error {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return errStopping
	}
	a.heres.Add(1)
	a.mu.Unlock()
	defer a.heres.Done()
	var h *engine.Hold
	var err error
	if seenHost == "" {
		// Never taken: the first take binds it.
		h, err = a.e.TakeHold(ctx, engine.HoldOptions{Host: a.host})
		if errors.Is(err, engine.ErrHeldElsewhere) {
			err = engine.ErrHoldChanged
		}
	} else {
		h, err = a.e.RebindHold(ctx, engine.HoldOptions{Host: a.host}, seenHost, seenFence)
	}
	if err != nil {
		return err
	}
	// Handed to the loop under mu, so the loop's end (closeRebinds) sees
	// it or this sees the loop ended.
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		h.Close()
		return errStopping
	}
	select {
	case a.rebound <- h:
		return nil
	default:
		h.Close()
		return engine.ErrHoldChanged
	}
}

// errStopping is a rebind asked as this server stops.
var errStopping = &engine.Error{Code: engine.CodeConflict, Message: "this server is stopping: run the agents here once it has started again"}

// closeRebinds ends the rebinds as the loop ends (S27): no more is
// taken, those under way end, and a hold one took that the loop will not
// serve is let go.
func (a *agents) closeRebinds() {
	a.mu.Lock()
	a.closed = true
	a.mu.Unlock()
	a.heres.Wait()
	for {
		select {
		case h := <-a.rebound:
			h.Close()
		default:
			return
		}
	}
}

// run holds the agents until ctx ends: it takes the hold, runs the runner
// while it holds, and takes it again after a loss.
func (a *agents) run(ctx context.Context) {
	defer close(a.done)
	defer a.closeRebinds()
	for ctx.Err() == nil {
		h, err := a.take(ctx)
		if err != nil {
			continue
		}
		a.serve(ctx, h)
	}
}

// take takes the hold, or waits for the next try or a rebind.
func (a *agents) take(ctx context.Context) (*engine.Hold, error) {
	h, err := a.e.TakeHold(ctx, engine.HoldOptions{Host: a.host})
	if err == nil {
		return h, nil
	}
	switch {
	case errors.Is(err, engine.ErrHeldElsewhere):
		a.log.Debug("another machine runs the agents: this server serves people only")
	case errors.Is(err, engine.ErrLockBusy):
		a.log.Info("another process holds the agents' lock; trying again")
	case ctx.Err() == nil:
		a.log.Warn("the agents' hold was not taken; trying again", "err", err)
	}
	select {
	case <-ctx.Done():
	case h := <-a.rebound:
		return h, nil
	case <-time.After(agentsRetry):
	}
	return nil, err
}

// serve runs the runner under h until ctx ends or h is lost; a rebind
// replaces h.
func (a *agents) serve(ctx context.Context, h *engine.Hold) {
	for h != nil {
		a.mu.Lock()
		a.hold = h
		a.mu.Unlock()
		a.log.Info("this server runs the agents", "fence", h.Fence(), "binding", h.Binding())
		next := a.runUnder(ctx, h)
		h.Close()
		a.mu.Lock()
		a.hold = nil
		a.mu.Unlock()
		h = next
	}
}

// runUnder runs the runner under h: until ctx ends (the runner stops in
// its deadline), h is lost, or a rebind took a new hold, which it returns.
func (a *agents) runUnder(ctx context.Context, h *engine.Hold) *engine.Hold {
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	writes, endWrites := writesFor(runCtx, h.Lost(), agentsDeadline)
	defer endWrites() // once the runner returned
	deps := a.deps
	eng := a.e.Runner(writes, h)
	eng.Stopping = runCtx.Done()
	deps.Engine, deps.Fence = eng, seam.Fence(h.Fence())
	r, err := runner.New(deps)
	if err != nil {
		a.log.Error("the agents cannot run", "err", err)
		select {
		case <-ctx.Done():
		case <-time.After(agentsRetry):
		}
		return nil
	}
	eng.Wake = r.Wake // set before Run: the engine's writes wake the runner
	a.mu.Lock()
	a.runner = r
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.runner = nil
		a.mu.Unlock()
	}()
	ended := make(chan error, 1)
	go func() { ended <- r.Run(runCtx) }()
	var next *engine.Hold
	select {
	case err := <-ended:
		// A failed pass (a refused Settle) or a fault: the hold is let
		// go, and taken again after a while.
		a.ended(err)
		if err != nil && ctx.Err() == nil {
			select {
			case <-ctx.Done():
			case <-time.After(agentsRetry):
			}
		}
		return nil
	case <-h.Lost():
		a.log.Error("the agents' hold was lost: every claim stops", "err", h.Why())
	case next = <-a.rebound:
	}
	stop()
	a.ended(<-ended)
	return next
}

// writesFor is the context of the engine's writes for a runner that runs
// under run (S8): it outlives run's end by deadline, so the runner's last
// End, Finish and Reaped are written as it stops; it ends at once when the
// hold is lost (lost closes), and with its cancel, once the runner
// returned.
func writesFor(run context.Context, lost <-chan struct{}, deadline time.Duration) (context.Context, context.CancelFunc) {
	writes, cancel := context.WithCancel(context.WithoutCancel(run))
	go func() {
		defer cancel()
		select {
		case <-lost:
			return
		case <-writes.Done():
			return
		case <-run.Done():
		}
		t := time.NewTimer(deadline)
		defer t.Stop()
		select {
		case <-lost:
		case <-writes.Done():
		case <-t.C:
		}
	}()
	return writes, cancel
}

func (a *agents) ended(err error) {
	if err != nil && !errors.Is(err, seam.ErrFence) {
		a.log.Error("the agents stopped", "err", err)
	}
}

// wait waits for the agents to stop, at most the deadline.
func (a *agents) wait() bool {
	select {
	case <-a.done:
		return true
	case <-time.After(agentsDeadline):
		return false
	}
}

// runnerDeps are what the runner is given by the server: the
// environment snapshot, this binary, the loopback address runs reach, the
// masker with the server's own values, and the pass list (passList).
func runnerDeps(o *Options, runURL, appKey string, secret []byte, pass []string) (runner.Deps, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return runner.Deps{}, fmt.Errorf("the programs' home: %w", err)
	}
	self, err := os.Executable()
	if err != nil {
		return runner.Deps{}, fmt.Errorf("this program's path: %w", err)
	}
	machine, _ := os.Hostname()
	m := masker.New()
	for _, v := range []string{o.DB, string(secret), appKey} {
		if len(v) >= masker.MinValue {
			if err := m.Register(v, masker.Secret); err != nil {
				return runner.Deps{}, err
			}
		}
	}
	return runner.Deps{Env: system.SnapshotEnvironment(), Home: home, Quadit: self, RunURL: runURL, Machine: machine, Masker: m, PassEnv: pass}, nil
}

// passName is a name the pass list may hold: a variable's, or its start
// with * after it.
var passName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\*?$`)

// passList is --agents-pass-env as written: names between commas, NAME*
// for those starting so. A name that is none refuses the start.
func passList(written string) ([]string, error) {
	var pass []string
	for name := range strings.SplitSeq(written, ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if !passName.MatchString(name) {
			return nil, fmt.Errorf("%q is not a variable's name, nor a name's start with * after it", name)
		}
		pass = append(pass, name)
	}
	return pass, nil
}
