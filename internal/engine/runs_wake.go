// The wake rule: what one of an agent's inbox items starts, decided at the
// moment the item is written, in the same transaction (notify). The first
// row that matches decides:
//
//  1. not about a task: not a waking item
//  2. the task is in the trash, or in a project the agent may not read: not
//     a waking item
//  3. made by the agent itself: not a waking item
//  4. a status change; a resource's turn; a question already answered or
//     closed; a comment or result not addressed to the agent; an unknown
//     type: not a waking item
//  5. written by the server in someone's name (a rule, a sync, a job): not
//     a waking item; a schedule's message is its person's own words, given
//     ahead, and asks as they would
//  6. nobody it is for (an agent acting outside any run): a not_started
//     run, no_asker
//  7. the agent has no program: not_started, no_program
//  8. an agent asked (in a run of its own) and a cap is reached: four runs
//     of this agent on this task in an hour, twelve of it in all, or its
//     last two runs on the task changed nothing: not_started, run_cap or
//     no_progress
//  9. the conversation has an open run: the item stays pending
//  10. otherwise: a requested run
//
// Rows 3 and 4 are what the clock and a claim ask of an item too: one
// place says them, for every kind of item (askFacts.asks); an item that was
// not for the agent itself (heard as a follower) asks nothing either.
//
// Rows 1 to 5 say whether an item is a waking item (waking); rows 6 to 10
// what a waking item starts (decide), which is also what decides the next
// run when one ends and what the outlook says.

package engine

import (
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// wakingTypes are the item types that may ask an agent to work.
var wakingTypes = []string{core.NoteAssigned, core.NoteMentioned, core.NoteWaitingOn, core.NoteAsked, core.NotePicked, core.NoteUnclear,
	core.NoteReplied, core.NoteComment, core.NoteResult, core.NoteNotNeeded, core.NoteHandoff, core.NoteReview}

// wakeFor applies the rule to item n, about to be put in agent's inbox on
// task t (t is zero for an item about no task). It marks a waking item
// with the person it is for (n.AskedBy) and, when nothing will start for
// it, attaches it to the run that says why (n.RunID). It returns the run
// to write once the item is written: that run, a requested one, or nil
// when the item asks nothing or stays pending.
func (c *cx) wakeFor(agent core.Member, n *core.Notification, t Work) (*core.Run, error) {
	if n.Type == core.NoteHandoff {
		return c.wakeForOutcome(agent, n, t)
	}
	if c.pendFor != "" {
		n.AskedBy = c.pendFor // pending, for the conversation's next run
		return nil, nil
	}
	askedBy, byAgent, inPerson := c.asking()
	n.AskedBy = askedBy
	if waking, err := c.waking(agent, *n, t, inPerson); err != nil || !waking {
		n.AskedBy = ""
		return nil, err
	}
	conv, err := c.session(agent.UserID, t)
	if err != nil {
		return nil, err
	}
	v, err := c.reads().decide(agent, conv, askedBy, byAgent)
	if err != nil || v.open {
		return nil, err
	}
	run := c.newRun(conv, t.ProjectID, askedBy, byAgent, n.Seq, n.Type, v)
	if v.reason != "" {
		n.RunID = run.ID
	}
	return &run, nil
}

// asking is who the change's words are for, and how it is made. A
// schedule's message is its person's, as if they wrote it then. A rule's
// write, and anything else the server writes in someone's name, is not
// made in person; a run's change (its token's, or its reply) is for the
// run's person, an agent asking; a person's own change is for them; an
// agent acting outside any run asks for nobody. What a review found asks
// for the person the change was for, as they would: its rounds bound it, not
// the caps.
func (c *cx) asking() (askedBy string, byAgent, inPerson bool) {
	switch {
	case c.asksFor != "":
		return c.asksFor, false, true
	case c.schedule != nil:
		return c.schedule.PersonID, false, true
	case c.origin != "":
		return "", false, false
	case c.run != nil:
		return c.run.AskedBy, true, true
	case c.system:
		return "", false, false
	case c.actor.Kind == core.KindAgent:
		return "", true, true
	}
	return c.actor.UserID, false, true
}

// waking is rows 1 to 5: whether item n, for agent, on task t, asks it to
// work: what it is about still stands, as a claim asks it (askFacts.asks),
// and it was made in person.
func (c *cx) waking(agent core.Member, n core.Notification, t Work, inPerson bool) (bool, error) {
	switch {
	case n.ThreadID == "" || t.ThreadID != n.ThreadID:
		return false, nil
	case t.DeletedAt != 0 || !agent.Scope.MayRead(t.ProjectID) || !inPerson:
		return false, nil
	case t.IsChat() && agent.UserID != t.Chat.AgentID: // another agent answers there
		return false, nil
	}
	f, err := c.reads().readAskFacts([]core.Notification{n}, []Work{t})
	if err != nil {
		return false, err
	}
	return f.asks(n, agent.UserID, t), nil
}

// verdict is what rows 6 to 10 say of a waking item: the reason a run
// does not start (with, for run_cap, when the cap lifts), or open when the
// conversation has an open run (the item waits for it), or neither when a
// run is requested.
type verdict struct {
	reason string
	lifts  int64 // ms
	open   bool
}

// decide is rows 6 to 10 for a waking item of conversation conv, for
// askedBy, an agent asking or not.
func (r runReads) decide(agent core.Member, conv core.AgentSession, askedBy string, byAgent bool) (verdict, error) {
	switch {
	case askedBy == "":
		return verdict{reason: core.RunNoAsker}, nil
	case agent.Program == "":
		return verdict{reason: core.RunNoProgram}, nil
	}
	if byAgent {
		if v, err := r.capReached(conv); err != nil || v.reason != "" {
			return v, err
		}
	}
	open, err := r.hasOpenRun(conv.ID)
	return verdict{open: open}, err
}

// capReached is row 8's verdict, when an agent's asking would make one run
// too many: run_cap past capOnTask runs of the agent on the task, or
// capOfAgent of it in all, in the last capWindow, counting only runs an
// agent asked for that were claimed or are open, with when enough of them
// will have left the window for one more (the most-th newest leaves it); no_progress when its last two
// runs on the task that ended in the last capWindow were both asked by an
// agent and changed nothing (a person's run between clears it; reading or
// archiving the inbox is no change).
func (r runReads) capReached(conv core.AgentSession) (verdict, error) {
	counted := []store.Cond{store.Eq("agent_id", conv.AgentID), store.Eq("by_agent", true), store.Gte("requested_at", r.at-capWindow.Milliseconds()),
		store.Either(store.NotNull("claimed_at"), store.In("state", core.OpenRunStates))}
	var lifts int64
	for _, limit := range []struct {
		where []store.Cond
		most  int
	}{{append(slices.Clip(counted), store.Eq("thread_id", conv.ThreadID)), capOnTask}, {counted, capOfAgent}} {
		// The cap holds while its most-th newest run is in the window, and
		// lifts when that run leaves it: one read, so that runs leaving the
		// count meanwhile cannot make it say something else.
		var nth []core.RunHead
		if err := r.db.List(r.ctx, &nth, store.Q{Where: limit.where, Order: "-requested_at,id", Offset: limit.most - 1, Limit: 1}); err != nil {
			return verdict{}, err
		}
		// The window counts a run requested exactly capWindow ago: the cap
		// lifts a millisecond after.
		if len(nth) == 1 {
			lifts = max(lifts, nth[0].RequestedAt+capWindow.Milliseconds()+1)
		}
	}
	if lifts != 0 {
		return verdict{reason: core.RunCapped, lifts: lifts}, nil
	}
	var last []core.Run
	if err := r.db.List(r.ctx, &last, store.Q{Where: []store.Cond{store.Eq("session_id", conv.ID),
		store.In("state", core.EndedRunStates), store.Gte("ended_at", r.at-capWindow.Milliseconds())}, Order: "-ended_at,id", Limit: 2}); err != nil {
		return verdict{}, err
	}
	if len(last) == 2 && !slices.ContainsFunc(last, func(r core.Run) bool { return !r.ByAgent || r.Changes > 0 }) {
		return verdict{reason: core.RunNoProgress}, nil
	}
	return verdict{}, nil
}
