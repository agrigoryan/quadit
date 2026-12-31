// Agents going in circles. Agents start each other by what they write, and
// nothing limits how often: a busy project runs as long as it has work. What
// is stopped is a line of work that goes round and round.
//
// Every run belongs to the line of the person's words it goes back to
// (core.Run.Root), across tasks, chats and the tasks agents make, whoever
// asks for it: an agent, or the server going on with their work (a review's
// findings, a goal's check). A line moves when a run leaves something new, or
// when a person says to go on. It goes in circles once many runs ended in it
// since it last moved: on one task or chat (circleOnThread), or anywhere
// (circleInLine). One that keeps moving without end is stopped too, much
// later (circleInAll).
//
// What would start one more is kept, pending, with a run that did not start
// (core.RunCircles) to say so, and its person is told. The line goes on with
// all that waits in it (lineGoesOn) when that person says Continue
// (run.retry), or when a run still at work leaves something new after all.
// Until then each conversation it was stopped in waits, whatever else runs
// there: another line's run never takes what waits.

package engine

import (
	"cmp"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/runner/wire"
	"github.com/agrigoryan/quadit/internal/store"
)

// How many runs one line of work has before it goes in circles. They are far past what work that gets somewhere needs, and no
// setting: a person's Continue is the way past them.
const (
	circleOnThread = 12
	circleInLine   = 200
	circleInAll    = 1000
)

// rootOf is the root of run's line: itself, for one from before lines had
// roots.
func rootOf(run core.Run) string { return cmp.Or(run.Root, run.ID) }

// rootOn is the root of the line that the work done on thread is of: that of
// the run that worked there last, not of one still to come; "" when none did.
func (r runReads) rootOn(thread core.ThreadID) (string, error) {
	var last []core.Run
	if err := r.db.List(r.ctx, &last, store.Q{Where: []store.Cond{store.Eq("thread_id", thread), store.NotNull("claimed_at"), store.NotNull("ended_at")},
		Order: "-ended_at,-id", Limit: 1}); err != nil || len(last) == 0 {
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
// belongs to: that of the change's run; when the server goes on with work
// done already, that of the work on thread; "" for a person's own words, a
// schedule's among them, which begin a line. own says it is a person's.
func (c *cx) rootHere(thread core.ThreadID) (root string, own bool, err error) {
	switch {
	case c.root != "":
		return c.root, false, nil
	case c.schedule != nil:
		return "", true, nil
	case c.run != nil:
		return rootOf(*c.run), false, nil
	case c.system || c.origin != "" || c.asksFor != "" || c.actor.Kind == core.KindAgent:
		root, err = c.reads().rootOn(thread)
		return root, false, err
	}
	return "", true, nil
}

// rootOfOutcome is rootHere for how the task that h handed off turned out:
// one no run worked on goes back to the run that handed it off.
func (c *cx) rootOfOutcome(h core.Handoff) (string, error) {
	var t core.Task
	if err := c.tx.Get(c.ctx, &t, store.Eq("id", h.TaskID)); err != nil {
		return "", err
	}
	root, own, err := c.rootHere(t.ThreadID)
	if err != nil || own || root != "" || h.RunID == "" {
		return root, err
	}
	var by core.Run
	if err := c.tx.Get(c.ctx, &by, store.Eq("id", h.RunID)); err != nil {
		return "", err
	}
	return rootOf(by), nil
}

// leftMoved marks run, about to end, as one that left something new: a commit
// on its task's branch, when the tree it ends with says so, or, where it
// worked in the project's folder itself, files it changed. It says whether it
// did. It is asked before the run ends: its end may start the next.
func (c *cx) leftMoved(run core.Run, now *wire.Tree, files int) (bool, error) {
	if run.Moved || run.ReviewID != "" {
		return run.Moved, nil
	}
	var own core.RunSource
	there, err := store.Find(c.ctx, c.tx, &own, store.Eq("run_id", run.ID), store.Eq("role", core.SourceOwn))
	if err != nil {
		return false, err
	}
	moved := files > 0
	if there && own.WorktreeID != "" {
		var tree core.Worktree
		if err := c.tx.Get(c.ctx, &tree, store.Eq("id", own.WorktreeID)); err != nil {
			return false, err
		}
		moved = now != nil && now.Head != "" && now.Ahead > 0 && now.Head != cmp.Or(tree.RunHead, tree.BaseOID)
	}
	if !moved {
		return false, nil
	}
	_, err = c.tx.Update(c.ctx, "runs", map[string]any{"moved": true}, store.Eq("id", run.ID))
	return true, err
}

// circles reports whether the line of root goes in circles, for one more run
// on thread that no person asks for.
func (r runReads) circles(root string, thread core.ThreadID) (bool, error) {
	if root == "" {
		return false, nil
	}
	line := store.Eq("root", root)
	said, err := r.latestAt("requested_at", line, store.NotNull("retry_of"))
	if err != nil {
		return false, err
	}
	// The first run is a person's; continuations are the same work going on.
	n, err := r.db.Count(r.ctx, "runs", line, store.Ne("id", root), store.Null("continues_run"), store.Gte("requested_at", said),
		store.Either(store.NotNull("claimed_at"), store.In("state", core.OpenRunStates)))
	if err != nil || n >= circleInAll {
		return err == nil, err
	}
	past := func(most int, where ...store.Cond) (bool, error) {
		where = append(where, line)
		moves := append(slices.Clip(where), store.Eq("moved", true))
		if n, err := r.db.Count(r.ctx, "runs", append(slices.Clip(moves), store.In("state", core.OpenRunStates))...); err != nil || n > 0 {
			return false, err // its person wrote to one at work
		}
		moved, err := r.latestAt("ended_at", moves...)
		if err != nil {
			return false, err
		}
		// Runs under way or queued may yet get somewhere; a review is of
		// something new; and what a chat hears of its tasks is those tasks'
		// work, unless its run failed.
		n, err := r.db.Count(r.ctx, "runs", append(where, store.Ne("id", root), store.Null("continues_run"), store.Null("review_id"),
			store.NotNull("claimed_at"), store.NotNull("ended_at"), store.Gte("requested_at", max(said, moved)),
			store.Either(store.Ne("cause_type", core.NoteHandoff), store.Eq("state", core.RunFailed)))...)
		return n >= most, err
	}
	if blind, err := r.changesUnseen(thread); err != nil {
		return false, err
	} else if !blind {
		if yes, err := past(circleOnThread, store.Eq("thread_id", thread)); err != nil || yes {
			return yes, err
		}
	}
	return past(circleInLine)
}

// changesUnseen reports whether agents work on thread in a plain folder, with
// no repository to tell what they changed: there only the whole line counts.
func (r runReads) changesUnseen(thread core.ThreadID) (bool, error) {
	t, there, err := WorkOf(r.ctx, r.db, thread)
	if err != nil || !there || t.ProjectID == "" {
		return false, err
	}
	n, err := r.db.Count(r.ctx, "project_sources", store.Eq("project_id", t.ProjectID), store.Eq("mode", core.FolderInPlace),
		store.Eq("common_dir", ""), store.Null("retired_at"))
	return n > 0, err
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

// stoppedInCircles is the run that says that the line of root was stopped in
// conversation convID and waits there; "" when it does not: its latest run
// there says no such thing.
func (r runReads) stoppedInCircles(convID, root string) (string, error) {
	var last []core.Run
	err := r.db.List(r.ctx, &last, store.Q{Where: []store.Cond{store.Eq("session_id", convID), store.Eq("root", root)}, Order: "-requested_at,-id", Limit: 1})
	if err != nil || len(last) == 0 || last[0].Reason != core.RunCircles {
		return "", err
	}
	return last[0].ID, nil
}

// notStopped are those of items, pending in conversation convID, that a run
// of the line of root may take: not what waits there of another line, which
// was stopped in circles.
func (r runReads) notStopped(items []core.Notification, convID, root string) ([]core.Notification, error) {
	stopped := map[string]bool{"": false, root: false}
	for _, n := range items {
		if _, known := stopped[n.Root]; known {
			continue
		}
		by, err := r.stoppedInCircles(convID, n.Root)
		if err != nil {
			return nil, err
		}
		stopped[n.Root] = by != ""
	}
	return slices.DeleteFunc(items, func(n core.Notification) bool { return stopped[n.Root] }), nil
}

// circlesGoOn takes out of the inbox what said that run's line was stopped
// in run's conversation, as run goes on with it.
func (c *cx) circlesGoOn(run core.Run) error {
	var stopped []core.Run
	if err := c.tx.List(c.ctx, &stopped, store.Where(store.Eq("session_id", run.SessionID), store.Eq("root", rootOf(run)), store.Eq("reason", core.RunCircles))); err != nil || len(stopped) == 0 {
		return err
	}
	ids := make([]string, len(stopped))
	for i, s := range stopped {
		ids[i] = s.ID
	}
	return c.circlesNoMore(store.Eq("thread_id", run.ThreadID), store.In("entity_id", ids))
}

// tellCircles tells the person run was for that its line goes in circles
// and that it waits for them.
func (c *cx) tellCircles(run core.Run) error {
	t, err := c.work(run.ThreadID)
	if err != nil {
		return err
	}
	// It is the stopped agent's, whoever's words asked for the run, and
	// comes beside what else the change tells them of the thread.
	key := noteKey(run.AskedBy, core.Notification{ThreadID: run.ThreadID})
	told := c.notified[key]
	delete(c.notified, key)
	err = c.asAgent(run.AgentID, func() error {
		return c.notifyTask(run.AskedBy, core.NoteCircles, t, about{entity: "run", id: run.ID})
	})
	c.notified[key] = told
	return err
}

// asAgent runs fn with the agent as the actor its events name.
func (c *cx) asAgent(agentID string, fn func() error) error {
	was := c.actor
	defer func() { c.actor = was }()
	if err := c.as(agentID); err != nil {
		return err
	}
	return fn()
}

// personGoesOn is lineGoesOn as the person says so: for what was asked for
// them, and where their credential reaches. What is another's keeps waiting
// for that person.
func (c *cx) personGoesOn(root string) error {
	return c.lineGoesOn(root, func(run core.Run) bool {
		held := len(c.scope.Projects) > 0 && (run.ProjectID == "" || c.mayWriteIn(run.ProjectID) != nil)
		return run.AskedBy == c.actor.UserID && !held
	})
}

// lineGoesOn starts what waits in the line of root, which went in circles
// and does no more, in each conversation it was stopped in that may says.
func (c *cx) lineGoesOn(root string, may func(core.Run) bool) error {
	was := c.goesOn
	c.goesOn = root
	defer func() { c.goesOn = was }()
	var stopped []core.Run
	if err := c.tx.List(c.ctx, &stopped, store.Q{Where: []store.Cond{store.Eq("root", root), store.Eq("reason", core.RunCircles)}, Order: "requested_at,id"}); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, run := range stopped {
		if seen[run.SessionID] || !may(run) {
			continue
		}
		if by, err := c.reads().stoppedInCircles(run.SessionID, root); err != nil {
			return err
		} else if by != run.ID {
			continue // it went on already
		}
		seen[run.SessionID] = true
		// Work cut short waits for its person, with what else waits there.
		if ended, err := c.reads().lastEnded(run.SessionID); err != nil {
			return err
		} else if cutShort(ended) {
			continue
		}
		if err := c.asEngine(func() error {
			return c.asAgent(run.AgentID, func() error { return c.reconsider(run.SessionID) })
		}); err != nil {
			return err
		}
	}
	return nil
}
