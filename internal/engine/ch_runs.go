// What a person does to an agent's conversation on a task: run.stop stops
// its run, run.retry asks again what a run that came to nothing was asked,
// conversation.fresh makes its next run start a new session.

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
	register("conversation.fresh", core.RoleMember, conversationFresh)
}

type runStopArgs struct {
	ID    string `json:"id" quadit:"required"` // the run
	Force bool   `json:"force,omitempty"`      // kill its program at once instead of asking it to stop
}

// runStop stops a run, by a person who may write its task; an agent stops
// none. It records who and when, and revokes the run's token at once. A
// run not yet under way (requested or claimed) ends stopped right there;
// a running one ends when its computer says so (it hears of the stop by
// watching the run), or by the server's clock when its claim lapses. What
// the run's person had queued on the conversation is settled with it: a
// Stop is not undone by words already sent; what they say next starts a
// new run.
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
	var t core.Task
	if err := c.tx.Get(c.ctx, &t, store.Eq("id", run.TaskID)); err != nil {
		return err
	}
	if err := c.mayWriteIn(t.ProjectID); err != nil {
		return err
	}
	// A run of a task in the trash is stopped all the same.
	if _, err := c.anyTask("id", t.ID); err != nil {
		return err
	}
	c.ref = run.ID
	return c.stopRun(run, a.Force)
}

// stopRun stops an open run in the actor's name: one not running yet ends
// stopped, with what its person had pending; one running is asked to stop
// (its computer stops the program and ends it, or the clock does) and its
// token stops working at once. With force (runStop) a claimed or running
// run is marked forced too, one asked to stop already included; asking
// again does nothing.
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
		return conflictErr("the run moved on as it was being stopped; try again")
	}
	var conv core.Conversation
	if err := c.tx.Get(c.ctx, &conv, store.Eq("id", run.ConversationID)); err != nil {
		return err
	}
	queued, err := pending(c, conv, run.AskedBy)
	if err != nil {
		return err
	}
	if err := c.carry(queued, run.ID); err != nil {
		return err
	}
	if run.State != core.RunRunning {
		e := ending{state: core.RunStopped, stoppedBy: c.actor.UserID, forced: force && run.State == core.RunClaimed}
		if ended, err := c.end(&run, []string{run.State}, e); err != nil || ended {
			return err
		}
		return conflictErr("the run moved on as it was being stopped; try again")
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
		return conflictErr("the run moved on as it was being stopped; try again")
	}
	return c.revokeRunToken(run.ID)
}

// personsRun finds the run a person's change names, after what the actor
// may reach; an agent changes no run.
func (c *cx) personsRun(field, runID, what string) (core.Run, core.Task, error) {
	var run core.Run
	var t core.Task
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
	if !there {
		e := notFound("run", runID)
		e.Field = field
		return run, t, e
	}
	// What the actor may reach is asked before anything names the task.
	if err := c.tx.Get(c.ctx, &t, store.Eq("id", run.TaskID)); err != nil {
		return run, t, err
	}
	return run, t, c.mayWriteIn(t.ProjectID)
}

type runRetryArgs struct {
	ID string `json:"id" quadit:"required"` // the run
}

// runRetry asks an agent again, as a new run, what one of its runs that
// came to nothing was asked: the run must be the latest of its
// conversation, ended failed, stopped or not started, with nothing of the
// conversation open (retryWhy). The new run has the same cause and is for
// the person who retries; it carries that cause and, as any run, what that
// person has pending on the conversation.
func runRetry(c *cx, a runRetryArgs) error {
	run, _, err := c.personsRun("id", a.ID, "retry a run")
	if err != nil {
		return err
	}
	c.ref = run.ID
	why, cause, err := c.reads().retryWhy(run, c.actor)
	if err != nil {
		return err
	}
	if why != "" {
		return conflictErr("%s", why)
	}
	var conv core.Conversation
	if err := c.tx.Get(c.ctx, &conv, store.Eq("id", run.ConversationID)); err != nil {
		return err
	}
	again := c.newRun(conv, c.actor.UserID, false, cause.Seq, run.CauseType, verdict{})
	if err := c.openRun(again); err != nil {
		return err
	}
	c.ref = again.ID
	_, err = c.tx.Update(c.ctx, "notifications", map[string]any{"run_id": again.ID}, store.Eq("id", cause.ID))
	return err
}

// retryWhy is why run cannot be asked again by person asker now
// (runRetry), in words for them; "" when it can, with the item that caused
// it (of a run that goes on from another, what caused the first of its
// line). It must be the latest run of its conversation, ended failed,
// stopped or not started, nothing of the conversation open; the asker must
// be one the run may be for (standing.goOn); and what caused it, or what
// the asker has pending there, must still ask the agent something.
func (r runReads) retryWhy(run core.Run, asker core.Member) (string, core.Notification, error) {
	var cause core.Notification
	switch run.State {
	case core.RunFailed, core.RunStopped, core.RunNotStarted:
	default:
		return "only a run that failed, was stopped or did not start is asked again", cause, nil
	}
	var latest []core.RunHead
	if err := r.db.List(r.ctx, &latest, store.Q{Where: []store.Cond{store.Eq("conversation_id", run.ConversationID)}, Order: "-requested_at,-id", Limit: 1}); err != nil {
		return "", cause, err
	}
	if len(latest) == 1 && latest[0].ID != run.ID {
		return "a later run of the agent on this task came after it: ask again from there", cause, nil
	}
	if _, open, err := r.openRunOf(run.ConversationID); err != nil || open {
		return "the agent has a run open on this task", cause, err
	}
	again := run
	again.AskedBy = asker.UserID
	st, err := r.readStanding([]core.Run{again})
	if err != nil {
		return "", cause, err
	}
	if !st.goOn(again) {
		return "the agent cannot be asked on this task now: it, the task or your access to it changed", cause, nil
	}
	causeSeq := run.CauseSeq
	if line := core.LineOf(run); line != run.ID {
		var first core.Run
		if err := r.db.Get(r.ctx, &first, store.Eq("id", line)); err != nil {
			return "", cause, err
		}
		causeSeq = first.CauseSeq
	}
	var items []core.Notification
	if err := r.db.List(r.ctx, &items, store.Q{Where: []store.Cond{store.Eq("user_id", run.AgentID), store.Eq("task_id", run.TaskID),
		store.Either(store.Eq("seq", causeSeq), store.Null("run_id"))}, Order: "seq"}); err != nil {
		return "", cause, err
	}
	items = slices.DeleteFunc(items, func(n core.Notification) bool { return n.Seq != causeSeq && n.AskedBy != asker.UserID })
	asking, err := r.stillAsking(items, st.tasks[run.TaskID], run.ProjectID)
	if err != nil {
		return "", cause, err
	}
	if len(asking) == 0 {
		return "nothing it was asked asks the agent anything now: write to it instead", cause, nil
	}
	for _, n := range items {
		if n.Seq == causeSeq {
			cause = n
		}
	}
	return "", cause, nil
}

// RunsToRetry says which of runs person asker may ask again now
// (run.retry): by run id. Only the latest run of each conversation among
// runs is looked at, so it reads the same in any number of runs.
func RunsToRetry(ctx context.Context, db store.DB, asker core.Member, runs []core.Run, now int64) (map[string]bool, error) {
	out := map[string]bool{}
	if asker.Kind == core.KindAgent || !asker.Role.AtLeast(core.RoleMember) {
		return out, nil
	}
	latest := map[string]core.Run{}
	for _, run := range runs {
		if had, ok := latest[run.ConversationID]; !ok || run.RequestedAt > had.RequestedAt || run.RequestedAt == had.RequestedAt && run.ID > had.ID {
			latest[run.ConversationID] = run
		}
	}
	r := runReads{ctx: ctx, db: db, at: now}
	for _, run := range latest {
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
	Task  string `json:"task" quadit:"required"`  // the task, by key or id
	Agent string `json:"agent" quadit:"required"` // the agent, by @handle or id
}

// conversationFresh makes an agent's conversation on a task give up its
// program's session (giveUpSession): its next run starts a new one, which
// knows nothing of what the earlier said. It is a person's to ask, one who
// may write the task, while nothing of the conversation is open; the feed
// says so on the task, where the next run's work begins anew. A
// conversation not yet begun has no session to give up: nothing is done.
func conversationFresh(c *cx, a conversationFreshArgs) error {
	if c.actor.Kind == core.KindAgent {
		return forbidden("an agent cannot start a new session; a person who may write the task can")
	}
	t, err := c.task("task", a.Task)
	if err != nil {
		return err
	}
	if err := c.mayWriteIn(t.ProjectID); err != nil {
		return err
	}
	agent, err := c.memberRef("agent", a.Agent)
	if err != nil {
		return err
	}
	if agent.Kind != core.KindAgent {
		return invalid("agent", "@%s is a person; a conversation is an agent's", agent.Handle)
	}
	c.key = t.Key
	var conv core.Conversation
	there, err := store.Find(c.ctx, c.tx, &conv, store.Eq("task_id", t.ID), store.Eq("agent_id", agent.UserID))
	if err != nil || !there {
		return err
	}
	c.ref = conv.ID
	if _, open, err := c.reads().openRunOf(conv.ID); err != nil || open {
		return cmpErr(err, conflictErr("@%s has a run open on %s: stop it first, then start a new session", agent.Handle, t.Key))
	}
	if err := c.giveUpSession(store.Eq("id", conv.ID)); err != nil {
		return err
	}
	return c.emit(event{seq: c.tx.NextSeq(), typ: "conversation.fresh", entity: "conversation", entityID: conv.ID, place: inTask(t),
		data: core.EventData{ID: conv.ID, AgentID: agent.UserID}})
}
