// What an agent hears while it works (the seam's Give and Taken): the
// messages its run's person wrote since the grant. The rest of what waits
// for the agent keeps to the wake rule and the next run: what an agent
// asked (its caps count runs), what another person wrote (a run is for
// one), what a schedule posted (its person may not be there), and the
// outcomes of tasks handed off.

package engine

import (
	"context"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
)

// Give hands a run under way what its person wrote and nothing carries yet
// (seam.Engine): marked given, in the same write, so no round hands it to
// the run again. Once a stop was asked it is given nothing: what waits is
// the next run's.
func (r *Runner) Give(ref seam.ClaimRef) ([]seam.Item, error) {
	var given []seam.Item
	err := r.onClaim(ref, "run.give", func(c *cx, run *core.Run) error {
		given = nil
		if run.State != core.RunRunning || run.StopRequestedAt != 0 {
			return claimLost()
		}
		waiting, err := c.reads().heardNow(*run)
		if err != nil || len(waiting) == 0 {
			return err
		}
		t, err := c.work(run.ThreadID)
		if err != nil {
			return err
		}
		items, err := c.claimItems(waiting, t, &core.Run{}) // none is a retry's cause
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
// person and by a person, not given before, and still asking. It decides
// both for the holder's scan (Pending) and for what Give hands over.
func (r runReads) heardNow(run core.Run) ([]core.Notification, error) {
	var conv core.AgentSession
	if err := r.db.Get(r.ctx, &conv, store.Eq("id", run.SessionID)); err != nil {
		return nil, err
	}
	items, err := r.pending(conv, run.AskedBy)
	if err != nil {
		return nil, err
	}
	unsaid, err := r.unsaid(items)
	if err != nil {
		return nil, err
	}
	items = slices.DeleteFunc(items, func(n core.Notification) bool { return n.GivenAt != 0 || !hears(run, n, unsaid) })
	if len(items) == 0 {
		return nil, nil
	}
	t, there, err := WorkOf(r.ctx, r.db, run.ThreadID)
	if err != nil || !there {
		return nil, err
	}
	return r.stillAsking(items, t, run.ProjectID)
}

// hears is whether a run under way is given n, unless it was already;
// unsaid are the items no person said (runReads.unsaid).
func hears(run core.Run, n core.Notification, unsaid map[string]bool) bool {
	return run.StopRequestedAt == 0 && n.AskedBy == run.AskedBy && !unsaid[n.ID]
}

// unsaid are, by id, the items that are no person's own words of the
// moment: an agent's, the news of a task handed off, and what a schedule
// posted, whose person may not be there.
func (r runReads) unsaid(items []core.Notification) (map[string]bool, error) {
	var actors, messages []string
	for _, n := range items {
		actors = append(actors, n.ActorID)
		if n.EntityType == "message" {
			messages = append(messages, n.EntityID)
		}
	}
	agents, err := store.ListIn[core.Member](r.ctx, r.db, "user_id", actors, store.Eq("kind", core.KindAgent))
	if err != nil {
		return nil, err
	}
	scheduled, err := store.ListIn[core.Message](r.ctx, r.db, "id", messages, store.NotNull("schedule_id"))
	if err != nil {
		return nil, err
	}
	not := map[string]bool{} // agents and messages, by id
	for _, m := range agents {
		not[m.UserID] = true
	}
	for _, m := range scheduled {
		not[m.ID] = true
	}
	out := map[string]bool{}
	for _, n := range items {
		out[n.ID] = n.Type == core.NoteHandoff || not[n.ActorID] || not[n.EntityID]
	}
	return out, nil
}

// Ask is how far a message that asks an agent got with it.
type Ask struct {
	Agent string // the agent's user id
	State string
}

// The states of an Ask.
const (
	AskWaiting  = "waiting"  // no run took it: the one at work is given it, or the next starts with it
	AskNextRun  = "next_run" // the run at work is not given it: it waits for the one after
	AskReceived = "received" // the run at work was given it as it worked, and its program took it
)

// AsksOf says how far each message on task t got with each agent it asks,
// by message id, oldest item first; a message whose run has ended, or that
// a run began with, asks nothing more.
func AsksOf(ctx context.Context, db store.DB, t Work, now int64) (map[string][]Ask, error) {
	r := runReads{ctx: ctx, db: db, at: now}
	items, err := r.waiting(t, store.Eq("thread_id", t.ThreadID))
	if err != nil {
		return nil, err
	}
	unsaid, err := r.unsaid(items)
	if err != nil {
		return nil, err
	}
	working, err := r.working(t)
	if err != nil {
		return nil, err
	}
	at := map[string]core.Run{} // the run each agent works in
	var ids []string
	for _, run := range working {
		at[run.AgentID] = run
		ids = append(ids, run.ID)
	}
	out := map[string][]Ask{}
	add := func(n core.Notification, state string) {
		if !slices.ContainsFunc(out[n.EntityID], func(a Ask) bool { return a.Agent == n.UserID }) {
			out[n.EntityID] = append(out[n.EntityID], Ask{Agent: n.UserID, State: state})
		}
	}
	for _, n := range items {
		state := AskWaiting
		if run, works := at[n.UserID]; works && n.RunID == "" && (!hears(run, n, unsaid) || n.GivenAt != 0 && n.GivenAt < run.ClaimedAt) {
			state = AskNextRun
		}
		add(n, state)
	}
	taken, err := store.ListIn[core.Notification](ctx, db, "run_id", ids, store.Eq("entity_type", "message"), store.NotNull("given_at"))
	if err != nil {
		return nil, err
	}
	messages := make([]string, len(taken))
	for i, n := range taken {
		messages[i] = n.EntityID
	}
	edited, err := store.ListIn[core.Message](ctx, db, "id", messages, store.NotNull("edited_at"))
	if err != nil {
		return nil, err
	}
	editedAt := map[string]int64{}
	for _, m := range edited {
		editedAt[m.ID] = m.EditedAt
	}
	for _, n := range taken {
		// Not one an earlier run was given, that this one began with; nor one
		// that says something else since, which this one never got.
		if n.GivenAt >= at[n.UserID].ClaimedAt && n.GivenAt >= editedAt[n.EntityID] {
			add(n, AskReceived)
		}
	}
	return out, nil
}

// working are the runs at work on t.
func (r runReads) working(t Work) ([]core.Run, error) {
	var runs []core.Run
	err := r.db.List(r.ctx, &runs, store.Where(store.Eq("thread_id", t.ThreadID), store.In("state", []string{core.RunClaimed, core.RunRunning})))
	return runs, err
}

// Taken makes items given to a run under way the run's: its program took
// them (seam.Engine). One settled meanwhile (a stop) stays where it is.
func (r *Runner) Taken(ref seam.ClaimRef, items []string) error {
	return r.onClaim(ref, "run.taken", func(c *cx, run *core.Run) error {
		if run.State != core.RunRunning {
			return claimLost()
		}
		taken, err := store.ListIn[core.Notification](c.ctx, c.tx, "id", items, store.Null("run_id"),
			store.NotNull("given_at"), store.Eq("user_id", run.AgentID), store.Eq("thread_id", run.ThreadID))
		if err != nil || len(taken) == 0 {
			return err
		}
		heard, ids := run.HeardAt, []string{}
		for _, n := range taken {
			heard, ids = max(heard, n.CreatedAt), append(ids, n.ID)
		}
		if _, err := store.UpdateIn(c.ctx, c.tx, "notifications", map[string]any{"run_id": run.ID}, "id", ids); err != nil {
			return err
		}
		// Its person's own words (heardNow): the line goes in no circles.
		if _, err := c.tx.Update(c.ctx, "runs", map[string]any{"moved": true}, store.Eq("id", run.ID)); err != nil {
			return err
		}
		p := newPatch()
		p.put("heard_at", run.HeardAt, heard)
		_, err = c.move(run, []string{core.RunRunning}, p)
		return err
	})
}
