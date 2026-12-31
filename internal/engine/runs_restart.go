// Work cut short as Quadit stopped under it (it was quit, updated, its
// machine restarted, or it crashed) and what comes of it: it goes on by
// itself once Quadit runs again, or it waits for its person, who is told,
// and who says Continue (run.retry). Either way it goes on in the session
// it was in, or afresh when that can no longer be resumed (goOnWith).

package engine

import (
	"context"
	"slices"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// Work that goes on by itself and is cut short again may be what stops
// Quadit, or meet a machine that keeps failing: it goes on again only when
// it had restartWorked to work in, and at most restartsMost times in a
// row. Past either it waits for its person, so that a loop never uses up a
// plan.
const (
	restartWorked = 5 * time.Minute
	restartsMost  = 5
)

// goesOnByItself says whether run, cut short at cutAt as Quadit stopped
// under it, goes on without its person: never what a person asked to stop,
// always what was not launched yet, which only starts later, and else
// while an install admin has it so (AgentSettings.ContinueInterrupted).
func goesOnByItself(run core.Run, settings core.AgentSettings, cutAt int64) bool {
	switch {
	case run.StopRequestedAt != 0:
		return false
	case run.LaunchedAt == 0:
		return true
	case !settings.ContinueInterrupted:
		return false
	case run.Restarts == 0:
		return true
	}
	worked := run.AcceptedAt != 0 && cutAt-run.AcceptedAt >= restartWorked.Milliseconds()
	return worked && run.Restarts < restartsMost
}

// agentSettings are the install's; zero when never set.
func (r runReads) agentSettings() (core.AgentSettings, error) {
	var s core.AgentSettings
	_, err := store.Find(r.ctx, r.db, &s, store.Eq("id", 1))
	return s, err
}

// lastSign is when run, whose end nobody saw, last gave a sign of life:
// its last transcript write, or the last step of its claim.
func (r runReads) lastSign(run core.Run) (int64, error) {
	var tr core.RunTranscript
	if _, err := store.Find(r.ctx, r.db, &tr, store.Eq("run_id", run.ID)); err != nil {
		return 0, err
	}
	return max(tr.UpdatedAt, run.AcceptedAt, run.LaunchedAt, run.ClaimedAt), nil
}

// goOnWith opens the run that goes on with the work of run, which ended
// before it was done, of conversation conv: by itself (restarts, how many
// times in a row now) or for a limit that lifts or a person's Continue (0).
//
// What the program took is not asked again: the next run continues this
// one, in its session. A continuation cut before its program took the
// prompt leaves the run it was to continue, and the next continues that.
// Any other asks for the first time what this one was to. What the program
// never took is let go first, for the next to carry.
func (c *cx) goOnWith(conv core.AgentSession, run core.Run, byAgent bool, restarts int) (core.Run, error) {
	next := c.newRun(conv, run.ProjectID, run.AskedBy, rootOf(run), byAgent, 0, run.CauseType, verdict{})
	next.Restarts = restarts
	next.ContinuesRun = run.ID
	if run.AcceptedAt == 0 {
		next.ContinuesRun = run.ContinuesRun
		if _, err := c.tx.Update(c.ctx, "notifications", map[string]any{"run_id": nil}, store.Eq("run_id", run.ID)); err != nil {
			return next, err
		}
	}
	if next.ContinuesRun == "" {
		next.CauseSeq, next.RetryOf = run.CauseSeq, run.RetryOf
		return next, c.openRun(next)
	}
	next.Line = core.LineOf(run)
	return next, c.openContinuation(conv, next)
}

// cutShort says whether run ended because Quadit, or its hold of the work,
// stopped under it, with no one asking it to: what it was asked still
// waits for an answer.
func cutShort(run core.Run) bool {
	return run.State == core.RunFailed && run.Reason == core.RunInterrupted && run.StopRequestedAt == 0
}

// tellInterrupted tells the person run was for that it was cut short and
// waits for them, when they may say Continue (retryWhy).
func (c *cx) tellInterrupted(run core.Run) error {
	if !cutShort(run) {
		return nil
	}
	var asker core.Member
	if found, err := store.Find(c.ctx, c.tx, &asker, store.Eq("user_id", run.AskedBy)); err != nil || !found {
		return err
	}
	if why, _, err := c.reads().retryWhy(run, asker); err != nil || why != "" {
		return err
	}
	t, err := c.work(run.ThreadID)
	if err != nil {
		return err
	}
	// One item each: a restart may cut several agents short on one task.
	delete(c.notified, noteKey(run.AskedBy, core.Notification{ThreadID: run.ThreadID}))
	return c.notifyTask(run.AskedBy, core.NoteInterrupted, t, about{entity: "run", id: run.ID})
}

// waitsNoMore takes out of the inbox what said that work on thread was cut
// short and waits: that of agentID, as a run of it opens (the work went on,
// or something new was asked of it), or of every agent (""), as a chat is
// answered by another or starts afresh, with what said that it stopped in
// circles.
func (c *cx) waitsNoMore(thread core.ThreadID, agentID string) error {
	on := []store.Cond{store.Eq("thread_id", thread)}
	if agentID == "" {
		if err := c.circlesNoMore(on...); err != nil {
			return err
		}
	} else {
		on = append(on, store.Eq("actor_id", agentID))
	}
	return c.saidNoMore(core.NoteInterrupted, on...)
}

// circlesNoMore takes out of the inbox what said that work stopped in
// circles, of the items where says.
func (c *cx) circlesNoMore(where ...store.Cond) error {
	return c.saidNoMore(core.NoteCircles, where...)
}

// saidNoMore archives the items of type typ where says, whoever's they are.
func (c *cx) saidNoMore(typ string, where ...store.Cond) error {
	said := append(slices.Clip(where), store.Eq("type", typ), store.Null("archived_at"))
	var rows []core.Notification
	if err := c.tx.List(c.ctx, &rows, store.Where(said...)); err != nil {
		return err
	}
	for _, n := range rows {
		if err := c.markInbox(n.UserID, append(slices.Clone(said), store.Eq("id", n.ID)), map[string]any{"archived_at": c.at, "read_at": c.at}); err != nil {
			return err
		}
	}
	return nil
}

// ifCut counts, of the open runs of binding, those that would go on by
// themselves if Quadit stopped at now, and those that would wait for their
// person. One a person asked to stop does neither.
func ifCut(ctx context.Context, db store.DB, binding, now int64) (goOn, wait int, err error) {
	r := runReads{ctx: ctx, db: db, at: now}
	settings, err := r.agentSettings()
	if err != nil {
		return 0, 0, err
	}
	var open []core.RunHead
	if err := db.List(ctx, &open, store.Where(store.Eq("binding", binding), store.Null("reaped_at"),
		store.Null("stop_requested_at"), store.In("state", []string{core.RunClaimed, core.RunRunning}))); err != nil {
		return 0, 0, err
	}
	for _, h := range open {
		if goesOnByItself(h.Run(), settings, now) {
			goOn++
		} else {
			wait++
		}
	}
	return goOn, wait, nil
}
