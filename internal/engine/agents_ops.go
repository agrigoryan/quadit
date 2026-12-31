// Operations, the engine's side, as every kind of them goes (design note
// v3.2, 3.7, 3.12): the guard every writer of one checks again (submission,
// Start, each X:before), what the holder's scan lists of them (Pending),
// and Start, Step and Finish, the one end writer. What a kind does of its
// own is its action's (agents_ops_action.go). The runner's words for a
// refusal are its own; the row's outcome is one of its kind's failures,
// with the runner's reason kept in the result.

package engine

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
)

// approvalLasts is how long an approved merge may wait to start (3.7).
const approvalLasts = 24 * time.Hour

// diagnosticsMost cuts an operation's diagnostics (3.7).
const diagnosticsMost = 8 << 10

// intentOf is an operation's intent: the SHA-256 of its arguments'
// canonical JSON (2.6).
func intentOf(args any) string {
	raw, _ := json.Marshal(args)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// opRefusal is why an operation may not go on now: its outcome and words.
type opRefusal struct {
	reason, words string
	canceled      bool // the asking run ended: canceled run_ended, no start
}

func (o *opRefusal) refused() *seam.Refused { return refused(o.reason, "%s", o.words) }

func refuseOp(reason, format string, a ...any) *opRefusal {
	return &opRefusal{reason: reason, words: fmt.Sprintf(format, a...)}
}

// treeBusy says whether a claim not reaped holds the tree. A reviewer asked
// to stop, its change merged anyway, does not: the merge is started once its
// claim is reaped (Pending).
func (c *cx) treeBusy(treeID string) (bool, error) {
	var rows []core.RunSource
	if err := c.tx.List(c.ctx, &rows, store.Where(store.Eq("worktree_id", treeID))); err != nil {
		return false, err
	}
	if len(rows) == 0 {
		return false, nil
	}
	var ids []string
	for _, r := range rows {
		ids = append(ids, r.RunID)
	}
	n, err := c.tx.Count(c.ctx, "runs", store.In("id", ids), store.NotNull("claim_id"), store.Null("reaped_at"), notLeavingReview)
	return n > 0, err
}

// notLeavingReview leaves out a reviewer's run that was asked to stop.
var notLeavingReview = store.Either(store.Null("review_id"), store.Null("stop_requested_at"))

// opGuard is why an operation may not take the step to now, as submission
// and Start (seam.StepNone) and each X:before check it again (3.7): nil
// when it may.
func (c *cx) opGuard(op core.Operation, act action, to seam.StepName, binding int64) (*opRefusal, error) {
	var tree core.Worktree
	if there, err := store.Find(c.ctx, c.tx, &tree, store.Eq("id", op.WorktreeID)); err != nil || !there {
		return refuseOp("changed_since", "the worktree is gone"), err
	}
	if tree.Binding != binding {
		return refuseOp("changed_since", "the worktree is another machine's"), nil
	}
	return act.guard(c, tree, to)
}

// writesIn says whether a person is a current member who may write in a
// project: not removed or suspended, a member at least, not read-only,
// whose scope reads it.
func (c *cx) writesIn(userID, projectID string) (bool, error) {
	var mem core.Member
	there, err := store.Find(c.ctx, c.tx, &mem, store.Eq("user_id", userID))
	if err != nil || !there || mem.RemovedAt != 0 || mem.SuspendedAt != 0 {
		return false, err
	}
	return mayWorkIn(mem, projectID), nil
}

// pendingRead is one reading of what is pending: what its operations share
// is read once.
type pendingRead struct {
	r       *Runner
	db      store.DB
	earlier map[[2]string][]seam.EarlierMerge // by source and base (S30)
}

// pendingOps are Pending's operations and clean-ups, as the dispatcher acts
// on them: each with its source's place and what it needs to act without
// reading more.
func (r *Runner) pendingOps(p store.Pending, w *seam.Work) error {
	var ids []string
	for _, o := range p.Operations {
		ids = append(ids, o.SourceID)
	}
	for _, t := range p.Cleanups {
		ids = append(ids, t.SourceID)
	}
	sources, err := r.sourcesByID(ids)
	if err != nil {
		return err
	}
	read := &pendingRead{r: r, db: r.e.st.In(""), earlier: map[[2]string][]seam.EarlierMerge{}}
	for _, o := range p.Operations {
		var tree core.Worktree
		if there, err := store.Find(r.ctx, read.db, &tree, store.Eq("id", o.WorktreeID)); err != nil || !there {
			if err != nil {
				return err
			}
			continue
		}
		act, err := openAction(r.ctx, read.db, opRecord{op: &o})
		if err != nil {
			return err
		}
		q := seam.QueuedOp{ID: o.ID, Kind: act.kind(), Tree: o.WorktreeID, Version: tree.UpdatedSeq, Source: act.place(r, sources[o.SourceID]),
			Branch: tree.Branch, BaseOID: tree.BaseOID, Made: tree.OpenedAt != 0, Isolation: cmp.Or(tree.Isolation, core.IsolationHost)}
		if err := act.queued(read, &q); err != nil {
			return err
		}
		w.Operations = append(w.Operations, q)
	}
	for _, t := range p.Cleanups {
		w.Cleanups = append(w.Cleanups, seam.DueTree{Tree: t.ID, Version: t.UpdatedSeq, Source: opSource(sources[t.SourceID]), Branch: t.Branch, Isolation: cmp.Or(t.Isolation, core.IsolationHost)})
	}
	return nil
}

// opStepsOf are the step records of operations, read together, by
// operation.
func opStepsOf(ctx context.Context, db store.DB, opIDs []string) (map[string][]seam.StepRecord, error) {
	rows, err := store.ListIn[core.OperationStep](ctx, db, "operation_id", opIDs)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(rows, func(a, b core.OperationStep) int {
		return cmp.Or(strings.Compare(a.OperationID, b.OperationID), cmp.Compare(a.N, b.N))
	})
	out := map[string][]seam.StepRecord{}
	for _, s := range rows {
		rec := seam.StepRecord{Name: seam.StepName(s.Step)}
		if len(s.Data) > 0 {
			if err := json.Unmarshal(s.Data, &rec.Facts); err != nil {
				return nil, err
			}
		}
		out[s.OperationID] = append(out[s.OperationID], rec)
	}
	return out, nil
}

// opSteps are an operation's step records, read.
func opSteps(ctx context.Context, db store.DB, opID string) ([]seam.StepRecord, error) {
	var rows []core.OperationStep
	if err := db.List(ctx, &rows, store.Q{Where: []store.Cond{store.Eq("operation_id", opID)}, Order: "n"}); err != nil {
		return nil, err
	}
	out := make([]seam.StepRecord, 0, len(rows))
	for _, s := range rows {
		rec := seam.StepRecord{Name: seam.StepName(s.Step)}
		if len(s.Data) > 0 {
			if err := json.Unmarshal(s.Data, &rec.Facts); err != nil {
				return nil, err
			}
		}
		out = append(out, rec)
	}
	return out, nil
}

// opResult is what an ended operation's result says.
type opResult struct {
	Reason     string            `json:"reason,omitempty"` // the runner's own, when the outcome is mapped
	Paths      []string          `json:"paths,omitempty"`
	Merged     *seam.MergeResult `json:"merged,omitempty"`
	Recovered  *seam.Recovered   `json:"recovered,omitempty"`
	Inventory  string            `json:"inventory,omitempty"`
	NoDecision string            `json:"no_decision,omitempty"`
	Asked      *mergeTuple       `json:"asked,omitempty"`
	Decision   string            `json:"decision,omitempty"`
	// PushedCommits is how many commits a pushed merge's push carried.
	PushedCommits *int `json:"pushed_commits,omitempty"`
	// BaseAhead is, for base_ahead, how many commits no merge made a push
	// would have published.
	BaseAhead int `json:"base_ahead,omitempty"`
}

// onOp runs fn in one fenced write to the workspace of operation opID,
// on the operation read again there, as its asker (or, for the system's,
// the tree's agent).
func (r *Runner) onOp(opID, typ string, fn func(c *cx, op *core.Operation) error) error {
	if !id.Valid(opID) {
		return refused("bad_args", "not an operation")
	}
	var op core.Operation
	if there, err := store.Find(r.ctx, r.e.st.In(""), &op, store.Eq("id", opID)); err != nil || !there {
		return seamErr(cmpErr(err, notFound("operation", opID)))
	}
	return seamErr(r.write(op.WorkspaceID, typ, func(c *cx) error {
		if err := c.tx.Get(c.ctx, &op, store.Eq("id", opID)); err != nil {
			return err
		}
		if err := c.asOp(op); err != nil {
			return err
		}
		return fn(c, &op)
	}))
}

// asOp makes the write the operation's asker's, or for the system's, its
// tree's agent's.
func (c *cx) asOp(op core.Operation) error {
	if op.AskedBy != "" {
		return c.as(op.AskedBy)
	}
	var tree core.Worktree
	if err := c.tx.Get(c.ctx, &tree, store.Eq("id", op.WorktreeID)); err != nil {
		return err
	}
	return c.as(tree.AgentID)
}

// Start starts an operation (3.7): a queued one of this binding, its
// guards checked again (a refusal ends it failed, or canceled run_ended,
// and is answered after the commit); or a clean-up made here, while its
// tree is still due.
func (r *Runner) Start(fence seam.Fence, s seam.OpStart) error {
	if err := r.fenced(fence); err != nil {
		return err
	}
	if s.Kind == seam.OpCleanup {
		return r.startCleanup(s)
	}
	var no *opRefusal
	err := r.onOp(s.ID, "operation.start", func(c *cx, op *core.Operation) error {
		switch {
		case op.Binding != r.h.Binding():
			return refused("foreign", "the operation is another machine's")
		case op.State == core.OpRunning && op.StartedAt != 0:
			return nil // a replay
		case op.State != core.OpQueued:
			return refused("not_queued", "the operation is %s", op.State)
		}
		if wait, waits, err := r.admission(c.tx); err != nil {
			return err
		} else if waits {
			return notAdmitted(wait) // it stays queued
		}
		if wait, waits, err := r.workspaceAdmission(c.tx); err != nil {
			return err
		} else if waits {
			return notAdmitted(wait) // it stays queued
		}
		act, err := openAction(c.ctx, c.tx, opRecord{op: op})
		if err != nil {
			return err
		}
		if no, err = c.opGuard(*op, act, seam.StepNone, r.h.Binding()); err != nil {
			return err
		}
		if no != nil {
			return c.refuseStart(op, act, no)
		}
		return c.setOp(op, map[string]any{"state": core.OpRunning, "started_at": c.at}, store.Eq("state", core.OpQueued))
	})
	if err == nil && no != nil {
		return no.refused()
	}
	return err
}

// notAdmitted is a start refused while no work is admitted (S9): the
// operation is left as it was, to start once it is; the reason is the
// wait's.
func notAdmitted(w seam.Wait) error {
	return refused(cmpStr(strings.Join(w.Reasons, ","), "not_admitted"), "no work is admitted now: it waits, queued")
}

// refuseStart ends an operation refused at its start: failed with the
// reason, started and ended at once (H16), or canceled run_ended with
// neither.
func (c *cx) refuseStart(op *core.Operation, act action, no *opRefusal) error {
	res, _ := json.Marshal(opResult{Reason: no.reason})
	if no.canceled {
		return c.setOp(op, map[string]any{"state": core.OpCanceled, "outcome": "run_ended", "diagnostics": no.words, "ended_at": c.at},
			store.Eq("state", core.OpQueued))
	}
	if err := c.setOp(op, map[string]any{"state": core.OpFailed, "outcome": actionKinds[op.Kind].failures.outcome(no.reason), "result": json.RawMessage(res),
		"diagnostics": no.words, "started_at": c.at, "ended_at": c.at}, store.Eq("state", core.OpQueued)); err != nil {
		return err
	}
	return act.refused(c, no.reason)
}

// setOp writes an operation's columns while it is as conds say, with a
// new row version, and reads it back.
func (c *cx) setOp(op *core.Operation, set map[string]any, conds ...store.Cond) error {
	set["updated_seq"] = c.tx.NextSeq()
	n, err := c.tx.Update(c.ctx, "operations", set, append([]store.Cond{store.Eq("id", op.ID)}, conds...)...)
	if err != nil {
		return err
	}
	if n == 0 {
		return &Error{Code: CodeConflict, Reason: "changed_since", Message: "the operation changed meanwhile: read it again"}
	}
	if err := c.tx.Get(c.ctx, op, store.Eq("id", op.ID)); err != nil {
		return err
	}
	return c.opChanged(op.ID, false)
}

// startCleanup makes and starts a clean-up of a tree still due (3.7): a
// removal of the system's, at the tree's row version.
func (r *Runner) startCleanup(s seam.OpStart) error {
	if !id.Valid(s.ID) || !id.Valid(s.Tree) {
		return refused("bad_args", "a clean-up names its own new id and its tree")
	}
	var tree core.Worktree
	if there, err := store.Find(r.ctx, r.e.st.In(""), &tree, store.Eq("id", s.Tree)); err != nil || !there {
		return seamErr(cmpErr(err, notFound("worktree", s.Tree)))
	}
	return seamErr(r.write(tree.WorkspaceID, "operation.start", func(c *cx) error {
		if n, err := c.tx.Count(c.ctx, "operations", store.Eq("id", s.ID), store.Eq("state", core.OpRunning)); err != nil || n > 0 {
			return err // a replay
		}
		if wait, waits, err := r.admission(c.tx); err != nil {
			return err
		} else if waits {
			return notAdmitted(wait)
		}
		if wait, waits, err := r.workspaceAdmission(c.tx); err != nil {
			return err
		} else if waits {
			return notAdmitted(wait)
		}
		// That tree's alone, in this write (S32).
		at, due, err := c.tx.Install().CleanupDue(c.ctx, r.h.Binding(), s.Tree)
		if err != nil {
			return err
		}
		if !due || at.UpdatedSeq != s.Version {
			return refused("changed_since", "the worktree's clean-up is no longer due")
		}
		if err := c.tx.Get(c.ctx, &tree, store.Eq("id", s.Tree)); err != nil {
			return err
		}
		if err := c.as(tree.AgentID); err != nil {
			return err
		}
		op := core.Operation{ID: s.ID, WorkspaceID: tree.WorkspaceID, Kind: core.OpRemove, Origin: core.OpBySystem, SourceID: tree.SourceID,
			WorktreeID: tree.ID, TaskID: tree.TaskID, Binding: r.h.Binding(), State: core.OpRunning, RequestID: s.ID,
			Intent:    intentOf(map[string]any{"kind": "cleanup", "tree": tree.ID, "version": s.Version, "request_id": s.ID}),
			CreatedAt: c.at, StartedAt: c.at}
		return c.addOp(op)
	}))
}

// Step writes a step of a running operation of this binding, by
// compare-and-set on its last step (3.7). Before an irreversible act the
// guards are checked again; a refusal writes nothing.
func (r *Runner) Step(fence seam.Fence, opID string, from, to seam.StepName, facts seam.StepFacts) error {
	if err := r.fenced(fence); err != nil {
		return err
	}
	var no *opRefusal
	err := r.onOp(opID, "operation.step", func(c *cx, op *core.Operation) error {
		switch {
		case op.Binding != r.h.Binding():
			return refused("foreign", "the operation is another machine's")
		case op.State != core.OpRunning:
			return refused("not_running", "the operation is %s", op.State)
		}
		ev, err := c.opEvidence(op)
		if err != nil {
			return err
		}
		switch {
		case seam.StepName(op.Step) == to && op.Step != "":
			if !ev.sameReplay(to, facts) {
				return refused("step_refused", "the %s step was written with other facts", to)
			}
			return nil // a replay
		case seam.StepName(op.Step) != from:
			return refused("step_refused", "the operation's last step is %q, not %q", op.Step, from)
		}
		if why := ev.stepRefusal(from, to, facts); why != nil {
			return why
		}
		if to.IsIntent() {
			if no, err = c.opGuard(*op, ev.act, to, r.h.Binding()); err != nil || no != nil {
				return err
			}
		}
		data, err := json.Marshal(facts)
		if err != nil {
			return err
		}
		if err := c.tx.Insert(c.ctx, core.OperationStep{OperationID: op.ID, WorkspaceID: op.WorkspaceID, N: op.Steps + 1, Step: string(to),
			Data: data, At: c.at}); err != nil {
			return err
		}
		if err := ev.act.wrote(c, to, facts); err != nil {
			return err
		}
		return c.setOp(op, map[string]any{"step": string(to), "steps": op.Steps + 1}, store.Eq("state", core.OpRunning), store.Eq("step", string(from)))
	})
	if err == nil && no != nil {
		return refused(no.reason, "%s", no.words)
	}
	return err
}

// Finish is the one end writer (3.7): the outcome's evidence asserted, the
// row ended (unresolved stays open), and what follows from it written in
// the same write: the tree's end and disk, the merge decision an --ask
// asks, the merge decisions of a tree that ended closed.
func (r *Runner) Finish(fence seam.Fence, opID string, o seam.Outcome) error {
	if err := r.fenced(fence); err != nil {
		return err
	}
	return r.onOp(opID, "operation.finish", func(c *cx, op *core.Operation) error {
		switch {
		case op.Binding != r.h.Binding():
			return refused("foreign", "the operation is another machine's")
		case op.State != core.OpRunning:
			return nil // ended already: a replay
		}
		ev, err := c.opEvidence(op)
		if err != nil {
			return err
		}
		if why := ev.endRefusal(o); why != nil {
			return why
		}
		return c.finish(op, ev.act, o)
	})
}

// finish writes an operation's end and what follows from it.
func (c *cx) finish(op *core.Operation, act action, o seam.Outcome) error {
	res := opResult{Paths: o.Paths, Merged: o.Merged, Recovered: o.Recovered}
	set := map[string]any{"state": string(o.State), "diagnostics": cutText(o.Words, diagnosticsMost)}
	switch o.State {
	case seam.OpDone:
		set["outcome"], set["ended_at"] = o.Outcome, c.at
	case seam.OpFailed:
		outcome := actionKinds[op.Kind].failures.outcome(o.Reason)
		set["outcome"], set["ended_at"] = outcome, c.at
		if outcome != o.Reason {
			res.Reason = o.Reason
		}
	case seam.OpUnresolved:
		res.Reason = o.Reason
	}
	if err := act.ending(c, o, &res); err != nil {
		return err
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return err
	}
	set["result"] = json.RawMessage(raw)
	if err := c.setOp(op, set, store.Eq("state", core.OpRunning)); err != nil {
		return err
	}
	var tree core.Worktree
	if err := c.tx.Get(c.ctx, &tree, store.Eq("id", op.WorktreeID)); err != nil {
		return err
	}
	return act.ended(c, o, tree)
}

// nilIfEmpty is nil for "", for a nullable column.
func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// cutText cuts s to at most n bytes, on a rune.
func cutText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func utf8RuneStart(b byte) bool { return b&0xC0 != 0x80 }
