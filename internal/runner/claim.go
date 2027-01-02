// A claim's life on the seam (§3): reserved, granted, prepared under its
// locks, launched only once Launched commits, its transcript written by
// one writer, ended once, and reaped once its groups are proven gone.

package runner

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/masker"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// claim is one granted claim, from its grant to its Reaped.
type claim struct {
	r   *Runner
	g   *seam.Grant
	ref seam.ClaimRef
	key string // the task's or the chat's key
	// ctx is its work: it ends when the runner stops or the hold is lost;
	// writes is its writes, which go on writesAfter past ctx (§4.3).
	ctx, writes    context.Context
	cancel, cancW  context.CancelFunc
	log            *runLog
	prog           agent.Program
	path           string // the program's
	home           string // the program's home for this run
	attemptN       int    // the attempt last started (the server's log)
	endLine        string // how it ended, as its log says (the server's log)
	place          *claimPlace
	transcript     *transcript
	writer         *itemsWriter
	messages       *messages
	stopAsked      chan struct{}
	forceAsked     chan struct{}
	superseded     chan struct{} // Accept answered ErrSuperseded: the engine ended the run
	stopOnce       sync.Once
	forceOnce      sync.Once
	supersededOnce sync.Once
	faulted        atomic.Bool   // a panic recovered in one of its goroutines: it ends failed internal
	launched       bool          // Launched committed: the gate may open
	launchedAt     time.Duration // when it did, in time awake

	mu      sync.Mutex
	groups  []system.GroupRecord // its groups not yet removed
	session string               // the program's session: Claude Code's chosen or resumed one, Codex's said one
	fresh   bool                 // the session is a new one
	tools   bool                 // the program began to work in this attempt: it is not started again
	calls   map[string]bool      // the tools and subagents of this attempt begun and not ended, by the program's id
	accept  *wire.Accepted       // made once the program took the task on
	// acceptWanted is a program that took the task on before it said its
	// session (Codex's thread): the accept is made once it says it.
	acceptWanted bool
	acceptDone   bool          // Accept committed
	silentFor    time.Duration // the limit the idle watchdog stopped it at (the attempt's goroutine alone)
	// plan is the session's to-do list as the program said it last, for
	// the session's row; planSent the version of it written.
	plan              *wire.SessionPlan
	planNow, planSent int
	sign              sign // the agent's last sign of life
	// quietSince is since when the agent is quiet though it was asked to
	// look (unix ms), 0 while it is not; quietSent, what of it is written
	// (quietUnknown after a write that may have failed).
	quietSince, quietSent int64
	// waitsOn is the agent having answered, asked in this silence: it waits
	// for something, whether or not a call of its is open.
	waitsOn bool
	// aside is whether something of the agent's works on beside its turns.
	aside bool
}

// ending is how a claim's run ends: its End, or none (the engine ended
// it already, or the hold is lost: nothing more is written).
type ending struct {
	end  wire.Ended
	none bool
	// busy is a lock found busy before Launched (source_busy, tree_busy):
	// no end, the claim is Unprepared and its run offered again (§6.2).
	busy string
	line string // what the log says of it
}

func failed(reason, final, line string) ending {
	return ending{end: wire.Ended{State: wire.StateFailed, Reason: reason, Final: final}, line: "failed: " + line}
}

// start begins a granted claim's life on a goroutine of its own.
func (r *Runner) start(work context.Context, g *seam.Grant) {
	c := &claim{r: r, g: g, ref: g.Ref, key: cmp.Or(g.Task.Key, g.Chat.Key), stopAsked: make(chan struct{}), forceAsked: make(chan struct{}), superseded: make(chan struct{})}
	c.ctx, c.cancel = context.WithCancel(work)
	c.writes, c.cancW = context.WithCancel(context.WithoutCancel(work))
	stopWrites := context.AfterFunc(work, func() {
		time.AfterFunc(r.t.writesAfter, c.cancW)
	})
	go func() {
		select {
		case <-r.lost:
			c.cancel()
			c.cancW()
		case <-c.writes.Done():
		}
	}()
	if g.Agent.APIKey != "" {
		if g.Agent.Home != "" {
			c.home = g.Agent.Home
		} else if id.Valid(g.Agent.AccountID) {
			c.home = r.path(dirHomes, g.Agent.AccountID)
		}
	} else {
		c.home = cmp.Or(g.Agent.Home, r.d.Home)
	}
	c.messages = newMessages(c)
	c.transcript = newTranscript(g.NextOrdinal, c.masked, r.d.Masker.Unfinished, r.d.Clock.Now)
	r.mu.Lock()
	r.reserved[g.Ref.ClaimID] = c
	force, asked := r.stopped[g.Ref.ClaimID]
	r.mu.Unlock()
	if asked {
		c.stop(force)
	}
	r.claims.Go(func() {
		defer stopWrites()
		defer c.cancW()
		defer c.cancel()
		c.run(c.ctx)
	})
}

// run is the claim's whole life. A panic anywhere in it is recovered: its
// groups get the ladder, what is left is quarantined, and the run ends
// failed internal (§2.2).
func (c *claim) run(ctx context.Context) {
	var end ending
	func() {
		defer func() {
			if p := recover(); p != nil {
				c.fault("the claim", p)
				end = c.internal()
			}
		}()
		end = c.live(ctx)
	}()
	if c.faulted.Load() && !end.none {
		end = c.internal()
	}
	defer func() {
		if p := recover(); p != nil {
			// A panic in its end or its reap: nothing more is written from
			// here (its end may not have committed). Its groups are
			// stopped, and the claim is kept with its place held; each
			// round tries to prove its groups gone and reap it.
			c.fault("its end", p)
			c.stopGroups()
			c.r.retain(&retained{key: "claim/" + c.ref.ClaimID, owns: ownedByClaim(c.ref.ClaimID), claimID: c.ref.ClaimID, release: c.releasePlace, known: c.groupsNow(), awaitEnding: true})
		}
	}()
	c.finish(end)
}

// groupsNow are the records the claim keeps.
func (c *claim) groupsNow() []system.GroupRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]system.GroupRecord(nil), c.groups...)
}

// fault logs a panic recovered in one of the claim's goroutines, and
// stops the claim at once: its groups get the force ladder.
func (c *claim) fault(where string, p any) {
	c.faulted.Store(true)
	c.r.log.Error("a panic, recovered: the claim ends failed internal", "claim", c.ref.ClaimID, "in", where, "panic", c.masked(fmt.Sprint(p)))
	if c.log != nil {
		c.log.Line("panic", c.masked(fmt.Sprintf("%s: %v", where, p)))
	}
	c.stop(true)
}

// goSafe runs f on a goroutine of the claim's: a panic in it is the
// claim's fault (fault).
func (c *claim) goSafe(what string, f func()) {
	go func() {
		defer func() {
			if p := recover(); p != nil {
				c.fault(what, p)
			}
		}()
		f()
	}()
}

func (c *claim) internal() ending {
	return failed(wire.ReasonInternal, "Quadit's runner failed while it worked on this run: the run was stopped.", "a fault of the runner's own")
}

// stop asks the claim to stop; force, at once.
func (c *claim) stop(force bool) {
	c.stopOnce.Do(func() { close(c.stopAsked) })
	if force {
		c.forceOnce.Do(func() { close(c.forceAsked) })
	}
}

// stopped is the stopped set's word, the claim's own stop included.
func (c *claim) stopped() bool {
	if isClosed(c.stopAsked) {
		return true
	}
	if asked, force := c.r.stopAsked(c.ref.ClaimID); asked {
		c.stop(force)
		return true
	}
	return false
}

// masked is a text with every registered value masked.
func (c *claim) masked(s string) string { return c.r.d.Masker.Text(s) }

// loggable is a line of the program's as the log may hold it.
func (c *claim) loggable(line []byte) string { return c.r.d.Masker.Line(string(line)) }

// owner is the owner its groups are recorded with.
func (c *claim) owner() string { return "run/" + c.ref.Run + "/" + c.ref.ClaimID }

// live is the claim from its grant to its program's end: the end to write.
func (c *claim) live(ctx context.Context) ending {
	r, g := c.r, c.g
	if !auth.IsAPIToken(g.Token) {
		// Only a token of Quadit's form is masked for sure, and given.
		return failed(wire.ReasonStartFailed, "The run has no token of Quadit's form, so Quadit did not start it.", "the grant has no token of Quadit's form")
	}
	if err := r.d.Masker.Register(g.Token, masker.RunToken); err != nil {
		return failed(wire.ReasonStartFailed, "The run's token could not be masked, so Quadit did not start it.", err.Error())
	}
	for _, s := range g.Sources {
		if s.AuthToken != "" {
			if err := r.registerGitToken(s.AuthToken); err != nil {
				return failed(wire.ReasonStartFailed, "The source's git credentials could not be masked, so Quadit did not start the run.", err.Error())
			}
		}
	}
	if g.Agent.APIKey != "" {
		if c.home == "" {
			return failed(wire.ReasonStartFailed, "The API-key account has no isolated home directory, so Quadit did not start the run.", "missing account home")
		}
		if err := r.d.Masker.Register(g.Agent.APIKey, masker.Secret); err != nil {
			return failed(wire.ReasonStartFailed, "The account's API key could not be masked, so Quadit did not start the run.", err.Error())
		}
		dirs := []string{
			c.home,
			filepath.Join(c.home, ".config"),
			filepath.Join(c.home, ".local", "share"),
			filepath.Join(c.home, ".cache"),
		}
		for _, dir := range dirs {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return failed(wire.ReasonStartFailed, "Quadit could not create the account's home directory, so it did not start the run.", err.Error())
			}
		}
	}
	c.log = openRunLog(r.path(dirLogs), c.ref.Run, r.d.Masker.Text)
	c.log.Line("claim", fmt.Sprintf("%s, for %s; the program's starts for it below count from 1", c.ref.ClaimID, c.key))
	c.writer = newItemsWriter(c)
	c.goSafe("the transcript's writer", func() { c.writer.loop() })
	c.goSafe("the messages while it works", func() { c.messages.loop(ctx) })
	prep := c.until(ctx)
	if err := r.retry(prep, "preparing", func() error { return r.eng.Preparing(c.ref) }); err != nil {
		return c.refused("its preparation", err)
	}
	// The agent is held to the server's own rule before anything starts:
	// its model and effort go on the program's command line.
	if field, why := core.AgentRunProblem(g.Agent.Model, g.Agent.Effort, g.Agent.Instructions); field != "" {
		return failed(wire.ReasonStartFailed, fmt.Sprintf("The agent's %s is not of a form Quadit starts a program with (%s), so it did not start.", field, why),
			"the agent's "+field+" is not of a form Quadit starts a program with")
	}
	prog, ok := agent.Known(g.Agent.Program)
	if !ok {
		return failed(wire.ReasonStartFailed, fmt.Sprintf("%s is not a supported agent program.", g.Agent.Program), "unknown program "+g.Agent.Program)
	}
	var found seam.Found
	if g.Container != nil {
		if g.Agent.APIKey == "" || c.home == "" {
			return failed(wire.ReasonStartFailed, "Container isolation requires an API-key account with an isolated home directory.", "container requires api_key account")
		}
		if r.tools.Docker == "" {
			return failed(wire.ReasonStartFailed, fmt.Sprintf("Docker is not installed on %s, so the containerized run did not start.", r.d.Machine), "docker not found on host")
		}
		c.prog, c.path = prog, r.tools.Docker
	} else {
		var there bool
		found, there = r.program(g.Agent.Program)
		if !there {
			return failed(wire.ReasonStartFailed, fmt.Sprintf("%s is not on %s.", prog.Title(), r.d.Machine), prog.Title()+" is not on this computer")
		}
		c.prog, c.path = prog, found.Path
	}
	if g.Agent.APIKey != "" || prog.Folder().Own {
		if err := agent.Furnish(prog, c.madeFolder()); err != nil {
			return failed(wire.ReasonStartFailed, fmt.Sprintf("Quadit could not make the folder %s keeps its settings in, so it did not start.", prog.Title()), err.Error())
		}
	}
	// Every provider's and cloud's value of the server's environment
	// (another provider's too: it may come out of anything the run
	// reads), and every value the pass list lets through that is likely a
	// secret, is masked before anything of the claim runs: its setup's
	// output included. A value shorter than masker.MinValue is never
	// registered (it would shred the logs).
	for _, v := range append(agent.FamilyValues(append(slices.Clone(r.env), c.programEnv()...)), place.PassedSecrets(r.env, r.d.PassEnv)...) {
		if len(v) >= masker.MinValue {
			_ = r.d.Masker.Register(v, masker.Secret)
		}
	}
	c.transcript.setStage(wire.StagePreparing)
	if end, ok := c.endedYet(); !ok {
		return end
	}
	end, ok := c.prepare(prep)
	if !ok {
		return end
	}
	c.transcript.workIn(c.place.folder, found.SignIn == agent.SignInAPIKey || g.Agent.APIKey != "")
	resume := ""
	if g.Session.Resume && id.Valid(g.Session.NativeSession) {
		resume = g.Session.NativeSession
		if end, ok := c.waitForQuietSession(resume); !ok {
			return end
		}
	}
	// What it changed: in its folder, or for a chat of no project in each
	// source open to it, its own folder being no repository.
	scan, cancel := c.scanCtx(ctx)
	before := c.place.gitNow(scan, c)
	cancel()
	end = c.attempts(ctx, resume)
	if !end.none && c.begun() {
		scan, cancel := c.scanCtx(ctx)
		end.end.Files, end.end.FilesMore = changedIn(scan, before)
		cancel()
		for i := range end.end.Files {
			end.end.Files[i].Path = c.masked(end.end.Files[i].Path)
		}
	}
	if !end.none && c.place.tree != nil {
		scan, cancel := c.scanCtx(ctx)
		end.end.Tree = c.place.tree.atEnd(scan, c)
		cancel()
	}
	return end
}

// until is a context that ends once the claim is stopped or its work
// ends: what waits before the program starts.
func (c *claim) until(parent context.Context) context.Context {
	ctx, cancel := context.WithCancel(parent)
	go func() {
		select {
		case <-c.stopAsked:
		case <-ctx.Done():
		}
		cancel()
	}()
	return ctx
}

// refused is the end of a write before the launch that did not commit:
// the hold lost (none), refused by the engine (failed, with its words),
// or cut short (endedYet).
func (c *claim) refused(what string, err error) ending {
	if errors.Is(err, seam.ErrFence) {
		return ending{none: true, line: "the hold is lost"}
	}
	if rf, ok := seam.AsRefused(err); ok {
		if end, ok := c.endedYet(); !ok {
			return end
		}
		return failed(wire.ReasonStartFailed, fmt.Sprintf("Quadit refused %s: %s", what, c.masked(rf.Error())), what+" refused: "+rf.Reason)
	}
	if end, ok := c.endedYet(); !ok {
		return end
	}
	return failed(wire.ReasonInterrupted, "", what+": "+err.Error())
}

// endedYet is the end of a claim that ended before its program started:
// the hold lost, stopped, or the runner stopping.
func (c *claim) endedYet() (ending, bool) {
	switch {
	case c.r.holdLost():
		return ending{none: true, line: "the hold is lost"}, false
	case c.stopped():
		return ending{end: wire.Ended{State: wire.StateStopped}, line: "stopped before it started"}, false
	case c.ctx.Err() != nil:
		return failed(wire.ReasonInterrupted, "", "Quadit stopped before this run started"), false
	}
	return ending{}, true
}

// pauseWithin waits d, unless the claim ends first.
func (c *claim) pauseWithin(d time.Duration) (ending, bool) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-c.stopAsked:
	case <-c.ctx.Done():
	}
	return c.endedYet()
}

// scanCtx bounds a scan of the run's files to GitWithin in all, and ends
// it at once when the claim is forced to stop or the hold is lost.
func (c *claim) scanCtx(parent context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), place.GitWithin)
	go func() {
		select {
		case <-c.forceAsked:
		case <-c.r.lost:
		case <-ctx.Done():
		}
		cancel()
	}()
	return ctx, cancel
}

// begun is whether the program began to work: it took the task on, or a
// tool of its ran.
func (c *claim) begun() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.tools || c.accept != nil || c.acceptWanted
}

// waitForQuietSession waits while the session to resume was written by
// something else in the last few minutes (a person going on with it in a
// terminal). Best effort: what starts writing after the run started is
// not seen.
func (c *claim) waitForQuietSession(session string) (ending, bool) {
	r := c.r
	mark := c.g.Session.Mark
	path, ok := c.sessionFile(session)
	if !ok || mark == nil {
		return ending{}, true
	}
	said := false
	for {
		st, err := os.Stat(path)
		if err != nil || (wire.SessionMark{MTime: st.ModTime().UnixMilli(), Size: st.Size()}) == *mark || r.d.Clock.Now().Sub(st.ModTime()) >= r.t.sessionQuiet {
			return ending{}, true
		}
		if !said {
			said = true
			c.log.Line("claim", "waiting: its session was written outside Quadit a moment ago")
		}
		if end, ok := c.pauseWithin(r.t.sessionCheck); !ok {
			return end, false
		}
	}
}

// attempts starts the program, again while no work was done, until the
// run ends.
func (c *claim) attempts(ctx context.Context, resume string) ending {
	r, g := c.r, c.g
	t := r.t
	lostHere := false // the session to resume was not found in this claim
	for attempt := 1; ; attempt++ {
		if end, ok := c.endedYet(); !ok {
			return end
		}
		// Each attempt its own session: what a failed one said of its own
		// is not this one's. A conversation that had a session (its
		// generation counts those begun) and none resumed starts fresh,
		// and is told so (Lost).
		c.newSession(resume)
		prompt, err := c.prompt(resume, lostHere)
		if err != nil {
			return failed(wire.ReasonStartFailed, err.Error(), err.Error())
		}
		specFolder, specDirs := c.place.folder, c.place.dirs()
		keeps := c.madeFolder()
		if g.Container != nil {
			_, relSub := c.containerWorkRoot()
			specFolder = system.ContainerWorkPath(relSub)
			specDirs = nil
			keeps = path.Join(system.ContainerHomeDir, c.prog.Folder().Name)
		}
		spec := agent.RunSpec{Resume: resume, Title: c.key, Model: g.Agent.Model, Effort: g.Agent.Effort, Folder: specFolder, Dirs: specDirs, Now: r.d.Clock.Now, Mask: c.masked,
			APIKey: agent.APIKeyIn(c.prog, c.programEnv()), Setup: g.Agent.Setup, Keeps: keeps}
		if resume != "" && g.Session.Plan != nil {
			spec.Plan = g.Session.Plan.Tasks // the program's list goes on in its session
		}
		if resume == "" && c.prog.Name() == core.ProgramClaude {
			spec.Session = c.currentSession()
		}
		if attempt == 1 || lostHere {
			c.log.Line("claim", fmt.Sprintf("starting %s, %s", c.prog.Title(), sessionWords(resume, spec.Session)))
		}
		out, how, err := c.attempt(ctx, spec, prompt, attempt)
		c.mu.Lock()
		accepted, wanted := c.accept != nil, c.acceptWanted
		c.mu.Unlock()
		begun := c.begun() // nothing is tried again once the program began
		switch {
		case how == endedLeft:
			return failed(wire.ReasonInterrupted, fmt.Sprintf("Something of %s may still run on %s after Quadit stopped this run: what it holds stays closed until it ended, or after a person looked.",
				c.prog.Title(), r.d.Machine), "something of the program may still run: its places are quarantined")
		case how == endedNotStarted:
			return failed(wire.ReasonStartFailed, "Quadit could not start the program on "+r.d.Machine+": "+c.masked(err.Error()), err.Error())
		case how == endedLost:
			return ending{none: true, line: "the hold is lost: the program was stopped"}
		case how == endedSuperseded:
			return ending{none: true, line: "superseded: the program was stopped"}
		case how == endedRefused:
			return failed(wire.ReasonStartFailed, "Quadit refused the program's launch: "+c.masked(err.Error()), "the launch was refused: "+err.Error())
		case how == endedSourceNotReady:
			return failed(wire.ReasonSourceNotReady, "A folder of this run is not the one Quadit was given, as its program was to start: "+c.masked(err.Error()), err.Error())
		case how == endedByStop:
			return ending{end: wire.Ended{State: wire.StateStopped, Final: c.lastWords(out)}, line: "stopped: a member asked it to stop"}
		case how == endedInfra:
			return failed(wire.ReasonInterrupted, c.lastWords(out), "Quadit stopped while this run worked")
		case out.Kind == agent.OutcomeUsageLimit:
			end := failed(wire.ReasonUsageLimit, c.lastWords(out), c.prog.Title()+"'s usage limit")
			if !out.ResetsAt.IsZero() {
				end.end.ResetsAt = out.ResetsAt.UnixMilli()
				end.line += ", until " + out.ResetsAt.UTC().Format(time.RFC3339)
			}
			return end
		case out.Kind == agent.OutcomeNotSignedIn:
			return failed(wire.ReasonNotSignedIn, c.lastWords(out), c.prog.Title()+" is not signed in on this computer")
		case how == endedIdle:
			return failed(wire.ReasonIdle, c.lastWords(out), fmt.Sprintf("%s printed nothing for %s, so Quadit stopped it", c.prog.Title(), c.silentFor))
		case out.Kind == agent.OutcomeLostSession && !begun && !lostHere && attempt < 3:
			lostHere, resume = true, ""
			// What it no longer remembers is told by the run's new session, not by its transcript.
			c.log.Line("claim", c.prog.Title()+"'s session was not on this computer: starting a new one")
			continue
		case out.Kind == agent.OutcomeLostSession && !begun && lostHere:
			// The one fresh session was lost too: that is final.
			end := failed(wire.ReasonStartFailed, c.prog.Title()+" lost its session twice on "+r.d.Machine+".", c.prog.Title()+" lost its session twice")
			end.end.SessionState = wire.SessionLost
			return end
		case wanted && !accepted:
			// It took the task on, and never said its session: no accept
			// the engine takes can be made of that.
			return failed(wire.ReasonProgramError, fmt.Sprintf("%s took the task on on %s but never said its session, so Quadit could not report its start (%s).", c.prog.Title(), r.d.Machine, out.Detail),
				c.prog.Title()+" took the task on but never said its session")
		case out.Kind == agent.OutcomeOK && !accepted:
			// Ended well with nothing taken (a turn that only compacted):
			// the task was not worked, so the run is not done.
			return failed(wire.ReasonProgramError, c.prog.Title()+" ended on "+r.d.Machine+" without taking the task on.",
				c.prog.Title()+" ended without taking the task on")
		case out.Kind == agent.OutcomeOK:
			return ending{end: wire.Ended{State: wire.StateDone, Final: out.Final}, line: "done"}
		case begun:
			end := failed(wire.ReasonProgramError, c.lastWords(out), fmt.Sprintf("%s failed after it began to work (%s)", c.prog.Title(), out.Detail))
			if out.Kind == agent.OutcomeLostSession {
				end.end.SessionState = wire.SessionLost // its session is not one to resume
			}
			return end
		case attempt < 3:
			wait := t.attemptWaits[min(attempt, len(t.attemptWaits))-1]
			if end, ok := c.pauseWithin(wait); !ok {
				return end
			}
			c.log.Line("claim", c.prog.Title()+" ended before it began: starting it again")
		default:
			// That it did not start is told by the reason; its own words may say why.
			return failed(wire.ReasonStartFailed, out.Detail,
				fmt.Sprintf("%s did not start (%s)", c.prog.Title(), out.Detail))
		}
	}
}

// newSession sets the session the next attempt uses: resume, or a fresh
// one (Claude Code's chosen here, Codex's said by it).
func (c *claim) newSession(resume string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.session, c.fresh = resume, resume == ""
	if resume == "" && c.prog.Name() == core.ProgramClaude {
		c.session = id.New()
	}
}

func (c *claim) currentSession() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.session
}

// sessionWords say which session an attempt uses, for the log.
func sessionWords(resume, chosen string) string {
	switch {
	case resume != "":
		return "session " + resume
	case chosen != "":
		return "new session " + chosen
	}
	return "a new session"
}

// nonce is the run's mark around the items: words cannot guess it.
func nonce() string {
	var b [6]byte
	_, _ = rand.Read(b[:]) // crypto/rand does not fail
	return hex.EncodeToString(b[:])
}

// sawEvents takes what the program's output said: its session, its
// taking the task on and its work for the run; everything for its
// transcript (which holds the reading back once too much waits, §3).
func (c *claim) sawEvents(events []agent.Event) {
	accepted, took := false, false
	c.mu.Lock()
	if slices.ContainsFunc(events, isSign) {
		c.sign = c.signNow()
	}
	for _, ev := range events {
		switch ev := ev.(type) {
		case agent.SessionSaid:
			if c.prog.Name() != core.ProgramClaude && c.session == "" && id.Valid(ev.Session) {
				c.session = ev.Session
				if c.acceptWanted && c.accept == nil {
					accepted = c.makeAccept()
				}
			}
		case agent.TurnTaken:
			// An accept names the session, as every one the engine takes:
			// one taken before its session was said waits for it.
			if c.accept == nil && c.session == "" {
				c.acceptWanted = true
			} else if c.accept == nil {
				accepted = c.makeAccept()
			}
		case agent.MessageTaken:
			took = c.messages.took(ev.ID) || took
		case agent.Compacted:
			// The program's own housekeeping: nothing its reader can use.
			c.log.Line("claim", fmt.Sprintf("compacted its conversation: %d to %d tokens", ev.Before, ev.After))
		case agent.Background:
			c.aside = ev.Working > 0
		case agent.UnreadableLine, agent.ToolBegun, agent.ToolEnded, agent.SubagentBegun, agent.SubagentEnded:
			c.tools = true // the work may have had effects: not started again
			c.sawCall(ev)
		case agent.PlanSaid:
			c.plan = &wire.SessionPlan{Tasks: slices.Clone(ev.Tasks[:min(len(ev.Tasks), agent.MaxPlan)])}
			c.planNow++
		}
	}
	c.mu.Unlock()
	c.transcript.said(events)
	if accepted || took {
		c.writer.kick()
	}
}

// sawCall keeps which calls are open; c.mu held.
func (c *claim) sawCall(ev agent.Event) {
	switch ev := ev.(type) {
	case agent.ToolBegun:
		c.calls[ev.ID] = true
	case agent.SubagentBegun:
		c.calls[ev.ID] = true
	case agent.ToolEnded:
		delete(c.calls, ev.ID)
	case agent.SubagentEnded:
		delete(c.calls, ev.ID)
	}
}

// silenceAllowed is how long the program may print nothing now.
func (c *claim) silenceAllowed() time.Duration {
	begun := c.begun()
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case len(c.calls) > 0 || c.aside || c.waitsOn:
		return c.r.t.idleInCall
	case !begun:
		return c.r.t.idleStart
	}
	return c.r.t.idle
}

// makeAccept makes the accept, of the session known; c.mu held.
func (c *claim) makeAccept() bool {
	c.accept = &wire.Accepted{ID: id.New(), ProgramSession: c.session, Fresh: c.fresh, Place: c.place.wirePlace(), SessionGen: c.g.Session.Generation}
	return true
}

// lastWords is what a run that did not end done says last: its program's
// final message, else the agent's last words in its transcript.
func (c *claim) lastWords(out agent.Outcome) string {
	return cmp.Or(out.Final, c.transcript.lastText())
}

// finish ends the claim: its transcript flushed, its End written (again
// until it commits, the hold is lost or the writes' time is over), its
// groups proven gone, then Reaped, and only then their records removed
// and its locks let go.
func (c *claim) finish(end ending) {
	r := c.r
	if c.log == nil {
		c.log = openRunLog(r.path(dirLogs), c.ref.Run, r.d.Masker.Text)
	}
	defer c.log.Close()
	c.log.Line("end", end.line)
	c.endLine = end.line
	c.stopGroups() // nothing of the claim runs past here
	if c.writer != nil {
		c.transcript.endOpen()
		c.writer.close()
	}
	if isClosed(c.superseded) {
		end = ending{none: true, line: "superseded: the engine ended the run"}
	}
	if end.busy != "" && !r.holdLost() {
		err := r.retry(c.writes, "unprepared", func() error { return r.eng.Unprepared(c.ref, end.busy) })
		if err != nil {
			c.log.Line("end", "its busy place was not written: "+c.masked(err.Error()))
		}
	} else if !end.none && !r.holdLost() {
		e := end.end
		e.ID = id.New()
		if c.launched {
			e.WorkedMS = (r.d.Clock.Awake() - c.launchedAt).Milliseconds()
		}
		e.Final = agent.CutText(c.masked(e.Final), agent.MaxFinal)
		if e.Usage = c.transcript.usageNow(); e.Usage != nil {
			e.Model = e.Usage.Model
		}
		c.mu.Lock()
		if e.SessionState == "" && c.accept != nil && c.acceptDone && c.session != "" {
			e.SessionState = wire.SessionOK
		}
		e.Plan, e.SessionGen = c.plan, c.g.Session.Generation
		session := c.session
		c.mu.Unlock()
		e.Mark = c.sessionMark(session)
		c.log.flush(logFlush)
		err := r.retry(c.writes, "end", func() error { return r.eng.End(c.ref, e) })
		if err != nil {
			c.log.Line("end", "its end was not written: "+c.masked(err.Error()))
		}
	}
	c.reap()
}

// logAttrs are what the server's log says of the claim: its run, claim,
// program, attempt and tree (no prompt, no path), with more.
func (c *claim) logAttrs(more ...any) []any {
	program := ""
	if c.prog != nil {
		program = c.prog.Name()
	}
	attrs := []any{"run", c.ref.Run, "claim", c.ref.ClaimID, "program", program, "attempt", c.attemptN}
	if c.place != nil && c.place.tree != nil {
		attrs = append(attrs, "tree", c.place.tree.id)
	}
	return append(attrs, more...)
}

// stopGroups stops what is left of the claim's groups (a program a
// fault left, a setup): the Infra ladder on each.
func (c *claim) stopGroups() {
	c.mu.Lock()
	recs := append([]system.GroupRecord(nil), c.groups...)
	c.mu.Unlock()
	for _, rec := range recs {
		if g := system.LeftGroup(rec.Pgid, rec.LeaderStart); g != nil {
			c.r.t.ladders.Ladder(g, c.r.t.ladders.Infra, nil)
		}
	}
}

// addGroup keeps a group's record with the claim until it is reaped.
func (c *claim) addGroup(rec system.GroupRecord) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.groups = append(c.groups, rec)
}

// reap proves every group of the claim gone (both proofs, §2.3; every
// record of its owner, a git's left by a failed call included), each
// within goneWithin; then Reaped, and only once it committed the records
// removed, the locks let go and the reservation dropped (H9). A group
// not gone is quarantined and the claim is kept, its place still held,
// until a later round proves it gone (retain.go).
func (c *claim) reap() {
	r := c.r
	defer r.d.Masker.Forget(c.g.Token)
	c.mu.Lock()
	known := append([]system.GroupRecord(nil), c.groups...)
	c.mu.Unlock()
	k := &retained{key: "claim/" + c.ref.ClaimID, owns: ownedByClaim(c.ref.ClaimID), claimID: c.ref.ClaimID, release: c.releasePlace, known: known,
		said: c.logAttrs("ended", c.endLine)}
	recs, err := r.recordsOf(k.owns, known)
	if err != nil {
		c.log.Line("end", "its groups cannot be read: it keeps its place ("+err.Error()+")")
		r.retain(k)
		return
	}
	for _, rec := range recs {
		c.provenGone(rec) // waits a while for each; settle decides
	}
	if r.holdLost() {
		// Nothing is written: the records stay for the next pass, and the
		// locks are let go only once every group is gone.
		for _, rec := range recs {
			if r.groupGone(rec) != nil {
				return
			}
		}
		c.releasePlace()
		return
	}
	if !r.settle(c.writes, k) {
		c.log.Line("end", "its groups are not all proven gone, or its reap was not written: it keeps its place until they are")
		r.retain(k)
	}
}

// provenGone proves a group gone, waiting goneWithin at most for what
// still holds its hold file to let go.
func (c *claim) provenGone(rec system.GroupRecord) bool {
	err := c.r.provenGone(rec)
	if err != nil {
		c.log.Line("end", fmt.Sprintf("its group %s is not proven gone: %v", rec.ID, err))
	}
	return err == nil
}

// held is what the claim's groups are recorded with of its locks.
func (c *claim) held() []system.HeldLock {
	if c.place == nil {
		return nil
	}
	return c.place.held
}

// sessionFolder is the working directory path the agent program sees (and
// keys its session files under): the container path when running isolated, or
// the host folder otherwise.
func (c *claim) sessionFolder() string {
	if c.g.Container != nil {
		_, relSub := c.containerWorkRoot()
		return system.ContainerWorkPath(relSub)
	}
	return c.place.folder
}

// sessionFile is the file the program keeps session in, if found.
func (c *claim) sessionFile(session string) (string, bool) {
	return c.prog.SessionFile(c.programFolder(), session, c.sessionFolder())
}

// sessionMark is the session's file as the run leaves it, for its row;
// nil when there is none to read.
func (c *claim) sessionMark(session string) *wire.SessionMark {
	if session == "" || c.prog == nil || c.place == nil {
		return nil
	}
	file, ok := c.sessionFile(session)
	if !ok {
		return nil
	}
	st, err := os.Stat(file)
	if err != nil {
		return nil
	}
	return &wire.SessionMark{MTime: st.ModTime().UnixMilli(), Size: st.Size()}
}

// planToWrite is the session's list when it changed since it was last
// written, with its version.
func (c *claim) planToWrite() (*wire.SessionPlan, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.planNow == c.planSent {
		return nil, 0
	}
	return c.plan, c.planNow
}

// planWritten says the list of version v was written.
func (c *claim) planWritten(v int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.planSent = max(c.planSent, v)
}
