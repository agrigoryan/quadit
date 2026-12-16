// run.stop: a person stops an agent's run.

package engine

import (
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

func init() {
	register("run.stop", core.RoleMember, runStop)
}

type runStopArgs struct {
	ID string `json:"id" quadit:"required"` // the run
}

// runStop stops a run, by a person who may write its task; an agent stops
// none. It records who and when, and revokes the run's token at once. A
// run not yet under way (requested or claimed) ends stopped right there;
// a running one ends when its computer says so (it hears of the stop by
// watching the run), or by the server's clock when its claim lapses. What
// the run's person had queued on the conversation is settled with it: a
// Stop is not undone by words already sent; what they say next starts a
// new run.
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
	return c.stopRun(run)
}

// stopRun stops an open run in the actor's name: one not running yet ends
// stopped, with what its person had pending; one running is asked to stop
// (its computer stops the program and ends it, or the clock does) and its
// token stops working at once.
func (c *cx) stopRun(run core.Run) error {
	if !run.Open() || run.StopRequestedAt != 0 {
		return nil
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
		if ended, err := c.end(&run, []string{run.State}, ending{state: core.RunStopped, stoppedBy: c.actor.UserID}); err != nil || ended {
			return err
		}
		return conflictErr("the run moved on as it was being stopped; try again")
	}
	p := newPatch()
	p.put("stop_requested_at", int64(0), c.at)
	p.put("stop_requested_by", "", c.actor.UserID)
	moved, err := c.move(&run, []string{core.RunRunning}, p)
	if err != nil {
		return err
	}
	if !moved {
		return conflictErr("the run moved on as it was being stopped; try again")
	}
	return c.revokeRunToken(run.ID)
}
