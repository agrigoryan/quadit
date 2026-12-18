// The runner's loop: one runner per computer; what the last one left
// recovered first; the programs found; the computer registered and its
// folders made the server's; then runs claimed and worked, as many at once
// as the server says, until the runner is asked to stop.

package runner

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// Config is what Serve is given.
type Config struct {
	// Dir is the runner's folder: runner.json and the runner's own files
	// (local.go). The person's commands write runner.json first.
	Dir string
	// Server is the server to serve; nil, Connect's.
	Server wire.Server
	// Connect makes the server of a setup: the one Serve reads while it
	// holds the serve lock, so no newer setup is served with an older
	// login. Nil: over HTTP, as NewHTTPServer.
	Connect func(Setup) wire.Server
	// Name, when given, renames the computer.
	Name string
	// Computer, when given, is the only computer this runner serves as
	// (quadit runner --computer ID serve): a setup of another, or none,
	// is ErrNotThatComputer.
	Computer string
	// Version is this quadit's, as the computer registers it.
	Version string
	// Quadit is the path of this quadit binary: its folder goes first in
	// each program's PATH.
	Quadit string
	// Out takes what the runner says, a line at a time; nil, nothing.
	Out io.Writer
	// Programs are the programs' paths by name, for tests; nil, each is
	// looked for on PATH.
	Programs map[string]string
	// Home is the runner user's home: what labels write ~, and the home a
	// program signed in on this computer runs with (run.home); "", the
	// user's (os.UserHomeDir).
	Home string
	// Env is the environment what the runner starts is built from; nil,
	// the runner's. Each gets of it only its own allowlist (B7): a program
	// (agent.ProgramEnv), a setup script or the person's hooks
	// (place.ScriptEnv), git (place.GitEnv).
	Env []string
	// PassEnv names more variables of Env a program and a setup script get,
	// beyond their allowlists (never git): each a name, or NAME* for every
	// one starting so (QUADIT_RUNNER_PASS_ENV, read by the quadit command).
	PassEnv []string

	clock clock    // nil: the system's
	times *timings // nil: defaultTimings
}

// clock is the runner's time: the wall clock, and the time awake (which
// stands still while the computer sleeps), which the idle watchdog counts.
type clock interface {
	Now() time.Time
	Awake() time.Duration
}

// instant is a moment as this computer's two clocks read it: the wall
// clock, which counts a sleep but can be set back, and the time awake,
// which is never set back but may stand still while the computer sleeps.
type instant struct {
	wall  time.Time
	awake time.Duration
}

func (s *serving) now() instant {
	return instant{wall: s.clock.Now().Round(0), awake: s.clock.Awake()}
}

// since is how long ago i was: the larger of the two clocks' counts, so
// that neither a sleep nor a clock set back hides time. Nothing the
// server says of its own clock is ever compared with these.
func (s *serving) since(i instant) time.Duration {
	n := s.now()
	return max(n.wall.Sub(i.wall), n.awake-i.awake)
}

type systemClock struct{ start time.Time }

func (c systemClock) Now() time.Time       { return time.Now() }
func (c systemClock) Awake() time.Duration { return time.Since(c.start) } // the monotonic clock, which stops in sleep

// timings are every waiting time of the runner, in one place.
type timings struct {
	claimWait, watchWait time.Duration    // a long poll's wait
	renew                time.Duration    // a claim's renewal (the server lets it lapse after 45 s)
	unrenewed            time.Duration    // a running run with no renewal taken this long is stopped (the server gives it up at twice that)
	items                time.Duration    // a write of a run's transcript, at most this often
	itemsBeat            <-chan time.Time // a test's own beat in place of items
	forceWatch           time.Duration    // a run asked to stop asks again, this often, whether to stop at once
	idle                 time.Duration    // the idle watchdog, in time awake
	watchdogTick         time.Duration
	ladders              system.Ladders
	drain                time.Duration   // the pipes after the program exited
	attemptWaits         []time.Duration // before the second and third attempt
	sessionQuiet         time.Duration   // a session written outside the runner more recently is not resumed yet
	sessionCheck         time.Duration
	folderPoll           time.Duration
	probe                time.Duration // the programs probed and the computer registered again
	probeWithin          time.Duration // one probe at most
	awayFirst, awayMax   time.Duration // trying again while the server is away
	endOnStop            time.Duration // the last try of the ends waiting, all of them, while the runner stops
	lastSends            time.Duration // a run's last accept and transcript, before its end, in all
	syncFolders          time.Duration // the folders made the server's as serve starts, the setup held
	promptWrite          time.Duration // the prompt written to the program, in all
	setupWithin          time.Duration // a worktree's .quadit/setup, at most: within the time to start (acceptCeiling, 9 min), which ends it too
	sweepEvery           time.Duration // the worktrees looked at, told and removed, this often
	fetchEvery           time.Duration // a repository fetched by the sweep, at most this often
}

func defaultTimings() timings {
	return timings{
		claimWait: 30 * time.Second, watchWait: 30 * time.Second, renew: 15 * time.Second, unrenewed: 5 * time.Minute, items: 400 * time.Millisecond, forceWatch: time.Second,
		idle: 30 * time.Minute, watchdogTick: 10 * time.Second, ladders: system.DefaultLadders(), drain: 5 * time.Second,
		attemptWaits: []time.Duration{10 * time.Second, time.Minute}, sessionQuiet: 5 * time.Minute, sessionCheck: 30 * time.Second,
		folderPoll: time.Second, probe: 10 * time.Minute, probeWithin: 10 * time.Second,
		awayFirst: time.Second, awayMax: time.Minute, endOnStop: 5 * time.Second, lastSends: 10 * time.Second, syncFolders: 30 * time.Second, promptWrite: time.Minute,
		setupWithin: 8 * time.Minute, sweepEvery: 10 * time.Minute, fetchEvery: 10 * time.Minute,
	}
}

// serving is one Serve: the runner while it runs.
type serving struct {
	cfg   Config
	times timings
	clock clock
	srv   wire.Server
	env   []string
	home  string
	// caffeinate is keep-awake's helper, found once on env's PATH ("": none).
	caffeinate string
	marks      *sessionMarks
	plans      *sessionPlans // the sessions' to-do lists

	outMu sync.Mutex

	failMu   sync.Mutex
	failSaid map[string]time.Time // a kind of call that keeps failing → when that was last said

	// sweepMu holds one sweep at a time: the clock's, and a folder's once
	// a run in its main checkout ended.
	sweepMu sync.Mutex

	// gitOnce checks the git worktrees are made with once (gitErr), and
	// makes the runner's empty hooks folder (hooks).
	gitOnce sync.Once
	gitErr  error
	hooks   string

	mu      sync.Mutex
	setup   Setup
	machine string // the setup's machine id, as Serve began: it never changes while it serves
	found   []wire.ProgramFound
	reprobe chan struct{}

	// gone ends the serving's work, the server no longer taking the
	// computer (computerGone).
	gone     context.CancelCauseFunc
	goneOnce sync.Once
	// otherSetup is a setup on disk that names another computer, said.
	otherSetup bool
	// named is that the server took the name asked for (Config.Name): it
	// is not sent again, so a rename made on the server since stays.
	named bool

	localMu     sync.Mutex
	closedLocks map[string][]*os.File // folder locks kept, by folder, while something of a run's program may still run there ("": until serving ends)
	folders     map[string]string     // a folder's lock key → the run of this runner holding it
	active      map[string]*run       // the runs working, by id: one claim of each
	closedRuns  map[runKey]closedRun
	fetchedAt   map[string]time.Time // a repository and base → when it was last fetched
	refusedSaid map[string]string    // a task → why the server refused its worktree's entry, once said
	// unkept are what could not be written down while serving (a run's
	// end, a folder's closed or stuck mark): whatever stopped serving, it
	// returns an error for them (ErrNotKept), the stop asked among them.
	unkept []error
	// endsHeld are the ends the delivery loop leaves alone: their runs
	// still send the last of their transcript, or they were given up
	// until the next start.
	endsHeld map[runKey]bool

	// endsWake wakes the delivery loop (deliverEnds), which closes
	// delivered when it is done. A run's slot and its folder are free
	// while its end goes.
	endsWake, delivered chan struct{}
}

// workOn makes r the one claim of its run working here; it gives the
// claim it replaces, if any, or, same, the very claim already working
// (then r is not taken).
func (s *serving) workOn(r *run) (old *run, same bool) {
	s.localMu.Lock()
	defer s.localMu.Unlock()
	if s.active == nil {
		s.active = map[string]*run{}
	}
	old = s.active[r.c.Run.ID]
	if old != nil && old.key == r.key {
		return old, true
	}
	s.active[r.c.Run.ID] = r
	return old, false
}

func (s *serving) doneWith(r *run) {
	s.localMu.Lock()
	defer s.localMu.Unlock()
	if s.active[r.c.Run.ID] == r {
		delete(s.active, r.c.Run.ID)
	}
}

// holdFolder, letFolder and folderHolder keep which run of this runner
// holds which folder.
func (s *serving) holdFolder(folder, run string) {
	s.localMu.Lock()
	defer s.localMu.Unlock()
	if s.folders == nil {
		s.folders = map[string]string{}
	}
	s.folders[folder] = run
}

func (s *serving) letFolder(folder string) {
	s.localMu.Lock()
	defer s.localMu.Unlock()
	delete(s.folders, folder)
}

func (s *serving) folderHolder(folder string) string {
	s.localMu.Lock()
	defer s.localMu.Unlock()
	return s.folders[folder]
}

// keepClosed keeps the lock of the folder of identity: something of a
// run's program may still run in it. It is let go once the folder's stuck
// mark and closure are gone (openResolved); with identity "", only when
// serving ends.
func (s *serving) keepClosed(identity string, lock *os.File) {
	s.localMu.Lock()
	defer s.localMu.Unlock()
	if s.closedLocks == nil {
		s.closedLocks = map[string][]*os.File{}
	}
	s.closedLocks[identity] = append(s.closedLocks[identity], lock)
}

// openResolved lets go of the locks kept of the folder of identity once
// nothing keeps it closed any more: no stuck mark (gone, or cleared), no
// closure. What of a program still runs there holds a lock of its own,
// which it inherited, so the folder opens only once that ended too.
func (s *serving) openResolved(identity string) {
	if identity == "" {
		return
	}
	if _, stuck, err := stuckOver(s.cfg.Dir, identity); err != nil || stuck {
		return
	}
	if _, closed := s.closedOver(identity); closed {
		return
	}
	s.localMu.Lock()
	locks := s.closedLocks[identity]
	delete(s.closedLocks, identity)
	s.localMu.Unlock()
	closeFiles(locks...)
}

// computerGone stops serving when err says the server no longer takes
// the computer: no more claims, and each run's program stopped with the
// ladder. Any other error is passed over.
func (s *serving) computerGone(err error) {
	if !errors.Is(err, wire.ErrComputerGone) || s.gone == nil {
		return
	}
	s.goneOnce.Do(func() {
		s.say("", "this computer is no longer set up on the server (%v): it stops taking work and stops what runs. To serve again: quadit runner forget, then quadit runner serve", err)
		s.gone(err)
	})
}

// Serve serves the computer until ctx ends: it recovers what an earlier
// runner left, registers the computer, and claims and works runs. When ctx
// ends, each run's program is stopped and the run reported interrupted.
// It returns ErrAnotherServes when another runner serves already, and
// ErrComputerGone when the server no longer takes the computer; nil when
// it stopped as asked, whatever it was doing then.
func Serve(ctx context.Context, cfg Config) (err error) {
	asked := ctx
	defer func() {
		// A stop asked cuts short what was under way (a recovery, a call):
		// that is the stop, not a failure.
		if asked.Err() != nil && errors.Is(err, context.Canceled) && !errors.Is(err, ErrNotKept) {
			err = nil
		}
	}()
	if !filepath.IsAbs(cfg.Dir) {
		return fmt.Errorf("the runner's folder %s is not an absolute path", cfg.Dir)
	}
	lock, err := takeServeLock(cfg.Dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	// Whether a runner serves is told by this record, never by the lock
	// (ServingNow): it goes before the lock does.
	if err := writeServing(cfg.Dir, time.Now()); err != nil {
		return fmt.Errorf("this runner could not write down that it serves (%w)", err)
	}
	defer dropServing(cfg.Dir)
	setup, err := ReadSetup(cfg.Dir)
	switch {
	case cfg.Computer != "" && errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("%w: it is not set up at all", ErrNotThatComputer)
	case errors.Is(err, fs.ErrNotExist):
		return errors.New("this computer is not set up to run agents yet")
	case err != nil:
		return err
	case cfg.Computer != "" && setup.Computer != cfg.Computer:
		return fmt.Errorf("%w: it is set up as %s (%s) now", ErrNotThatComputer, setup.Name, setup.Computer)
	}
	s := &serving{cfg: cfg, clock: cfg.clock, srv: cfg.Server, env: cfg.Env, home: cfg.Home, setup: setup, machine: setup.MachineID, reprobe: make(chan struct{}, 1),
		marks: &sessionMarks{path: filepath.Join(cfg.Dir, "sessions.json")}, plans: &sessionPlans{path: filepath.Join(cfg.Dir, "plans.json")},
		endsWake: make(chan struct{}, 1), delivered: make(chan struct{})}
	s.times = defaultTimings()
	if cfg.times != nil {
		s.times = *cfg.times
	}
	if s.clock == nil {
		s.clock = systemClock{start: time.Now()}
	}
	if s.srv == nil && cfg.Connect != nil {
		s.srv = cfg.Connect(setup)
	}
	if s.srv == nil {
		s.srv = wire.NewHTTPServer(setup.Server, setup.Token, &http.Client{})
	}
	if s.env == nil {
		s.env = os.Environ()
	}
	if runtime.GOOS == "darwin" {
		s.caffeinate, _ = system.LookPathIn("caffeinate", system.EnvironmentOf(s.env))
	}
	if s.home == "" {
		s.home, _ = os.UserHomeDir() // no home: no session file is found, so no session_open wait
	}
	// Run last, once every run and delivery is done: what could not be
	// written down is never a clean stop.
	defer func() {
		unkept := s.unkeptErr()
		switch {
		case unkept == nil:
		case errors.Is(err, wire.ErrComputerGone):
			err = errors.Join(err, unkept) // still the computer gone (exit 4), with this said
		case err == nil, errors.Is(err, context.Canceled), errors.Is(err, wire.ErrNotKeptClosed):
			err = unkept // the stop asked, or what unkept says already
		default:
			err = errors.Join(unkept, err)
		}
	}()

	// The delivery loop goes on while the runs end, and stops after them:
	// each end is then tried once more, briefly.
	delivery, stopDelivery := context.WithCancel(context.WithoutCancel(ctx))
	delivering := false
	defer func() {
		stopDelivery()
		if delivering {
			<-s.delivered
		}
	}()
	ctx, s.gone = context.WithCancelCause(ctx)
	defer s.gone(nil)
	defer func() {
		s.localMu.Lock()
		defer s.localMu.Unlock()
		for _, locks := range s.closedLocks {
			closeFiles(locks...)
		}
	}()

	// What the last runner left is finished before anything new starts.
	if err := s.recoverLeft(ctx); err != nil {
		return goneOr(ctx, err)
	}
	if cause := context.Cause(ctx); errors.Is(cause, wire.ErrComputerGone) || errors.Is(cause, wire.ErrNotKeptClosed) {
		return cause
	}
	// The ends on disk, the recovered ones among them, go out beside the
	// runs.
	delivering = true
	go s.deliverEnds(delivery)
	s.probePrograms(ctx)
	computer, err := s.register(ctx)
	if err != nil || ctx.Err() != nil {
		return goneOr(ctx, err)
	}
	s.syncFolders(ctx, computer)
	// The worktrees are swept beside the runs, and stop with them.
	var sweeping sync.WaitGroup
	defer sweeping.Wait()
	sweep, stopSweep := context.WithCancel(ctx)
	defer stopSweep()
	sweeping.Go(func() { s.sweepLoop(sweep) })
	s.say("", "serving %s as %s, %d at once", setup.Workspace.Name, computer.Name, max(computer.Parallel, 1))
	return goneOr(ctx, s.claimRuns(ctx, computer.Parallel))
}

// goneOr is err, or what ended ctx when that was the computer gone or a
// folder not kept closed.
func goneOr(ctx context.Context, err error) error {
	if cause := context.Cause(ctx); errors.Is(cause, wire.ErrComputerGone) || errors.Is(cause, wire.ErrNotKeptClosed) {
		return cause
	}
	return err
}

// ErrNotKept is a runner that stopped with something it could not write
// down: a run's end, or a folder's closed or stuck mark.
var ErrNotKept = errors.New("what this runner had to write down could not all be written")

// notKept remembers that err could not be written down: serving then
// ends with ErrNotKept, however it stops.
func (s *serving) notKept(err error) {
	s.localMu.Lock()
	defer s.localMu.Unlock()
	s.unkept = append(s.unkept, err)
}

// unkeptErr is ErrNotKept with what could not be written down; nil when
// everything was.
func (s *serving) unkeptErr() error {
	s.localMu.Lock()
	defer s.localMu.Unlock()
	if len(s.unkept) == 0 {
		return nil
	}
	return fmt.Errorf("%w: %w; start quadit runner serve again once the disk is free, and look at quadit runner status", ErrNotKept, errors.Join(s.unkept...))
}

// notKeptClosed stops serving: a folder something may still run in could
// not be written down as closed (err says what and why).
func (s *serving) notKeptClosed(err error) {
	err = fmt.Errorf("%w: %w", wire.ErrNotKeptClosed, err)
	s.notKept(err)
	s.say("", "QUADIT STOPS SERVING THIS COMPUTER: %v. Free the disk, look at the folder, then start quadit runner serve again", err)
	if s.gone != nil {
		s.gone(err)
	}
}

// claimRuns claims runs while there is room, and works each beside the
// others, until ctx ends or the server no longer takes the computer.
func (s *serving) claimRuns(ctx context.Context, parallel int) error {
	var wg sync.WaitGroup
	defer wg.Wait() // after the runs were told to stop, below
	runs, stopRuns := context.WithCancel(ctx)
	defer stopRuns()
	var open atomic.Int32
	freed := make(chan struct{}, 1)
	probe := time.NewTimer(s.times.probe)
	defer probe.Stop()
	away := s.times.awayFirst
	for ctx.Err() == nil {
		select {
		case <-s.reprobe:
			parallel = s.refresh(ctx, parallel)
		case <-probe.C:
			parallel = s.refresh(ctx, parallel)
			probe.Reset(s.times.probe)
		default:
		}
		if int(open.Load()) >= max(parallel, 1) {
			select {
			case <-freed:
			case <-s.reprobe:
				s.probeAgain() // taken above, on the next turn
			case <-probe.C:
				probe.Reset(0)
			case <-ctx.Done():
			}
			continue
		}
		began := time.Now()
		c, err := s.srv.Claim(ctx, s.times.claimWait)
		// A claim's time counts from its answer: it may be granted late in
		// the wait. Its first renewal, before anything else, checks it.
		answered := s.now()
		switch {
		case errors.Is(err, wire.ErrComputerGone):
			s.computerGone(err)
			return err
		case err != nil:
			if ctx.Err() == nil {
				s.failing("claiming a run", err)
			}
			sleepCtx(ctx, jitter(away))
			away = min(away*2, s.times.awayMax)
			continue
		case c == nil && time.Since(began) < s.times.claimWait/2:
			// Nothing, at once: asked again after a while, not in a spin.
			sleepCtx(ctx, jitter(away))
			away = min(away*2, s.times.awayMax)
			continue
		}
		away = s.times.awayFirst
		if c == nil {
			continue
		}
		r, ok := s.reserve(c, answered)
		if !ok {
			continue
		}
		open.Add(1)
		wg.Go(func() {
			defer func() {
				open.Add(-1)
				select {
				case freed <- struct{}{}:
				default:
				}
			}()
			s.runClaim(runs, r)
		})
	}
	return nil
}

// refresh probes the programs and registers again: the computer's
// parallel as the server says it now, or as it was.
func (s *serving) refresh(ctx context.Context, parallel int) int {
	s.probePrograms(ctx)
	callCtx, cancel := context.WithTimeout(ctx, s.times.claimWait)
	defer cancel()
	computer, err := s.srv.Register(callCtx, s.registration())
	if err != nil {
		s.computerGone(err)
		return parallel // the next refresh, or the claims, find out more
	}
	s.registered(ctx, computer)
	return computer.Parallel
}

// probePrograms finds the programs and asks each its version and sign-in.
func (s *serving) probePrograms(ctx context.Context) {
	found := agent.FindPrograms(ctx, s.cfg.Programs, agent.WithHome(agent.ProgramEnv(s.env, s.cfg.PassEnv, s.cfg.Quadit, nil), s.home), s.times.probeWithin)
	s.mu.Lock()
	s.found = found
	s.mu.Unlock()
	// What status says of them, without starting them itself.
	if err := writePrograms(s.cfg.Dir, s.clock.Now(), found); err != nil {
		s.say("", "the programs found could not be written down for quadit runner status (%v)", err)
	}
}

// program is the program of name found on this computer.
func (s *serving) program(name string) (wire.ProgramFound, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.found {
		if p.Program == name {
			return p, true
		}
	}
	return wire.ProgramFound{}, false
}

// probeAgain asks for the programs to be probed, and the computer
// registered, on the next turn of the claims.
func (s *serving) probeAgain() {
	select {
	case s.reprobe <- struct{}{}:
	default:
	}
}

func (s *serving) registration() wire.Registration {
	s.mu.Lock()
	defer s.mu.Unlock()
	name := s.cfg.Name
	if s.named {
		name = ""
	}
	return wire.Registration{MachineID: s.machine, Name: name, Version: s.cfg.Version, Programs: append([]wire.ProgramFound(nil), s.found...)}
}

// registered is a registration the server took: the name asked for is not
// sent again, and the computer's name as the server has it (renamed
// there, or here) is the one this setup keeps.
func (s *serving) registered(ctx context.Context, computer wire.Computer) {
	s.mu.Lock()
	s.named = true
	s.mu.Unlock()
	if computer.Name == "" || s.readSetup().Name == computer.Name {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, s.times.syncFolders)
	defer cancel()
	held, err := holdSetupCtx(ctx, s.cfg.Dir)
	if err != nil {
		s.failing("keeping the computer's name", err)
		return
	}
	defer held.Close()
	setup := s.readSetup()
	if s.otherSetupSeen() {
		return // the setup on disk is another computer's: not ours to write
	}
	setup.Name = computer.Name
	if err := WriteSetup(s.cfg.Dir, setup); err != nil {
		s.failing("keeping the computer's name", err)
		return
	}
	s.readSetup()
}

// otherSetupSeen is whether the setup on disk names another computer.
func (s *serving) otherSetupSeen() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.otherSetup
}

// register registers the computer, trying again while the server is away.
// Ended by ctx, it gives nothing and no error: the runner is stopping.
func (s *serving) register(ctx context.Context) (wire.Computer, error) {
	away := s.times.awayFirst
	for {
		computer, err := s.srv.Register(ctx, s.registration())
		switch {
		case err == nil:
			s.registered(ctx, computer)
			return computer, nil
		case errors.Is(err, wire.ErrComputerGone):
			s.computerGone(err)
			return computer, err
		case wire.Refused(err):
			return computer, err
		case ctx.Err() != nil:
			return computer, nil //nolint:nilerr // the runner is stopping: a call it cut short is no failure
		}
		s.failing("registering the computer", err)
		if !sleepCtx(ctx, jitter(away)) {
			return computer, nil
		}
		away = min(away*2, s.times.awayMax)
	}
}

// syncFolders makes the server's folders of this computer the local ones.
// It holds the setup meanwhile, after the serve lock (the order every
// holder of both takes them in; a command that holds the setup only tries
// the serve lock), so no folder added or removed meanwhile is undone; and
// it holds it a bounded while.
func (s *serving) syncFolders(ctx context.Context, computer wire.Computer) {
	held, err := holdSetupCtx(ctx, s.cfg.Dir)
	if err != nil {
		if ctx.Err() == nil {
			s.say("", "the folders were not made the server's: the setup could not be held (%v)", err)
		}
		return
	}
	defer held.Close()
	ctx, cancel := context.WithTimeout(ctx, s.times.syncFolders)
	defer cancel()
	local := s.readSetup().Folders
	for _, f := range local {
		same := false
		for _, there := range computer.Folders {
			// A server that says no mode is one that knows only in place.
			// One that says no merge or push has them as their defaults.
			same = same || (there.ProjectID == f.ProjectID && there.Label == f.Label && (there.Mode == "" || there.Mode == f.mode()) && there.Base == f.Base &&
				(f.mode() != wire.ModeWorktree || cmp.Or(there.Merge, wire.MergeAuto) == f.merge() && cmp.Or(there.Push, wire.PushAfterMerge) == f.push()))
		}
		if same {
			continue
		}
		if _, err := s.srv.SetFolder(ctx, f.ProjectID, f.Spec()); err != nil {
			s.computerGone(err)
			s.say("", "the folder %s for %s could not be set on the server: %v", f.Label, f.Project, err)
		}
	}
	for _, there := range computer.Folders {
		kept := false
		for _, f := range local {
			kept = kept || there.ProjectID == f.ProjectID
		}
		if kept {
			continue
		}
		if err := s.srv.RemoveFolder(ctx, there.ProjectID); err != nil {
			s.computerGone(err)
			s.say("", "the folder %s for %s could not be removed on the server: %v", there.Label, there.ProjectKey, err)
		}
	}
}

// readSetup is the setup as it is on disk now (a person may add a folder
// while the runner serves), or as it was last read. What makes it this
// computer (the server, the workspace, the computer, the machine and the
// token) stays the one this Serve started with: a setup on disk that
// changes them is passed over, and said once.
func (s *serving) readSetup() Setup {
	s.mu.Lock()
	defer s.mu.Unlock()
	setup, err := ReadSetup(s.cfg.Dir)
	if err != nil {
		return s.setup
	}
	if setup.Server != s.setup.Server || setup.Workspace.ID != s.setup.Workspace.ID || setup.Computer != s.setup.Computer ||
		setup.MachineID != s.setup.MachineID || setup.Token != s.setup.Token {
		if !s.otherSetup {
			s.otherSetup = true
			s.say("", "the setup in %s now names another computer or server: this runner goes on as it started; restart it to serve that one", s.cfg.Dir)
		}
		return s.setup
	}
	s.setup = setup
	return s.setup
}

// failing says that a kind of call failed (what: "the renewal of run X"),
// with the answer's status in err: at most once a minute for each kind
// while it lasts, so a failure that goes on is said and never floods.
func (s *serving) failing(what string, err error) {
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}
	now := time.Now()
	s.failMu.Lock()
	if s.failSaid == nil {
		s.failSaid = map[string]time.Time{}
	}
	last, said := s.failSaid[what]
	if said && now.Sub(last) < failSayEvery {
		s.failMu.Unlock()
		return
	}
	s.failSaid[what] = now
	s.failMu.Unlock()
	s.say("", "%s failed: %v (said at most once a minute while it goes on)", what, err)
}

// failSayEvery is how often a failure that goes on is said.
const failSayEvery = time.Minute

// say prints a line of what the runner does, about a task (key) or not.
func (s *serving) say(key, format string, args ...any) {
	if s.cfg.Out == nil {
		return
	}
	line := s.clock.Now().Local().Format("15:04:05") + " "
	if key != "" {
		line += key + " "
	}
	line += fmt.Sprintf(format, args...)
	s.outMu.Lock()
	defer s.outMu.Unlock()
	fmt.Fprintln(s.cfg.Out, line)
}

func (s *serving) logs() string { return filepath.Join(s.cfg.Dir, "logs") }

// dropRun forgets a run's claim that is over on both sides; its log
// stays, with the last runs' others.
func (s *serving) dropRun(k runKey) {
	if err := dropRunFiles(s.cfg.Dir, k); err != nil {
		s.say("", "the files of run %s could not be removed: %v", k.run, err)
	}
	pruneLogs(s.cfg.Dir)
}

// jitter is d give or take a fifth, so computers that lost the server
// together do not come back together.
func jitter(d time.Duration) time.Duration {
	if d <= 0 {
		return d
	}
	return d - d/5 + rand.N(2*d/5+1)
}

// FindPrograms is the programs found on this computer, as Serve finds
// them (Config's Programs, Quadit and Env): their version, and whether
// they are signed in, by the same passive probes. No session is started.
func FindPrograms(ctx context.Context, cfg Config) []wire.ProgramFound {
	env := cfg.Env
	if env == nil {
		env = os.Environ()
	}
	return agent.FindPrograms(ctx, cfg.Programs, agent.WithHome(agent.ProgramEnv(env, cfg.PassEnv, cfg.Quadit, nil), cfg.Home), defaultTimings().probeWithin)
}
