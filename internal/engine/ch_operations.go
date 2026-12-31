// People's and runs' acts on worktrees and operations (design note v3.2,
// 3.6–3.8, 4.2): a chat's run asks a merge (task.merge); a project's
// admin removes a tree (and confirms a removal's inventory), abandons it
// or accepts its loss; an operation's asker or a project's admin cancels
// a queued one or closes an unresolved or foreign one; a person answers
// or closes a merge decision. Each writes rows only: the holder acts.

package engine

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
)

func init() {
	register("task.merge", core.RoleMember, taskMerge)
	register("worktree.remove", core.RoleAdmin, worktreeRemove)
	register("worktree.abandon", core.RoleAdmin, worktreeAbandon)
	register("worktree.accept_loss", core.RoleAdmin, worktreeAcceptLoss)
	register("worktree.inspect", core.RoleAdmin, worktreeInspect)
	register("operation.cancel", core.RoleMember, operationCancel)
	register("operation.close", core.RoleAdmin, operationClose)
	register("decision.merge.pick", core.RoleMember, decisionMergePick)
	register("decision.merge.close", core.RoleMember, decisionMergeClose)
}

// The refusals of operations (4).
const (
	CodeTreeBusy        = "tree_busy"
	CodeTreeUnknown     = "tree_unknown"
	CodeTreeForeign     = "tree_foreign"
	CodeTreeLost        = "tree_lost"
	CodeMergeUnresolved = "merge_unresolved"
	CodeRequestReused   = "request_reused"
)

// opCodes are the refusals said as their own codes; any other is a
// conflict with its reason.
var opCodes = []string{CodeTreeBusy, CodeTreeUnknown, CodeTreeForeign, CodeTreeLost, CodeMergeUnresolved, CodeInUse}

// opRefused is a guard's refusal as a change's error.
func opRefused(no *opRefusal) *Error {
	if slices.Contains(opCodes, no.reason) {
		return &Error{Code: no.reason, Message: no.words}
	}
	return &Error{Code: CodeConflict, Reason: no.reason, Message: no.words}
}

// projectAdmin refuses who is not a project's admin. The design's
// "project admin" (3.8) is decided here alone: a person (no run's token)
// who is an admin of the workspace and whose credential reaches the
// project.
func (c *cx) projectAdmin(projectID, act string) error {
	if c.system {
		return nil
	}
	if c.run != nil || c.actor.Kind != core.KindPerson || !c.actor.Role.AtLeast(core.RoleAdmin) {
		return forbidden("%s is for a person who is an admin of the project", act)
	}
	if !c.actor.Scope.MayRead(projectID) {
		return forbidden("your access does not include this project")
	}
	return c.mayWriteIn(projectID)
}

// holdBinding is the hold's binding requests and operations are made
// under: refused while no machine holds the agents.
func (c *cx) holdBinding() (int64, error) {
	hold, err := heldBy(c.ctx, c.e.st.Install())
	if err != nil {
		return 0, err
	}
	if hold.HostID == "" {
		return 0, &Error{Code: CodeAgentsUnbound, Message: agentsUnboundWords}
	}
	return hold.Binding, nil
}

// asked looks a request up by (origin, asker, request id) before anything
// that may change (3.7): the same intent is answered as it stands, another
// is refused request_reused.
func (c *cx) asked(origin, requestID, intent string) (*core.Operation, error) {
	var op core.Operation
	there, err := store.Find(c.ctx, c.tx, &op, store.Eq("origin", origin), store.Eq("asked_by", c.actor.UserID), store.Eq("request_id", requestID))
	switch {
	case err != nil || !there:
		return nil, err
	case op.Intent != intent:
		return nil, &Error{Code: CodeRequestReused, Field: "request_id", Message: "this request id was used for another request: make a new one"}
	}
	return &op, nil
}

// answerOp makes an operation the change's answer.
func (c *cx) answerOp(op core.Operation) {
	c.ref, c.key = op.ID, "operation"
}

// treeOpen refuses a tree with an open operation or a claim not reaped on
// it.
func (c *cx) treeOpen(treeID string) error {
	if n, err := c.tx.Count(c.ctx, "operations", store.Eq("worktree_id", treeID), store.In("state", core.OpenOpStates)); err != nil || n > 0 {
		return cmpErr(err, &Error{Code: CodeTreeBusy, Message: "an operation on the worktree is under way"})
	}
	if busy, err := c.treeBusy(treeID); err != nil || busy {
		return cmpErr(err, &Error{Code: CodeTreeBusy, Message: "a run of the task is still under way in the worktree"})
	}
	return nil
}

// taskMergeArgs are task.merge's: a chat's run asks a done task's branch
// merged into its base, or (ask) checked and put to a person; a person
// merges a task's branch (C19ah), never asking.
type taskMergeArgs struct {
	Task string `json:"task" quadit:"required"`
	Ask  bool   `json:"ask"`
	// WithoutReview is a person's word that it merges though its review has
	// not passed: a review under way is given up.
	WithoutReview bool   `json:"without_review"`
	RequestID     string `json:"request_id" quadit:"required"`
}

// taskMerge queues a merge (3.7): asked by a chat's run, of a task the
// chat handed off, the project's policy turning it into an --ask; or by a
// person who may change the task, approving it themself, whatever the
// policy. The task's latest tree is live and made, of this binding, with
// a head a run ended at. A latest tree merged already answers already_in
// (Key) with nothing queued.
func taskMerge(c *cx, a taskMergeArgs) error {
	run := c.run
	origin := core.OpByRun
	var intent map[string]any
	switch {
	case run == nil && c.actor.Kind == core.KindPerson:
		if a.Ask {
			return invalid("ask", "a person merges, or not: ask is a chat's run's, to put a merge to a person")
		}
		origin, intent = core.OpByPerson, map[string]any{"person": c.actor.UserID}
		if a.WithoutReview {
			intent["without_review"] = true
		}
	case run == nil || c.actor.Kind != core.KindAgent:
		return forbidden("a merge is asked by a chat's run, with its token, or by a person")
	case a.WithoutReview:
		return forbidden("only a person merges a change without the review it is set to have")
	default:
		var chat core.Chat
		if there, err := store.Find(c.ctx, c.tx, &chat, store.Eq("thread_id", run.ThreadID)); err != nil || !there {
			return cmpErr(err, forbidden("a merge is asked by a chat's run: this run is a task's"))
		}
		if run.State != core.RunRunning || run.StopRequestedAt != 0 {
			return conflictErr("the run has ended or is stopping: nothing is merged")
		}
		intent = map[string]any{"ask": a.Ask, "run": run.ID, "claim": run.ClaimID}
	}
	if !id.Valid(a.RequestID) {
		return invalid("request_id", "request_id is a lower-case UUID made by the caller")
	}
	t, err := c.task("task", a.Task)
	if err != nil {
		return err
	}
	// Only within the caller's reach, before anything of the task is
	// told: a credential narrowed to other projects merges nothing of
	// this one, nor learns its tree's state (A1).
	if err := c.mayWriteIn(t.ProjectID); err != nil {
		return err
	}
	intent["task"] = t.ID
	if op, err := c.asked(origin, a.RequestID, intentOf(intent)); err != nil || op != nil {
		if op != nil {
			c.answerOp(*op)
		}
		return err
	}
	binding, err := c.holdBinding()
	if err != nil {
		return err
	}
	var latest []core.Worktree
	if err := c.tx.List(c.ctx, &latest, store.Q{Where: []store.Cond{store.Eq("task_id", t.ID)}, Order: "-generation", Limit: 1}); err != nil {
		return err
	}
	switch {
	case len(latest) == 0:
		return &Error{Code: CodeConflict, Reason: "tree_missing", Message: t.Key + " has no worktree: nothing of it is merged"}
	case latest[0].EndState == core.TreeMerged:
		c.ref, c.key = latest[0].ID, seam.AlreadyIn
		return nil
	case latest[0].Binding != binding:
		return &Error{Code: CodeTreeForeign, Message: t.Key + "'s worktree is another machine's"}
	case latest[0].RunHead == "":
		return &Error{Code: CodeConflict, Reason: "not_known", Message: "no run of " + t.Key + " has ended in its worktree: what to merge is not known"}
	}
	tree := latest[0]
	src, there, err := c.liveSource(tree.SourceID)
	if err != nil {
		return err
	}
	if !there || src.Mode != core.FolderWorktree {
		return &Error{Code: CodeConflict, Reason: "source_not_ready", Message: "the project's source is not one of worktrees"}
	}
	ask := origin == core.OpByRun && (a.Ask || src.MergePolicy == core.MergeAsk)
	op := core.Operation{ID: id.New(), WorkspaceID: c.ws, Kind: core.OpMerge, Origin: origin, SourceID: src.ID, WorktreeID: tree.ID, TaskID: t.ID,
		Binding: binding, State: core.OpQueued, AskedBy: c.actor.UserID, RequestID: a.RequestID, Intent: intentOf(intent), CreatedAt: c.at}
	m := core.OperationMerge{OperationID: op.ID, Kind: core.OpMerge, Origin: origin, WorkspaceID: c.ws, WorktreeID: tree.ID, SourceID: src.ID,
		SourceRev: src.Rev, Branch: tree.Branch, Head: tree.RunHead, Base: tree.Base, MayPush: src.PushPolicy == core.PushAfterMerge, Ask: ask,
		ChatKind: core.ThreadChat}
	if run != nil {
		m.ChatThreadID, m.RunID = run.ThreadID, run.ID
	}
	if a.WithoutReview {
		st, err := c.reads().reviewOf(t)
		if err != nil {
			return err
		}
		if m.Unreviewed = st.waits(); m.Unreviewed {
			if err := c.dropReview(t); err != nil {
				return err
			}
		}
	}
	if err := c.treeOpen(tree.ID); err != nil {
		return err
	}
	no, err := c.opGuard(op, &m, binding)
	if err != nil {
		return err
	}
	if no != nil {
		return opRefused(no)
	}
	return c.insertOp(op, &m)
}

// liveSource is a source by id, if it is live.
func (c *cx) liveSource(id string) (core.ProjectSource, bool, error) {
	var s core.ProjectSource
	there, err := store.Find(c.ctx, c.tx, &s, store.Eq("id", id), store.Null("retired_at"))
	return s, there, err
}

// insertOp writes a new queued operation, and its merge's row.
func (c *cx) insertOp(op core.Operation, m *core.OperationMerge) error {
	if err := ClaimID(c.ctx, c.tx, c.ws, "operation", op.ID); err != nil {
		return err
	}
	op.UpdatedSeq = c.tx.NextSeq()
	if err := c.tx.Insert(c.ctx, op); err != nil {
		return err
	}
	if m != nil {
		if err := c.tx.Insert(c.ctx, *m); err != nil {
			return err
		}
	}
	c.answerOp(op)
	return c.opChanged(op.ID, true)
}

// worktreeInspect asks the host to look at a worktree again (3.11): a
// project admin of its source's project, for a tree of this binding; the
// holder observes it (a lost tree: its facts in the answer alone). The
// change's answer is the request.
func worktreeInspect(c *cx, a struct {
	Worktree string `json:"worktree" quadit:"required"`
}) error {
	tree, err := c.treeFor(a.Worktree, "inspecting a worktree")
	if err != nil {
		return err
	}
	binding, err := c.holdBinding()
	if err != nil {
		return err
	}
	if tree.Binding != binding {
		return &Error{Code: CodeTreeForeign, Message: "the worktree is another machine's: abandon it, or run the agents there"}
	}
	var src core.ProjectSource
	if err := c.tx.Get(c.ctx, &src, store.Eq("id", tree.SourceID)); err != nil {
		return err
	}
	q, err := askHost(c.ctx, c.tx, c.at, c.actor.UserID, c.ws, "", core.RequestTreeInspect,
		seam.TreeArgs{Tree: tree.ID, Version: tree.UpdatedSeq, Source: opSource(src), Branch: tree.Branch, Isolation: tree.Isolation})
	if err != nil {
		return err
	}
	c.ref, c.key = q.ID, "request"
	return nil
}

// treeFor reads a worktree a person names by id, for an act of the
// source's project's admin.
func (c *cx) treeFor(ref, act string) (core.Worktree, error) {
	var tree core.Worktree
	if !id.Valid(ref) {
		return tree, notFound("worktree", ref)
	}
	if there, err := store.Find(c.ctx, c.tx, &tree, store.Eq("id", ref)); err != nil || !there {
		return tree, cmpErr(err, notFound("worktree", ref))
	}
	return tree, c.projectAdmin(tree.ProjectID, act)
}

type worktreeRemoveArgs struct {
	Worktree  string `json:"worktree" quadit:"required"`
	RequestID string `json:"request_id" quadit:"required"`
	// Confirms is the inventory a removal that found risk named: removing
	// what it lists is confirmed.
	Confirms string `json:"confirms"`
}

// worktreeRemove queues a person's removal of a tree, named by its id
// (3.7): a tree of this binding, not lost, with something on disk, nothing
// open on it (an unresolved removal is asked again: closed in the same
// write). A live tree with nothing on disk ends removed at once.
func worktreeRemove(c *cx, a worktreeRemoveArgs) error {
	tree, err := c.treeFor(a.Worktree, "removing a worktree")
	if err != nil {
		return err
	}
	if !id.Valid(a.RequestID) {
		return invalid("request_id", "request_id is a lower-case UUID made by the caller")
	}
	intent := intentOf(map[string]any{"worktree": tree.ID, "confirms": a.Confirms})
	if op, err := c.asked(core.OpByPerson, a.RequestID, intent); err != nil || op != nil {
		if op != nil {
			c.answerOp(*op)
		}
		return err
	}
	binding, err := c.holdBinding()
	if err != nil {
		return err
	}
	switch {
	case tree.Binding != binding:
		return &Error{Code: CodeTreeForeign, Message: "the worktree is another machine's: abandon it instead"}
	case tree.EndState == core.TreeLost:
		return &Error{Code: CodeTreeLost, Message: "the worktree was lost: there is nothing of it to remove"}
	}
	var open []core.Operation
	if err := c.tx.List(c.ctx, &open, store.Where(store.Eq("worktree_id", tree.ID), store.In("state", core.OpenOpStates))); err != nil {
		return err
	}
	for _, o := range open {
		if o.Kind != core.OpRemove || o.State != core.OpUnresolved || o.Binding != binding {
			return &Error{Code: CodeTreeBusy, Message: "an operation on the worktree is under way"}
		}
		if err := c.setOp(&o, map[string]any{"state": core.OpClosed, "ended_by": c.actor.UserID, "ended_at": c.at}, store.Eq("state", core.OpUnresolved)); err != nil {
			return err
		}
	}
	if err := c.treeOpen(tree.ID); err != nil {
		return err
	}
	if tree.Live() && tree.Disk == core.DiskNone {
		_, err := c.setTree(tree.ID, map[string]any{"end_state": core.TreeRemoved, "ended_at": c.at, "ended_by": c.actor.UserID},
			store.Eq("end_state", ""))
		c.ref, c.key = tree.ID, seam.Removed
		if err == nil {
			err = c.closeMergeDecisions(store.Eq("worktree_id", tree.ID), "tree_ended")
		}
		return err
	}
	if no, err := c.removalGuard(tree); err != nil || no != nil {
		if no != nil {
			return opRefused(no)
		}
		return err
	}
	op := core.Operation{ID: id.New(), WorkspaceID: c.ws, Kind: core.OpRemove, Origin: core.OpByPerson, SourceID: tree.SourceID, WorktreeID: tree.ID,
		TaskID: tree.TaskID, Binding: binding, State: core.OpQueued, AskedBy: c.actor.UserID, RequestID: a.RequestID, Intent: intent, CreatedAt: c.at}
	if a.Confirms != "" {
		var inv core.Inventory
		if there, err := store.Find(c.ctx, c.tx, &inv, store.Eq("id", a.Confirms), store.Eq("worktree_id", tree.ID)); err != nil || !there {
			return cmpErr(err, invalid("confirms", "confirms names an inventory of this worktree's removal"))
		}
		if n, err := c.tx.Count(c.ctx, "operations", store.Eq("inventory_id", inv.ID)); err != nil || n > 0 {
			return cmpErr(err, invalid("confirms", "that inventory was confirmed already: remove again to see what is there now"))
		}
		op.InventoryID = inv.ID
	}
	return c.insertOp(op, nil)
}

type worktreeAbandonArgs struct {
	Worktree string `json:"worktree" quadit:"required"`
	// Expect is the tree's row version the person saw.
	Expect struct {
		Version int64 `json:"version"`
	} `json:"expect" quadit:"required"`
	Words string `json:"words"`
}

// worktreeAbandon ends a live tree abandoned by a person (3.6), at any disk,
// which is kept and never touched (a making one becomes unknown, H8); the
// one way out of a foreign tree. Refused while a claim or an operation owns
// it.
func worktreeAbandon(c *cx, a worktreeAbandonArgs) error {
	tree, err := c.treeFor(a.Worktree, "abandoning a worktree")
	if err != nil {
		return err
	}
	switch {
	case !tree.Live():
		return conflictErr("the worktree ended %s already", tree.EndState)
	case a.Expect.Version != tree.UpdatedSeq:
		return &Error{Code: CodeStale, Message: "the worktree changed since you looked: look again"}
	}
	if err := c.treeOpen(tree.ID); err != nil {
		return err
	}
	set := map[string]any{"end_state": core.TreeAbandoned, "ended_at": c.at, "ended_by": c.actor.UserID, "end_words": strings.TrimSpace(a.Words)}
	if tree.Disk == core.DiskMaking {
		set["disk"] = core.DiskUnknown
	}
	if _, err := c.setTree(tree.ID, set, store.Eq("end_state", "")); err != nil {
		return err
	}
	c.ref, c.key = tree.ID, "worktree"
	return c.closeMergeDecisions(store.Eq("worktree_id", tree.ID), "tree_ended")
}

// worktreeAcceptLoss is a project admin's acceptance of a lost tree's loss
// (3.6): its dependents are released.
func worktreeAcceptLoss(c *cx, a struct {
	Worktree string `json:"worktree" quadit:"required"`
}) error {
	tree, err := c.treeFor(a.Worktree, "accepting a worktree's loss")
	if err != nil {
		return err
	}
	if tree.EndState != core.TreeLost {
		return conflictErr("the worktree is not lost")
	}
	c.ref, c.key = tree.ID, "worktree"
	if tree.EndedBy != "" {
		return nil
	}
	_, err = c.setTree(tree.ID, map[string]any{"ended_by": c.actor.UserID}, store.Null("ended_by"))
	return err
}

// opFor reads an operation a person names, with its project for the act.
func (c *cx) opFor(ref string) (core.Operation, error) {
	var op core.Operation
	if !id.Valid(ref) {
		return op, notFound("operation", ref)
	}
	if there, err := store.Find(c.ctx, c.tx, &op, store.Eq("id", ref)); err != nil || !there {
		return op, cmpErr(err, notFound("operation", ref))
	}
	return op, nil
}

// opProject is the project of an operation's source.
func (c *cx) opProject(op core.Operation) (string, error) {
	var tree core.Worktree
	err := c.tx.Get(c.ctx, &tree, store.Eq("id", op.WorktreeID))
	return tree.ProjectID, err
}

// operationCancel cancels a queued operation (3.7), by its asker (a
// person) or a project admin: never one started.
func operationCancel(c *cx, a idArgs) error {
	op, err := c.opFor(a.ID)
	if err != nil {
		return err
	}
	project, err := c.opProject(op)
	if err != nil {
		return err
	}
	if op.AskedBy != c.actor.UserID || c.actor.Kind != core.KindPerson || c.run != nil {
		if err := c.projectAdmin(project, "canceling another's operation"); err != nil {
			return err
		}
	}
	c.answerOp(op)
	switch op.State {
	case core.OpCanceled:
		return nil
	case core.OpQueued:
	default:
		return conflictErr("the operation is %s: only a queued one is canceled", op.State)
	}
	if err := c.setOp(&op, map[string]any{"state": core.OpCanceled, "outcome": "by_person", "ended_by": c.actor.UserID, "ended_at": c.at},
		store.Eq("state", core.OpQueued)); err != nil {
		return err
	}
	if m, err := c.opMerge(op); err != nil || m == nil || !m.Unreviewed {
		return err
	}
	return c.reviewAfterMerge(op.TaskID)
}

type operationCloseArgs struct {
	ID    string `json:"id" quadit:"required"`
	Words string `json:"words"`
	// RequestID is the new removal's, when an unresolved removal is asked
	// again; made when left out.
	RequestID string `json:"request_id"`
}

// operationClose is a project admin's close of an unresolved or foreign
// operation (3.7): a foreign one is closed by its row alone; an unresolved
// removal of this binding is asked again (closed, and a new removal
// queued); an unresolved merge of this binding goes to the holder as an
// op_close request, which reads the base tip (Key "request").
func operationClose(c *cx, a operationCloseArgs) error {
	op, err := c.opFor(a.ID)
	if err != nil {
		return err
	}
	project, err := c.opProject(op)
	if err != nil {
		return err
	}
	if err := c.projectAdmin(project, "closing an operation"); err != nil {
		return err
	}
	hold, err := heldBy(c.ctx, c.e.st.Install())
	if err != nil {
		return err
	}
	foreign := op.Binding != hold.Binding && slices.Contains(core.OpenOpStates, op.State)
	switch {
	case op.State == core.OpClosed:
		c.answerOp(op)
		return nil
	case foreign:
		c.answerOp(op)
		return c.setOp(&op, map[string]any{"state": core.OpClosed, "ended_by": c.actor.UserID, "ended_at": c.at, "diagnostics": cutText(a.Words, diagnosticsMost)},
			store.In("state", core.OpenOpStates))
	case op.State != core.OpUnresolved:
		return conflictErr("the operation is %s: only an unresolved or another machine's operation is closed", op.State)
	case op.Kind == core.OpRemove:
		return worktreeRemove(c, worktreeRemoveArgs{Worktree: op.WorktreeID, RequestID: cmpStr(a.RequestID, id.New())})
	}
	var m core.OperationMerge
	if err := c.tx.Get(c.ctx, &m, store.Eq("operation_id", op.ID)); err != nil {
		return err
	}
	var src core.ProjectSource
	if err := c.tx.Get(c.ctx, &src, store.Eq("id", op.SourceID)); err != nil {
		return err
	}
	// An op_close names its workspace, not its project (only a source's
	// requests do: the host_requests CHECK).
	q, err := askHost(c.ctx, c.tx, c.at, c.actor.UserID, c.ws, "", core.RequestOpClose,
		seam.OpCloseArgs{Op: op.ID, Source: mergeSource(src, m), Head: m.Head})
	if err != nil {
		return err
	}
	c.ref, c.key = q.ID, "request"
	return nil
}

func cmpStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// answerOpClose completes an op_close the holder answered done (3.7): the
// unresolved merge closed by its asker, and its tree ended merged when the
// tip read contains the head.
func (r *Runner) answerOpClose(c *cx, q core.HostRequest, a seam.Answer) error {
	var args seam.OpCloseArgs
	var tip seam.TipRead
	if json.Unmarshal(q.Args, &args) != nil || a.State != seam.AnswerDone || json.Unmarshal(a.Body, &tip) != nil {
		return r.answered(c.tx, q, a.State, a.Reason, a.Body)
	}
	var op core.Operation
	if there, err := store.Find(c.ctx, c.tx, &op, store.Eq("id", args.Op)); err != nil || !there || op.State != core.OpUnresolved {
		if err != nil {
			return err
		}
		return r.answered(c.tx, q, seam.AnswerRefused, "not_found", nil) // no unresolved operation of that id now
	}
	if err := c.as(q.AskedBy); err != nil {
		return err
	}
	if err := c.setOp(&op, map[string]any{"state": core.OpClosed, "ended_by": q.AskedBy, "ended_at": c.at}, store.Eq("state", core.OpUnresolved)); err != nil {
		return err
	}
	answer := map[string]any{"tip": tip.Tip, "contains": tip.Contains}
	if tip.Contains {
		var tree core.Worktree
		if err := c.tx.Get(c.ctx, &tree, store.Eq("id", op.WorktreeID)); err != nil {
			return err
		}
		if tree.Live() && tree.OpenedAt != 0 {
			if _, err := c.setTree(tree.ID, map[string]any{"end_state": core.TreeMerged, "ended_at": c.at, "end_words": "found merged"},
				store.Eq("end_state", "")); err != nil {
				return err
			}
			if err := c.mergedDone(op.TaskID); err != nil {
				return err
			}
			if err := c.closeMergeDecisions(store.Eq("worktree_id", tree.ID), "tree_ended"); err != nil {
				return err
			}
			answer["outcome"] = seam.AlreadyIn
		}
	}
	body, err := json.Marshal(answer)
	if err != nil {
		return err
	}
	return r.answered(c.tx, q, seam.AnswerDone, "", body)
}

// mergeIsPersons is why an agent neither answers nor closes a merge
// decision (2.7): the agent that asked never closes its own.
const mergeIsPersons = "a merge decision is a person's: an agent neither answers nor closes one"

type decisionMergePickArgs struct {
	ID     string `json:"id" quadit:"required"`
	Answer string `json:"answer" quadit:"required"` // yes or no
}

// mergeDecision reads a merge decision and its link, for a person who
// reaches its chat.
func (c *cx) mergeDecision(ref string) (core.Decision, core.MergeApproval, Work, error) {
	var d core.Decision
	var l core.MergeApproval
	if !id.Valid(ref) {
		return d, l, Work{}, notFound("decision", ref)
	}
	if there, err := store.Find(c.ctx, c.tx, &d, store.Eq("id", ref)); err != nil || !there {
		return d, l, Work{}, cmpErr(err, notFound("decision", ref))
	}
	if d.Kind != core.DecisionMerge {
		return d, l, Work{}, invalid("decision", "this is not a merge decision: answer it with decision.pick")
	}
	o, err := c.ownerInReach(d.ThreadID, "decision", ref)
	if err != nil {
		return d, l, Work{}, err
	}
	if err := c.tx.Get(c.ctx, &l, store.Eq("decision_id", d.ID)); err != nil {
		return d, l, Work{}, err
	}
	return d, l, o.work, nil
}

// decisionMergePick answers a merge decision (2.7, 3.7): a person with
// write reach on the task's project who reaches the chat. Yes queues the
// approved merge from the link's tuple, while it still holds; no declines.
// Either way the decision ends picked; a tuple that no longer holds, a
// busy tree and a day gone by are said in the link's answer.
func decisionMergePick(c *cx, a decisionMergePickArgs) error {
	if c.run != nil || c.actor.Kind != core.KindPerson {
		return forbidden(mergeIsPersons)
	}
	if a.Answer != "yes" && a.Answer != "no" {
		return oneOf("answer", "answer", a.Answer, []string{"yes", "no"})
	}
	d, l, chat, err := c.mergeDecision(a.ID)
	if err != nil {
		return err
	}
	var ask core.Operation
	if err := c.tx.Get(c.ctx, &ask, store.Eq("id", l.AskOperationID)); err != nil {
		return err
	}
	var tree core.Worktree
	if err := c.tx.Get(c.ctx, &tree, store.Eq("id", l.WorktreeID)); err != nil {
		return err
	}
	if !c.actor.Scope.MayRead(tree.ProjectID) || c.actor.Scope != nil && c.actor.Scope.ReadOnly || !c.actor.Role.AtLeast(core.RoleMember) {
		return forbidden("a merge decision is answered by one who writes in the task's project")
	}
	if err := c.mayWriteIn(tree.ProjectID); err != nil {
		return err
	}
	c.ref, c.key = d.ID, chat.Key
	if d.State != core.StateOpen {
		return conflictErr("this decision was answered already")
	}
	outcome, answer := "declined", "declined"
	var queued *core.Operation
	switch {
	case a.Answer == "no":
	case c.at-d.CreatedAt > approvalLasts.Milliseconds():
		outcome, answer = "approved", "expired"
	default:
		outcome = "approved"
		binding, err := c.holdBinding()
		if err != nil {
			return err
		}
		op := core.Operation{ID: id.New(), WorkspaceID: c.ws, Kind: core.OpMerge, Origin: core.OpByApproval, SourceID: l.SourceID, WorktreeID: l.WorktreeID,
			TaskID: ask.TaskID, Binding: binding, State: core.OpQueued, AskedBy: c.actor.UserID, RequestID: d.ID,
			Intent: intentOf(map[string]any{"decision": d.ID}), CreatedAt: c.at}
		m := core.OperationMerge{OperationID: op.ID, Kind: core.OpMerge, Origin: core.OpByApproval, WorkspaceID: c.ws, WorktreeID: l.WorktreeID,
			SourceID: l.SourceID, SourceRev: l.SourceRev, Branch: l.Branch, Head: l.Head, Base: l.Base, MayPush: l.MayPush,
			ChatThreadID: core.ThreadID(l.ThreadID), ChatKind: core.ThreadChat, DecisionID: d.ID}
		no, err := c.opGuard(op, &m, binding)
		if err != nil {
			return err
		}
		if no == nil {
			if err := c.treeOpen(tree.ID); err != nil {
				no = &opRefusal{reason: "tree_busy", words: err.Error()}
			}
		}
		var src core.ProjectSource
		if no == nil {
			if err := c.tx.Get(c.ctx, &src, store.Eq("id", l.SourceID)); err != nil {
				return err
			}
			if src.Rev != l.SourceRev && (src.PushPolicy == core.PushAfterMerge) != l.MayPush {
				no = refuseOp("changed_since", "the project's push changed since it was asked")
			}
		}
		switch {
		case no == nil:
			answer = "queued"
			if err := c.insertOp(op, &m); err != nil {
				return err
			}
			queued = &op
		case no.reason == "tree_busy" || no.reason == "merge_unresolved":
			answer = "tree_busy"
			c.warnings = append(c.warnings, no.words+": nothing was queued; ask again later")
		default:
			answer = "changed_since"
			c.warnings = append(c.warnings, "changed since it was asked: ask again ("+no.words+")")
		}
	}
	if _, err := c.tx.Update(c.ctx, "merge_approvals", map[string]any{"answer": answer, "answered_at": c.at}, store.Eq("decision_id", d.ID),
		store.Eq("answer", "")); err != nil {
		return err
	}
	if err := c.pickMerge(&d, chat, outcome); err != nil {
		return err
	}
	if queued != nil {
		c.subRef = queued.ID
	}
	c.ref, c.key = d.ID, answer
	return nil
}

// pickMerge writes a merge decision's answer: picked, approved or declined.
func (c *cx) pickMerge(d *core.Decision, t Work, outcome string) error {
	seq := c.tx.NextSeq()
	set := map[string]any{"state": core.StatePicked, "outcome": outcome, "decided_by": c.actor.UserID, "decided_at": c.at, "updated_at": c.at,
		"updated_seq": seq}
	if _, err := c.tx.Update(c.ctx, "decisions", set, store.Eq("id", d.ID), store.Eq("state", core.StateOpen)); err != nil {
		return err
	}
	d.State, d.Outcome, d.DecidedBy, d.DecidedAt, d.UpdatedAt, d.UpdatedSeq = core.StatePicked, outcome, c.actor.UserID, c.at, c.at, seq
	if err := c.touchWork(t, seq); err != nil {
		return err
	}
	if err := fillMerge(c.ctx, c.tx, d); err != nil {
		return err
	}
	if err := c.emit(event{seq: seq, typ: "decision.picked", entity: "decision", entityID: d.ID, place: t.place(), data: core.EventData{Row: *d, Key: &t.Key}}); err != nil {
		return err
	}
	return c.readQuestion(*d)
}

// decisionMergeClose closes an open merge decision (2.7): the asked
// person or a project admin who reaches the chat; never the agent that
// asked.
func decisionMergeClose(c *cx, a struct {
	ID string `json:"id" quadit:"required"`
}) error {
	if c.run != nil || c.actor.Kind != core.KindPerson {
		return forbidden(mergeIsPersons)
	}
	d, l, chat, err := c.mergeDecision(a.ID)
	if err != nil {
		return err
	}
	if d.AskedID != c.actor.UserID {
		var tree core.Worktree
		if err := c.tx.Get(c.ctx, &tree, store.Eq("id", l.WorktreeID)); err != nil {
			return err
		}
		if err := c.projectAdmin(tree.ProjectID, "closing a merge decision asked of another"); err != nil {
			return err
		}
	}
	c.ref, c.key = d.ID, chat.Key
	if d.State != core.StateOpen {
		return nil
	}
	if _, err := c.tx.Update(c.ctx, "merge_approvals", map[string]any{"answer": "closed", "answered_at": c.at}, store.Eq("decision_id", d.ID),
		store.Eq("answer", "")); err != nil {
		return err
	}
	return c.closeQuestion(&d, chat, "")
}

// notMerge refuses a generic decision handler on a merge decision (2.7).
func notMerge(d core.Decision) error {
	if d.Kind == core.DecisionMerge {
		e := invalid("id", "a merge decision is answered with decision.merge.pick and closed with decision.merge.close; it is not changed otherwise")
		e.Reason = ReasonMergeDecision
		return e
	}
	return nil
}
