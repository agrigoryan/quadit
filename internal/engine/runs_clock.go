// The server's clock on runs. Every server runs
// the clock; each step is one conditional write, so two servers doing the
// same step do no harm: the second finds the run moved and writes nothing.

package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// ExpireRuns does what the clock does to runs at now, workspace by
// workspace (a deleted one is skipped; one that fails is reported and the
// others are done all the same):
//
//   - a running run asked to stop is left to the agents' word for
//     stopWithin (forceWithin once a person asked it killed), whatever
//     else no longer stands; past it, it is stopped, its stop not
//     confirmed;
//   - an open run that may no longer go on (goOn: its task, project or
//     workspace gone, its person or agent no longer standing there) failed,
//     interrupted, or when it was not claimed, is not started, no longer
//     asked;
//   - a requested run whose items, or its line's for a continuation, no
//     longer ask anything (its task closed, trashed or given to another,
//     its question answered) is not started, no longer asked;
//   - a claimed run whose claim lapsed (lapsed): one never launched is
//     given up (claim_end give_up), its claim kept until the holder reaps
//     it, which gives it back to requested, one attempt more (after
//     attemptsMost it failed, start_failed); one launched, or that made
//     changes, failed, interrupted, and is not asked again (no launched run
//     returns to requested);
//   - a chat's outcomes held pending (its person not a current member) start their run once that no longer holds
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
		if err := e.expireApprovals(ctx, ws.ID); err != nil {
			failed = append(failed, fmt.Errorf("the clock on the approved merges of %s: %w", ws.Slug, err))
		}
	}
	return errors.Join(failed...)
}

// expireApprovals cancels, expired, the workspace's approved merges still
// queued a day after they were approved (approvalLasts; design note v3.2,
// 1138, S28): neither started nor stepped, so the tree is free again,
// whether or not the holder ever takes them up. Each is one conditional
// write.
func (e *Engine) expireApprovals(ctx context.Context, workspaceID string) error {
	var due []core.Operation
	if err := e.st.In(workspaceID).List(ctx, &due, store.Where(store.Eq("origin", core.OpByApproval), store.Eq("state", core.OpQueued),
		store.Lt("created_at", e.now().UnixMilli()-approvalLasts.Milliseconds()))); err != nil {
		return err
	}
	var failed []error
	for _, op := range due {
		err := e.runWrite(ctx, workspaceID, "operation.expire", func(c *cx) error {
			c.system = true
			err := c.setOp(&op, map[string]any{"state": core.OpCanceled, "outcome": "expired", "ended_at": c.at}, store.Eq("state", core.OpQueued))
			if ee, ok := errors.AsType[*Error](err); ok && ee.Reason == "changed_since" {
				return nil // started or ended meanwhile
			}
			if err != nil {
				return err
			}
			act, err := openAction(c.ctx, c.tx, opRecord{op: &op})
			if err != nil {
				return err
			}
			return act.canceled(c, "expired")
		})
		if err != nil {
			failed = append(failed, err)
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
	stepGiveUp
	stepStop
	stepBegunLapsed
)

// begunLapsed is the summary of a claimed run whose claim lapsed after its
// program was launched: it may have begun, so it is not asked again.
const begunLapsed = "Its program had begun (it was started, or made changes with the run's token) when its claim lapsed before it took the prompt, so the run is not asked again: see what it did before asking again."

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
	// agents have stopWithin to say the run stopped (forceWithin once
	// forced); past it, the clock ends it stopped.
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
	lapse := lapsed(run, r.at)
	switch {
	case run.State == core.RunRequested && !asking:
		return stepNoLongerAsked
	case lapse && (run.LaunchedAt != 0 || run.Changes > 0):
		return stepBegunLapsed
	case lapse && run.ClaimEnd == "":
		return stepGiveUp
	}
	return stepNone
}

// asksStill says whether a run has anything that still asks: of what it
// and its line carry (lineItems: a continuation goes on what the runs
// before it were asked), or of its person's pending items on its
// conversation. A review's asks while the review does, and one an
// improvement asked while that wants it.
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
	reviews, err := r.reviewsAsked(runs)
	if err != nil {
		return nil, err
	}
	improvements, err := r.improvementsAsk(runs, works)
	if err != nil {
		return nil, err
	}
	for _, run := range runs {
		if run.ReviewID != "" {
			out[run.ID] = reviews[run.ReviewID]
			continue
		}
		if improvements[run.ID] {
			out[run.ID] = true
			continue
		}
		var its []core.Notification
		for _, n := range waiting {
			if n.UserID == run.AgentID && n.ThreadID == run.ThreadID && n.AskedBy == run.AskedBy {
				its = append(its, n)
			}
		}
		if its, err = r.notStopped(its, run.SessionID, rootOf(run)); err != nil {
			return nil, err
		}
		items := append(slices.Clone(byLine[core.LineOf(run)]), its...)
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
	case stepGiveUp:
		err = c.giveUpClaim(run)
	case stepStop:
		_, err = c.end(&run, []string{core.RunRunning}, ending{state: core.RunStopped})
	case stepBegunLapsed:
		_, err = c.end(&run, []string{core.RunClaimed}, ending{state: core.RunFailed, reason: core.RunInterrupted, summary: begunLapsed})
	}
	return err
}

// unclaim puts a claimed run its program was never launched for back to
// requested, at attempt: its claim cleared, its token revoked, and its
// place, the source's that claimed it. What its claim fixed stays with it.
// A launched run never goes back (design note v3.2, 3.3, H5).
func (c *cx) unclaim(run *core.Run, attempt int) error {
	if run.LaunchedAt != 0 {
		return nil
	}
	p := newPatch()
	p.put("state", run.State, core.RunRequested)
	p.put("claimed_at", run.ClaimedAt, int64(0))
	p.set["account_id"], p.set["claim_id"], p.set["login_seq"], p.set["fence"], p.set["binding"] = nil, nil, 0, 0, 0
	p.set["session_gen"], p.set["preparing_at"], p.set["claim_end"] = 0, nil, ""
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

// reconsiderOutcomes is the clock's look at a workspace's chats whose
// outcomes are held, pending with no run: once nothing holds them any
// more (decideOutcome: the chat's person can be asked for again, no run
// open), what is pending on the chat starts as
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
		var conv core.AgentSession
		if found, err := store.Find(ctx, db, &conv, store.Eq("agent_id", n.UserID), store.Eq("thread_id", n.ThreadID), store.Null("review_id")); err != nil || !found {
			failed = append(failed, err)
			continue
		}
		var agent core.Member
		if found, err := store.Find(ctx, db, &agent, store.Eq("user_id", n.UserID), store.Null("removed_at"), store.Null("suspended_at")); err != nil || !found {
			failed = append(failed, err)
			continue
		}
		if v, err := r.decideOutcome(agent, conv, n.AskedBy, n.Root); err != nil || v.open || v.held {
			failed = append(failed, err)
			continue
		}
		seen[n.UserID+"|"+string(n.ThreadID)] = true
		// Work cut short waits for its person, with the outcomes it had.
		if ended, err := r.lastEnded(conv.ID); err != nil || cutShort(ended) {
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
	ended, err := c.reads().lastEnded(conv.ID)
	if err != nil {
		return err
	}
	return c.startNext(conv, ended)
}

// lastEnded is the run of conversation convID that ended last, zero for
// none.
func (r runReads) lastEnded(convID string) (core.Run, error) {
	var last []core.Run
	if err := r.db.List(r.ctx, &last, store.Q{Where: []store.Cond{store.Eq("session_id", convID), store.In("state", core.EndedRunStates)},
		Order: "-ended_at,-id", Limit: 1}); err != nil || len(last) == 0 {
		return core.Run{}, err
	}
	return last[0], nil
}
