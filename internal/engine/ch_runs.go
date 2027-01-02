// What a person does to an agent's conversation on a task: run.stop stops
// its run, run.retry asks again what a run that came to nothing was asked,
// or goes on with one that was cut short, session.fresh makes its next run
// start a new session.

package engine

import (
	"context"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

func init() {
	register("run.stop", core.RoleMember, runStop)
	register("run.retry", core.RoleMember, runRetry)
	register("session.fresh", core.RoleMember, conversationFresh)
}

type runStopArgs struct {
	ID    string `json:"id" quadit:"required"` // the run
	Force bool   `json:"force,omitempty"`      // kill its program at once instead of asking it to stop
}

// runStop stops a run, by a person who may write its task; an agent stops
// none. It records who and when, and revokes the run's token at once. A
// run not yet under way (requested or claimed) ends stopped right there;
// a running one ends when its computer says so (it hears of the stop by
// watching the run), or by the server's clock when its claim lapses.
//
// A stop ends this run alone: what else waits for the agent (messages the
// run did not take, what a schedule posted, the outcomes of tasks handed
// off) starts the next run once it ended. A person who stops the agent to
// have it read now what they write sends that after the stop.
//
// Force asks the program killed at once, not stopped in order, whether
// or not a stop was asked before: the run is marked forced, its computer
// hears it, and when the computer has not ended the run within forceWithin
// the server's clock ends it stopped, the stop not confirmed. A force of a
// run no computer took yet is a plain stop: there is nothing to kill.
func runStop(c *cx, a runStopArgs) error {
	if c.actor.Kind == core.KindAgent {
		return forbidden("an agent cannot stop a run; a person who may write the task can")
	}
	var run core.Run
	there := false
	if id.Valid(a.ID) {
		var err error
		if there, err = store.Find(c.ctx, c.tx, &run, store.Eq("id", a.ID)); err != nil {
			return err
		}
	}
	if !there {
		e := notFound("run", a.ID)
		e.Field = "id"
		return e
	}
	// What the actor may reach is asked before anything names the task.
	// A run of a task or a chat in the trash is stopped all the same.
	t, err := c.work(run.ThreadID)
	if err != nil {
		return err
	}
	if t.IsChat() && !c.reachesChat(*t.Chat) {
		e := notFound("run", a.ID)
		e.Field = "id"
		return e
	}
	if err := c.mayWriteIn(t.ProjectID); err != nil {
		return err
	}
	c.ref = run.ID
	return c.stopRun(run, a.Force)
}

// stopRun stops an open run in the actor's name: one not running yet ends
// stopped; one running is asked to stop (its computer stops the program
// and ends it, or the clock does) and its token stops working at once.
// With force (runStop) a claimed or running run is marked forced too, one
// asked to stop already included; asking again does nothing.
func (c *cx) stopRun(run core.Run, force bool) error {
	switch {
	case !run.Open():
		return nil
	case run.StopRequestedAt != 0:
		if !force || run.Forced {
			return nil
		}
		p := newPatch()
		p.put("forced", false, true)
		p.set["forced_at"] = c.at
		if moved, err := c.move(&run, []string{core.RunRunning}, p); err != nil || moved {
			return err
		}
		return conflictErr("its work moved on as it was being stopped; try again")
	}
	if run.State != core.RunRunning {
		if err := c.settleUnstarted(run); err != nil {
			return err
		}
	}
	if run.State != core.RunRunning {
		e := ending{state: core.RunStopped, stoppedBy: c.actor.UserID, forced: force && run.State == core.RunClaimed}
		if ended, err := c.end(&run, []string{run.State}, e); err != nil || ended {
			return err
		}
		return conflictErr("its work moved on as it was being stopped; try again")
	}
	p := newPatch()
	p.put("stop_requested_at", int64(0), c.at)
	p.put("stop_requested_by", "", c.actor.UserID)
	if force {
		p.put("forced", false, true)
		p.set["forced_at"] = c.at
	}
	moved, err := c.move(&run, []string{core.RunRunning}, p)
	if err != nil {
		return err
	}
	if !moved {
		return conflictErr("its work moved on as it was being stopped; try again")
	}
	return c.revokeRunToken(run.ID)
}

// settleUnstarted settles with run, stopped before its program had
// anything, what it was for: what caused it, and what its person wrote.
// The rest, carried since a claim or waiting still, starts the next.
func (c *cx) settleUnstarted(run core.Run) error {
	var conv core.AgentSession
	if err := c.tx.Get(c.ctx, &conv, store.Eq("id", run.SessionID)); err != nil {
		return err
	}
	waiting, err := c.reads().pending(conv, run.AskedBy)
	if err != nil {
		return err
	}
	var carried []core.Notification
	if err := c.tx.List(c.ctx, &carried, store.Where(store.Eq("run_id", run.ID))); err != nil {
		return err
	}
	unsaid, err := c.reads().unsaid(slices.Concat(carried, waiting))
	if err != nil {
		return err
	}
	beside := func(n core.Notification) bool { return n.Seq != run.CauseSeq && unsaid[n.ID] }
	var free []string
	for _, n := range carried {
		if beside(n) {
			free = append(free, n.ID)
		}
	}
	if _, err := store.UpdateIn(c.ctx, c.tx, "notifications", map[string]any{"run_id": nil}, "id", free); err != nil {
		return err
	}
	return c.carry(slices.DeleteFunc(waiting, beside), run.ID)
}

// personsRun finds the run a person's change names, after what the actor
// may reach; an agent changes no run.
func (c *cx) personsRun(field, runID, what string) (core.Run, Work, error) {
	var run core.Run
	var t Work
	if c.actor.Kind == core.KindAgent {
		return run, t, forbidden("an agent cannot %s; a person who may write the task can", what)
	}
	there := false
	if id.Valid(runID) {
		var err error
		if there, err = store.Find(c.ctx, c.tx, &run, store.Eq("id", runID)); err != nil {
			return run, t, err
		}
	}
	// A run of a project the actor may not read is answered as not there.
	if there {
		var err error
		if t, err = c.work(run.ThreadID); err != nil {
			return run, t, err
		}
		if t.IsChat() {
			there = c.reachesChat(*t.Chat)
		} else {
			there = c.system || c.scope.MayRead(t.ProjectID)
		}
	}
	if !there {
		e := notFound("run", runID)
		e.Field = field
		return core.Run{}, Work{}, e
	}
	return run, t, c.mayWriteIn(t.ProjectID)
}

type runRetryArgs struct {
	ID string `json:"id" quadit:"required"` // the run
}

// runRetry asks an agent again, as a new run, what one of its runs that
// came to nothing was asked: the run must be the latest of its
// conversation, ended failed, stopped or not started, with nothing of the
// conversation open, and it is the person it was for who asks (retryWhy):
// anyone else writes to the agent, an ask of their own. The new run names
// the run it asks again (RetryOf) and has the same cause; it carries that
// cause, what the run was given and its program never took, and, as any
// run, what its person has pending on the conversation.
//
// A run that was cut short is not asked again: it goes on from where it
// was (goOnWith).
func runRetry(c *cx, a runRetryArgs) error {
	run, _, err := c.personsRun("id", a.ID, "retry a run")
	if err != nil {
		return err
	}
	c.ref = run.ID
	if run.AskedBy != c.actor.UserID {
		return forbidden("only the person who asked for this can ask it again: write to the agent instead")
	}
	why, carried, err := c.reads().retryWhy(run, c.actor)
	if err != nil {
		return err
	}
	if why != "" {
		return conflictErr("%s", why)
	}
	if run.Reason == core.RunInterrupted {
		var conv core.AgentSession
		if err := c.tx.Get(c.ctx, &conv, store.Eq("id", run.SessionID)); err != nil {
			return err
		}
		next, err := c.goOnWith(conv, run, false, 0)
		c.ref = next.ID
		return err
	}
	again, err := c.askAgain(run, carried)
	if err != nil {
		return err
	}
	c.ref = again.ID
	if run.Reason == core.RunCircles {
		return c.personGoesOn(rootOf(run))
	}
	return nil
}

// askAgain opens the run that asks run again, for its person, carrying the
// items carried: in run's line where that went in circles, which it goes on
// with, and as the person's new words otherwise.
func (c *cx) askAgain(run core.Run, carried []core.Notification) (core.Run, error) {
	var conv core.AgentSession
	if err := c.tx.Get(c.ctx, &conv, store.Eq("id", run.SessionID)); err != nil {
		return core.Run{}, err
	}
	root := ""
	if run.Reason == core.RunCircles {
		root = rootOf(run)
	}
	again := c.newRun(conv, run.ProjectID, run.AskedBy, root, false, carried[0].Seq, carried[0].Type, verdict{})
	again.RetryOf = run.ID
	if err := c.openRun(again); err != nil {
		return again, err
	}
	ids := make([]string, len(carried))
	for i, n := range carried {
		ids[i] = n.ID
	}
	_, err := store.UpdateIn(c.ctx, c.tx, "notifications", map[string]any{"run_id": again.ID}, "id", ids)
	return again, err
}

// retryWhy is why run cannot be asked again by person asker now
// (runRetry), in words for them; "" when it can, with what the new run
// carries from the start: the item that caused run (of a run that goes on
// from another, what caused the first of its line) first, then, of a run
// whose program never took the prompt, the other items it was given that
// still ask. It must be the latest run of its conversation, ended failed,
// stopped or not started, nothing of the conversation open; asker must be
// the person it was for, and it may still be for them (standing.goOn);
// and what caused it, or what they have pending there, must still ask the
// agent something.
func (r runReads) retryWhy(run core.Run, asker core.Member) (string, []core.Notification, error) {
	switch run.State {
	case core.RunFailed, core.RunStopped, core.RunNotStarted:
	default:
		return "only a run that failed, was stopped or did not start is asked again", nil, nil
	}
	if run.ReviewID != "" {
		return "a review is asked again on its task", nil, nil
	}
	if run.AskedBy != asker.UserID {
		return "only the person who asked for this can ask it again: write to the agent instead", nil, nil
	}
	var latest []core.RunHead
	if err := r.db.List(r.ctx, &latest, store.Q{Where: []store.Cond{store.Eq("session_id", run.SessionID)}, Order: "-requested_at,-id", Limit: 1}); err != nil {
		return "", nil, err
	}
	// What stopped in circles waits, pending, whatever else ran there since,
	// until its line goes on there.
	last := len(latest) == 0 || latest[0].ID == run.ID
	if run.Reason == core.RunCircles {
		by, err := r.stoppedInCircles(run.SessionID, rootOf(run), run.AskedBy)
		if err != nil {
			return "", nil, err
		}
		last = by == run.ID
	}
	if !last {
		return "a later run of the agent on this task came after it: ask again from there", nil, nil
	}
	if open, err := r.hasOpenRun(run.SessionID); err != nil || open {
		return "the agent has a run open on this task", nil, err
	}
	st, err := r.readStanding([]core.Run{run})
	if err != nil {
		return "", nil, err
	}
	if on := st.tasks[run.ThreadID]; on.IsChat() && on.AssigneeID != run.AgentID {
		return "another agent answers in this chat now: write to it instead", nil, nil
	}
	if !st.goOn(run) {
		return "the agent cannot be asked on this task now: it, the task or your access to it changed", nil, nil
	}
	if run.Reason == core.RunInterrupted {
		if asks, err := r.askersAsk([]core.Run{run}, st.tasks); err != nil || asks[run.ID] {
			return "", nil, err // it goes on: no item asks it
		}
	}
	causeSeq := run.CauseSeq
	if line := core.LineOf(run); line != run.ID {
		var first core.Run
		if err := r.db.Get(r.ctx, &first, store.Eq("id", line)); err != nil {
			return "", nil, err
		}
		causeSeq = first.CauseSeq
	}
	given := []store.Cond{store.Eq("seq", causeSeq), store.Null("run_id")}
	// Of one that was cut short, all it was asked still waits for an answer.
	line := []core.Notification{}
	if run.AcceptedAt == 0 {
		given = append(given, store.Eq("run_id", run.ID))
	} else if run.Reason == core.RunInterrupted {
		lines, err := r.lineItems([]string{core.LineOf(run)})
		if err != nil {
			return "", nil, err
		}
		line = lines[core.LineOf(run)]
	}
	if run.Reason == core.RunCircles {
		var conv core.AgentSession
		if err := r.db.Get(r.ctx, &conv, store.Eq("id", run.SessionID)); err != nil {
			return "", nil, err
		}
		if line, err = r.pending(conv, run.AskedBy); err != nil {
			return "", nil, err
		}
		line = slices.DeleteFunc(line, func(n core.Notification) bool { return n.Root != rootOf(run) })
	}
	var items []core.Notification
	if err := r.db.List(r.ctx, &items, store.Q{Where: []store.Cond{store.Eq("user_id", run.AgentID), store.Eq("thread_id", run.ThreadID),
		store.Either(given...)}, Order: "seq"}); err != nil {
		return "", nil, err
	}
	if run.Reason == core.RunCircles {
		items = nil // what waits of its line, and no other's
	}
	for _, n := range line {
		if !slices.ContainsFunc(items, func(have core.Notification) bool { return have.ID == n.ID }) {
			items = append(items, n)
		}
	}
	items = slices.DeleteFunc(items, func(n core.Notification) bool { return n.Seq != causeSeq && n.AskedBy != asker.UserID })
	asking, err := r.stillAsking(items, st.tasks[run.ThreadID], run.ProjectID)
	if err != nil {
		return "", nil, err
	}
	if len(asking) == 0 {
		return "nothing it was asked asks the agent anything now: write to it instead", nil, nil
	}
	// What caused it first, or when that asks nothing now, the first that
	// still asks; then what the run was given and never took.
	carried := []core.Notification{asking[0]}
	for _, n := range asking {
		if n.Seq == causeSeq {
			carried[0] = n
			break
		}
	}
	for _, n := range asking {
		if n.RunID == run.ID && n.ID != carried[0].ID {
			carried = append(carried, n)
		}
	}
	return "", carried, nil
}

// RunsToRetry says which of runs person asker may ask again now
// (run.retry): by run id. Only the latest run of each conversation among
// runs is looked at, with those stopped in circles, and only one that was for asker, so it reads the
// same in any number of runs.
func RunsToRetry(ctx context.Context, db store.DB, asker core.Member, runs []core.Run, now int64) (map[string]bool, error) {
	out := map[string]bool{}
	if asker.Kind == core.KindAgent || !asker.Role.AtLeast(core.RoleMember) || asker.Scope != nil && asker.Scope.ReadOnly {
		return out, nil
	}
	latest := map[string]core.Run{} // by conversation; each stopped in circles by itself
	for _, run := range runs {
		if run.Reason == core.RunCircles {
			latest[run.ID] = run
		}
		if had, ok := latest[run.SessionID]; !ok || run.RequestedAt > had.RequestedAt || run.RequestedAt == had.RequestedAt && run.ID > had.ID {
			latest[run.SessionID] = run
		}
	}
	r := runReads{ctx: ctx, db: db, at: now}
	for _, run := range latest {
		if run.AskedBy != asker.UserID {
			continue
		}
		why, _, err := r.retryWhy(run, asker)
		if err != nil {
			return nil, err
		}
		if why == "" {
			out[run.ID] = true
		}
	}
	return out, nil
}

type conversationFreshArgs struct {
	Task  string `json:"task" quadit:"required,handler"`  // by key or id
	Agent string `json:"agent" quadit:"required,handler"` // the agent on the task, by @handle or id
}

// conversationFresh makes an agent's session on a task (a chat's agents
// start afresh with chat.reset) give up its program's session (giveUpSession): its next run starts a
// new one, which knows nothing of what the earlier said. It is a person's
// to ask, one who may write there, while nothing of the session is open;
// the feed says so on the task, where the next run's work
// begins anew. A session not yet begun, or given up already, has no
// program's session to give up: nothing is done.
func conversationFresh(c *cx, a conversationFreshArgs) error {
	if c.actor.Kind == core.KindAgent {
		return forbidden("an agent cannot start a new session; a person who may write the task can")
	}
	if a.Task == "" {
		return invalid("task", "a task is required")
	}
	t, err := c.task("task", a.Task)
	if t.ID != "" && !c.system && !c.scope.MayRead(t.ProjectID) {
		// A task of a project the actor may not read is answered as not there.
		e := notFound("task", a.Task)
		e.Field, err = "task", e
	}
	if err != nil {
		return err
	}
	if err := c.mayWriteIn(t.ProjectID); err != nil {
		return err
	}
	if a.Agent == "" {
		return invalid("agent", "the agent is required: whose session on %s starts afresh", t.Key)
	}
	agent, err := c.memberRef("agent", a.Agent)
	if err != nil {
		return err
	}
	if agent.Kind != core.KindAgent {
		return invalid("agent", "@%s is a person; a session is an agent's", agent.Handle)
	}
	w := TaskWork(t)
	c.key = w.Key
	var conv core.AgentSession
	there, err := store.Find(c.ctx, c.tx, &conv, store.Eq("thread_id", w.ThreadID), store.Eq("agent_id", agent.UserID), store.Null("review_id"))
	if err != nil || !there {
		return err
	}
	c.ref = conv.ID
	if open, err := c.reads().hasOpenRun(conv.ID); err != nil || open {
		return cmpErr(err, conflictErr("@%s is at work on %s: stop it first, then start a new session", agent.Handle, w.Key))
	}
	// A session already given up, or never made, has nothing to give up.
	parked, err := c.tx.Count(c.ctx, "parked_sessions", store.Eq("session_id", conv.ID))
	if err != nil || parked == 0 && conv.SessionState == core.SessionNone && conv.NativeSession == "" {
		return err
	}
	if err := c.forgetSessions(store.Eq("id", conv.ID)); err != nil {
		return err
	}
	return c.emit(event{seq: c.tx.NextSeq(), typ: "session.fresh", entity: "session", entityID: conv.ID, place: w.place(),
		data: core.EventData{ID: conv.ID, AgentID: agent.UserID}})
}
