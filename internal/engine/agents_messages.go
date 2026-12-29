// What an agent hears while it works (the seam's Give and Taken): the
// messages its run's person wrote since the grant. The rest of what waits
// for the agent keeps to the wake rule and the next run: what an agent
// asked (its caps count runs), what another person wrote (a run is for
// one), and the outcomes of tasks handed off.

package engine

import (
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
)

// Give hands a run under way what its person wrote and nothing carries yet
// (seam.Engine): marked given, in the same write, so no round hands it to
// the run again. What a stop asked already settled or left to the next run
// is not given.
func (r *Runner) Give(ref seam.ClaimRef) ([]seam.Item, error) {
	var given []seam.Item
	err := r.onClaim(ref, "run.give", func(c *cx, run *core.Run) error {
		given = nil
		if run.State != core.RunRunning || run.StopRequestedAt != 0 {
			return claimLost()
		}
		waiting, err := c.heardNow(*run)
		if err != nil || len(waiting) == 0 {
			return err
		}
		t, err := c.work(run.ThreadID)
		if err != nil {
			return err
		}
		items, err := c.claimItems(waiting, t.Key, &core.Run{}) // none is a retry's cause
		if err != nil {
			return err
		}
		// The oldest first, as many as fit; the others go in the next.
		n, size := 0, 0
		for n < len(items) && n < claimItemsMost {
			if size += jsonSize(items[n]); n > 0 && size > claimBytesMost {
				break
			}
			n++
		}
		ids := make([]string, n)
		for i := range ids {
			ids[i] = waiting[i].ID
		}
		if _, err := store.UpdateIn(c.ctx, c.tx, "notifications", map[string]any{"given_at": c.at}, "id", ids, store.Null("run_id")); err != nil {
			return err
		}
		given, err = wireItems(items[:n])
		return err
	})
	if err != nil {
		return nil, err
	}
	return given, nil
}

// heardNow are the items a run under way may be given: pending, of its
// person and by a person, not given before, and still asking.
func (c *cx) heardNow(run core.Run) ([]core.Notification, error) {
	var conv core.AgentSession
	if err := c.tx.Get(c.ctx, &conv, store.Eq("id", run.SessionID)); err != nil {
		return nil, err
	}
	items, err := pending(c, conv, run.AskedBy)
	if err != nil {
		return nil, err
	}
	var actors []string
	for _, n := range items {
		actors = append(actors, n.ActorID)
	}
	agents, err := store.ListIn[core.Member](c.ctx, c.tx, "user_id", actors, store.Eq("kind", core.KindAgent))
	if err != nil {
		return nil, err
	}
	items = slices.DeleteFunc(items, func(n core.Notification) bool {
		return n.GivenAt != 0 || n.Type == core.NoteHandoff ||
			slices.ContainsFunc(agents, func(m core.Member) bool { return m.UserID == n.ActorID })
	})
	t, err := c.work(run.ThreadID)
	if err != nil {
		return nil, err
	}
	return c.reads().stillAsking(items, t, run.ProjectID)
}

// Taken makes items given to a run under way the run's: its program took
// them (seam.Engine). One settled meanwhile (a stop) stays where it is.
func (r *Runner) Taken(ref seam.ClaimRef, items []string) error {
	return r.onClaim(ref, "run.taken", func(c *cx, run *core.Run) error {
		if run.State != core.RunRunning {
			return claimLost()
		}
		n, err := store.UpdateIn(c.ctx, c.tx, "notifications", map[string]any{"run_id": run.ID}, "id", items, store.Null("run_id"),
			store.NotNull("given_at"), store.Eq("user_id", run.AgentID), store.Eq("thread_id", run.ThreadID))
		if err != nil || n == 0 {
			return err
		}
		p := newPatch()
		p.put("heard_at", run.HeardAt, c.at)
		_, err = c.move(run, []string{core.RunRunning}, p)
		return err
	})
}
