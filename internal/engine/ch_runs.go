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
	ID    string `json:"id" quadit:"required"` // the run
	Force bool   `json:"force,omitempty"`      // kill its program at once instead of asking it to stop
}

// runStop stops a run, by a person who may write its task; an agent stops
// none. It records who and when, and revokes the run's token at once. A
// run not yet under way (requested or claimed) ends stopped right there;
// a running one ends when its computer says so (it hears of the stop by
// watching the run), or by the server's clock when its claim lapses. What
// the run's person had queued on the conversation is settled with it: a
// Stop is not undone by words already sent; what they say next starts a
// new run.
//
// Force asks the program killed at once, not stopped in order, whether
// or not a stop was asked before: the run is marked forced, its computer
// hears it, and when the computer has not ended the run within forceWithin
// the server's clock ends it stopped, the stop not confirmed. A force of a
// run no computer took yet is a plain stop: there is nothing to kill.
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
	return c.stopRun(run, a.Force)
}

// stopRun stops an open run in the actor's name: one not running yet ends
// stopped, with what its person had pending; one running is asked to stop
// (its computer stops the program and ends it, or the clock does) and its
// token stops working at once. With force (runStop) a claimed or running
// run is marked forced too, one asked to stop already included; asking
// again does nothing.
func (c *cx) stopRun(run core.Run, force bool) error {
	switch {
	case !run.Open():
		return nil
	case run.StopRequestedAt != 0:
		if !force || run.Forced {
			return nil
		}
		p := newPatch()
		p.put("forced", false, true)
		p.set["forced_at"] = c.at
		if moved, err := c.move(&run, []string{core.RunRunning}, p); err != nil || moved {
			return err
		}
		return conflictErr("the run moved on as it was being stopped; try again")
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
		e := ending{state: core.RunStopped, stoppedBy: c.actor.UserID, forced: force && run.State == core.RunClaimed}
		if ended, err := c.end(&run, []string{run.State}, e); err != nil || ended {
			return err
		}
		return conflictErr("the run moved on as it was being stopped; try again")
	}
	p := newPatch()
	p.put("stop_requested_at", int64(0), c.at)
	p.put("stop_requested_by", "", c.actor.UserID)
	if force {
		p.put("forced", false, true)
		p.set["forced_at"] = c.at
	}
	moved, err := c.move(&run, []string{core.RunRunning}, p)
	if err != nil {
		return err
	}
	if !moved {
		return conflictErr("the run moved on as it was being stopped; try again")
	}
	return c.revokeRunToken(run.ID)
}
