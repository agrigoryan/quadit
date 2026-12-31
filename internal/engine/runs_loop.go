// Agents going in circles. Agents start each other by what they write, and
// nothing limits how often: a busy project runs as long as it has work. What
// is stopped is a line of work that goes round and round.
//
// Every run belongs to the line of the person's words it goes back to
// (core.Run.Root), across tasks, chats and the tasks agents make. A line
// moves when a run leaves something new on its branch, or when a person says
// to go on. It goes in circles once agents asked for many runs in it since
// it last moved: on one task (circleOnTask), or anywhere (circleInLine). One
// that keeps moving without end is stopped too, much later (circleInAll).
//
// The run that would be one more does not start (core.RunCircles), and its
// person is told, once for the line. Continue (run.retry) starts it, with
// all that was stopped in the line, and counting begins anew.

package engine

import (
	"cmp"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/runner/wire"
	"github.com/agrigoryan/quadit/internal/store"
)

// How many runs agents ask for in one line of work before it goes in
// circles. They are far past what work that gets somewhere needs, and no
// setting: a person's Continue is the way past them.
const (
	circleOnTask = 12
	circleInLine = 200
	circleInAll  = 1000
)

// rootOf is the root of run's line: itself, for one from before lines had
// roots.
func rootOf(run core.Run) string { return cmp.Or(run.Root, run.ID) }

// rootOn is the root of the line that work on thread is of now: its latest
// run's; "" when it had none.
func (r runReads) rootOn(thread core.ThreadID) (string, error) {
	return r.latestRoot(store.Eq("thread_id", thread))
}

// latestRoot is the root of the latest run among those where says.
func (r runReads) latestRoot(where ...store.Cond) (string, error) {
	var last []core.Run
	if err := r.db.List(r.ctx, &last, store.Q{Where: where, Order: "-requested_at,-id", Limit: 1}); err != nil || len(last) == 0 {
		return "", err
	}
	return rootOf(last[0]), nil
}

// rootOfEpic is the root of the line that the work on epic epicID is of: that
// of the task of it closed last; "" when no run worked on it.
func (r runReads) rootOfEpic(epicID string) (string, error) {
	var last []core.Task
	if err := r.db.List(r.ctx, &last, store.Q{Where: []store.Cond{store.Eq("epic_id", epicID), store.NotNull("completed_at"), store.Live},
		Order: "-completed_at,id", Limit: 1}); err != nil || len(last) == 0 {
		return "", err
	}
	return r.rootOn(last[0].ThreadID)
}

// rootHere is the root of the line that an item the change makes on thread
// belongs to: that of the change's run; when the server goes on with an
// agent's work, that of the work on thread; "" for a person's own words, a
// schedule's among them, which begin a line.
func (c *cx) rootHere(thread core.ThreadID) (string, error) {
	switch {
	case c.root != "":
		return c.root, nil
	case c.schedule != nil:
		return "", nil
	case c.run != nil:
		return rootOf(*c.run), nil
	case c.system || c.asksFor != "" || c.actor.Kind == core.KindAgent:
		return c.reads().rootOn(thread)
	}
	return "", nil
}

// leftMoved marks run, about to end, as one that left something new on its
// task's branch, when the tree it ends with says so. It is asked before the
// run ends: its end may start the next.
func (c *cx) leftMoved(run core.Run, now *wire.Tree) error {
	if now == nil || now.Head == "" || now.Ahead <= 0 || run.ReviewID != "" {
		return nil
	}
	var own core.RunSource
	if there, err := store.Find(c.ctx, c.tx, &own, store.Eq("run_id", run.ID), store.Eq("role", core.SourceOwn)); err != nil || !there || own.WorktreeID == "" {
		return err
	}
	var tree core.Worktree
	if err := c.tx.Get(c.ctx, &tree, store.Eq("id", own.WorktreeID)); err != nil {
		return err
	}
	if now.Head == cmp.Or(tree.RunHead, tree.BaseOID) {
		return nil
	}
	_, err := c.tx.Update(c.ctx, "runs", map[string]any{"moved": true}, store.Eq("id", run.ID))
	return err
}

// circles reports whether one more run that an agent asks for, on thread
// (chat: a chat's), would have the line of root go in circles.
func (r runReads) circles(root string, thread core.ThreadID, chat bool) (bool, error) {
	if root == "" {
		return false, nil
	}
	line := store.Eq("root", root)
	// Continuations are the same work going on.
	asked := []store.Cond{line, store.Eq("by_agent", true), store.Null("continues_run")}
	said, err := r.latestAt("requested_at", line, store.NotNull("retry_of"))
	if err != nil {
		return false, err
	}
	n, err := r.db.Count(r.ctx, "runs", append(asked, store.Gte("requested_at", said),
		store.Either(store.NotNull("claimed_at"), store.In("state", core.OpenRunStates)))...)
	if err != nil || n >= circleInAll {
		return err == nil, err
	}
	// Runs still queued may yet get somewhere, and what a chat hears of its
	// tasks is those tasks' work: neither counts.
	asked = append(asked, store.NotNull("claimed_at"), store.Ne("cause_type", core.NoteHandoff))
	past := func(most int, where ...store.Cond) (bool, error) {
		moved, err := r.latestAt("ended_at", append(where, line, store.Eq("moved", true))...)
		if err != nil {
			return false, err
		}
		n, err := r.db.Count(r.ctx, "runs", append(append(where, asked...), store.Gte("requested_at", max(said, moved)))...)
		return n >= most, err
	}
	if !chat {
		if yes, err := past(circleOnTask, store.Eq("thread_id", thread)); err != nil || yes {
			return yes, err
		}
	}
	return past(circleInLine)
}

// latestAt is the latest of the time column at among the runs where says, 0
// when there is none.
func (r runReads) latestAt(at string, where ...store.Cond) (int64, error) {
	var last []core.Run
	if err := r.db.List(r.ctx, &last, store.Q{Where: append(where, store.NotNull(at)), Order: "-" + at + ",id", Limit: 1}); err != nil || len(last) == 0 {
		return 0, err
	}
	if at == "ended_at" {
		return last[0].EndedAt, nil
	}
	return last[0].RequestedAt, nil
}

// stoppedInCircles reports whether the conversation's latest run is one that
// did not start because its line went in circles: what else is asked there
// in circles waits with it.
func (r runReads) stoppedInCircles(convID string) (bool, error) {
	var last []core.Run
	err := r.db.List(r.ctx, &last, store.Q{Where: []store.Cond{store.Eq("session_id", convID)}, Order: "-requested_at,-id", Limit: 1})
	return len(last) == 1 && last[0].Reason == core.RunCircles, err
}

// tellCircles tells the person run was for that its line goes in circles
// and stopped, unless their inbox says so of the line already.
func (c *cx) tellCircles(run core.Run) error {
	var said []core.Notification
	if err := c.tx.List(c.ctx, &said, store.Where(store.Eq("user_id", run.AskedBy), store.Eq("type", core.NoteCircles), store.Null("archived_at"))); err != nil {
		return err
	}
	for _, n := range said {
		var of core.Run
		if there, err := store.Find(c.ctx, c.tx, &of, store.Eq("id", n.EntityID)); err != nil {
			return err
		} else if there && rootOf(of) == rootOf(run) {
			return nil
		}
	}
	t, err := c.work(run.ThreadID)
	if err != nil {
		return err
	}
	// It is the stopped agent's, whoever's words asked for the run, and
	// comes beside what else the change tells them of the thread.
	key := noteKey(run.AskedBy, core.Notification{ThreadID: run.ThreadID})
	actor, told := c.actor, c.notified[key]
	defer func() { c.actor, c.notified[key] = actor, told }()
	if err := c.as(run.AgentID); err != nil {
		return err
	}
	delete(c.notified, key)
	return c.notifyTask(run.AskedBy, core.NoteCircles, t, about{entity: "run", id: run.ID})
}

// goRoundAgain starts the other runs that did not start in run's line, as
// its person, who said to go on, may ask each again.
func (c *cx) goRoundAgain(run core.Run) error {
	var stopped []core.Run
	if err := c.tx.List(c.ctx, &stopped, store.Q{Where: []store.Cond{store.Eq("root", rootOf(run)), store.Eq("reason", core.RunCircles), store.Ne("id", run.ID)},
		Order: "requested_at,id"}); err != nil {
		return err
	}
	for _, other := range stopped {
		why, carried, err := c.reads().retryWhy(other, c.actor)
		if err != nil {
			return err
		}
		if why != "" {
			continue
		}
		if _, err := c.askAgain(other, carried); err != nil {
			return err
		}
	}
	return nil
}
