package runner

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/locks"
	"github.com/agrigoryan/quadit/internal/runner/masker"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// Deps are what the app gives the runner (§2.2): every outside thing it
// uses, so it reads no process-global state (no os.Environ, home,
// working directory or signal).
type Deps struct {
	Engine seam.Engine
	// Fence is the hold's fence, taken by the app before New.
	Fence seam.Fence
	// Dir is <data>/agents, this host's own.
	Dir string
	// Env is the environment snapshot, taken once; Home the programs'
	// home when a grant names none; PassEnv what programs and setup
	// scripts are passed of Env beyond the rules (§10).
	Env     system.Environment
	Home    string
	PassEnv []string
	// Programs are the agent programs' paths by name, given explicitly;
	// nil: found on Env's PATH at the probe.
	Programs map[string]string
	// Quadit is this binary, put first on a program's PATH; RunURL the
	// holder's loopback address a run's quadit commands reach.
	Quadit string
	RunURL string
	// Machine is this computer's name, as the prompts say it.
	Machine string
	// Masker is the one masker: the app registers its own values
	// (QUADIT_DB, QUADIT_SECRET, the app key, storage credentials); the
	// runner adds each run token and the program family values it gives.
	Masker *masker.Masker
	Logger *slog.Logger
	Clock  Clock
	// Parallel is how many claims this host holds at most (the engine's
	// rule too); nil: one.
	Parallel func() int

	times *timings // a test's own
}

// Clock is the runner's two clocks: the wall clock, and the time awake
// (the monotonic clock, which stops while the computer sleeps).
type Clock interface {
	Now() time.Time
	Awake() time.Duration
}

// SystemClock is the computer's clocks, the time awake counted from now.
func SystemClock() Clock { return systemClock{start: time.Now()} }

type systemClock struct{ start time.Time }

func (c systemClock) Now() time.Time       { return time.Now() }
func (c systemClock) Awake() time.Duration { return time.Since(c.start) }

// timings are every waiting time of the runner, in one place.
type timings struct {
	round        time.Duration    // the holder's loop, without a Wake
	items        time.Duration    // the transcript's batches are coalesced this long
	itemsBeat    <-chan time.Time // a test's own beat in place of items
	retryFirst   time.Duration    // a write that did not commit is tried again after this, doubling
	retryMost    time.Duration
	writesAfter  time.Duration // after the runner's ctx ends, writes go on this long (§4.3: reserved for End, Reaped)
	idle         time.Duration // the idle watchdog, in time awake: how long a program may print nothing
	idleStart    time.Duration // the same before the agent began on what it was given: nothing is lost by stopping it, and a person waits
	idleInCall   time.Duration // the same while a tool or a subagent it started has not ended: a build prints nothing here
	quiet        quietTimes    // when an agent gone quiet is asked to look (quiet.go)
	watchdogTick time.Duration
	ladders      system.Ladders
	drain        time.Duration   // the pipes after the program exited
	attemptWaits []time.Duration // before the second and third attempt
	sessionQuiet time.Duration   // a session written outside the runner more recently is not resumed yet
	sessionCheck time.Duration
	probeWithin  time.Duration // one probe at most
	modelsWithin time.Duration // one program asked for its models, at most
	planWithin   time.Duration // one program asked how much of its plan is used, at most
	signInWithin time.Duration // a person's sign-in in their browser, at most
	modelsFirst  time.Duration // from the start until they are asked for their models: the work that waited starts first
	modelsEvery  time.Duration // the programs are asked for their models again: one that updated itself offers others
	setupWithin  time.Duration // a worktree's setup, at most
	goneWithin   time.Duration // a group's hold file freed after its leader ended, at most
	gitWithin    time.Duration // the claim's own git (0: place.GitWithin)
	sourceCheck  time.Duration // a source check in all (0: 30 s)
	opLockWait   time.Duration // an operation's first lock (0: opLockWait)
	asleep       bool          // a test's: nothing is kept awake
}

func defaultTimings() *timings {
	return &timings{
		round: 5 * time.Second, items: 400 * time.Millisecond, retryFirst: 500 * time.Millisecond, retryMost: 15 * time.Second, writesAfter: 25 * time.Second,
		idleStart: 5 * time.Minute, idle: 30 * time.Minute, idleInCall: 6 * time.Hour, quiet: defaultQuiet, watchdogTick: 10 * time.Second, ladders: system.DefaultLadders(), drain: 5 * time.Second,
		attemptWaits: []time.Duration{10 * time.Second, time.Minute}, sessionQuiet: 5 * time.Minute, sessionCheck: 30 * time.Second,
		probeWithin: 10 * time.Second, modelsWithin: 45 * time.Second, planWithin: 30 * time.Second, signInWithin: 10 * time.Minute, modelsFirst: 2 * time.Second, modelsEvery: 6 * time.Hour, setupWithin: 8 * time.Minute, goneWithin: 2 * time.Second,
	}
}

// Runner is the component: the grant loop, its claims, and the holder's
// loop over Pending. It implements seam.Host.
type Runner struct {
	d      Deps
	t      *timings
	log    *slog.Logger
	groups *system.Groups
	locks  *locks.Table
	env    []string // Deps.Env's variables
	hooks  string   // an empty hooks folder: the runner's own git runs no hook
	// workID and removedID are the identities of work/ and removed/, read
	// as Run starts: the trees' facts are read only under them (§5.1).
	workID, removedID string

	wake chan struct{}
	lost chan struct{} // closed once a fenced write was refused: fail-stop
	lose sync.Once

	mu           sync.Mutex
	reading      sync.Mutex // held while the programs are asked for their models
	probing      sync.Mutex // one probe of the programs at a time
	admit        bool
	reserved     map[string]*claim            // claim ids reserved: nil while its Grant is out, or being abandoned
	stopped      map[string]bool              // claims Pending said must end (true: at once)
	programs     map[string]wire.ProgramFound // as last probed
	setup        string                       // the setup they were probed in
	signIns      map[string]*signIn           // the sign-in under way, by program
	waits        map[string]*opWait
	owned        map[string]bool            // the operations the dispatcher owns, from registration to Finish
	cleanups     map[string]*cleanupBackoff // by tree
	ops          sync.WaitGroup
	eng          seam.Engine     // d.Engine behind the fence guard (fence.go)
	alive        context.Context // ended by failStop: every context of work is under it
	kill         context.CancelFunc
	retainedSet  map[string]*retained      // what is kept until its groups are proven gone (retain.go)
	passing      atomic.Pointer[passTally] // the recovery pass running, counting what it finds
	saidMu       sync.Mutex
	refusalsSaid map[string]time.Time // the engine's refusals said in the log, by call and reason (fence.go)
	chores       map[string]bool      // the holder's own acts under way (a source check, an inspection, a request), by what they act on
	choresWG     sync.WaitGroup
	fetched      map[string]time.Time // when a branch that work is awaited in was last fetched (arrivals.go)
	closed       bool                 // admission closed for good: the runner stops
	tools        place.Tools          // git, caffeinate and Git for Windows' sh, found once
	claims       sync.WaitGroup
}

var _ seam.Host = (*Runner)(nil)

// New is the runner of d. Nothing runs before Run.
func New(d Deps) (*Runner, error) {
	switch {
	case d.Engine == nil:
		return nil, errors.New("the runner needs its engine")
	case d.Dir == "" || !filepath.IsAbs(d.Dir):
		return nil, errors.New("the runner needs its folder, an absolute path")
	case d.Home == "":
		return nil, errors.New("the runner needs a home for its programs")
	case d.Masker == nil:
		return nil, errors.New("the runner needs the masker")
	}
	for name, path := range d.Programs {
		if !filepath.IsAbs(path) {
			return nil, fmt.Errorf("the program %s is given by %q: a program is given by its full path", name, path)
		}
	}
	t := d.times
	if t == nil {
		t = defaultTimings()
	}
	r := &Runner{d: d, t: t, log: cmp.Or(d.Logger, slog.New(slog.DiscardHandler)), locks: locks.NewTable(), env: d.Env.Vars(),
		wake: make(chan struct{}, 1), lost: make(chan struct{}), reserved: map[string]*claim{}, stopped: map[string]bool{}, signIns: map[string]*signIn{},
		programs: map[string]wire.ProgramFound{}, waits: map[string]*opWait{},
		owned: map[string]bool{}, cleanups: map[string]*cleanupBackoff{}, chores: map[string]bool{}, fetched: map[string]time.Time{}, retainedSet: map[string]*retained{}}
	r.eng = guarded{e: d.Engine, r: r}
	r.log = slog.New(maskedHandler{h: r.log.Handler(), mask: d.Masker.Text}) // the server's log is masked as a run's is
	r.alive, r.kill = context.WithCancel(context.Background())
	if r.d.Clock == nil {
		r.d.Clock = SystemClock()

	}
	return r, nil
}

// The folders of <data>/agents (§2.3).
const (
	dirWork    = "work"
	dirRemoved = "removed"
	dirApart   = "apart" // an operation's own folder, by its id (place.MakeApart)
	dirChats   = "chats"
	dirClones  = "clones"
	dirHomes   = "homes"
	dirLocks   = "locks"
	dirGroups  = "groups"
	dirLogs    = "logs"
	dirProbe   = "probe"
	dirHooks   = "hooks"
)

func (r *Runner) path(parts ...string) string {
	return filepath.Join(append([]string{r.d.Dir}, parts...)...)
}

// Run runs the runner until ctx ends, or the hold is lost (seam.ErrFence).
// Its folders are made, the programs probed, then the loop: on each Wake
// and every round, Pending is read once and acted on, and grants are
// asked for while the reservations allow. Once ctx ends, admission
// closes, every claim's program is stopped, and their last writes go on
// for a bounded while (§4.3) before Run returns.
func (r *Runner) Run(ctx context.Context) error {
	defer r.shut()
	for _, d := range []string{dirWork, dirRemoved, dirApart, dirChats, dirClones, dirHomes, dirLocks, dirGroups, dirLogs, dirProbe} {
		if err := os.MkdirAll(r.path(d), 0o700); err != nil {
			return err
		}
	}
	for _, name := range agent.KnownNames() {
		prog, _ := agent.Known(name)
		if prog.Folder().Own { // there, in the clean setup, to be signed in to before any run
			if err := agent.Furnish(prog, r.ownFolder(prog)); err != nil {
				return err
			}
		}
	}
	hooks, err := place.NoHooksDir(r.path(dirHooks))
	if err != nil {
		return err
	}
	r.hooks = hooks
	if r.workID, err = system.FolderIdentity(r.path(dirWork)); err != nil {
		return err
	}
	if r.removedID, err = system.FolderIdentity(r.path(dirRemoved)); err != nil {
		return err
	}
	if r.groups, err = system.OpenGroups(r.path(dirGroups)); err != nil {
		return err
	}
	r.groups.Admit = func() error { // no gate opens once the hold is lost
		if r.holdLost() {
			return seam.ErrFence
		}
		return nil
	}
	// What the pass and the probe do ends at once on the hold lost.
	ctx, stopPass := context.WithCancel(ctx)
	defer stopPass()
	defer context.AfterFunc(r.alive, stopPass)() //nolint:contextcheck // r.alive is the hold, not a request: it ends the pass on loss
	// Git, caffeinate and Git for Windows' sh, found once, through the
	// groups, in probe/.
	if r.tools, err = place.FindTools(ctx, r.d.Env, r.gitRun("probe", nil), r.path(dirProbe)); err != nil {
		if ctx.Err() != nil {
			return r.ended() // stopped as it began
		}
		return err
	}
	pruneLogs(r.path(dirLogs))
	for {
		done, err := r.recoverPass(ctx)
		if err != nil {
			return err
		}
		if done {
			break
		}
		if !sleepCtx(ctx, r.t.round) {
			return r.ended()
		}
	}
	_ = r.probe(ctx) // not told, its programs are asked for again with Check again
	if ctx.Err() != nil {
		return r.ended()
	}
	r.mu.Lock()
	r.admit = true
	r.mu.Unlock()
	work, stopWork := context.WithCancel(r.alive) // ended by failStop itself, before anything else runs
	defer stopWork()
	tick := time.NewTicker(r.t.round)
	defer tick.Stop()
	var grantAfter time.Time
	modelsAfter := time.Now().Round(0).Add(r.t.modelsFirst)
	for {
		// The wall clock's word: a computer that slept past it asks as it wakes.
		if now := time.Now().Round(0); now.After(modelsAfter) {
			modelsAfter = now.Add(r.t.modelsEvery)
			r.chore(work, "the programs' models", r.readModels) //nolint:contextcheck // work is the hold, not a request
		}
		r.round(ctx, work, &grantAfter)
		select {
		case <-ctx.Done():
			r.close(stopWork)
			return r.ended()
		case <-r.lost:
			r.close(stopWork)
			return seam.ErrFence
		case <-r.wake:
			grantAfter = time.Time{} // something changed: a grant may be made now
		case <-tick.C:
		}
	}
}

// close closes admission in one step, stops every claim (their programs'
// ladders at once), and waits for them: each ends within the writes'
// bound.
func (r *Runner) close(stopWork context.CancelFunc) {
	r.shut()
	stopWork()
	r.claims.Wait()
	r.ops.Wait()
	r.choresWG.Wait()
}

// shut closes admission for good, in one step, and answers every held
// call whose operation is not the dispatcher's (§4.3).
func (r *Runner) shut() {
	r.mu.Lock()
	r.admit, r.closed = false, true
	r.mu.Unlock()
	r.interruptQueued()
}

// Wake says something changed; it never blocks.
func (r *Runner) Wake() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// failStop is a refused fence: this process is no longer the holder.
// Admission closes, every claim stops at once and writes nothing more
// (§4.2).
func (r *Runner) failStop() {
	r.lose.Do(func() {
		r.log.Error("the hold's fence was refused: every claim stops, nothing more is written")
		r.kill() // every context of work ends here, before any other act
		close(r.lost)
	})
}

// ended is what Run answers once it stopped: seam.ErrFence when the
// hold was lost.
func (r *Runner) ended() error {
	if r.holdLost() {
		return seam.ErrFence
	}
	return nil
}

// holdLost says whether the fence was refused.
func (r *Runner) holdLost() bool { return isClosed(r.lost) }

// fenced fail-stops on a refused fence, and says whether err was one.
func (r *Runner) fenced(err error) bool {
	if errors.Is(err, seam.ErrFence) {
		r.failStop()
		return true
	}
	return false
}

// round is one turn of the holder's loop: Pending read once, its claims
// to end stopped; then grants asked for while the reservations allow.
// While a group record cannot be read, nothing is reaped, let go,
// dispatched or granted: it may be anyone's.
func (r *Runner) round(ctx, work context.Context, grantAfter *time.Time) {
	if ctx.Err() != nil || r.holdLost() {
		return
	}
	readable := r.recordsReadable()
	if !readable {
		r.log.Error("a group record cannot be read: nothing is reaped, dispatched or granted until it can")
	}
	w, err := r.eng.Pending(r.d.Fence)
	if r.fenced(err) {
		return
	}
	if err != nil {
		r.log.Warn("pending could not be read", "err", err)
	} else {
		r.stopEnding(work, w.Ending, readable)
		r.tellWorking(w.Messages)
		if readable {
			r.settleRetained(work)
			r.dispatch(work, w.Operations, w.Cleanups)
		}
		for _, q := range w.Requests {
			r.chore(work, "request/"+q.ID, func(ctx context.Context) { r.serveRequest(ctx, q) })
		}
		for _, p := range w.Plans {
			r.chore(work, "plan/"+p, func(ctx context.Context) { r.readPlan(ctx, p) })
		}
		for _, s := range w.Sources {
			r.chore(work, "source/"+s, func(ctx context.Context) { r.checkSource(ctx, s) })
		}
		for _, t := range w.Trees {
			r.chore(work, "tree/"+t.Tree, func(ctx context.Context) {
				if _, _, err := r.observeTree(ctx, t, ""); err != nil && !errors.Is(err, errSkipped) {
					r.log.Warn("a tree was not observed", "tree", t.Tree, "err", err)
				}
			})
		}
		for _, a := range w.Arrivals {
			r.chore(work, "arrival/"+a.Tree+" "+a.Branch, func(ctx context.Context) { r.checkArrival(ctx, a) })
		}
	}
	r.pruneAnswers()
	if readable && !r.d.Clock.Now().Before(*grantAfter) {
		r.grants(work, grantAfter)
	}
}

// stopEnding marks each claim Pending says must end in the stopped set,
// and stops it when it is held here. One this process holds nothing of
// (an earlier holder's, settled) is reaped by the pass's rule: Reaped
// once none of its groups is left, then its records removed.
func (r *Runner) stopEnding(work context.Context, ending []seam.Ending, readable bool) {
	for _, e := range ending {
		r.mu.Lock()
		r.stopped[e.ClaimID] = r.stopped[e.ClaimID] || e.Force
		c, here := r.reserved[e.ClaimID]
		k, kept := r.retainedSet["claim/"+e.ClaimID]
		if kept {
			k.awaitEnding = false // the engine ends it: it may be reaped
		}
		r.mu.Unlock()
		switch {
		case kept:
			// tried each round (settleRetained)
		case c != nil:
			c.stop(e.Force)
		case !here && readable:
			r.chore(work, "claim/"+e.ClaimID, func(ctx context.Context) { r.reapAbsent(ctx, e.ClaimID) })
		}
	}
}

// tellWorking has each claim held here whose agent has messages waiting
// give it them.
func (r *Runner) tellWorking(claims []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range claims {
		if c := r.reserved[id]; c != nil {
			c.messages.kick()
		}
	}
}

// settleRetained tries, each round, to let go of what is kept.
func (r *Runner) settleRetained(work context.Context) {
	for _, k := range r.retainedNow() {
		r.mu.Lock()
		wait := k.awaitEnding
		r.mu.Unlock()
		if !wait {
			r.chore(work, k.key, func(ctx context.Context) { r.settle(ctx, k) })
		}
	}
}

// reapAbsent reaps a claim this process holds nothing of (an earlier
// holder's, settled): every group of it proven gone, its quarantines
// closed, Reaped, then its records removed. One not gone keeps the claim
// unreaped and reserved, tried each round.
func (r *Runner) reapAbsent(ctx context.Context, claimID string) {
	k := &retained{key: "claim/" + claimID, owns: ownedByClaim(claimID), claimID: claimID, closeAll: true}
	if !r.settle(ctx, k) {
		r.retain(k)
	}
}

// chore runs one of the holder's own acts on key in the background,
// unless one runs on key already or admission is closed.
func (r *Runner) chore(work context.Context, key string, act func(ctx context.Context)) {
	r.mu.Lock()
	if !r.admit || r.chores[key] {
		r.mu.Unlock()
		return
	}
	r.chores[key] = true
	r.choresWG.Add(1)
	r.mu.Unlock()
	r.goSafe(key, func() {
		defer func() {
			r.mu.Lock()
			delete(r.chores, key)
			r.mu.Unlock()
			r.choresWG.Done()
		}()
		act(work)
	})
}

// stopAsked is the stopped set's word on a claim: asked, and at once.
func (r *Runner) stopAsked(claimID string) (asked, force bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	force, asked = r.stopped[claimID]
	return asked, force
}

func (r *Runner) parallel() int {
	if r.d.Parallel == nil {
		return 1
	}
	return max(r.d.Parallel(), 0)
}

// grants asks for grants one at a time, each with a claim id reserved
// first, while admission is open and the reservations are fewer than
// parallel (§3). A grant whose commit is unknown is never asked again:
// its id stays reserved until Abandon commits.
func (r *Runner) grants(work context.Context, grantAfter *time.Time) {
	for {
		r.mu.Lock()
		if !r.admit || len(r.reserved) >= r.parallel() {
			r.mu.Unlock()
			return
		}
		claimID := id.New()
		r.reserved[claimID] = nil
		r.mu.Unlock()
		g, wait, err := r.eng.Grant(r.d.Fence, claimID)
		switch _, refused := seam.AsRefused(err); {
		case r.fenced(err):
			r.unreserve(claimID)
			return
		case refused:
			r.unreserve(claimID)
			*grantAfter = r.d.Clock.Now().Add(r.t.round)
			return
		case err != nil:
			r.log.Warn("a grant's result is not known: abandoned until that commits", "claim", claimID, "err", err)
			r.goAbandon(work, claimID)
			*grantAfter = r.d.Clock.Now().Add(r.t.round)
			return
		case g == nil:
			r.unreserve(claimID)
			*grantAfter = r.d.Clock.Now().Add(max(wait.After, r.t.round))
			return
		case g.Ref.ClaimID != claimID:
			// Not the claim reserved: nothing of it is started; it is
			// abandoned as a grant of unknown result.
			r.log.Error("a grant named another claim than the one asked for", "claim", claimID, "granted", g.Ref.ClaimID)
			r.goAbandon(work, claimID)
			return
		}
		r.start(work, g)
	}
}

func (r *Runner) unreserve(claimID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.reserved, claimID)
	delete(r.stopped, claimID)
}

// abandon calls Abandon until it commits (the id then leaves the set),
// the hold is lost, or the runner stops (the id stays: the next pass's
// reservations come from the engine's rows).
func (r *Runner) abandon(work context.Context, claimID string) {
	if work.Err() != nil || r.holdLost() {
		return
	}
	_ = r.retry(work, "abandon "+claimID, func() error { return r.eng.Abandon(r.d.Fence, claimID) })
	if !r.holdLost() && work.Err() == nil {
		r.unreserve(claimID)
	}
}

// goAbandon runs abandon among the chores, joined by close.
func (r *Runner) goAbandon(work context.Context, claimID string) {
	r.choresWG.Add(1)
	r.goSafe("abandon", func() {
		defer r.choresWG.Done()
		r.abandon(work, claimID)
	})
}

// retry calls write until it commits, is refused, the hold is lost, or
// ctx ends, waiting longer each time; it gives the last error.
func (r *Runner) retry(ctx context.Context, what string, write func() error) error {
	wait := r.t.retryFirst
	for {
		err := write()
		if err == nil {
			return nil
		}
		if r.fenced(err) {
			return err
		}
		if _, refused := seam.AsRefused(err); refused {
			return err
		}
		r.log.Warn("a write did not commit: tried again", "what", what, "err", err)
		if !sleepCtx(ctx, wait) {
			return err
		}
		wait = min(2*wait, r.t.retryMost)
	}
}

// sleepCtx waits d, unless ctx ends first; it says whether d passed.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// goSafe runs f on a goroutine of its own whose panic is recovered and
// logged; a claim's own goroutines go through claim.goSafe, which ends
// the claim too.
func (r *Runner) goSafe(what string, f func()) {
	go func() {
		defer func() {
			if p := recover(); p != nil {
				r.log.Error("a panic, recovered", "in", what, "panic", r.d.Masker.Text(fmt.Sprint(p)))
			}
		}()
		f()
	}()
}

// prober probes programs in setup, each for at most within, in probe/ (§2.2).
func (r *Runner) prober(setup string, within time.Duration) agent.Prober {
	return agent.Prober{Env: r.probeEnv(setup), Dir: r.path(dirProbe), Within: within, Groups: r.groups, Owner: "probe",
		Failed: func(program string, err error) {
			r.log.Warn("a program's probe failed", "program", program, "err", err)
		}}
}

// probe finds the agent programs and probes each in the setup in force,
// and tells the engine what it found. One at a time, so that the later one
// is the one kept here too.
func (r *Runner) probe(ctx context.Context) error {
	r.probing.Lock()
	defer r.probing.Unlock()
	ref, err := r.eng.ProbeBegin(r.d.Fence)
	if r.fenced(err) || err != nil {
		return err
	}
	found := agent.FindPrograms(ctx, r.d.Programs, r.prober(ref.Setup, r.t.probeWithin))
	r.mu.Lock()
	r.setup, r.programs = ref.Setup, map[string]wire.ProgramFound{}
	for _, p := range found {
		r.programs[p.Program] = p
	}
	r.mu.Unlock()
	err = r.eng.Programs(ref, found)
	r.fenced(err)
	return err
}

// readModels asks each program found which models it offers, all at once,
// and tells the engine. One that does not say is as it was: the list it
// gave last stays. One reading at a time, so that the later one is the one
// kept. No run waits for it.
func (r *Runner) readModels(ctx context.Context) {
	r.reading.Lock()
	defer r.reading.Unlock()
	r.mu.Lock()
	programs, setup := slices.Collect(maps.Values(r.programs)), r.setup
	r.mu.Unlock()
	var asked sync.WaitGroup
	for _, found := range programs {
		prog, ok := agent.Known(found.Program)
		if !ok {
			continue
		}
		asked.Add(1)
		r.goSafe("a program's models", func() {
			defer asked.Done()
			models, signedIn, err := agent.ReadModels(ctx, prog, found.Path, r.prober(setup, r.t.modelsWithin))
			if err == nil {
				err = ctx.Err() // the hold may be gone since: nothing is written then
			}
			if setup == core.SetupPersonal {
				// What the program calls its default is not what the person's own
				// settings have it work with.
				models = core.WithoutDefault(models)
			}
			if err == nil {
				err = r.eng.Models(r.d.Fence, found.Program, models, signedIn)
				r.fenced(err)
			}
			if err != nil && ctx.Err() == nil {
				r.log.Warn("a program's models were not read", "program", found.Program, "err", r.d.Masker.Text(err.Error()))
			}
		})
	}
	asked.Wait()
}

// readPlan asks a program how much of its plan is used, and tells the
// engine: that it did not say, too, so that it is not asked at once again.
func (r *Runner) readPlan(ctx context.Context, program string) {
	r.mu.Lock()
	found, there := r.programs[program]
	setup := r.setup
	r.mu.Unlock()
	prog, known := agent.Known(program)
	if !there || !known {
		return // not looked for yet: asked once it was found
	}
	limits, err := agent.ReadPlan(ctx, prog, found.Path, found.Version, r.prober(setup, r.t.planWithin))
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		r.log.Warn("how much of a plan is used was not read", "program", program, "err", r.d.Masker.Text(err.Error()))
	}
	r.fenced(r.eng.PlanRead(r.d.Fence, program, setup, limits))
}

// gitRun is the runner's git, through its groups with owner and the
// locks it is lent, with no hook of the person's.
func (r *Runner) gitRun(owner string, held []system.HeldLock) place.GitRun {
	return place.GitRun{Exe: r.tools.Git, Hooks: r.hooks, Groups: r.groups, Owner: owner, Locks: held, Ladders: &r.t.ladders}
}

func (r *Runner) program(name string) (wire.ProgramFound, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.programs[name]
	return p, ok
}

// dirTag is a short stable identifier for this runner's data directory, used
// to label managed containers so startup recovery only reaps its own.
func (r *Runner) dirTag() string {
	sum := sha256.Sum256([]byte(filepath.Clean(r.d.Dir)))
	return hex.EncodeToString(sum[:8])
}

// groupGone checks that both the host process group and (when applicable) its
// managed Docker container are no longer running.
func (r *Runner) groupGone(rec system.GroupRecord) error {
	if err := r.groups.Gone(rec); err != nil {
		return err
	}
	if rec.Container != "" {
		alive, err := system.ContainerAlive(r.tools.Docker, r.env, rec.Container)
		if err != nil {
			return err
		}
		if alive {
			return fmt.Errorf("container %s is still running", rec.Container)
		}
	}
	return nil
}

func isClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}
