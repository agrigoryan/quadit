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
//  8. no person asked, and the line of work goes in circles
//     (runs_loop.go): the item stays pending, with a not_started run,
//     circles, to say so, unless one does already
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
	"github.com/agrigoryan/quadit/internal/core"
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
	var err error
	if n.Root, _, err = c.rootHere(n.ThreadID); err != nil {
		return nil, err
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
	v, err := c.reads().decide(agent, conv, askedBy, n.Root)
	if err != nil || v.open || v.held {
		return nil, err
	}
	run := c.newRun(conv, t.ProjectID, askedBy, n.Root, byAgent, n.Seq, n.Type, v)
	startedBy(n, run)
	return &run, nil
}

// startedBy is what item n keeps of the run it started: one that says why
// nothing started has it attached, but for a line in circles, where it waits,
// pending, for the line to go on; and its line, so that what is asked again
// of a run that failed is of the same.
func startedBy(n *core.Notification, run core.Run) {
	n.Root = rootOf(run)
	if run.State == core.RunNotStarted && run.Reason != core.RunCircles {
		n.RunID = run.ID
	}
}

// asking is who the change's words are for, and how it is made. A
// schedule's message is its person's, as if they wrote it then. A rule's
// write, and anything else the server writes in someone's name, is not
// made in person; a run's change (its token's, or its reply) is for the
// run's person, an agent asking; a person's own change is for them; an
// agent acting outside any run asks for nobody. What a review found asks
// for the person the change was for, as they would: its rounds bound it.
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
// does not start, or open when the conversation has an open run (the item
// waits for it), or held when the item waits for something else, or none of
// them when a run is requested.
type verdict struct {
	reason string
	open   bool
	held   bool
}

// decide is rows 6 to 10 for a waking item of conversation conv, for
// askedBy, in the line of work of root ("" for a person's own words).
func (r runReads) decide(agent core.Member, conv core.AgentSession, askedBy, root string) (verdict, error) {
	switch {
	case askedBy == "":
		return verdict{reason: core.RunNoAsker}, nil
	case agent.Program == "":
		return verdict{reason: core.RunNoProgram}, nil
	}
	if v, err := r.inCircles(conv, root, askedBy); err != nil || v != (verdict{}) {
		return v, err
	}
	open, err := r.hasOpenRun(conv.ID)
	return verdict{open: open}, err
}

// inCircles is row 8's verdict on one more run in the line of root, in
// conversation conv for askedBy; zero while the line gets somewhere.
func (r runReads) inCircles(conv core.AgentSession, root, askedBy string) (verdict, error) {
	if root == "" {
		return verdict{}, nil
	}
	by, err := r.stoppedInCircles(conv.ID, root, askedBy)
	if err != nil {
		return verdict{}, err
	}
	stopped := by != ""
	if !stopped {
		if yes, err := r.circles(root, conv.ThreadID); err != nil || !yes {
			return verdict{}, err
		}
	}
	if open, err := r.hasOpenRun(conv.ID); err != nil || open {
		return verdict{open: open}, err // asked again as that run ends
	}
	if stopped {
		return verdict{held: true}, nil
	}
	return verdict{reason: core.RunCircles}, nil
}
