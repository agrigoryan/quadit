// The engine's side of the seam (design note v3.2, 4.6): Runner is what
// the runner calls, seam.Engine exactly. It holds the process's hold and
// puts its fence into every write: each method is its own transaction,
// fenced (Hold.Fenced), never nested, and a fence that is no longer the
// hold's answers seam.ErrFence, whatever the method. A refusal by a rule is
// a seam.Refused, which the runner does not try again.

package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/store"
)

// Runner is the engine as the runner calls it, under one hold.
type Runner struct {
	e   *Engine
	h   *Hold
	ctx context.Context

	mu   sync.Mutex // one grant at a time
	scan grantScan
	// Wake, when set, tells the runner a grant may be made now: after a
	// write of its own that frees what kept one (a claim reaped, a
	// request answered, a quarantine found gone), which no workspace's
	// feed says to the server's (Server.wakeAgents).
	Wake func()
	// Stopping, when set, closes as the runner is told to stop: the waits
	// end with it (Settle's quiet), while the writes go on under ctx, so
	// the runner's last ones are still written (S8).
	Stopping <-chan struct{}
}

// stopping says whether the runner was told to stop.
func (r *Runner) stopping() bool {
	select {
	case <-r.Stopping:
		return true
	default:
		return false
	}
}

// woke wakes the runner after a write that may free a grant.
func (r *Runner) woke(err error) error {
	if err == nil && r.Wake != nil {
		r.Wake()
	}
	return err
}

var _ seam.Engine = (*Runner)(nil)

// Runner is the engine's side of the seam under the hold h; ctx is the
// context of every transaction it makes (the runner's calls take none),
// which outlives the runner's stop by its deadline (Stopping).
func (e *Engine) Runner(ctx context.Context, h *Hold) *Runner {
	return &Runner{e: e, h: h, ctx: ctx, scan: grantScan{at: map[string]keyset{}}}
}

// fenced refuses a fence that is not the hold's, or a hold lost.
func (r *Runner) fenced(f seam.Fence) error {
	if int64(f) != r.h.Fence() {
		return fmt.Errorf("%w: fence %d, the hold's is %d", seam.ErrFence, f, r.h.Fence())
	}
	if why := r.h.Why(); why != nil {
		return fmt.Errorf("%w: %w", seam.ErrFence, why)
	}
	return nil
}

// seamErr is err as the seam answers it: the hold no longer this
// process's is seam.ErrFence (errors.Is finds it), a refusal by a rule a
// seam.Refused.
func seamErr(err error) error {
	switch {
	case err == nil, errors.Is(err, seam.ErrFence), errors.Is(err, seam.ErrSuperseded):
		return err
	case errors.Is(err, ErrNotHolder):
		return fmt.Errorf("%w: %w", seam.ErrFence, err)
	}
	if _, ok := seam.AsRefused(err); ok {
		return err
	}
	if ee, ok := errors.AsType[*Error](err); ok {
		words := ee.Message
		if ee.Field != "" && !strings.Contains(words, ee.Field) {
			words = ee.Field + ": " + words
		}
		return &seam.Refused{Reason: cmp.Or(ee.Reason, ee.Code), Words: words}
	}
	return err
}

// refused is a refusal by a rule.
func refused(reason, format string, a ...any) *seam.Refused {
	return &seam.Refused{Reason: reason, Words: fmt.Sprintf(format, a...)}
}

// now is the engine's time, in milliseconds.
func (r *Runner) now() int64 { return r.e.now().UnixMilli() }

// write is a fenced write to a workspace, as the engine itself.
func (r *Runner) write(workspaceID, typ string, fn func(c *cx) error) error {
	return r.e.runWriteBy(r.ctx, r.h.Write, workspaceID, typ, fn)
}

// runBy finds a run install-wide by cond, outside any write: its workspace
// is what the write is to.
func (r *Runner) runBy(cond store.Cond) (core.Run, bool, error) {
	var run core.Run
	there, err := store.Find(r.ctx, r.e.st.In(""), &run, cond)
	return run, there, err
}

// onClaim runs fn in one fenced write to the workspace of ref's run, on
// the run read again there, while ref's claim is current: the run's claim
// id, fence and binding are ref's and the hold's, it is open and not
// reaped. Otherwise the claim is lost.
func (r *Runner) onClaim(ref seam.ClaimRef, typ string, fn func(c *cx, run *core.Run) error) error {
	if err := r.fenced(ref.Fence); err != nil {
		return err
	}
	if !id.Valid(ref.Run) || !id.Valid(ref.ClaimID) {
		return claimLostRefused()
	}
	run, there, err := r.runBy(store.Eq("id", ref.Run))
	if err != nil || !there {
		return cmpErr(err, claimLost())
	}
	return seamErr(r.write(run.WorkspaceID, typ, func(c *cx) error {
		run, err := r.current(c, ref)
		if err != nil {
			return err
		}
		if err := c.as(run.AgentID); err != nil {
			return err
		}
		return fn(c, &run)
	}))
}

// current reads ref's run in the write and says whether ref's claim is
// still the run's (onClaim).
func (r *Runner) current(c *cx, ref seam.ClaimRef) (core.Run, error) {
	var run core.Run
	there, err := store.Find(c.ctx, c.tx, &run, store.Eq("id", ref.Run))
	switch {
	case err != nil:
		return run, err
	case !there || run.ClaimID != ref.ClaimID || run.Fence != int64(ref.Fence) || run.Binding != r.h.Binding() || run.ReapedAt != 0 || !run.Open():
		return run, claimLost()
	}
	return run, nil
}

func claimLostRefused() *seam.Refused {
	return refused(ReasonClaimLost, "%s", claimLost().Message)
}

// setRun writes the claim's own columns, none of which the feed shows,
// while the run is as conds say: it says whether it wrote.
func (c *cx) setRun(run *core.Run, set map[string]any, conds ...store.Cond) (bool, error) {
	n, err := c.tx.Update(c.ctx, "runs", set, append([]store.Cond{store.Eq("id", run.ID)}, conds...)...)
	if err != nil || n == 0 {
		return false, err
	}
	return true, c.tx.Get(c.ctx, run, store.Eq("id", run.ID))
}

// Preparing says the preparation begins (3.3).
func (r *Runner) Preparing(ref seam.ClaimRef) error {
	return r.onClaim(ref, "run.preparing", func(c *cx, run *core.Run) error {
		if run.State != core.RunClaimed {
			return claimLost()
		}
		if run.PreparingAt != 0 {
			return nil // a replay
		}
		if lapsed(*run, c.at) {
			return claimLost() // not prepared in time: it renews nothing
		}
		_, err := c.setRun(run, map[string]any{"preparing_at": c.at}, store.Eq("state", core.RunClaimed), store.Null("preparing_at"))
		return err
	})
}

// Launched is said before the gate opens (3.3): the claim is current, the
// run claimed and preparing, not given up, no stop asked, and the run
// still stands. The busy backoff ends with it.
func (r *Runner) Launched(ref seam.ClaimRef) error {
	return r.onClaim(ref, "run.launched", func(c *cx, run *core.Run) error {
		switch {
		case run.State != core.RunClaimed || run.PreparingAt == 0:
			return claimLost()
		case run.LaunchedAt != 0:
			return nil
		case run.ClaimEnd != "":
			return refused("given_up", "the claim was given up: its run goes back to the queue at its reap")
		case run.StopRequestedAt != 0:
			return refused(ReasonStopRequested, "a person asked the run to stop before its program started")
		case lapsed(*run, c.at):
			return claimLost() // not launched in time: it renews nothing
		}
		goOn, err := c.reads().goOn(*run)
		if err != nil {
			return err
		}
		if !goOn {
			return refused(core.WaitsNoLongerAsked, "the run no longer stands: its task, project or person changed")
		}
		wrote, err := c.setRun(run, map[string]any{"launched_at": c.at, "busy_count": 0, "not_before": nil, "busy_reason": nil},
			store.Eq("state", core.RunClaimed), store.Null("launched_at"), store.Eq("claim_end", ""), store.Null("stop_requested_at"))
		if err == nil && !wrote && run.LaunchedAt == 0 {
			return refused("given_up", "the claim was given up or a stop asked before the launch")
		}
		return err
	})
}

// The busy backoff (3.3, C19z): 5 s doubled with each busy lock in a row,
// at most 5 min.
const (
	busyFirst = 5 * time.Second
	busyMost  = 5 * time.Minute
)

// busyBackoff is the backoff after the count-th busy lock in a row.
func busyBackoff(count int) time.Duration {
	d := busyFirst
	for i := 1; i < count && d < busyMost; i++ {
		d *= 2
	}
	return min(d, busyMost)
}

// Unprepared gives a claim up that met a busy host lock before its launch
// (3.3, C19z): no failure; its Reaped gives it back to requested, not
// granted again before the backoff.
func (r *Runner) Unprepared(ref seam.ClaimRef, reason string) error {
	if reason != core.WaitsSourceBusy && reason != core.WaitsTreeBusy {
		return refused("bad_args", "a claim is unprepared for source_busy or tree_busy, not %q", reason)
	}
	return r.onClaim(ref, "run.unprepared", func(c *cx, run *core.Run) error {
		switch {
		case run.State != core.RunClaimed:
			return claimLost()
		case run.LaunchedAt != 0:
			return refused("launched", "the run was launched: its locks were held before")
		case run.ClaimEnd != "":
			return nil
		}
		count := run.BusyCount + 1
		_, err := c.setRun(run, map[string]any{"claim_end": core.ClaimGiveUp, "busy_reason": reason, "busy_count": count,
			"not_before": c.at + busyBackoff(count).Milliseconds()},
			store.Eq("state", core.RunClaimed), store.Null("launched_at"), store.Eq("claim_end", ""))
		return err
	})
}

// giveUpClaim gives a claim never launched up (claim_end give_up): its
// Reaped gives the run back to requested.
func (c *cx) giveUpClaim(run core.Run) error {
	_, err := c.setRun(&run, map[string]any{"claim_end": core.ClaimGiveUp}, store.Eq("state", core.RunClaimed), store.Null("launched_at"),
		store.Eq("claim_end", ""))
	return err
}

// Abandon settles a grant of unknown result (3.3): of a claim never
// launched alone (one a stop ended before its launch too). A launched one
// is settled by its Reaped, the proof its groups are gone.
func (r *Runner) Abandon(fence seam.Fence, claimID string) error {
	return r.settleClaim(fence, claimID, "run.abandon", false)
}

// Reaped says a claim's groups are gone (3.3): reaped_at; a run never
// launched goes back to requested, one launched and still open ends
// failed interrupted (the runner lost it).
func (r *Runner) Reaped(fence seam.Fence, claimID string) error {
	return r.woke(r.settleClaim(fence, claimID, "run.reaped", true))
}

// settleClaim is Abandon and Reaped: what the claim claimID's run comes
// to once nothing of it is left on the host. A claim no run carries, or
// one reaped already, changes nothing. reaped counts the attempt (a
// claim given up for a busy lock does not).
func (r *Runner) settleClaim(fence seam.Fence, claimID, typ string, reaped bool) error {
	if err := r.fenced(fence); err != nil {
		return err
	}
	if !id.Valid(claimID) {
		return nil
	}
	run, there, err := r.runBy(store.Eq("claim_id", claimID))
	if err != nil || !there || run.ReapedAt != 0 {
		return err
	}
	return seamErr(r.write(run.WorkspaceID, typ, func(c *cx) error {
		var run core.Run
		if there, err := store.Find(c.ctx, c.tx, &run, store.Eq("claim_id", claimID)); err != nil || !there || run.ReapedAt != 0 {
			return err
		}
		if err := c.as(run.AgentID); err != nil {
			return err
		}
		if !reaped && run.LaunchedAt != 0 {
			return refused("launched", "the claim was launched: it is settled by its reap")
		}
		return c.settle(&run, reaped)
	}))
}

// settle is what a claim comes to once nothing of it is left on the
// host: an open run never launched goes back to requested (attempt counts
// one more when counted, unless a busy lock gave it up; past attemptsMost
// it failed, start_failed, and is reaped); one launched and still open
// ends failed interrupted; an ended one is reaped.
func (c *cx) settle(run *core.Run, counted bool) error {
	if run.Open() && run.LaunchedAt == 0 {
		attempt := run.Attempt
		if counted && run.BusyReason == "" {
			if attempt >= attemptsMost {
				if _, err := c.end(run, []string{run.State}, ending{state: core.RunFailed, reason: core.RunStartFailed}); err != nil {
					return err
				}
				return c.reap(run)
			}
			attempt++
		}
		return c.requeue(run, attempt)
	}
	if run.Open() {
		if _, err := c.end(run, []string{run.State}, ending{state: core.RunFailed, reason: core.RunInterrupted}); err != nil {
			return err
		}
	}
	return c.reap(run)
}

// reap writes reaped_at. Of a run the server ended stopped, its end not
// confirmed, this is the confirmation: the feed tells it, so a page that
// says new work may have to wait for it stops saying so.
func (c *cx) reap(run *core.Run) error {
	if run.State == core.RunStopped && run.StopConfirmed != nil && !*run.StopConfirmed {
		p := newPatch()
		p.put("reaped_at", int64(0), c.at)
		_, err := c.move(run, []string{core.RunStopped}, p)
		return err
	}
	_, err := c.setRun(run, map[string]any{"reaped_at": c.at}, store.Null("reaped_at"))
	return err
}

// requeue gives a claimed run never launched back to requested at
// attempt: its run_sources deleted, its claim cleared (unclaim), the busy
// backoff kept; a continuation whose session cannot go on here starts
// afresh.
func (c *cx) requeue(run *core.Run, attempt int) error {
	if _, err := c.tx.Delete(c.ctx, "run_sources", store.Eq("run_id", run.ID)); err != nil {
		return err
	}
	if err := c.unclaim(run, attempt); err != nil {
		return err
	}
	if ch, passed, err := c.passedChat(*run); err != nil {
		return err
	} else if passed && run.State == core.RunRequested {
		return c.passAll(ch, run.AgentID)
	}
	return c.afreshIfUntied(run)
}

// Settle is the recovery pass's engine step (3.1 step 2): the claims of
// this binding's earlier fences, never launched, are given up, launched
// ones end failed interrupted; in a new binding's first pass, once its
// quiet is over, the old bindings' unreaped claims are no longer theirs;
// requests taken under an earlier fence are refused interrupted.
func (r *Runner) Settle(fence seam.Fence) error {
	if err := r.fenced(fence); err != nil {
		return err
	}
	f, b := r.h.Fence(), r.h.Binding()
	all := r.e.st.In("")
	var earlier, older []core.Run
	if err := all.List(r.ctx, &earlier, store.Q{Where: []store.Cond{store.Eq("binding", b), store.Lt("fence", f), store.NotNull("claimed_at"),
		store.Null("reaped_at"), store.In("state", []string{core.RunClaimed, core.RunRunning})}, Order: "workspace_id,id"}); err != nil {
		return err
	}
	if err := all.List(r.ctx, &older, store.Q{Where: []store.Cond{store.Lt("binding", b), store.Gt("binding", 0), store.NotNull("claimed_at"),
		store.Null("reaped_at")}, Order: "workspace_id,id"}); err != nil {
		return err
	}
	// The old bindings' claims wait for the quiet: an old holder still
	// writing meets the fence first (Q26).
	if len(older) > 0 {
		if wait := time.Until(time.UnixMilli(r.h.boundAt + r.h.quiet.Milliseconds())); wait > 0 {
			select {
			case <-time.After(wait):
			case <-r.ctx.Done():
				return r.ctx.Err()
			case <-r.Stopping:
				return context.Canceled
			case <-r.h.Lost():
				return fmt.Errorf("%w: %w", seam.ErrFence, r.h.Why())
			}
		}
	}
	byWorkspace := map[string][]string{}
	var spaces []string
	for _, run := range slices.Concat(earlier, older) {
		if byWorkspace[run.WorkspaceID] == nil {
			spaces = append(spaces, run.WorkspaceID)
		}
		byWorkspace[run.WorkspaceID] = append(byWorkspace[run.WorkspaceID], run.ID)
	}
	slices.Sort(spaces)
	for _, ws := range spaces {
		err := r.write(ws, "run.settle", func(c *cx) error {
			runs, err := store.ListIn[core.Run](c.ctx, c.tx, "id", byWorkspace[ws], store.NotNull("claimed_at"), store.Null("reaped_at"))
			if err != nil {
				return err
			}
			for _, run := range runs {
				if err := c.as(run.AgentID); err != nil {
					return err
				}
				if err := c.settleRestart(&run, f, b); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return seamErr(err)
		}
	}
	return seamErr(r.h.Install(r.ctx, func(db store.DB) error {
		return db.Install().InterruptRequests(r.ctx, b, f, r.now())
	}))
}

// settleRestart is Settle's rule for one unreaped claim: of this binding
// and an earlier fence, given up (never launched) or ended failed
// interrupted (launched), cut short, its claim kept for its Reaped; of an older
// binding, no longer that binding's: never launched, back to requested;
// launched, failed interrupted; either way reaped_at, which says so.
func (c *cx) settleRestart(run *core.Run, fence, binding int64) error {
	if run.Binding == binding {
		if run.Fence >= fence || !run.Open() {
			return nil
		}
		if run.LaunchedAt == 0 {
			return c.giveUpClaim(*run)
		}
		// The process ended with no word of it. Its session's file was last
		// written by the program that is gone, which nothing needs to wait
		// out: the run that goes on starts once this one is reaped.
		cutAt, err := c.reads().lastSign(*run)
		if err != nil {
			return err
		}
		if _, err := c.tx.Update(c.ctx, "agent_sessions", map[string]any{"file_mark": ""}, store.Eq("id", run.SessionID)); err != nil {
			return err
		}
		_, err = c.end(run, []string{run.State}, ending{state: core.RunFailed, reason: core.RunInterrupted, cutAt: cutAt})
		return err
	}
	return c.settle(run, false)
}

// Pending is the holder's scan (3.11): the unreaped claims of this binding
// that must end, those whose agent has messages waiting while it works,
// the open requests, the sources due for a check, the
// queued operations and the clean-ups due.
func (r *Runner) Pending(fence seam.Fence) (seam.Work, error) {
	var w seam.Work
	if err := r.fenced(fence); err != nil {
		return w, err
	}
	now := r.now()
	p, err := r.e.st.Install().Pending(r.ctx, r.h.Binding(), store.Lapse{Fence: r.h.Fence(), Claimed: now - grantWithin.Milliseconds(),
		Preparing: now - prepareWithin.Milliseconds(), Launched: now - acceptWithin.Milliseconds()})
	if err != nil {
		return w, seamErr(err)
	}
	if err := r.h.Scan(r.ctx); err != nil {
		return w, seamErr(err)
	}
	for _, run := range p.Ending {
		why := "give_up"
		switch {
		case !run.Open():
			why = "ended"
		case run.StopRequestedAt != 0:
			why = "stop"
		}
		w.Ending = append(w.Ending, seam.Ending{Run: run.ID, ClaimID: run.ClaimID, Why: why, Force: run.Forced})
	}
	for _, run := range p.Awaited {
		waiting, err := runReads{ctx: r.ctx, db: r.e.st.In(run.WorkspaceID), at: now}.heardNow(run)
		if err != nil {
			return w, seamErr(err)
		}
		if len(waiting) > 0 {
			w.Messages = append(w.Messages, run.ClaimID)
		}
	}
	if w.Arrivals, err = r.arrivals(p.Behind); err != nil {
		return w, seamErr(err)
	}
	for _, q := range p.Requests {
		req := seam.Request{ID: q.ID, Kind: q.Kind, Args: q.Args, AskedBy: q.AskedBy, TakenFence: seam.Fence(q.TakenFence)}
		if q.Kind == core.RequestSourceSet {
			var args SourceRequestArgs
			if json.Unmarshal(q.Args, &args) == nil && args.Kind == core.SourceKindGit && args.SecretID != "" {
				tok, err := r.gitAuthToken(q.WorkspaceID, args.SecretID, args.URL)
				if err != nil {
					req.AuthMissing = true
				} else {
					req.AuthToken = tok
				}
			}
		}
		w.Requests = append(w.Requests, req)
	}
	for _, l := range p.Plans {
		w.Plans = append(w.Plans, l.Program)
	}
	for _, s := range p.Sources {
		w.Sources = append(w.Sources, s.ID)
	}
	// Operations and clean-ups only while work is admitted (S9): they
	// stay queued, and are listed again once it is.
	if _, waits, err := r.admission(r.e.st.In("")); err != nil || waits {
		return w, seamErr(err)
	}
	return w, seamErr(r.pendingOps(p, &w))
}

// ProbeBegin is an observation number for a program probe (3.3), and the
// setup in force for it: every program's and sign-in's obs_seq grows to it.
func (r *Runner) ProbeBegin(fence seam.Fence) (seam.ProbeRef, error) {
	ref := seam.ProbeRef{Fence: fence}
	if err := r.fenced(fence); err != nil {
		return ref, err
	}
	err := r.h.Install(r.ctx, func(db store.DB) error {
		var programs []core.Program
		if err := db.List(r.ctx, &programs, store.Q{}); err != nil {
			return err
		}
		var logins []core.HostLogin
		if err := db.List(r.ctx, &logins, store.Q{}); err != nil {
			return err
		}
		var obs int64
		for _, p := range programs {
			obs = max(obs, p.ObsSeq)
		}
		for _, l := range logins {
			obs = max(obs, l.ObsSeq)
		}
		obs++
		ref.Observation = obs
		if _, err := db.Update(r.ctx, "programs", map[string]any{"obs_seq": obs}, store.Lt("obs_seq", obs)); err != nil {
			return err
		}
		if _, err := db.Update(r.ctx, "host_logins", map[string]any{"obs_seq": obs}, store.Lt("obs_seq", obs)); err != nil {
			return err
		}
		// Read once the sign-ins are this observation's: another setup
		// chosen meanwhile writes them too, later, and this one is then
		// passed over (forgetSignIns).
		var settings core.AgentSettings
		_, err := store.Find(r.ctx, db, &settings, store.Eq("id", 1))
		ref.Setup = settings.Setup
		return err
	})
	return ref, seamErr(err)
}

// Programs is a probe's result (3.3): each program and its sign-in written
// unless a later observation said otherwise. A program the probe did not
// find is not installed, nor signed in.
func (r *Runner) Programs(ref seam.ProbeRef, found []seam.Found) error {
	if err := r.fenced(ref.Fence); err != nil {
		return err
	}
	byName := map[string]seam.Found{}
	for _, f := range found {
		byName[f.Program] = f
	}
	o, now := ref.Observation, r.now()
	return seamErr(r.h.Install(r.ctx, func(db store.DB) error {
		for _, program := range core.Programs {
			f, ok := byName[program]
			if _, err := db.Update(r.ctx, "programs", map[string]any{"found": ok, "version": f.Version, "path": f.Path, "sign_in_command": f.SignInCommand, "seen_seq": o, "checked_at": now},
				store.Eq("program", program), store.Lt("seen_seq", o)); err != nil {
				return err
			}
			set := map[string]any{"signed_in": ok && f.SignedIn, "signed_seq": o, "signed_phase": core.SignedByProbe, "checked_at": now}
			if ok && f.SignIn != "" {
				set["sign_in"] = f.SignIn
			}
			if _, err := db.Update(r.ctx, "host_logins", set, store.Eq("program", program), store.Lt("signed_seq", o)); err != nil {
				return err
			}
		}
		return nil
	}))
}

// Models keeps what a program listed as its models. Signed out, a program
// lists fewer than its person has: that list never replaces one.
func (r *Runner) Models(fence seam.Fence, program string, models []core.Model, signedIn bool) error {
	if err := r.fenced(fence); err != nil {
		return err
	}
	models = core.CleanModels(models)
	if len(models) == 0 {
		return nil
	}
	where := []store.Cond{store.Eq("program", program)}
	if !signedIn {
		where = append(where, store.Null("models"))
	}
	return seamErr(r.h.Install(r.ctx, func(db store.DB) error {
		_, err := db.Update(r.ctx, "programs", map[string]any{"models": models}, where...)
		return err
	}))
}

// PlanRead keeps what a program said of its plan's limits (seam.Engine).
func (r *Runner) PlanRead(fence seam.Fence, program, setup string, limits []core.PlanLimit) error {
	if err := r.fenced(fence); err != nil {
		return err
	}
	now := r.now()
	// The look is answered, also where the server that took it has its clock ahead.
	set := map[string]any{"plan_asked_at": now, "plan_wanted_at": 0}
	if limits != nil {
		set["plan_limits"], set["plan_read_at"] = core.CleanPlanLimits(limits), now
	}
	return seamErr(r.h.Install(r.ctx, func(db store.DB) error {
		var settings core.AgentSettings
		if there, err := store.Find(r.ctx, db, &settings, store.Eq("id", 1)); err != nil || there && settings.Setup != setup {
			return err
		}
		_, err := db.Update(r.ctx, "host_logins", set, store.Eq("program", program))
		return err
	}))
}

// Quarantine writes a group that could not be reaped, with the places it
// keeps; one open already for the record is kept as it is.
func (r *Runner) Quarantine(fence seam.Fence, q seam.QuarantineRow) error {
	if err := r.fenced(fence); err != nil {
		return err
	}
	if q.Record.ID == "" {
		return refused("bad_args", "a quarantine names its group record")
	}
	row := core.Quarantine{ID: id.New(), Binding: r.h.Binding(), Record: q.Record.ID, Words: cmp.Or(q.Why, "not_gone"),
		Everything: q.Why == "unreadable", Since: r.now()}
	var places []core.QuarantinePlace
	seen := map[string]bool{}
	add := func(path string, at system.Place) {
		if path == "" || seen[path] {
			return
		}
		seen[path] = true
		places = append(places, core.QuarantinePlace{QuarantineID: row.ID, N: len(places) + 1, Path: path, SourceID: validOr(at.Source),
			WorktreeID: validOr(at.Tree), RunID: validOr(at.Run)})
	}
	for _, l := range q.Record.Locks {
		add(l.Path, l.Place)
	}
	for _, f := range q.Record.Folders {
		add(f.Path, f.Place)
	}
	return seamErr(r.h.Install(r.ctx, func(db store.DB) error {
		_, err := db.Install().Quarantine(r.ctx, row, places)
		return err
	}))
}

// validOr is s when it is an id, else "".
func validOr(s string) string {
	if id.Valid(s) {
		return s
	}
	return ""
}

// Unquarantined closes the open quarantine of a group found gone by
// itself, with both proofs (why gone).
func (r *Runner) Unquarantined(fence seam.Fence, record string) error {
	if err := r.fenced(fence); err != nil {
		return err
	}
	return r.woke(seamErr(r.h.Install(r.ctx, func(db store.DB) error {
		return db.Install().Unquarantine(r.ctx, r.h.Binding(), record, core.QuarantineGone, "", r.now())
	})))
}

// recoveryPage is how many operations and trees a page of Recovery holds.
const recoveryPage = 50

// Recovery is a page of the recovery pass's read (3.1 step 4): this
// binding's running operations with their steps and inventory, and its
// trees left making with no live claim, or unknown with no unresolved
// operation.
func (r *Runner) Recovery(fence seam.Fence, cursor string) (seam.RecoveryPage, error) {
	var page seam.RecoveryPage
	if err := r.fenced(fence); err != nil {
		return page, err
	}
	p, err := r.e.st.Install().Recovery(r.ctx, r.h.Binding(), cursor, recoveryPage)
	if err != nil {
		return page, seamErr(err)
	}
	var ids []string
	for _, o := range p.Operations {
		ids = append(ids, o.Operation.SourceID)
	}
	for _, t := range p.Trees {
		ids = append(ids, t.SourceID)
	}
	sources, err := r.sourcesByID(ids)
	if err != nil {
		return page, err
	}
	for _, o := range p.Operations {
		act, err := openAction(r.ctx, r.e.st.In(""), opRecord{op: &o.Operation})
		if err != nil {
			return page, err
		}
		op := seam.RunningOp{ID: o.Operation.ID, Kind: act.kind(), Tree: o.Operation.WorktreeID, Source: act.place(r, sources[o.Operation.SourceID])}
		for _, st := range o.Steps {
			rec := seam.StepRecord{Name: seam.StepName(st.Step)}
			if len(st.Data) > 0 {
				if err := json.Unmarshal(st.Data, &rec.Facts); err != nil {
					return page, fmt.Errorf("operation %s, step %d: %w", o.Operation.ID, st.N, err)
				}
			}
			if rec.Name == seam.StepInspected && o.Inventory != nil && rec.Facts.Inventory == nil {
				inv := o.Inventory
				rec.Facts.Inventory = &seam.InventoryRecord{ID: inv.ID, Mode: inv.Mode, Digest: inv.Digest, Facts: inv.Facts}
			}
			op.Steps = append(op.Steps, rec)
		}
		page.Operations = append(page.Operations, op)
	}
	for _, t := range p.Trees {
		page.Trees = append(page.Trees, seam.TreeToSee{Tree: t.ID, Version: t.UpdatedSeq, Disk: seam.Disk(t.Disk), Source: opSource(sources[t.SourceID]),
			Branch: t.Branch, Isolation: cmp.Or(t.Isolation, core.IsolationHost)})
	}
	page.Next = p.Next
	return page, nil
}

// sourcesByID reads sources install-wide, retired ones included.
func (r *Runner) sourcesByID(ids []string) (map[string]core.ProjectSource, error) {
	out := map[string]core.ProjectSource{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := store.ListIn[core.ProjectSource](r.ctx, r.e.st.In(""), "id", ids)
	if err != nil {
		return nil, err
	}
	for _, s := range rows {
		out[s.ID] = s
	}
	return out, nil
}

// opSource is a source's recorded place, as an operation acts in it.
func opSource(s core.ProjectSource) seam.OpSource {
	return seam.OpSource{ID: s.ID, Path: s.Path, FolderID: s.Identity, Common: s.CommonDir, CommonID: s.CommonID, Base: s.Base, Push: s.PushPolicy}
}

// gitAuthToken decrypts the workspace secret referenced by secretID and
// verifies its host policy against rawURL.
func (r *Runner) gitAuthToken(workspaceID, secretID, rawURL string) (string, error) {
	if secretID == "" {
		return "", nil
	}
	var sec core.Secret
	there, err := store.Find(r.ctx, r.e.st.In(workspaceID), &sec, store.Eq("id", secretID), store.Live)
	if err != nil {
		return "", err
	}
	if !there {
		return "", fmt.Errorf("git secret %s not found", secretID)
	}
	if !secretHostAllowed(sec, rawURL) {
		return "", fmt.Errorf("git secret %s is not allowed for URL %s", sec.Name, rawURL)
	}
	tok, err := r.e.openSecret(sec.Value)
	if err != nil || tok == "" {
		return "", fmt.Errorf("git secret %s could not be decrypted", sec.Name)
	}
	return tok, nil
}

// sourceGitToken decrypts the workspace secret configured for a git source.
func (r *Runner) sourceGitToken(s core.ProjectSource) (string, error) {
	if s.Kind != core.SourceKindGit {
		return "", nil
	}
	var sg core.SourceGit
	there, err := store.Find(r.ctx, r.e.st.In(s.WorkspaceID), &sg, store.Eq("source_id", s.ID))
	if err != nil || !there || sg.SecretID == "" {
		return "", err
	}
	return r.gitAuthToken(s.WorkspaceID, sg.SecretID, sg.URL)
}
