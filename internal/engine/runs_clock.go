// The server's clock on runs, and a computer removed. Every server runs
// the clock; each step is one conditional write, so two servers doing the
// same step do no harm: the second finds the run moved and writes nothing.

package engine

import (
	"context"
	"slices"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// ExpireRuns does what the clock does to runs at now:
//
//   - a claimed run whose claim lapsed goes back to requested, its claim
//     cleared and its token revoked, one attempt more; after attemptsMost
//     it failed, start_failed;
//   - a claimed run whose program has not taken the prompt acceptWithin
//     after the claim is taken as a lapsed claim, however it was renewed;
//   - a running run asked to stop whose claim lapsed, or whose computer
//     has not said it stopped stopWithin after the ask, is stopped;
//   - a running run whose claim lapsed more than staleRunning ago failed,
//     interrupted: what it carried stays with it, nothing is replayed. In
//     that wait no report of it is taken (held): the wait only keeps the
//     conversation from starting another run while the program may still
//     be at work in the folder of a computer asleep, which drops the run
//     once it wakes and hears its claim is lost;
//   - an open run whose person, or whose agent, is no longer a current
//     member failed, interrupted.
func (e *Engine) ExpireRuns(ctx context.Context) error {
	now := e.now().UnixMilli()
	var lapsed, unaccepted, unstopped []core.Run
	if err := e.st.List(ctx, &lapsed, store.Where(store.In("state", []string{core.RunClaimed, core.RunRunning}), store.Lt("claimed_until", now))); err != nil {
		return err
	}
	if err := e.st.List(ctx, &unaccepted, store.Where(store.Eq("state", core.RunClaimed), store.Lt("claimed_at", now-acceptWithin.Milliseconds()))); err != nil {
		return err
	}
	if err := e.st.List(ctx, &unstopped, store.Where(store.Eq("state", core.RunRunning), store.Lt("stop_requested_at", now-stopWithin.Milliseconds()))); err != nil {
		return err
	}
	lapsed = append(append(lapsed, unaccepted...), unstopped...)
	var open []core.Run
	if err := e.st.List(ctx, &open, store.Where(store.In("state", core.OpenRunStates))); err != nil {
		return err
	}
	gone, err := e.goneFrom(ctx, open)
	if err != nil {
		return err
	}
	for _, run := range append(lapsed, gone...) {
		err := e.runWrite(ctx, run.WorkspaceID, "run.expire", func(c *cx) error {
			if err := c.as(run.AgentID); err != nil {
				return err
			}
			return c.expire(run, slices.ContainsFunc(gone, func(g core.Run) bool { return g.ID == run.ID }))
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// goneFrom keeps, of the open runs, those whose person or agent is no
// longer a current member.
func (e *Engine) goneFrom(ctx context.Context, open []core.Run) ([]core.Run, error) {
	var people []string
	for _, run := range open {
		people = append(people, run.AskedBy, run.AgentID)
	}
	slices.Sort(people)
	people = slices.Compact(people)
	current, err := runReads{ctx: ctx, db: e.st}.currentMembers(people)
	if err != nil {
		return nil, err
	}
	var gone []core.Run
	for _, run := range open {
		if !current[run.AskedBy] || !current[run.AgentID] {
			gone = append(gone, run)
		}
	}
	return gone, nil
}

// expire does the clock's step for one run, read again inside the write:
// gone says its person or agent is no longer a current member.
func (c *cx) expire(seen core.Run, gone bool) error {
	var run core.Run
	if there, err := store.Find(c.ctx, c.tx, &run, store.Eq("id", seen.ID)); err != nil || !there || !run.Open() {
		return err
	}
	// A claim whose program has not taken the prompt acceptWithin after it
	// was made lapses, however it was renewed.
	lapsed := run.ClaimedUntil != 0 && run.ClaimedUntil < c.at ||
		run.State == core.RunClaimed && run.ClaimedAt < c.at-acceptWithin.Milliseconds()
	unstopped := run.StopRequestedAt != 0 && run.StopRequestedAt < c.at-stopWithin.Milliseconds()
	switch {
	case gone:
		_, err := c.end(&run, []string{run.State}, ending{state: core.RunFailed, reason: core.RunInterrupted})
		return err
	case run.State == core.RunClaimed && lapsed && run.Attempt >= attemptsMost:
		_, err := c.end(&run, []string{core.RunClaimed}, ending{state: core.RunFailed, reason: core.RunStartFailed})
		return err
	case run.State == core.RunClaimed && lapsed:
		return c.unclaim(&run, run.Attempt+1)
	case run.State == core.RunRunning && (lapsed || unstopped) && run.StopRequestedAt != 0:
		_, err := c.end(&run, []string{core.RunRunning}, ending{state: core.RunStopped})
		return err
	case run.State == core.RunRunning && run.ClaimedUntil < c.at-staleRunning.Milliseconds():
		_, err := c.end(&run, []string{core.RunRunning}, ending{state: core.RunFailed, reason: core.RunInterrupted})
		return err
	}
	return nil
}

// unclaim puts a claimed run back to requested, at attempt: its claim
// cleared, its token revoked. What its claim fixed stays with it.
func (c *cx) unclaim(run *core.Run, attempt int) error {
	p := newPatch()
	p.put("state", run.State, core.RunRequested)
	p.putRef("runner_id", run.RunnerID, "")
	p.set["account_id"], p.set["claim_id"], p.set["claimed_until"] = nil, nil, nil
	p.put("machine_name", run.MachineName, "")
	p.put("folder_label", run.FolderLabel, "")
	if attempt != run.Attempt {
		p.put("attempt", run.Attempt, attempt)
	}
	moved, err := c.move(run, []string{core.RunClaimed}, p)
	if err != nil || !moved {
		return err
	}
	return c.revokeRunToken(run.ID)
}

// EndComputerRuns ends the open runs of a computer being removed, at now,
// in the write (tx) that removes it (see endComputerRuns). Whoever commits
// tx tells the hub, for those who wait on the feed or for a run.
func EndComputerRuns(ctx context.Context, tx store.Tx, workspaceID, runnerID string, now time.Time) error {
	return engineCx(ctx, tx, workspaceID, "run.expire", now).endComputerRuns(runnerID)
}

// endComputerRuns ends the open runs of a computer being removed, as the
// engine in the name of each run's agent: one claimed goes back to
// requested, for another computer (its attempt not counted: it did not
// fail); one running failed, interrupted. It is the one place that does,
// for a computer its owner removes and for the computers of a member
// removed (removeComputersOf).
func (c *cx) endComputerRuns(runnerID string) error {
	var open []core.Run
	if err := c.tx.List(c.ctx, &open, store.Where(store.Eq("runner_id", runnerID), store.In("state", []string{core.RunClaimed, core.RunRunning}))); err != nil {
		return err
	}
	actor, system := c.actor, c.system
	defer func() { c.actor, c.system = actor, system }()
	c.system = true
	for _, run := range open {
		if err := c.as(run.AgentID); err != nil {
			return err
		}
		if run.State == core.RunClaimed {
			if err := c.unclaim(&run, run.Attempt); err != nil {
				return err
			}
			continue
		}
		if _, err := c.end(&run, []string{core.RunRunning}, ending{state: core.RunFailed, reason: core.RunInterrupted}); err != nil {
			return err
		}
	}
	return nil
}
