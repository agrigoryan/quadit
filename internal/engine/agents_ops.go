// Operations, the engine's side (design note v3.2, 3.7, 3.12): the guards
// every writer of an operation checks again (submission, Start, each
// X:before), what the holder's scan lists of them (Pending), and Start,
// Step and Finish, the one end writer. The runner's words for a refusal
// are its own; the row's outcome is one of the CHECK's, mapped by
// opOutcome, with the runner's reason kept in the result.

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

// The outcomes of a failed operation the row takes (2.6), and of a
// canceled one.
var (
	opFailedAny    = []string{"interrupted", "out_of_time", "changed_since", "source_not_ready", "source_busy", "tree_busy", "in_use", "tree_unknown", "tree_lost"}
	opFailedMerge  = []string{"merge_aborted", "tree_missing", "branch_moved", "base_missing", "checkout_dirty", "checkout_busy", "conflict", "not_done", "not_handed_off", "no_reach", "expired", "merge_unresolved", "range_too_large"}
	opFailedRemove = []string{"needs_confirmation", "digest_changed", "too_large", "unsafe", "branch_checked_out"}
	opDoneMerge    = []string{seam.MergedPushed, seam.MergedNotPushed, seam.MergedPushUnknown, seam.AlreadyIn, seam.Asked}
)

// opReasons maps the runner's own reasons, which the row's CHECK does not
// list, to the outcome closest to them; the runner's word is kept in the
// result as reason.
var opReasons = map[string]map[string]string{
	core.OpMerge: {
		"checkout_changed": "changed_since", "not_on_base": "checkout_busy", "base_moved": "changed_since", "git_busy": "checkout_busy",
		"head_moved": "branch_moved", "branch_checked_out": "checkout_busy", "in_the_way": "checkout_dirty", "unreadable": "changed_since",
		"not_reviewed": "changed_since",
	},
	core.OpRemove: {
		"tree_unclear": "tree_unknown", "changed": "digest_changed", "branch_changed": "changed_since", "act_failed": "unsafe", "not_proven": "unsafe",
		"checked_out_elsewhere": "branch_checked_out", "over_caps": "too_large", "unreadable": "changed_since", "changing": "changed_since",
		"not_linked_worktree": "unsafe", "ref_storage": "unsafe", "object_format": "unsafe", "symbolic_branch": "unsafe",
		"operation_in_progress": "unsafe", "submodule": "unsafe", "nested_repository": "unsafe", "locked_worktree": "unsafe", "fsmonitor": "unsafe",
	},
}

// opOutcome is the row's outcome of a failed operation of kind for the
// runner's reason.
func opOutcome(kind, reason string) string {
	own := opFailedMerge
	if kind == core.OpRemove {
		own = opFailedRemove
	}
	if slices.Contains(opFailedAny, reason) || slices.Contains(own, reason) {
		return reason
	}
	return cmp.Or(opReasons[kind][reason], "changed_since")
}

// intentOf is an operation's intent: the SHA-256 of its arguments'
// canonical JSON (2.6).
func intentOf(args any) string {
	raw, _ := json.Marshal(args)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// The runner's inventory digests are bare hex; the row keeps
// "sha256:<hex>", and it goes back to the runner as it made it. Its ids
// are UUIDs, kept as they are.

func rowDigest(d string) string {
	if strings.HasPrefix(d, "sha256:") {
		return d
	}
	return "sha256:" + d
}

func runnerDigest(d string) string { return strings.TrimPrefix(d, "sha256:") }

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

// opGuard is why op may not go on now, as submission, Start and each
// X:before check it again (3.7): nil when it may.
func (c *cx) opGuard(op core.Operation, m *core.OperationMerge, binding int64) (*opRefusal, error) {
	var tree core.Worktree
	if there, err := store.Find(c.ctx, c.tx, &tree, store.Eq("id", op.WorktreeID)); err != nil || !there {
		return refuseOp("changed_since", "the worktree is gone"), err
	}
	if tree.Binding != binding {
		return refuseOp("changed_since", "the worktree is another machine's"), nil
	}
	if op.Kind == core.OpRemove {
		return c.removalGuard(tree)
	}
	switch {
	case tree.EndState == core.TreeLost:
		return refuseOp("tree_lost", "the worktree was lost"), nil
	case tree.EndState != "":
		return refuseOp("changed_since", "the worktree ended %s", tree.EndState), nil
	case tree.Disk == core.DiskUnknown:
		return refuseOp("tree_unknown", "what is on disk of the worktree is not known"), nil
	case tree.Disk != core.DiskMade:
		return refuseOp("tree_missing", "the worktree is not on disk"), nil
	case m == nil || tree.RunHead != m.Head:
		return refuseOp("changed_since", "the task's branch moved since the merge was asked"), nil
	case tree.Base != m.Base:
		return refuseOp("changed_since", "the worktree's base changed since the merge was asked"), nil
	}
	var src core.ProjectSource
	if there, err := store.Find(c.ctx, c.tx, &src, store.Eq("id", op.SourceID)); err != nil || !there {
		return refuseOp("source_not_ready", "the source is gone"), err
	}
	switch {
	case src.RetiredAt != 0 || src.ID != tree.SourceID:
		return refuseOp("changed_since", "the project's source changed since the merge was asked"), nil
	case src.State != core.SourceReady || src.CheckedBinding != binding:
		return refuseOp("source_not_ready", "the project's source is not ready here"), nil
	case op.Origin == core.OpByRun && !m.Ask && src.MergePolicy == core.MergeAsk,
		op.Origin == core.OpBySystem && src.MergePolicy != core.MergeAuto:
		return refuseOp("changed_since", "the project now asks before a merge"), nil
	}
	if busy, err := c.treeBusy(tree.ID); err != nil || busy {
		return refuseOp("tree_busy", "a run of the task is still under way"), err
	}
	if n, err := c.tx.Count(c.ctx, "operations", store.Eq("source_id", src.ID), store.Eq("kind", core.OpMerge),
		store.Eq("state", core.OpUnresolved), store.Ne("id", op.ID)); err != nil || n > 0 {
		return refuseOp("merge_unresolved", "a merge into this checkout is unresolved: a person closes it first"), err
	}
	return c.taskGuard(op, *m)
}

// pushGuard is the push's own guard at its intent (3.7): the merge was
// asked with its push, and its project still pushes after a merge. A push
// forbidden since leaves the merge done, not pushed.
func (c *cx) pushGuard(op core.Operation, m core.OperationMerge) (*opRefusal, error) {
	var src core.ProjectSource
	if err := c.tx.Get(c.ctx, &src, store.Eq("id", op.SourceID)); err != nil {
		return nil, err
	}
	if !mayPush(m, src) {
		return refuseOp("changed_since", "the merge may not push: the project does not push after a merge"), nil
	}
	return nil, nil
}

// mayPush says a merge pushes: asked with its push, and its project's
// policy after_merge now.
func mayPush(m core.OperationMerge, src core.ProjectSource) bool {
	return m.MayPush && src.PushPolicy == core.PushAfterMerge
}

// mergeSource is the place a merge acts in: its source's, with the base
// it was asked for and the push it may make now (never when either its
// ask or its project's policy forbids it).
func mergeSource(src core.ProjectSource, m core.OperationMerge) seam.OpSource {
	s := opSource(src)
	s.Base, s.Push = m.Base, core.PushNever
	if mayPush(m, src) {
		s.Push = core.PushAfterMerge
	}
	return s
}

// removalGuard is Start's admission of a removal (H21): a tree not lost,
// made or unknown, or making with no live claim, whatever its end, and no
// claim not reaped on it.
func (c *cx) removalGuard(tree core.Worktree) (*opRefusal, error) {
	busy, err := c.treeBusy(tree.ID)
	switch {
	case err != nil:
		return nil, err
	case tree.EndState == core.TreeLost:
		return refuseOp("tree_lost", "the worktree was lost: nothing of it is removed"), nil
	case busy:
		return refuseOp("tree_busy", "a run of the task is still under way in the worktree"), nil
	case tree.Disk == core.DiskMade, tree.Disk == core.DiskUnknown, tree.Disk == core.DiskMaking:
		return nil, nil
	}
	return refuseOp("changed_since", "nothing of the worktree is on disk"), nil
}

// taskGuard is P5's guards of a merge's task (F3): a run's merge while its
// run goes on, of a task done and handed off by its chat, which the run
// still reaches; an approval's while its answerer may write the task and
// the day is not over.
func (c *cx) taskGuard(op core.Operation, m core.OperationMerge) (*opRefusal, error) {
	var t core.Task
	if there, err := store.Find(c.ctx, c.tx, &t, store.Eq("id", op.TaskID), store.Live); err != nil || !there {
		return refuseOp("changed_since", "the task is gone"), err
	}
	if no, err := c.reviewGuard(t, m); err != nil || no != nil {
		return no, err
	}
	if op.Origin == core.OpByPerson {
		// A person's merge (C19ah): the task's status is theirs to judge;
		// no run of the task may be open, and they may still change it.
		if n, err := c.tx.Count(c.ctx, "runs", store.Eq("thread_id", t.ThreadID), store.In("state", core.OpenRunStates), notLeavingReview); err != nil || n > 0 {
			return refuseOp("tree_busy", "a run of %s is open: merge it once the run ends", t.Key), err
		}
		if ok, err := c.writesIn(op.AskedBy, t.ProjectID); err != nil || !ok {
			return refuseOp("no_reach", "the person who asked no longer writes in %s's project", t.Key), err
		}
		return nil, nil
	}
	var st core.Status
	if err := c.tx.Get(c.ctx, &st, store.Eq("id", t.StatusID)); err != nil {
		return nil, err
	}
	if st.Category != core.CatDone {
		return refuseOp("not_done", "%s is not done", t.Key), nil
	}
	if op.Origin == core.OpBySystem {
		// A merge by itself (C19ai): of a task no chat handed off, while no
		// run of it is open.
		if n, err := c.tx.Count(c.ctx, "handoffs", store.Eq("task_id", t.ID)); err != nil || n > 0 {
			return refuseOp("changed_since", "a chat handed %s off since: its chat merges it", t.Key), err
		}
		if n, err := c.tx.Count(c.ctx, "runs", store.Eq("thread_id", t.ThreadID), store.In("state", core.OpenRunStates)); err != nil || n > 0 {
			return refuseOp("tree_busy", "a run of %s is open", t.Key), err
		}
		var tree core.Worktree
		if err := c.tx.Get(c.ctx, &tree, store.Eq("id", op.WorktreeID)); err != nil {
			return nil, err
		}
		if ok, err := c.headOfDone(tree); err != nil || !ok {
			return refuseOp("changed_since", "the head is not one a run of %s ended done at", t.Key), err
		}
		return nil, nil
	}
	if m.ChatThreadID == "" {
		return refuseOp("not_handed_off", "the chat that asked is gone"), nil
	}
	if n, err := c.tx.Count(c.ctx, "handoffs", store.Eq("thread_id", m.ChatThreadID), store.Eq("task_id", t.ID)); err != nil || n == 0 {
		return refuseOp("not_handed_off", "%s is not a task this chat handed off", t.Key), err
	}
	switch op.Origin {
	case core.OpByRun:
		var run core.Run
		if there, err := store.Find(c.ctx, c.tx, &run, store.Eq("id", m.RunID)); err != nil || !there {
			return &opRefusal{reason: "run_ended", words: "the run that asked has ended", canceled: true}, err
		}
		if run.State != core.RunRunning || run.StopRequestedAt != 0 {
			return &opRefusal{reason: "run_ended", words: "the run that asked has ended", canceled: true}, nil
		}
		if ok, err := c.reads().goOn(run); err != nil || !ok {
			return refuseOp("no_reach", "the run no longer reaches %s", t.Key), err
		}
		if run.ProjectID == "" {
			if ok, err := c.writesIn(run.AskedBy, t.ProjectID); err != nil || !ok {
				return refuseOp("no_reach", "the run no longer reaches %s", t.Key), err
			}
			var agent core.Member
			if there, err := store.Find(c.ctx, c.tx, &agent, store.Eq("user_id", run.AgentID), store.Null("removed_at"), store.Null("suspended_at")); err != nil || !there || !agent.Scope.MayRead(t.ProjectID) {
				return refuseOp("no_reach", "the run no longer reaches %s", t.Key), err
			}
		}
	case core.OpByApproval:
		if c.at-op.CreatedAt > approvalLasts.Milliseconds() {
			return refuseOp("expired", "the approval is more than a day old: ask again"), nil
		}
		if ok, err := c.writesIn(op.AskedBy, t.ProjectID); err != nil || !ok {
			return refuseOp("no_reach", "the person who approved no longer writes in %s's project", t.Key), err
		}
	}
	return nil, nil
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

// Pending's operations and clean-ups, as the dispatcher acts on them:
// each with its source's place and what it needs to act without reading
// more.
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
	db := r.e.st.In("")
	earlier := map[[2]string][]seam.EarlierMerge{} // by source and base, read once (S30)
	for _, o := range p.Operations {
		var tree core.Worktree
		if there, err := store.Find(r.ctx, db, &tree, store.Eq("id", o.WorktreeID)); err != nil || !there {
			if err != nil {
				return err
			}
			continue
		}
		q := seam.QueuedOp{ID: o.ID, Kind: opKind(o), Tree: o.WorktreeID, Version: tree.UpdatedSeq, Source: opSource(sources[o.SourceID]),
			Branch: tree.Branch, BaseOID: tree.BaseOID, Made: tree.OpenedAt != 0, Isolation: cmp.Or(tree.Isolation, core.IsolationHost)}
		switch o.Kind {
		case core.OpMerge:
			var m core.OperationMerge
			if err := db.Get(r.ctx, &m, store.Eq("operation_id", o.ID)); err != nil {
				return err
			}
			q.Source = mergeSource(sources[o.SourceID], m)
			if tok, err := r.sourceGitToken(sources[o.SourceID]); err != nil {
				q.Source.AuthMissing = true
			} else {
				q.Source.AuthToken = tok
			}
			if q.Merge, err = r.mergeAsked(db, o, m, earlier); err != nil {
				return err
			}
		case core.OpRemove:
			if o.InventoryID != "" {
				var inv core.Inventory
				if err := db.Get(r.ctx, &inv, store.Eq("id", o.InventoryID)); err != nil {
					return err
				}
				q.Confirms = inventoryRecord(inv)
			}
		}
		w.Operations = append(w.Operations, q)
	}
	for _, t := range p.Cleanups {
		w.Cleanups = append(w.Cleanups, seam.DueTree{Tree: t.ID, Version: t.UpdatedSeq, Source: opSource(sources[t.SourceID]), Branch: t.Branch, Isolation: cmp.Or(t.Isolation, core.IsolationHost)})
	}
	return nil
}

// inventoryRecord is an inventory as the runner made it.
func inventoryRecord(inv core.Inventory) *seam.InventoryRecord {
	rec := &seam.InventoryRecord{ID: inv.ID, Mode: inv.Mode, Digest: runnerDigest(inv.Digest)}
	var wrap struct {
		Record struct {
			FolderID string `json:"folder_id"`
			AdminID  string `json:"admin_id"`
			Branch   string `json:"branch"`
			OID      string `json:"oid"`
			AtRisk   bool   `json:"at_risk"`
		} `json:"record"`
		Facts json.RawMessage `json:"facts"`
	}
	if json.Unmarshal(inv.Facts, &wrap) == nil {
		f := wrap.Record
		rec.FolderID, rec.AdminID, rec.Branch, rec.OID, rec.AtRisk, rec.Facts = f.FolderID, f.AdminID, f.Branch, f.OID, f.AtRisk, wrap.Facts
	}
	return rec
}

// mergeAsked is a queued merge's own facts: its task's key, its head, the
// chat's claim when the run that asked holds one here, and the done
// merges of the same checkout and base.
func (r *Runner) mergeAsked(db store.DB, o core.Operation, m core.OperationMerge, earlier map[[2]string][]seam.EarlierMerge) (*seam.MergeAsked, error) {
	asked := &seam.MergeAsked{Head: m.Head, Ask: m.Ask}
	var t core.Task
	if there, err := store.Find(r.ctx, db, &t, store.Eq("id", o.TaskID)); err != nil {
		return nil, err
	} else if there {
		asked.Key = t.Key
	}
	if m.RunID != "" {
		var run core.Run
		if there, err := store.Find(r.ctx, db, &run, store.Eq("id", m.RunID)); err != nil {
			return nil, err
		} else if there && run.ClaimID != "" && run.ReapedAt == 0 && run.Binding == r.h.Binding() && run.State == core.RunRunning {
			asked.Chat = run.ClaimID
		}
	}
	key := [2]string{m.SourceID, m.Base}
	if had, ok := earlier[key]; ok {
		asked.Earlier = had
		return asked, nil
	}
	ems, err := r.earlierMerges(db, m.SourceID, m.Base)
	asked.Earlier, earlier[key] = ems, ems
	return asked, err
}

// earlierShown is how many done merges of a checkout and base a merge is
// given (the push's range, G18).
const earlierShown = 100

// earlierMerges are the done merges of a source into base, oldest first,
// as C9 records them.
func (r *Runner) earlierMerges(db store.DB, sourceID, base string) ([]seam.EarlierMerge, error) {
	ops, merges, err := r.e.st.Install().MergedInto(r.ctx, sourceID, base, earlierShown)
	if err != nil || len(ops) == 0 {
		return nil, err
	}
	treeIDs, opIDs := make([]string, len(ops)), make([]string, len(ops))
	for i, o := range ops {
		treeIDs[i], opIDs[i] = o.WorktreeID, o.ID
	}
	trees, err := store.ListIn[core.Worktree](r.ctx, db, "id", treeIDs)
	if err != nil {
		return nil, err
	}
	baseOf := map[string]string{}
	for _, t := range trees {
		baseOf[t.ID] = t.BaseOID
	}
	steps, err := opStepsOf(r.ctx, db, opIDs)
	if err != nil {
		return nil, err
	}
	out := make([]seam.EarlierMerge, 0, len(ops))
	for i, o := range slices.Backward(ops) { // oldest first
		e := seam.EarlierMerge{BaseCommit: baseOf[o.WorktreeID], Head: merges[i].Head}
		for _, s := range steps[o.ID] {
			if s.Facts.Checked != nil {
				e.Before = s.Facts.Checked.BaseBefore
			}
		}
		if res := mergedOf(o, steps[o.ID]); res != nil {
			e.Result, e.MergeCommit = res.OID, len(res.Parents) == 2
		}
		out = append(out, e)
	}
	return out, nil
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

// mergeTuple is what an --ask checked: what a person is asked to approve.
type mergeTuple struct {
	Head    string `json:"head"`
	Base    string `json:"base"`
	MayPush bool   `json:"may_push"`
}

// mergedOf is the merge commit an ended merge made: its merged step's, or
// the evidence recovered.
func mergedOf(o core.Operation, steps []seam.StepRecord) *seam.MergeResult {
	for _, s := range steps {
		if s.Facts.Merged != nil {
			return s.Facts.Merged
		}
	}
	var res opResult
	if json.Unmarshal(o.Result, &res) == nil {
		if res.Merged != nil {
			return res.Merged
		}
		if res.Recovered != nil && res.Recovered.Merged != nil {
			return res.Recovered.Merged
		}
	}
	return nil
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

// opMerge is a merge's own row; nil for a removal.
func (c *cx) opMerge(op core.Operation) (*core.OperationMerge, error) {
	if op.Kind != core.OpMerge {
		return nil, nil
	}
	var m core.OperationMerge
	return &m, c.tx.Get(c.ctx, &m, store.Eq("operation_id", op.ID))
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
		m, err := c.opMerge(*op)
		if err != nil {
			return err
		}
		if no, err = c.opGuard(*op, m, r.h.Binding()); err != nil {
			return err
		}
		if no != nil {
			return c.refuseStart(op, no)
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
func (c *cx) refuseStart(op *core.Operation, no *opRefusal) error {
	res, _ := json.Marshal(opResult{Reason: no.reason})
	if no.canceled {
		return c.setOp(op, map[string]any{"state": core.OpCanceled, "outcome": "run_ended", "diagnostics": no.words, "ended_at": c.at},
			store.Eq("state", core.OpQueued))
	}
	if err := c.setOp(op, map[string]any{"state": core.OpFailed, "outcome": opOutcome(op.Kind, no.reason), "result": json.RawMessage(res),
		"diagnostics": no.words, "started_at": c.at, "ended_at": c.at}, store.Eq("state", core.OpQueued)); err != nil {
		return err
	}
	if err := c.tellMerge(*op, no.reason, nil); err != nil || no.reason != "not_reviewed" {
		return err
	}
	return c.reviewAfterMerge(op.TaskID)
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
			CreatedAt: c.at, StartedAt: c.at, UpdatedSeq: c.tx.NextSeq()}
		if err := c.tx.Insert(c.ctx, op); err != nil {
			return err
		}
		return c.opChanged(op.ID, true)
	}))
}

// Step writes a step of a running operation of this binding, by
// compare-and-set on its last step (3.7). Before an irreversible act the
// guards are checked again; a refusal writes nothing. inspected writes the
// removal's inventory.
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
		ev, err := c.opEvidence(*op)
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
			if no, err = c.opGuard(*op, ev.m, r.h.Binding()); err != nil || no != nil {
				return err
			}
			if to == seam.StepPushingBefore {
				if no, err = c.pushGuard(*op, *ev.m); err != nil || no != nil {
					return err
				}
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
		if to == seam.StepInspected && facts.Inventory != nil {
			if err := c.writeInventory(*op, *facts.Inventory, r.h.Binding()); err != nil {
				return err
			}
		}
		return c.setOp(op, map[string]any{"step": string(to), "steps": op.Steps + 1}, store.Eq("state", core.OpRunning), store.Eq("step", string(from)))
	})
	if err == nil && no != nil {
		return refused(no.reason, "%s", no.words)
	}
	return err
}

// writeInventory writes a removal's inventory once, with the runner's
// record's identities kept beside its mode's facts.
func (c *cx) writeInventory(op core.Operation, rec seam.InventoryRecord, binding int64) error {
	ident, err := json.Marshal(map[string]any{"folder_id": rec.FolderID, "admin_id": rec.AdminID, "branch": rec.Branch, "oid": rec.OID, "at_risk": rec.AtRisk})
	if err != nil {
		return err
	}
	modeFacts := json.RawMessage(rec.Facts)
	if len(modeFacts) == 0 {
		modeFacts = json.RawMessage("null")
	}
	facts, err := json.Marshal(map[string]json.RawMessage{"record": ident, "facts": modeFacts})
	if err != nil {
		return err
	}
	return c.tx.Insert(c.ctx, core.Inventory{ID: rec.ID, WorkspaceID: op.WorkspaceID, OperationID: op.ID, Kind: core.OpRemove,
		WorktreeID: op.WorktreeID, Binding: binding, Mode: rec.Mode, Digest: rowDigest(rec.Digest), Facts: facts, At: c.at})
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
		ev, err := c.opEvidence(*op)
		if err != nil {
			return err
		}
		if why := ev.endRefusal(o); why != nil {
			return why
		}
		return c.finish(op, o)
	})
}

// finish writes an operation's end and what follows from it.
func (c *cx) finish(op *core.Operation, o seam.Outcome) error {
	res := opResult{Paths: o.Paths, Merged: o.Merged, Recovered: o.Recovered}
	if o.State == seam.OpDone && o.Outcome == seam.MergedPushed {
		res.PushedCommits = o.PushedCommits
	}
	if o.Inventory != "" {
		if !id.Valid(o.Inventory) {
			return refused("bad_args", "the inventory %q is no UUID", o.Inventory)
		}
		res.Inventory = o.Inventory
	}
	set := map[string]any{"state": string(o.State), "diagnostics": cutText(o.Words, diagnosticsMost)}
	switch o.State {
	case seam.OpDone:
		set["outcome"], set["ended_at"] = o.Outcome, c.at
	case seam.OpFailed:
		set["outcome"], set["ended_at"] = opOutcome(op.Kind, o.Reason), c.at
		if set["outcome"] != o.Reason {
			res.Reason = o.Reason
		}
	case seam.OpUnresolved:
		res.Reason = o.Reason
	}
	var tree core.Worktree
	if err := c.tx.Get(c.ctx, &tree, store.Eq("id", op.WorktreeID)); err != nil {
		return err
	}
	m, err := c.opMerge(*op)
	if err != nil {
		return err
	}
	// A merge not pushed keeps why, as the runner gave it (endRefusal
	// holds it to core.NotPushedWhys), and base_ahead's count.
	why := o.Reason
	if o.State == seam.OpDone && (o.Outcome == seam.MergedNotPushed || o.Outcome == seam.MergedPushUnknown) {
		res.Reason, res.BaseAhead = why, o.BaseAhead
	}
	if o.State == seam.OpDone && o.Outcome == seam.Asked {
		res.Asked = &mergeTuple{Head: m.Head, Base: m.Base, MayPush: m.MayPush}
		decision, why, err := c.askMerge(*op, *m)
		if err != nil {
			return err
		}
		res.Decision, res.NoDecision = decision, why
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return err
	}
	set["result"] = json.RawMessage(raw)
	if err := c.setOp(op, set, store.Eq("state", core.OpRunning)); err != nil {
		return err
	}
	if err := c.tellMerge(*op, why, o.Paths); err != nil {
		return err
	}
	treeSet := map[string]any{}
	switch {
	case op.Kind == core.OpMerge && o.State == seam.OpDone && o.Outcome != seam.Asked && tree.Live():
		treeSet["end_state"], treeSet["ended_at"], treeSet["end_words"] = core.TreeMerged, c.at, "merged into "+m.Base
	case op.Kind == core.OpRemove && o.State == seam.OpDone:
		treeSet["disk"] = core.DiskGone
		if tree.Live() {
			treeSet["end_state"], treeSet["ended_at"], treeSet["ended_by"] = core.TreeRemoved, c.at, nilIfEmpty(op.AskedBy)
		}
	case op.Kind == core.OpRemove && o.State == seam.OpUnresolved:
		treeSet["disk"] = core.DiskUnknown
	}
	if len(treeSet) == 0 {
		return nil
	}
	if _, err := c.setTree(tree.ID, treeSet); err != nil {
		return err
	}
	if treeSet["end_state"] == core.TreeMerged {
		if err := c.mergedDone(op.TaskID); err != nil {
			return err
		}
	}
	if _, ended := treeSet["end_state"]; ended {
		return c.closeMergeDecisions(store.Eq("worktree_id", tree.ID), "tree_ended")
	}
	return nil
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

// askMerge puts an --ask's merge to the person its run is for (3.7): a
// merge decision on the chat, with its link, while the run goes on;
// otherwise why there is none.
func (c *cx) askMerge(op core.Operation, m core.OperationMerge) (decision, why string, err error) {
	var run core.Run
	if there, err := store.Find(c.ctx, c.tx, &run, store.Eq("id", m.RunID)); err != nil || !there || m.ChatThreadID == "" ||
		run.State != core.RunRunning || run.StopRequestedAt != 0 || run.AskedBy == "" {
		return "", "run_ended", err
	}
	t, err := c.work(m.ChatThreadID)
	if err != nil {
		return "", "", err
	}
	var task core.Task
	if err := c.tx.Get(c.ctx, &task, store.Eq("id", op.TaskID)); err != nil {
		return "", "", err
	}
	if err := c.as(run.AgentID); err != nil {
		return "", "", err
	}
	q := "Merge " + task.Key + " (" + m.Branch + " at " + shortOID(m.Head) + ") into " + m.Base
	if m.MayPush {
		q += " and push to origin"
	}
	tuple := &core.MergeAsked{TaskKey: task.Key, Branch: m.Branch, Head: m.Head, Base: m.Base, MayPush: m.MayPush}
	if abroad, err := mergeAbroad(c.ctx, c.tx, m.ChatThreadID, task.ProjectID); err != nil {
		return "", "", err
	} else if abroad {
		// The chat's readers may not read the task's project: neutral
		// words, and no tuple (A9).
		q, tuple = "Merge the work of a task of another project that this chat handed off", &core.MergeAsked{}
	}
	did, err := c.claimID("id", "decision", "")
	if err != nil {
		return "", "", err
	}
	d := core.Decision{ID: did, WorkspaceID: c.ws, ThreadID: m.ChatThreadID, Kind: core.DecisionMerge, Question: q + "?", State: core.StateOpen,
		AskedID: run.AskedBy, CreatedBy: run.AgentID, CreatedAt: c.at, UpdatedAt: c.at, Merge: tuple}
	if err := c.insertDecision(&d, t, decisionOpenArgs{}); err != nil {
		return "", "", err
	}
	if err := c.tx.Insert(c.ctx, core.MergeApproval{DecisionID: d.ID, DecisionKind: core.DecisionMerge, WorkspaceID: c.ws, ThreadID: string(m.ChatThreadID),
		AskOperationID: op.ID, Ask: true, WorktreeID: m.WorktreeID, SourceID: m.SourceID, SourceRev: m.SourceRev, Branch: m.Branch, Head: m.Head,
		Base: m.Base, MayPush: m.MayPush}); err != nil {
		return "", "", err
	}
	return d.ID, "", c.putQuestion(d, t)
}

// mergeAbroad says a merge decision on a chat is about a task of another
// project than the chat's (a chat of no project: any task's).
func mergeAbroad(ctx context.Context, db store.DB, chatThread core.ThreadID, taskProject string) (bool, error) {
	var chat core.Chat
	there, err := store.Find(ctx, db, &chat, store.Eq("thread_id", chatThread))
	if err != nil || !there {
		return there, err
	}
	return chat.ProjectID != taskProject, nil
}

func shortOID(oid string) string { return oid[:min(len(oid), 12)] }

// closeMergeDecisions closes the open merge decisions whose link cond
// selects, with answer (tree_ended, gone, closed).
func (c *cx) closeMergeDecisions(cond store.Cond, answer string) error {
	var links []core.MergeApproval
	if err := c.tx.List(c.ctx, &links, store.Where(cond, store.Eq("answer", ""))); err != nil {
		return err
	}
	for _, l := range links {
		var d core.Decision
		if err := c.tx.Get(c.ctx, &d, store.Eq("id", l.DecisionID)); err != nil {
			return err
		}
		if _, err := c.tx.Update(c.ctx, "merge_approvals", map[string]any{"answer": answer, "answered_at": c.at},
			store.Eq("decision_id", l.DecisionID), store.Eq("answer", "")); err != nil {
			return err
		}
		if d.State == core.StateOpen {
			t, err := c.work(d.ThreadID)
			if err != nil {
				return err
			}
			if err := c.closeQuestion(&d, t, ""); err != nil {
				return err
			}
		}
	}
	return nil
}
