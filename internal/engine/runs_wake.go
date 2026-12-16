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
//     a waking item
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
	core.NoteReplied, core.NoteComment, core.NoteResult, core.NoteNotNeeded}

// wakeFor applies the rule to item n, about to be put in agent's inbox on
// task t (t is zero for an item about no task). It marks a waking item
// with the person it is for (n.AskedBy) and, when nothing will start for
// it, attaches it to the run that says why (n.RunID). It returns the run
// to write once the item is written: that run, a requested one, or nil
// when the item asks nothing or stays pending.
func (c *cx) wakeFor(agent core.Member, n *core.Notification, t core.Task) (*core.Run, error) {
	askedBy, byAgent, inPerson := c.asking()
	if waking, err := c.waking(agent, *n, t, inPerson); err != nil || !waking {
		return nil, err
	}
	n.AskedBy = askedBy
	conv, err := c.conversation(agent.UserID, t)
	if err != nil {
		return nil, err
	}
	reason, open, err := c.reads().decide(agent, conv, askedBy, byAgent)
	if err != nil || open {
		return nil, err
	}
	run := c.newRun(conv, askedBy, byAgent, n.Seq, n.Type, reason)
	if reason != "" {
		n.RunID = run.ID
	}
	return &run, nil
}

// asking is who the change's words are for, and how it is made. A rule's
// write, and anything else the server writes in someone's name, is not
// made in person; a run's change (its token's, or its reply) is for the
// run's person, an agent asking; a person's own change is for them; an
// agent acting outside any run asks for nobody.
func (c *cx) asking() (askedBy string, byAgent, inPerson bool) {
	switch {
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
// work.
func (c *cx) waking(agent core.Member, n core.Notification, t core.Task, inPerson bool) (bool, error) {
	switch {
	case n.TaskID == "" || t.ID != n.TaskID:
		return false, nil
	case t.DeletedAt != 0 || !agent.Scope.MayRead(t.ProjectID):
		return false, nil
	case n.ActorID == agent.UserID:
		return false, nil
	case n.Type == core.NoteStatus:
		return false, nil
	case n.Type == core.NoteWaitingOn && n.EntityType == "resource":
		return false, nil
	case n.Type == core.NoteAsked || n.Type == core.NoteUnclear:
		var d core.Decision
		open, err := store.Find(c.ctx, c.tx, &d, store.Eq("id", n.EntityID), store.Live, store.Eq("state", core.StateOpen), store.Eq("asked_id", agent.UserID))
		if err != nil || !open {
			return false, err
		}
	case n.Type == core.NotePicked:
		// An answer to a question closed since as no longer needed (or put
		// in the trash) is about something that no longer stands.
		var d core.Decision
		stands, err := store.Find(c.ctx, c.tx, &d, store.Eq("id", n.EntityID), store.Live, store.Ne("state", core.StateNotNeeded))
		if err != nil || !stands {
			return false, err
		}
	case n.Type == core.NoteNotNeeded && !n.Addressed:
		// A question closed as no longer needed asks nothing of its asker;
		// only a note of whoever closed it, which makes the item
		// addressed, may.
		return false, nil
	case (n.Type == core.NoteComment || n.Type == core.NoteResult) && !n.Addressed:
		return false, nil
	case !slices.Contains(wakingTypes, n.Type):
		return false, nil
	}
	return inPerson, nil
}

// decide is rows 6 to 10 for a waking item of conversation conv, for
// askedBy, an agent asking or not: the reason a run does not start, or
// open when the conversation has an open run (the item waits for it), or
// neither when a run is requested.
func (r runReads) decide(agent core.Member, conv core.Conversation, askedBy string, byAgent bool) (reason string, open bool, err error) {
	switch {
	case askedBy == "":
		return core.RunNoAsker, false, nil
	case agent.Program == "":
		return core.RunNoProgram, false, nil
	}
	if byAgent {
		if reason, err := r.capReached(conv); err != nil || reason != "" {
			return reason, false, err
		}
	}
	_, open, err = r.openRunOf(conv.ID)
	return "", open, err
}

// capReached is row 8's reason, when an agent's asking would make one run
// too many: run_cap past capOnTask runs of the agent on the task, or
// capOfAgent of it in all, in the last capWindow, counting only runs an
// agent asked for that were claimed or are open; no_progress when its last
// two runs on the task that ended in the last capWindow were both asked by
// an agent and changed nothing (a person's run between clears it; reading
// or archiving the inbox is no change).
func (r runReads) capReached(conv core.Conversation) (string, error) {
	counted := []store.Cond{store.Eq("agent_id", conv.AgentID), store.Eq("by_agent", true), store.Gte("requested_at", r.at-capWindow.Milliseconds()),
		store.Either(store.NotNull("claimed_at"), store.In("state", core.OpenRunStates))}
	onTask, err := r.db.Count(r.ctx, "runs", append(counted, store.Eq("task_id", conv.TaskID))...)
	if err != nil {
		return "", err
	}
	if onTask >= capOnTask {
		return core.RunCapped, nil
	}
	all, err := r.db.Count(r.ctx, "runs", counted...)
	if err != nil {
		return "", err
	}
	if all >= capOfAgent {
		return core.RunCapped, nil
	}
	var last []core.Run
	if err := r.db.List(r.ctx, &last, store.Q{Where: []store.Cond{store.Eq("agent_id", conv.AgentID), store.Eq("task_id", conv.TaskID),
		store.In("state", core.EndedRunStates), store.Gte("ended_at", r.at-capWindow.Milliseconds())}, Order: "-ended_at,id", Limit: 2}); err != nil {
		return "", err
	}
	if len(last) == 2 && !slices.ContainsFunc(last, func(r core.Run) bool { return !r.ByAgent || r.Changes > 0 }) {
		return core.RunNoProgress, nil
	}
	return "", nil
}
