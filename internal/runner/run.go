// One run, step by step: its record written before anything starts; the
// folder and the program's session free; the program started, again only
// before any work; watched beside it for a stop, the run lost, silence;
// and ended with its end report written down before it is sent.

package runner

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/agent"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// run is one claimed run, from its claim to its end report.
type run struct {
	s     *serving
	c     *wire.Claim
	key   runKey // its files
	setup Setup  // as it was when the run was claimed
	prog  agent.Program
	path  string // the program's
	// folder is where the run works: the folder added, or in worktree
	// mode the task's worktree (its subfolder), by the worktree's lock
	// key; main is then the folder added, wtPath the worktree and wt its
	// record once found or made. startID is the identity the launcher
	// checks before the program starts.
	folder LocalFolder
	main   LocalFolder
	inMain bool // a chat's run in the main checkout of a folder of worktree mode (ModeMain)
	// attached are the project folders open to a chat of no project
	// (Claim.Anywhere), which works in a folder of its own.
	attached []attachedFolder
	// mainBase is the name of that folder's base, "" when it cannot be read.
	mainBase string
	wtPath   string
	wt       *place.WorktreeRecord
	startID  string
	// home is the program's home for this run, where it keeps its sign-in
	// and sessions: for the program's own sign-in on this computer (the one
	// kind of account now) the runner user's home. "": the environment's.
	home    string
	log     *runLog
	token   string            // the run token, of Quadit's form
	mask    *strings.Replacer // the run's secrets out of anything written or sent (newMask)
	secrets []string          // those secrets, the run token first

	// stopAsked is a member's stop; forceAsked a force stop, which asks
	// the stop too.
	stopAsked, forceAsked        chan struct{}
	lost                         chan struct{}
	done                         chan struct{} // closed once the run let go of everything
	replaces                     *run          // the claim of the run this one replaces, until it ended
	stopOnce, forceOnce, lostOne sync.Once
	lostWhy                      error         // what the server said as the run was lost (nil: it ended it, or it was claimed again here)
	wake                         chan struct{} // the reports have something to send now
	transcript                   *transcript

	recMu      sync.Mutex // held while the record is written: the writes in order
	mu         sync.Mutex
	rec        runRecord
	session    string // the program's session: Claude Code's chosen or resumed one, Codex's said one
	fresh      bool   // the session is a new one
	tools      bool   // the program began to work in this attempt: it is not started again
	accept     *wire.Accepted
	acceptSent bool
	// acceptKept is the accept written down in the record: none is sent
	// before; acceptRefused, the server refused it as it is, so it is
	// tried again only with the end.
	acceptKept, acceptRefused bool
	// acceptWanted is a program that took the task on before it said its
	// session (Codex's thread): the accept is made once it says it.
	acceptWanted bool
	stuck        bool // something of the program may still run: the folder stays closed
	stuckPID     int  // then the group's id and its leader's start
	stuckStart   string
	lock         *os.File // the folder's lock, which the program inherits
	// claimAsked is when the claim's answer came; leaseFrom, then, or
	// when the last renewal the server took was asked for: the lease
	// runs from then. renewing is closed when the renewal on its way is
	// answered (nil: none on its way).
	claimAsked, leaseFrom instant
	lease                 time.Duration
	renewing              chan struct{}
}

// ending is how a run ends: its end report, or, lost, none at all.
type ending struct {
	end  wire.Ended
	lost bool   // the run is no longer this computer's: nothing more is reported
	line string // what the runner prints of it
}

// lapsed is a run whose claim lapsed before the server had its accept: no
// longer this computer's, and dropped here; the server hands it out again.
func lapsed() ending {
	return ending{lost: true, line: "its claim lapsed with no renewal taken: dropped here, the server hands it out again"}
}

// unrenewed is a run stopped because the server took no renewal of it for
// a while: its last message the agent's last words, if it said any, else
// why it stopped (always in the log).
func (r *run) unrenewed() ending {
	return failed(wire.ReasonInterrupted, cmp.Or(r.transcript.lastText(), fmt.Sprintf("Quadit on %s could not renew this run for %s, so it stopped it.", r.setup.Name, r.s.times.unrenewed)),
		fmt.Sprintf("no renewal taken for %s: the program was stopped", r.s.times.unrenewed))
}

func failed(reason, final, line string) ending {
	return ending{end: wire.Ended{State: wire.StateFailed, Reason: reason, Final: final}, line: "failed: " + line}
}

// reserve makes a claim the one of its run working here, in the order
// the claims came, before anything of it starts: a claim already working
// here is passed over; another claim of the run is lost, and the new one
// waits for it to end.
func (s *serving) reserve(c *wire.Claim, asked instant) (*run, bool) {
	key, err := newRunKey(c.Run.ID, c.Run.ClaimID)
	if err != nil {
		s.say(c.Owner().Key, "a run passed over: %v", err)
		return nil, false
	}
	r := &run{s: s, c: c, key: key, home: s.home, stopAsked: make(chan struct{}), forceAsked: make(chan struct{}), lost: make(chan struct{}), wake: make(chan struct{}, 1), done: make(chan struct{})}
	r.transcript = newTranscript(c.NextOrdinal, r.masked, r.unfinished, s.clock.Now)
	r.claimAsked, r.leaseFrom, r.lease = asked, asked, leaseOr(c.Run.LeaseMS)
	old, same := s.workOn(r)
	if same {
		s.say(c.Owner().Key, "run %s: its claim %s already works here: passed over", c.Run.ID, c.Run.ClaimID)
		return nil, false
	}
	// One live claim of a run here: a claim of it still working is no
	// longer the server's, so it is lost; its files are its own.
	r.replaces = old
	if old != nil {
		old.lose(nil)
	}
	return r, true
}

// runClaim works a claim reserve took to its end. Every path ends in
// finish, which writes the end down for delivery, or in a run left on
// disk for the next start to finish.
func (s *serving) runClaim(ctx context.Context, r *run) {
	defer close(r.done)
	defer s.doneWith(r)
	c, key := r.c, r.key
	// The claim is renewed first, before anything slow, until the server
	// takes a renewal: one it no longer holds as this computer's, or not
	// confirmed within the time to start, is dropped with nothing done.
	// The runner stopping meanwhile goes on to an end interrupted.
	if err := r.confirmClaim(ctx); err != nil && ctx.Err() == nil {
		why := "its claim was lost before it started"
		if errors.Is(err, errTooLate) {
			why = "no renewal of its claim was taken within the time to start"
		}
		s.say(c.Owner().Key, "run %s: %s (%v): dropped here", c.Run.ID, why, err)
		return
	}
	// The claim is renewed until the run's end is written down and the
	// last of its transcript sent; the delivery loop renews it from then on.
	renewal, stopRenewal := context.WithCancel(ctx)
	var renewing sync.WaitGroup
	defer renewing.Wait()
	defer stopRenewal()
	renewing.Go(func() { r.renewClaim(renewal) })
	if r.replaces != nil {
		// The claim it replaces is let go of first: its program stopped.
		select {
		case <-r.replaces.done:
		case <-ctx.Done():
		}
		r.replaces = nil
	}
	setup := s.readSetup()
	r.setup, r.log = setup, openRunLog(s.logs(), c.Run.ID)
	defer r.log.Close()
	// One log for the run, its claims one after another: each says which
	// it is, as its program's starts (attempt 1, 2…) count from 1 again.
	r.log.Line("claim", fmt.Sprintf("%s, the server's attempt %d; the program's starts for it below count from 1", c.Run.ClaimID, c.Run.Attempt))
	if auth.IsAPIToken(c.Token) {
		r.token = c.Token
		// The secrets of the runner's whole environment, not only of what the
		// program is given: one may still reach the run in a file it reads.
		env := slices.Clone(s.env)
		if prog, ok := agent.KnownPrograms[c.Agent.Program]; ok {
			env = append(env, prog.Env()...)
		}
		r.mask, r.secrets = newMask(c.Token, setup.Token, env)
	}
	r.rec = runRecord{Format: recordFormat, Machine: setup.MachineID, Host: hostName(), Run: c.Run.ID, Claim: c.Run.ClaimID, Key: c.Owner().Key, Program: c.Agent.Program,
		Agent: c.Agent.Handle, Claimed: s.clock.Now().UTC().Format(time.RFC3339)}
	if err := r.saveRecord(func(*runRecord) {}); err != nil {
		// Nothing starts that could not be recovered.
		r.finish(ctx, failed(wire.ReasonStartFailed, "Quadit could not write down the run on "+setup.Name+": "+err.Error(), err.Error()), nil)
		return
	}
	s.say(c.Owner().Key, "run %s for @%s: claimed", c.Run.ID, strings.TrimPrefix(c.AskedBy, "@"))
	if r.token == "" {
		// Only a token of Quadit's own form is masked for sure, and given.
		r.finish(ctx, failed(wire.ReasonStartFailed, "The server gave the run no token of Quadit's form, so Quadit did not start it on "+setup.Name+".", "the claim has no token of Quadit's form"), nil)
		return
	}
	// The agent is held to the server's own rule before anything starts:
	// its model and effort go on the program's command line.
	if field, why := core.AgentRunProblem(c.Agent.Model, c.Agent.Effort, c.Agent.Instructions); field != "" {
		r.finish(ctx, failed(wire.ReasonStartFailed, fmt.Sprintf("The agent's %s is not of a form Quadit starts a program with (%s), so it did not start on %s.", field, why, setup.Name),
			"the agent's "+field+" is not of a form Quadit starts a program with"), nil)
		return
	}

	helpers, stopHelpers := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() { r.watch(helpers) })
	wg.Go(func() { r.sendReports(helpers) })
	end, lock := r.work(ctx)
	stopHelpers()
	wg.Wait()
	s.holdEnd(key)
	defer s.giveEnd(key)
	r.finish(ctx, end, lock)
	stopRenewal()
	renewing.Wait()
	// A run in the main checkout may have merged its tasks' branches
	// there (C8a): once its end is given to delivery, the server hears of
	// their worktrees at once, not at the next sweep, so the tasks that
	// wait on them go on.
	if r.inMain && ctx.Err() == nil {
		s.giveEnd(key)
		s.tellFolder(ctx, r.main.Identity)
	}
}

// work is the run from the folder on: it takes the folder, waits for the
// session to be quiet, and starts the program, again while no work was
// done, until the run ends. It gives the end, and the folder's lock for
// the caller to let go once the end is written down.
func (r *run) work(ctx context.Context) (ending, *os.File) {
	s, c := r.s, r.c
	prog, ok := agent.KnownPrograms[c.Agent.Program]
	found, there := s.program(c.Agent.Program)
	if !ok || !there {
		name := c.Agent.Program
		if ok {
			name = prog.Title()
		}
		return failed(wire.ReasonStartFailed, fmt.Sprintf("%s is not on %s.", name, r.setup.Name), name+" is not on this computer"), nil
	}
	r.prog, r.path = prog, found.Path
	r.transcript.setStage(wire.StagePreparing)
	if c.Anywhere() {
		// A chat of no project works in a folder of its own; the claim's
		// folder and place, of a project's, say nothing of it.
		place, end, ok := r.anywherePlace()
		if !ok {
			return end, nil
		}
		r.folder, r.main = place, place
	} else if end, ok := r.projectPlace(ctx); !ok {
		return end, nil
	}
	r.transcript.workIn(r.folder.Path, found.SignIn == agent.SignInAPIKey)
	err := system.WriteFile(r.key.folder(s.cfg.Dir), []byte(r.folder.Identity+"\n"+r.folder.Path))
	if err == nil {
		err = r.saveRecord(func(rec *runRecord) {
			rec.Folder, rec.FolderID, rec.Label, rec.Worktree = r.folder.Path, r.folder.Identity, r.folder.Label, r.wtPath
			if r.inMain || c.Anywhere() {
				rec.Chat = chatOf(*c)
			}
		})
	}
	if err != nil {
		return failed(wire.ReasonStartFailed, "Quadit could not write down the run on "+r.setup.Name+": "+err.Error(), err.Error()), nil
	}
	if folder := r.main; !c.Anywhere() {
		if st, err := os.Stat(folder.Path); err != nil || !st.IsDir() {
			return failed(wire.ReasonStartFailed, fmt.Sprintf("The folder %s for %s is not on %s.", folder.Label, c.Owner().ProjectKey, r.setup.Name),
				"the folder "+folder.Label+" is not there"), nil
		}
		if now, err := system.FolderIdentity(folder.Path); err != nil || folder.Identity == "" || now != folder.Identity {
			return failed(wire.ReasonStartFailed, fmt.Sprintf("The folder %s on %s is no longer the one added for %s: it was moved or replaced. quadit runner add %s FOLDER on %s sets it again.",
				folder.Label, r.setup.Name, c.Owner().ProjectKey, c.Owner().ProjectKey, r.setup.Name),
				"the folder "+folder.Label+" is no longer the one added"), nil
		}
	}
	// Something an earlier run left that could not be stopped keeps the
	// folder (the worktree) closed, across restarts, until it is gone or
	// cleared.
	if st, closedNow, err := stuckOver(s.cfg.Dir, r.folder.Identity); closedNow || err != nil {
		words := "The folder " + st.words()
		if err != nil {
			words = fmt.Sprintf("The folder %s stays closed: %v", r.folder.Label, err)
		}
		return failed(wire.ReasonStartFailed, words+" ("+r.setup.Name+")", "the folder "+r.folder.Label+" is closed: something of an earlier run may still run in it"), nil
	}
	lock, end, ok := r.takeFolder(ctx)
	if !ok {
		return end, nil
	}
	r.lock = lock
	if err := r.saveRecord(func(rec *runRecord) { rec.Holding = true }); err != nil {
		return failed(wire.ReasonStartFailed, "Quadit could not write down the run on "+r.setup.Name+": "+err.Error(), err.Error()), lock
	}
	if r.wtPath != "" {
		if end, ok := r.prepareWorktree(ctx); !ok {
			return r.withTree(ctx, end), lock
		}
		id, err := system.FolderIdentity(r.folder.Path)
		if err != nil || !r.insideWorktree() {
			return failed(wire.ReasonStartFailed, fmt.Sprintf("The folder %s is not in the worktree of %s on %s.", r.folder.Label, c.Owner().Key, r.setup.Name),
				"the folder "+r.folder.Label+" is not in its worktree"), lock
		}
		r.startID = id
	}
	resume := ""
	if c.Session.Resume && id.Valid(c.Session.NativeSession) {
		resume = c.Session.NativeSession
		if end, ok := r.waitForQuietSession(ctx, resume); !ok {
			return end, lock
		}
	}
	// What it changed: in its folder, or for a chat of no project in each
	// project folder open to it (C18d), its own being no repository.
	scan, cancel := r.scanCtx(ctx)
	var before *place.GitState
	var beforeAttached []attachedGit
	if c.Anywhere() {
		beforeAttached = r.attachedNow(scan)
	} else {
		before = place.GitNow(scan, r.folder.Path, s.env)
	}
	cancel()
	end = r.attempts(ctx, resume)
	if !end.lost && r.begun() {
		scan, cancel := r.scanCtx(ctx)
		if c.Anywhere() {
			end.end.Files, end.end.FilesMore = changedIn(scan, beforeAttached)
		} else {
			end.end.Files, end.end.FilesMore = before.Changed(scan)
		}
		cancel()
		for i := range end.end.Files {
			end.end.Files[i].Path = r.masked(end.end.Files[i].Path)
		}
	}
	return r.withTree(ctx, end), lock
}

// projectPlace is where a run of a project works: the project's folder,
// by its id, or in worktree mode the task's worktree there. The server's
// label of it must be this computer's, and the folder the very one added.
func (r *run) projectPlace(ctx context.Context) (ending, bool) {
	c := r.c
	folder, ok := r.setup.folderOf(c.Owner().ProjectID)
	if !ok {
		return failed(wire.ReasonStartFailed, fmt.Sprintf("%s has no folder for project %s.", r.setup.Name, c.Owner().ProjectKey),
			"no folder for "+c.Owner().ProjectKey+" (quadit runner add "+c.Owner().ProjectKey+" FOLDER)"), false
	}
	if folder.Label != c.FolderLabel {
		return failed(wire.ReasonStartFailed, fmt.Sprintf("The folders of %s and the server disagree for %s: the server has %s, %s has %s. quadit runner status on %s shows it.",
			r.setup.Name, c.Owner().ProjectKey, c.FolderLabel, r.setup.Name, folder.Label, r.setup.Name),
			fmt.Sprintf("the server's folder for %s is %s, this computer's %s: quadit runner status shows it", c.Owner().ProjectKey, c.FolderLabel, folder.Label)), false
	}
	// A server that says the folder's mode must say this computer's: a
	// session resumes only in the same place (W14).
	if folder.mode() == wire.ModeWorktree && c.Place.Mode == "" {
		return failed(wire.ReasonStartFailed, fmt.Sprintf("The server did not say how the folder of %s is worked in, and %s works in it in worktrees: a Quadit server of this version says it.", c.Owner().ProjectKey, r.setup.Name),
			"the claim says no mode for a folder of worktree mode"), false
	}
	// The place the claim says must be the one the folder's mode and the
	// task's kind make (C7): a chat works in the main checkout of a folder
	// of worktree mode, a task in a worktree of its own there; both in the
	// folder itself of one worked in place. Refused before anything is
	// prepared.
	if want := placeFor(folder.mode(), c.IsChat()); c.Place.Mode != "" && c.Place.Mode != want {
		why := ""
		if c.IsChat() {
			why = " for a chat (which works in the main checkout of a folder of worktree mode, in the folder itself of one in place)"
		}
		return failed(wire.ReasonStartFailed, fmt.Sprintf("The server and %s disagree on how the folder of %s is worked in: the server has %s, %s has %s%s. quadit runner add %s FOLDER on %s sets it again.",
			r.setup.Name, c.Owner().ProjectKey, c.Place.Mode, r.setup.Name, want, why, c.Owner().ProjectKey, r.setup.Name),
			fmt.Sprintf("the server's mode for %s is %s, this computer's %s%s", c.Owner().Key, c.Place.Mode, want, why)), false
	}
	// The base is compared only for a task the server knows no worktree of
	// (no branch in the claim): for one it knows, the claim's base is the
	// one that worktree was made from, which a folder with no base of its
	// own never says.
	if c.Place.Mode == wire.ModeWorktree && c.Place.Branch == "" && c.Place.Base != folder.Base {
		return failed(wire.ReasonStartFailed, fmt.Sprintf("The server and %s disagree on the base of the folder of %s: the server has %q, %s has %q. quadit runner add %s FOLDER on %s sets it again.",
			r.setup.Name, c.Owner().ProjectKey, c.Place.Base, r.setup.Name, folder.Base, c.Owner().ProjectKey, r.setup.Name),
			fmt.Sprintf("the server's base for %s is %q, this computer's %q", c.Owner().ProjectKey, c.Place.Base, folder.Base)), false
	}
	r.folder, r.main, r.startID = folder, folder, folder.Identity
	r.inMain = placeFor(folder.mode(), c.IsChat()) == wire.ModeMain
	if r.inMain {
		r.mainBase = r.baseOfMain(ctx)
	}
	if folder.mode() == wire.ModeWorktree && !r.inMain {
		place, end, ok := r.worktreePlace(folder)
		if !ok {
			return end, false
		}
		r.folder = place
	}
	return ending{}, true
}

// scanCtx bounds a scan of the run's files to GitWithin in all, and ends
// it at once when the run is forced to stop or is lost.
func (r *run) scanCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), place.GitWithin)
	go func() {
		select {
		case <-r.forceAsked:
		case <-r.lost:
		case <-ctx.Done():
		}
		cancel()
	}()
	return ctx, cancel
}

// begun is whether the program began to work: it took the task on, or a
// tool of its ran.
func (r *run) begun() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.tools || r.accept != nil || r.acceptWanted
}

// attempts starts the program, again while no work was done, until the
// run ends.
func (r *run) attempts(ctx context.Context, resume string) ending {
	s, c := r.s, r.c
	t := s.times
	lostHere := false // the session to resume was not found in this run
	for attempt := 1; ; attempt++ {
		if end, ok := r.endedYet(ctx); !ok {
			return end
		}
		// A program is let go of only on a claim confirmed lately: after a
		// long wait (for the folder, a quiet session, a claim it replaces,
		// an attempt's pause) with no renewal taken, one is asked first.
		if !r.claimFresh() && r.confirmClaim(ctx) != nil {
			if end, ok := r.endedYet(ctx); !ok {
				return end
			}
			return r.tooLate()
		}
		// Each attempt its own session: what a failed one said of its own
		// is not this one's. A conversation that had a session (its
		// generation counts those begun) and none resumed starts fresh,
		// and is told so (Lost).
		r.newSession(resume)
		prompt, err := buildPrompt(promptFacts{Agent: c.Agent.Handle, AskedBy: c.AskedBy, Key: c.Owner().Key, Run: c.Run.ID, Machine: r.setup.Name,
			Folder: r.folder.Label, Program: r.prog.Title(), Items: c.Items, Instructions: c.Agent.Instructions, Resuming: resume != "",
			ItemsLeft: c.ItemsLeft, Continues: c.ContinuesRun != "", Lost: resume == "" && (lostHere || c.Session.Generation > 0), Interrupted: c.Interrupted, Again: c.Run.Attempt > 1,
			Worktree: r.promptPlace(), Chat: r.promptChat()}, nonce())
		if err != nil {
			return failed(wire.ReasonStartFailed, err.Error(), err.Error())
		}
		spec := agent.RunSpec{Resume: resume, Title: c.Owner().Key, Model: c.Agent.Model, Effort: c.Agent.Effort, Folder: r.folder.Path, Dirs: r.attachedPaths(), Now: s.clock.Now, Mask: r.masked}
		if resume != "" {
			spec.Plan = s.plans.get(resume) // the program's list goes on in its session
		}
		if resume == "" && r.prog.Name() == core.ProgramClaude {
			spec.Session = r.currentSession()
		}
		if attempt == 1 || lostHere {
			s.say(c.Owner().Key, "run %s: starting %s, %s", c.Run.ID, r.prog.Title(), sessionWords(resume, spec.Session))
		}
		out, how, err := r.attempt(ctx, spec, prompt, attempt)
		if r.stuck && how != endedLost {
			// Nothing more starts where something of it may still run.
			return failed(wire.ReasonInterrupted, fmt.Sprintf("Something of %s may still run in %s on %s after Quadit stopped this run: that folder stays closed until it ended, or after a person looked: quadit runner clear %s.",
				r.prog.Title(), r.folder.Label, r.setup.Name, c.Run.ID), "something of the program may still run: the folder stays closed")
		}
		r.mu.Lock()
		tools, accepted, wanted := r.tools, r.accept != nil, r.acceptWanted
		r.mu.Unlock()
		begun := tools || accepted || wanted // nothing is tried again once the program began
		switch {
		case how == endedNotStarted:
			return failed(wire.ReasonStartFailed, "Quadit could not write down the run on "+r.setup.Name+".", err.Error())
		case how == endedLost:
			return ending{lost: true, line: "no longer this computer's: the program was stopped"}
		case how == endedLapsed:
			return lapsed()
		case how == endedUnrenewed:
			return r.unrenewed()
		case how == endedTooLate:
			return r.tooLate()
		case how == endedFolderMoved:
			return r.folderMoved()
		case how == endedByStop:
			return ending{end: wire.Ended{State: wire.StateStopped, Final: r.lastWords(out)}, line: "stopped: a member asked it to stop"}
		case how == endedInfra:
			// The agent's last words, if it said any, else why it stopped.
			return failed(wire.ReasonInterrupted, cmp.Or(r.lastWords(out), "Quadit stopped on "+r.setup.Name+" while this run worked."), "Quadit stopped while this run worked")
		case out.Kind == agent.OutcomeUsageLimit:
			end := failed(wire.ReasonUsageLimit, r.lastWords(out), r.prog.Title()+"'s usage limit")
			if !out.ResetsAt.IsZero() {
				end.end.ResetsAt = out.ResetsAt.UnixMilli()
				end.line += ", until " + out.ResetsAt.Local().Format("15:04")
			}
			return end
		case out.Kind == agent.OutcomeNotSignedIn:
			s.probeAgain()
			return failed(wire.ReasonNotSignedIn, r.lastWords(out), r.prog.Title()+" is not signed in on this computer")
		case how == endedIdle:
			return failed(wire.ReasonIdle, r.lastWords(out), fmt.Sprintf("%s printed nothing for %s, so Quadit stopped it", r.prog.Title(), t.idle))
		case out.Kind == agent.OutcomeLostSession && !begun && !lostHere && attempt < 3:
			lostHere, resume = true, ""
			r.transcript.notice(r.prog.Title() + "'s session was not on this computer: starting a new one")
			continue
		case out.Kind == agent.OutcomeLostSession && !begun && lostHere:
			// The one fresh session was lost too: that is final.
			end := failed(wire.ReasonStartFailed, r.prog.Title()+" lost its session twice on "+r.setup.Name+".", r.prog.Title()+" lost its session twice")
			end.end.SessionState = wire.SessionLost
			return end
		case wanted && !accepted:
			// It took the task on, and never said its session: no accept
			// the server takes can be made of that.
			return failed(wire.ReasonProgramError, fmt.Sprintf("%s took the task on on %s but never said its session, so Quadit could not report its start (%s).", r.prog.Title(), r.setup.Name, out.Detail),
				r.prog.Title()+" took the task on but never said its session")
		case out.Kind == agent.OutcomeOK && !accepted:
			// Ended well with nothing taken (a turn that only compacted):
			// the task was not worked, so the run is not done.
			return failed(wire.ReasonProgramError, r.prog.Title()+" ended on "+r.setup.Name+" without taking the task on.",
				r.prog.Title()+" ended without taking the task on")
		case out.Kind == agent.OutcomeOK:
			return ending{end: wire.Ended{State: wire.StateDone, Final: out.Final}, line: "done"}
		case begun:
			end := failed(wire.ReasonProgramError, r.lastWords(out), fmt.Sprintf("%s failed after it began to work (%s)", r.prog.Title(), out.Detail))
			if out.Kind == agent.OutcomeLostSession {
				end.end.SessionState = wire.SessionLost // its session is not one to resume
			}
			return end
		case attempt < 3:
			wait := t.attemptWaits[min(attempt, len(t.attemptWaits))-1]
			if end, ok := r.pauseWithin(ctx, wait); !ok {
				return end
			}
			r.transcript.notice(r.prog.Title() + " ended before it began: starting it again")
		default:
			return failed(wire.ReasonStartFailed, r.prog.Title()+" did not start on "+r.setup.Name+": "+out.Detail,
				fmt.Sprintf("%s did not start (%s)", r.prog.Title(), out.Detail))
		}
	}
}

// newSession sets the session the next attempt uses: resume, or a fresh
// one (Claude Code's chosen here, Codex's said by it).
func (r *run) newSession(resume string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.session, r.fresh = resume, resume == ""
	if resume == "" && r.prog.Name() == core.ProgramClaude {
		r.session = id.New()
	}
}

func (r *run) currentSession() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.session
}

// sessionWords say which session an attempt uses, for the printed line.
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
// transcript.
func (r *run) sawEvents(events []agent.Event) {
	accepted := false
	r.mu.Lock()
	for _, ev := range events {
		switch ev := ev.(type) {
		case agent.SessionSaid:
			if r.prog.Name() != core.ProgramClaude && r.session == "" && id.Valid(ev.Session) {
				r.session = ev.Session
				r.rec.Session = ev.Session
				if r.acceptWanted && r.accept == nil {
					accepted = r.makeAccept()
				}
			}
		case agent.TurnTaken:
			// An accept names the session, as every one the server takes:
			// one taken before its session was said waits for it.
			if r.accept == nil && r.session == "" {
				r.acceptWanted = true
			} else if r.accept == nil {
				accepted = r.makeAccept()
			}
		case agent.UnreadableLine, agent.ToolBegun, agent.ToolEnded, agent.SubagentBegun, agent.SubagentEnded:
			r.tools = true // the work may have had effects: not started again
		case agent.PlanSaid:
			r.s.plans.set(r.session, ev.Tasks, r.s.clock.Now())
		}
	}
	r.mu.Unlock()
	r.transcript.said(events)
	if accepted {
		r.keepAccept() // not written: not sent, until it is
		select {
		case r.wake <- struct{}{}:
		default:
		}
	}
}

// lastWords is what a run that did not end done says last: its program's
// final message, else the agent's last words in its transcript.
func (r *run) lastWords(out agent.Outcome) string {
	return cmp.Or(out.Final, r.transcript.lastText())
}

// makeAccept makes the accept, of the session known; r.mu held.
func (r *run) makeAccept() bool {
	r.accept = &wire.Accepted{ID: id.New(), ProgramSession: r.session, Fresh: r.fresh, Place: r.place()}
	r.rec.Accepted, r.rec.Session = r.accept, r.session
	return true
}

// saveRecord changes the run's record and writes it.
func (r *run) saveRecord(change func(*runRecord)) error {
	r.recMu.Lock()
	defer r.recMu.Unlock()
	r.mu.Lock()
	change(&r.rec)
	rec := r.rec
	r.mu.Unlock()
	// Written outside mu, which the watchdog takes: a slow disk holds
	// no lease check back. recMu keeps the writes in order.
	return system.WriteJSONFile(r.key.record(r.s.cfg.Dir), rec)
}

// letFolderGo writes down that the run holds its folder's lock no more
// (the runner keeps it, or nothing does): a lock held then is not this
// run's, and says so to whoever looks.
func (r *run) letFolderGo() {
	r.mu.Lock()
	holding := r.rec.Holding
	r.mu.Unlock()
	if !holding {
		return
	}
	if err := r.saveRecord(func(rec *runRecord) { rec.Holding = false }); err != nil {
		r.log.Line("end", "that the run holds its folder no more could not be written down: "+err.Error())
	}
}

// recordNow is the run's record as it is now.
func (r *run) recordNow() runRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.rec
}

// keepAccept writes the record with the accept in it, and says so: an
// accept not written down is not sent.
func (r *run) keepAccept() {
	kept := r.saveRecord(func(*runRecord) {}) == nil
	r.mu.Lock()
	r.acceptKept = kept
	r.mu.Unlock()
}

// askStop is a member's stop; askForce a member's force stop, which is a
// stop too; lose is the run no longer this computer's.
func (r *run) askStop() { r.stopOnce.Do(func() { close(r.stopAsked) }) }

func (r *run) askForce() {
	r.forceOnce.Do(func() { close(r.forceAsked) })
	r.askStop()
}

// lose drops the run, the server having said it is no longer this
// computer's (err; nil: it was claimed again here); a computer the server
// no longer takes stops serving.
func (r *run) lose(err error) {
	if err != nil {
		r.s.computerGone(err)
	}
	r.lostOne.Do(func() {
		r.mu.Lock()
		r.lostWhy = err
		r.mu.Unlock()
		close(r.lost)
	})
}

func (r *run) stopped() bool { return closed(r.stopAsked) }

func closed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// endNow is what ends an attempt about to start, if anything has: looked
// at again after the lease, whose wait for a renewal a stop, the claim
// lost or the runner stopping cut short.
func (r *run) endNow(ctx context.Context) attemptEnd {
	if end := r.endedOtherwise(ctx); end != endedItself {
		return end
	}
	if end := r.leaseEnd(ctx); end != endedItself {
		return end
	}
	return r.endedOtherwise(ctx)
}

func (r *run) endedOtherwise(ctx context.Context) attemptEnd {
	switch {
	case closed(r.lost):
		return endedLost
	case r.stopped():
		return endedByStop
	case ctx.Err() != nil:
		return endedInfra
	}
	return endedItself
}

// folderMoved is a run whose folder was moved or replaced between its
// check and its program's start.
func (r *run) folderMoved() ending {
	if r.c.Anywhere() {
		return failed(wire.ReasonStartFailed, fmt.Sprintf("The folder of the chat %s on %s was moved or replaced as its program was to start, so it did not start.", r.c.Chat.Key, r.setup.Name),
			"the chat's folder "+r.folder.Label+" was moved or replaced")
	}
	return failed(wire.ReasonStartFailed, fmt.Sprintf("The folder %s on %s is no longer the one added for %s: it was moved or replaced. quadit runner add %s FOLDER on %s sets it again.",
		r.folder.Label, r.setup.Name, r.c.Owner().ProjectKey, r.c.Owner().ProjectKey, r.setup.Name), "the folder "+r.folder.Label+" is no longer the one added")
}

// endedYet is the end of a run that ended before its program started:
// lost, stopped, or the runner stopping.
func (r *run) endedYet(ctx context.Context) (ending, bool) {
	switch r.endNow(ctx) {
	case endedLost:
		return ending{lost: true, line: "no longer this computer's"}, false
	case endedByStop:
		return ending{end: wire.Ended{State: wire.StateStopped}, line: "stopped before it started"}, false
	case endedInfra:
		return failed(wire.ReasonInterrupted, "Quadit stopped on "+r.setup.Name+" before this run started.", "Quadit stopped before this run started"), false
	case endedLapsed:
		return lapsed(), false
	case endedUnrenewed:
		return r.unrenewed(), false
	case endedTooLate:
		return r.tooLate(), false
	}
	return ending{}, true
}

// pauseWithin waits d, unless the run ends first.
func (r *run) pauseWithin(ctx context.Context, d time.Duration) (ending, bool) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-r.lost:
	case <-r.stopAsked:
	case <-ctx.Done():
	}
	return r.endedYet(ctx)
}

// takeFolder takes the folder's lock, waiting while it is held: by
// another run of this runner (the server should not have handed this run
// out, so that is a second line of defense, never a failure), or by
// something an earlier run started that still works there (the program
// and everything it starts hold the lock they inherit).
func (r *run) takeFolder(ctx context.Context) (*os.File, ending, bool) {
	said := ""
	for {
		if c, ok := r.s.closedOver(r.folder.Identity); ok {
			words := fmt.Sprintf("the folder stays closed: run %s left by an earlier start cannot be finished (%s); once you looked: quadit runner clear %s", c.Run, c.Reason, c.Run)
			if words != said {
				said = words
				r.s.say(r.c.Owner().Key, "run %s: waiting: %s", r.c.Run.ID, words)
			}
			if end, ok := r.pauseWithin(ctx, r.s.times.folderPoll); !ok {
				return nil, end, false
			}
			continue
		}
		// A folder kept closed by this runner, its closure since resolved
		// (cleared, or what was left gone), opens.
		r.s.openResolved(r.folder.Identity)
		lock, err := folderLock(r.s.cfg.Dir, r.folder.Identity)
		if err == nil {
			if err = system.TryLock(lock); err == nil {
				r.s.holdFolder(r.folder.Identity, r.c.Run.ID)
				return lock, ending{}, true
			}
			lock.Close()
		}
		if !errors.Is(err, system.ErrLocked) {
			return nil, failed(wire.ReasonStartFailed, "Quadit could not take the folder "+r.folder.Label+" on "+r.setup.Name+".", "the folder's lock: "+err.Error()), false
		}
		words := "something from an earlier run still works in " + r.folder.Label
		if other := r.s.folderHolder(r.folder.Identity); other != "" {
			words = "run " + other + " works in " + r.folder.Label
		}
		if words != said {
			said = words
			r.s.say(r.c.Owner().Key, "run %s: waiting for the folder: %s", r.c.Run.ID, words)
		}
		if end, ok := r.pauseWithin(ctx, r.s.times.folderPoll); !ok {
			return nil, end, false
		}
	}
}

// waitForQuietSession waits while the session to resume was written by
// something else in the last few minutes (a person going on with it in a
// terminal). Best effort: what starts writing after the run started is
// not seen.
func (r *run) waitForQuietSession(ctx context.Context, session string) (ending, bool) {
	s := r.s
	mark, marked := s.marks.get(session)
	path, ok := r.prog.SessionFile(r.home, session, r.folder.Path)
	if !ok || !marked {
		return ending{}, true
	}
	said := false
	for {
		st, err := os.Stat(path)
		if err != nil || (place.FileMark{MTime: st.ModTime().UnixMilli(), Size: st.Size()}) == mark || s.clock.Now().Sub(st.ModTime()) >= s.times.sessionQuiet {
			return ending{}, true
		}
		if !said {
			said = true
			s.say(r.c.Owner().Key, "run %s: waiting, its session was written outside Quadit a moment ago", r.c.Run.ID)
		}
		if end, ok := r.pauseWithin(ctx, s.times.sessionCheck); !ok {
			return end, false
		}
	}
}

// finish ends the run once its program is gone: the end written down
// first (with the accept, when the server does not have it yet), then the
// folder let go, then the end handed to delivery, which sends it. An end
// that cannot be written down is never sent from memory: it is said, and
// the folder stays closed. A run lost reports nothing.
func (r *run) finish(ctx context.Context, end ending, lock *os.File) {
	s, c := r.s, r.c
	s.say(c.Owner().Key, "run %s: %s", c.Run.ID, end.line)
	session := r.currentSession()
	if session != "" && r.prog != nil {
		if file, ok := r.prog.SessionFile(r.home, session, r.folder.Path); ok {
			s.marks.set(session, file)
		}
	}
	if r.stuck {
		st := stuckRun{Machine: r.setup.MachineID, Host: hostName(), Folder: r.folder.Identity, Label: r.folder.Label, Run: c.Run.ID, Claim: c.Run.ClaimID,
			Key: c.Owner().Key, PID: r.stuckPID, Started: r.stuckStart}
		if err := writeStuck(s.cfg.Dir, st); err != nil {
			s.notKept(fmt.Errorf("run %s: its stuck mark: %w", c.Run.ID, err))
			// Then its run is closed: its files, its record among them,
			// stay, and the next start finds them so. When that cannot be
			// written either, serving stops.
			s.say(c.Owner().Key, "run %s: something of its program may still run in %s, and its stuck mark could not be written down (%v)", c.Run.ID, r.folder.Label, err)
			s.closeRun(r.key, r.recordNow(), fmt.Sprintf("something of its program (group %d) may still run in it, and its stuck mark could not be written down (%v)", r.stuckPID, err))
		}
	}
	letGo := func() {
		if lock == nil {
			return
		}
		s.letFolder(r.folder.Identity)
		if r.stuck {
			s.keepClosed(r.folder.Identity, lock) // something of the program may still run there
		} else {
			lock.Close()
		}
		r.letFolderGo()
	}
	r.mu.Lock()
	accept, acceptSent, lostWhy := r.accept, r.acceptSent, r.lostWhy
	r.mu.Unlock()
	if end.lost || closed(r.lost) {
		letGo()
		switch {
		case closed(r.lost) && !plainlyGone(lostWhy):
			s.keepAside(r.key, c.Owner().Key, "the server no longer knows it as this computer's ("+lostWhy.Error()+")")
		case !closed(r.lost) && accept != nil && !acceptSent:
			// Dropped here with work begun that the server never heard of.
			s.keepAside(r.key, c.Owner().Key, "it was dropped here after its program took the task on, and the server never had that")
		default:
			s.dropRun(r.key)
		}
		return
	}
	e := end.end
	e.ID = id.New()
	e.Final = agent.CutText(r.masked(e.Final), agent.MaxFinal)
	if e.Usage = r.transcript.usageNow(); e.Usage != nil {
		e.Model = e.Usage.Model
	}
	if e.SessionState == "" && accept != nil && session != "" {
		e.SessionState = wire.SessionOK
	}
	r.log.flush(logFlush) // its log written before its end, a bounded while
	pending := runEnd{Format: recordFormat, Machine: r.setup.MachineID, Host: hostName(), Run: c.Run.ID, Claim: c.Run.ClaimID, End: e}
	if accept != nil && !acceptSent {
		pending.Accept = accept
	}
	if err := system.WriteJSONFile(r.key.end(s.cfg.Dir), pending); err != nil {
		r.log.Line("end", "the end could not be written down: "+err.Error())
		s.notKept(fmt.Errorf("run %s: its end: %w", c.Run.ID, err))
		s.say(c.Owner().Key, "run %s: its end could not be written down (%v), so nothing is sent; the folder %s stays closed until Quadit restarts",
			c.Run.ID, err, r.folder.Label)
		if lock != nil {
			s.letFolder(r.folder.Identity)
			s.keepClosed("", lock) // its end not written down: until Quadit restarts, as said
			r.letFolderGo()
		}
		return
	}
	letGo()
	r.transcript.endOpen()
	r.lastSends(ctx, &pending)
	if closed(r.lost) {
		// The server no longer takes the run (its last items said so):
		// the end written down is not sent.
		r.mu.Lock()
		lostWhy := r.lostWhy
		r.mu.Unlock()
		if plainlyGone(lostWhy) {
			s.dropRun(r.key)
		} else {
			s.keepAside(r.key, c.Owner().Key, "the server no longer knows it as this computer's ("+lostWhy.Error()+")")
		}
		return
	}
	s.wakeDelivery()
}
