// The server's clock on runs, and a computer removed. Every server runs
// the clock; each step is one conditional write, so two servers doing the
// same step do no harm: the second finds the run moved and writes nothing.

package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// ExpireRuns does what the clock does to runs at now, workspace by
// workspace (a deleted one is skipped; one that fails is reported and the
// others are done all the same):
//
//   - a running run asked to stop is left to its computer's word for
//     stopWithin (forceWithin once a person asked it killed), whatever
//     else no longer stands; past it, or its claim lapsed, it is stopped,
//     its stop not confirmed;
//   - an open run that may no longer go on (goOn: its task, project or
//     workspace gone, its person or agent no longer standing there) failed,
//     interrupted, or when it was not claimed, is not started, no longer
//     asked;
//   - a requested run whose items, or its line's for a continuation, no
//     longer ask anything (its task closed, trashed or given to another,
//     its question answered) is not started, no longer asked;
//   - a claimed run whose claim lapsed goes back to requested, its claim
//     cleared and its token revoked, one attempt more; after attemptsMost
//     it failed, start_failed. One whose program has not taken the prompt
//     acceptWithin after the claim is taken as lapsed, however renewed;
//   - a running run whose claim lapsed more than staleRunning ago failed,
//     interrupted: what it carried stays with it, nothing is replayed. In
//     that wait no report of it is taken (held): the wait only keeps the
//     conversation from starting another run while the program may still
//     be at work in the folder of a computer asleep, which drops the run
//     once it wakes and hears its claim is lost;
//   - a chat's outcomes held pending (a cap reached, its person not a
//     current member) start their run once that no longer holds
//     (reconsiderOutcomes).
//
// What a run needs is read first, and only a run that needs a step is
// written, read again inside its write.
func (e *Engine) ExpireRuns(ctx context.Context) error {
	var wss []core.Workspace
	if err := e.st.List(ctx, &wss, store.Where(store.Live)); err != nil {
		return err
	}
	var failed []error
	for _, ws := range wss {
		if err := e.expireRunsOf(ctx, ws.ID); err != nil {
			failed = append(failed, fmt.Errorf("the clock on the runs of %s: %w", ws.Slug, err))
		}
		if err := e.reconsiderOutcomes(ctx, ws.ID); err != nil {
			failed = append(failed, fmt.Errorf("the clock on the held outcomes of %s: %w", ws.Slug, err))
		}
	}
	return errors.Join(failed...)
}

// expireRunsOf is the clock's round on one workspace's open runs, a batch
// of clockBatch at a time in the order they were made: each batch's heads
// read in one scan, what decides their steps in a few reads for all of
// them (clockSteps), and each run that needs a step read again inside its
// write. A batch that cannot be read, or a step that fails, keeps no other
// from its steps: the errors are given back together.
func (e *Engine) expireRunsOf(ctx context.Context, workspaceID string) error {
	db := e.st.In(workspaceID)
	var failed []error
	for after := ""; ; {
		where := []store.Cond{store.In("state", core.OpenRunStates)}
		if after != "" {
			where = append(where, store.Gt("id", after))
		}
		var heads []core.RunHead
		if err := db.List(ctx, &heads, store.Q{Where: where, Order: "id", Limit: clockBatch}); err != nil {
			return errors.Join(append(failed, err)...)
		}
		if len(heads) == 0 {
			return errors.Join(failed...)
		}
		after = heads[len(heads)-1].ID
		failed = append(failed, e.expireBatch(ctx, workspaceID, heads)...)
		if len(heads) < clockBatch {
			return errors.Join(failed...)
		}
	}
}

// clockBatch is how many open runs the clock looks at together.
const clockBatch = 500

// expireBatch takes the clock's steps on one batch of open runs, and says
// what failed.
func (e *Engine) expireBatch(ctx context.Context, workspaceID string, heads []core.RunHead) []error {
	open := make([]core.Run, len(heads))
	for i, h := range heads {
		open[i] = h.Run()
	}
	steps, err := runReads{ctx: ctx, db: e.st.In(workspaceID), at: e.now().UnixMilli()}.clockSteps(open)
	if err != nil {
		return []error{err}
	}
	var failed []error
	for _, run := range open {
		if steps[run.ID] == stepNone {
			continue
		}
		err = e.runWrite(ctx, workspaceID, "run.expire", func(c *cx) error {
			if err := c.as(run.AgentID); err != nil {
				return err
			}
			return c.expire(run.ID)
		})
		if err != nil {
			failed = append(failed, err)
		}
	}
	return failed
}

// The steps the clock takes on a run (clockStep).
const (
	stepNone = iota
	stepEndGone
	stepNoLongerAsked
	stepStartFailed
	stepUnclaim
	stepStop
	stepInterrupt
	stepBegunLapsed
)

// begunLapsed is the summary of a claimed run whose claim lapsed after it
// made changes: its program had begun, so it is not asked again.
const begunLapsed = "Its program had begun to work (it made changes with the run's token) when its computer stopped renewing the claim, so the run is not asked again: see what it did before asking again."

// begunRemoved is begunLapsed for a claimed run whose computer was removed.
const begunRemoved = "Its program had begun to work (it made changes with the run's token) when its computer was removed, so the run is not asked again: see what it did before asking again."

// clockStep is the step the clock takes on run now, read as stored.
func (r runReads) clockStep(run core.Run) (int, error) {
	steps, err := r.clockSteps([]core.Run{run})
	return steps[run.ID], err
}

// clockSteps is the step the clock takes on each of runs now, by run, read
// as stored in a few reads for all of them.
func (r runReads) clockSteps(runs []core.Run) (map[string]int, error) {
	out := map[string]int{}
	st, err := r.readStanding(runs)
	if err != nil {
		return nil, err
	}
	var requested []core.Run
	for _, run := range runs {
		if run.State == core.RunRequested {
			requested = append(requested, run)
		}
	}
	asking, err := r.asksStillAll(requested)
	if err != nil {
		return nil, err
	}
	for _, run := range runs {
		out[run.ID] = r.stepOf(run, st.goOn(run), asking[run.ID])
	}
	return out, nil
}

// stepOf is the step the clock takes on run now, given whether it may go
// on (goOn) and, for one requested, whether anything still asks it.
func (r runReads) stepOf(run core.Run, goOn, asking bool) int {
	if !run.Open() {
		return stepNone
	}
	// An asked stop comes first, whatever else no longer stands: the
	// computer has stopWithin to say the run stopped (forceWithin once
	// forced); past it, or its claim lapsed, the clock ends it stopped.
	if run.State == core.RunRunning && run.StopRequestedAt != 0 {
		if ClaimHolds(run, r.at) {
			return stepNone
		}
		return stepStop
	}
	switch {
	case !goOn && run.State == core.RunRequested:
		return stepNoLongerAsked
	case !goOn:
		return stepEndGone
	}
	lapsed := run.ClaimedUntil != 0 && run.ClaimedUntil < r.at ||
		run.State == core.RunClaimed && run.ClaimedAt < r.at-acceptWithin.Milliseconds()
	switch {
	case run.State == core.RunRequested && !asking:
		return stepNoLongerAsked
	case run.State == core.RunClaimed && lapsed && run.Changes > 0:
		return stepBegunLapsed
	case run.State == core.RunClaimed && lapsed && run.Attempt >= attemptsMost:
		return stepStartFailed
	case run.State == core.RunClaimed && lapsed:
		return stepUnclaim
	case run.State == core.RunRunning && run.ClaimedUntil < r.at-staleRunning.Milliseconds():
		return stepInterrupt
	}
	return stepNone
}

// asksStill says whether a run has anything that still asks: of what it
// and its line carry (lineItems: a continuation goes on what the runs
// before it were asked), or of its person's pending items on its conversation.
func (r runReads) asksStill(run core.Run) (bool, error) {
	asking, err := r.asksStillAll([]core.Run{run})
	return asking[run.ID], err
}

// asksStillAll is asksStill for each of runs, by run, in a few reads for
// all of them (and one more for each run of a continuation's line).
func (r runReads) asksStillAll(runs []core.Run) (map[string]bool, error) {
	out := map[string]bool{}
	if len(runs) == 0 {
		return out, nil
	}
	var lines []string
	var threads []core.ThreadID
	for _, run := range runs {
		lines, threads = append(lines, core.LineOf(run)), append(threads, run.ThreadID)
	}
	byLine, err := r.lineItems(lines)
	if err != nil {
		return nil, err
	}
	var carried []core.Notification
	for _, items := range byLine {
		carried = append(carried, items...)
	}
	// The items still pending on the runs' tasks: of agents only (an item
	// is for a person only when it asks an agent to work), of the runs'
	// agents kept below.
	waiting, err := store.ListIn[core.Notification](r.ctx, r.db, "thread_id", threads, store.Null("run_id"), store.NotNull("asked_by"))
	if err != nil {
		return nil, err
	}
	works, err := WorksOf(r.ctx, r.db, threads)
	if err != nil {
		return nil, err
	}
	facts, err := r.readAskFacts(append(slices.Clone(carried), waiting...), slices.Collect(maps.Values(works)))
	if err != nil {
		return nil, err
	}
	for _, run := range runs {
		items := slices.Clone(byLine[core.LineOf(run)])
		for _, n := range waiting {
			if n.UserID == run.AgentID && n.ThreadID == run.ThreadID && n.AskedBy == run.AskedBy {
				items = append(items, n)
			}
		}
		if w, ok := works[run.ThreadID]; ok {
			out[run.ID] = len(facts.asking(items, w, run.ProjectID)) > 0
		}
	}
	return out, nil
}

// expire does the clock's step for one run, read again inside the write.
func (c *cx) expire(runID string) error {
	var run core.Run
	if there, err := store.Find(c.ctx, c.tx, &run, store.Eq("id", runID)); err != nil || !there {
		return err
	}
	step, err := c.reads().clockStep(run)
	if err != nil {
		return err
	}
	switch step {
	case stepEndGone:
		_, err = c.end(&run, []string{run.State}, ending{state: core.RunFailed, reason: core.RunInterrupted})
	case stepNoLongerAsked:
		_, err = c.end(&run, []string{core.RunRequested}, ending{state: core.RunNotStarted, reason: core.RunNoLongerAsked})
	case stepStartFailed:
		_, err = c.end(&run, []string{core.RunClaimed}, ending{state: core.RunFailed, reason: core.RunStartFailed})
	case stepUnclaim:
		if err = c.unclaim(&run, run.Attempt+1); err == nil {
			err = c.afreshIfUntied(&run)
		}
	case stepStop:
		_, err = c.end(&run, []string{core.RunRunning}, ending{state: core.RunStopped})
	case stepInterrupt:
		_, err = c.end(&run, []string{core.RunRunning}, ending{state: core.RunFailed, reason: core.RunInterrupted})
	case stepBegunLapsed:
		_, err = c.end(&run, []string{core.RunClaimed}, ending{state: core.RunFailed, reason: core.RunInterrupted, summary: begunLapsed})
	}
	return err
}

// unclaim puts a claimed run back to requested, at attempt: its claim
// cleared, its token revoked, and its place, the folder's that claimed
// it. What its claim fixed stays with it.
func (c *cx) unclaim(run *core.Run, attempt int) error {
	p := newPatch()
	p.put("state", run.State, core.RunRequested)
	p.putRef("runner_id", run.RunnerID, "")
	p.set["account_id"], p.set["claim_id"], p.set["claimed_until"] = nil, nil, nil
	p.put("machine_name", run.MachineName, "")
	p.set["folder_label"] = ""
	if run.Place != nil {
		p.set["place"] = nil
		p.changes["place"] = core.FieldChange{From: run.Place}
	}
	if attempt != run.Attempt {
		p.put("attempt", run.Attempt, attempt)
	}
	moved, err := c.move(run, []string{core.RunClaimed}, p)
	if err != nil || !moved {
		return err
	}
	if err := c.closeTranscript(run.ID); err != nil {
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
// fail), unless its program had already made changes with its token: that
// one failed, interrupted, and is not asked again, as when its claim
// lapses (begunRemoved); one running failed, interrupted, or stopped when a
// person had asked it to stop; one that was to continue a run
// in its session here starts afresh (afresh). It is the one place that does,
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
		if run.State == core.RunClaimed && run.Changes > 0 {
			if _, err := c.end(&run, []string{core.RunClaimed}, ending{state: core.RunFailed, reason: core.RunInterrupted, summary: begunRemoved}); err != nil {
				return err
			}
			continue
		}
		if run.State == core.RunClaimed {
			if err := c.unclaim(&run, run.Attempt); err != nil {
				return err
			}
			continue
		}
		// One a person asked to stop ends as the clock would end it: stopped,
		// the stop not confirmed.
		e := ending{state: core.RunFailed, reason: core.RunInterrupted}
		if run.StopRequestedAt != 0 {
			e = ending{state: core.RunStopped}
		}
		if _, err := c.end(&run, []string{core.RunRunning}, e); err != nil {
			return err
		}
	}
	// A run that was to go on in a session on this computer starts afresh,
	// on any computer, with what its line carried.
	if err := c.afreshContinuations(store.Eq("runner_id", runnerID)); err != nil {
		return err
	}
	// Its worktrees are no longer told of, nor keep a task waiting: they
	// are told removed in its owner's name.
	var r core.Runner
	if err := c.tx.Get(c.ctx, &r, store.Eq("id", runnerID)); err != nil {
		return err
	}
	if err := c.as(r.OwnerID); err != nil {
		return err
	}
	return c.forgetWorktrees(runnerID)
}

// FolderRemoved starts afresh, in the write (tx) that removes computer
// runnerID's folder for project projectID, at now, each requested run
// that was to go on in a session made in that folder: no computer can
// resume it now, and any with a folder for the project takes it afresh.
func FolderRemoved(ctx context.Context, tx store.Tx, workspaceID, runnerID, projectID string, now time.Time) error {
	// The sessions are the runs': a session is of a thread, which moves
	// between projects with its task.
	var waiting []core.RunHead
	if err := tx.List(ctx, &waiting, store.Where(store.Eq("project_id", projectID), store.Eq("state", core.RunRequested), store.NotNull("continues_run"))); err != nil {
		return err
	}
	if len(waiting) == 0 {
		return nil
	}
	var convIDs []string
	for _, run := range waiting {
		convIDs = append(convIDs, run.SessionID)
	}
	return engineCx(ctx, tx, workspaceID, "run.expire", now).afreshContinuations(store.In("id", convIDs), store.Eq("runner_id", runnerID))
}

// FolderReplaced starts afresh, in the write (tx) that replaces computer
// runnerID's folder for project projectID, at now, each requested run
// that was to go on in a session made there that the folder can no longer
// resume (tied: another label or mode): any computer with a folder for
// the project takes it afresh, as it would were the folder removed.
func FolderReplaced(ctx context.Context, tx store.Tx, workspaceID, runnerID, projectID string, now time.Time) error {
	c := engineCx(ctx, tx, workspaceID, "run.expire", now)
	var waiting []core.RunHead
	if err := tx.List(ctx, &waiting, store.Where(store.Eq("project_id", projectID), store.Eq("state", core.RunRequested), store.NotNull("continues_run"))); err != nil {
		return err
	}
	var convIDs []string
	for _, run := range waiting {
		convIDs = append(convIDs, run.SessionID)
	}
	convs, err := store.ListIn[core.AgentSession](ctx, tx, "id", convIDs, store.Eq("runner_id", runnerID))
	if err != nil {
		return err
	}
	var untied []string
	for _, conv := range convs {
		tied, err := c.tied(conv, projectID)
		if err != nil {
			return err
		}
		if !tied {
			untied = append(untied, conv.ID)
		}
	}
	if len(untied) == 0 {
		return nil
	}
	return c.afreshContinuations(store.In("id", untied))
}

// afreshContinuations starts afresh (afresh) the requested runs that were
// to go on in a session of the conversations that where selects.
func (c *cx) afreshContinuations(where ...store.Cond) error {
	actor, system := c.actor, c.system
	defer func() { c.actor, c.system = actor, system }()
	c.system = true
	var convs []core.AgentSession
	if err := c.tx.List(c.ctx, &convs, store.Where(where...)); err != nil {
		return err
	}
	if len(convs) == 0 {
		return nil
	}
	ids := make([]string, len(convs))
	for i, cv := range convs {
		ids[i] = cv.ID
	}
	waiting, err := store.ListIn[core.Run](c.ctx, c.tx, "session_id", ids, store.Eq("state", core.RunRequested), store.NotNull("continues_run"))
	if err != nil {
		return err
	}
	for _, run := range waiting {
		if err := c.as(run.AgentID); err != nil {
			return err
		}
		if err := c.afresh(&run); err != nil {
			return err
		}
	}
	return nil
}

// reconsiderOutcomes is the clock's look at a workspace's chats whose
// outcomes are held, pending with no run: once nothing holds them any
// more (decideOutcome: the cap's hour lifted, the chat's person can be
// asked for again, no run open), what is pending on the chat starts as
// when its last run ended (startNext). Each chat is read first, and
// written only when it would start something.
func (e *Engine) reconsiderOutcomes(ctx context.Context, workspaceID string) error {
	db := e.st.In(workspaceID)
	var items []core.Notification
	if err := db.List(ctx, &items, store.Q{Where: []store.Cond{store.Eq("type", core.NoteHandoff), store.Null("run_id"), store.NotNull("asked_by")},
		Order: "seq"}); err != nil {
		return err
	}
	r := runReads{ctx: ctx, db: db, at: e.now().UnixMilli()}
	seen := map[string]bool{}
	var failed []error
	for _, n := range items {
		if seen[n.UserID+"|"+string(n.ThreadID)] {
			continue
		}
		seen[n.UserID+"|"+string(n.ThreadID)] = true
		var conv core.AgentSession
		if found, err := store.Find(ctx, db, &conv, store.Eq("agent_id", n.UserID), store.Eq("thread_id", n.ThreadID)); err != nil || !found {
			failed = append(failed, err)
			continue
		}
		var agent core.Member
		if found, err := store.Find(ctx, db, &agent, store.Eq("user_id", n.UserID), store.Null("removed_at"), store.Null("suspended_at")); err != nil || !found {
			failed = append(failed, err)
			continue
		}
		if _, wait, err := r.decideOutcome(agent, conv, n.AskedBy); err != nil || wait {
			failed = append(failed, err)
			continue
		}
		failed = append(failed, e.runWrite(ctx, workspaceID, "run.expire", func(c *cx) error {
			if err := c.as(n.UserID); err != nil {
				return err
			}
			return c.reconsider(conv.ID)
		}))
	}
	return errors.Join(failed...)
}

// reconsider starts what conversation convID's pending items ask, as its
// last run's end would have (startNext), unless it has a run open.
func (c *cx) reconsider(convID string) error {
	var conv core.AgentSession
	if err := c.tx.Get(c.ctx, &conv, store.Eq("id", convID)); err != nil {
		return err
	}
	if open, err := c.reads().hasOpenRun(conv.ID); err != nil || open {
		return err
	}
	var last []core.Run
	if err := c.tx.List(c.ctx, &last, store.Q{Where: []store.Cond{store.Eq("session_id", conv.ID), store.In("state", core.EndedRunStates)},
		Order: "-ended_at,id", Limit: 1}); err != nil {
		return err
	}
	var ended core.Run
	if len(last) == 1 {
		ended = last[0]
	}
	return c.startNext(conv, ended)
}
