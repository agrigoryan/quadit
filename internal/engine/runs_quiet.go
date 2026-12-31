// An agent that went quiet and did not answer when asked to look at what it
// waits for (internal/runner/quiet.go): the run says since when, and its
// person is told, until the agent is heard from or the run ends.

package engine

import (
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
)

// Quiet keeps since when the run's agent is quiet, 0 for no more
// (seam.Engine).
func (r *Runner) Quiet(ref seam.ClaimRef, since int64) error {
	return r.onClaim(ref, "run.quiet", func(c *cx, run *core.Run) error {
		if run.State != core.RunRunning {
			return claimLost()
		}
		if since != 0 && run.StopRequestedAt != 0 || since == run.QuietSince {
			return nil
		}
		was := run.QuietSince
		p := newPatch()
		if p.put("quiet_since", was, since); since == 0 {
			p.set["quiet_since"] = nil
		}
		if moved, err := c.move(run, []string{core.RunRunning}, p); err != nil || !moved {
			return err
		}
		switch {
		case since == 0:
			return c.quietNoMore(*run)
		case was != 0:
			return nil // told already
		}
		var asker core.Member
		if there, err := store.Find(c.ctx, c.tx, &asker, store.Eq("user_id", run.AskedBy)); err != nil || !there {
			return err
		}
		t, err := c.work(run.ThreadID)
		if err != nil {
			return err
		}
		return c.notifyTask(run.AskedBy, core.NoteQuiet, t, about{entity: "run", id: run.ID})
	})
}

// quietNoMore takes out of the inbox what said that run's agent is quiet.
func (c *cx) quietNoMore(run core.Run) error {
	said := []store.Cond{store.Eq("type", core.NoteQuiet), store.Eq("thread_id", run.ThreadID), store.Eq("entity_id", run.ID), store.Null("archived_at")}
	return c.markInbox(run.AskedBy, said, map[string]any{"archived_at": c.at, "read_at": c.at})
}
