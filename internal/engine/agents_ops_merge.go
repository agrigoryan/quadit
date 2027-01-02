// Merging a task's branch into its base (design note v3.2, 3.7): when a
// merge may go on, what shows each of its steps and its end, and what
// follows from it.

package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
)

// mergeKind is what every merge is.
var mergeKind = actionKind{
	origins:    []string{core.OpByRun, core.OpByApproval, core.OpByPerson, core.OpBySystem},
	inCheckout: true,
	failures: failures{
		own: []string{"merge_aborted", "tree_missing", "branch_moved", "base_missing", "checkout_dirty", "checkout_busy", "conflict", "not_done",
			"not_handed_off", "no_reach", "expired", "merge_unresolved", "range_too_large"},
		closest: map[string]string{
			"checkout_changed": "changed_since", "not_on_base": "checkout_busy", "base_checked_out": "checkout_busy", "base_moved": "changed_since", "git_busy": "checkout_busy",
			"head_moved": "branch_moved", "branch_checked_out": "checkout_busy", "in_the_way": "checkout_dirty", "unreadable": "changed_since",
			"not_reviewed": "changed_since",
		},
	},
	open: func(ctx context.Context, db store.DB, r opRecord) (action, error) {
		a := merging{opRecord: r}
		return a, db.Get(ctx, &a.m, store.Eq("operation_id", r.op.ID))
	},
	show: showMerges,
	view: viewMerge,
}

// merging is a merge: its operation, and what was asked merged.
type merging struct {
	opRecord
	m core.OperationMerge
}

func (merging) kind() seam.OpKind { return seam.OpMerge }

// showMerges gives merges what was asked merged.
func showMerges(ctx context.Context, db store.DB, facts []*OpFacts) error {
	ids := make([]string, len(facts))
	for i, f := range facts {
		ids[i] = f.Op.ID
	}
	merges, err := store.ListIn[core.OperationMerge](ctx, db, "operation_id", ids)
	if err != nil {
		return err
	}
	byOp := map[string]*core.OperationMerge{}
	for i := range merges {
		byOp[merges[i].OperationID] = &merges[i]
	}
	for _, f := range facts {
		if f.Merge = byOp[f.Op.ID]; f.Merge == nil {
			return fmt.Errorf("merge %s: what was asked merged is not there", f.Op.ID)
		}
	}
	return nil
}

// viewMerge: what a merge made and pushed is every reader's; who asked it,
// where, and the decision put to the chat's person (or why none was) are
// the chat's, for whoever reaches it (A2). Another reader sees that an
// agent asked, when one did.
func viewMerge(f OpFacts, sight OperationSight, res opResult, v *OperationView, pub *publicResult) {
	op := f.Op
	var steps []seam.StepRecord
	for _, st := range f.Steps {
		rec := seam.StepRecord{Name: seam.StepName(st.Step)}
		if json.Unmarshal(st.Data, &rec.Facts) == nil {
			steps = append(steps, rec)
		}
	}
	if m := mergedOf(op, steps); m != nil {
		pub.Merged, pub.Commits = m.OID, m.Commits
	}
	pub.Pushed, pub.PushedCommits, pub.BaseAhead = op.Outcome == seam.MergedPushed, res.PushedCommits, res.BaseAhead
	if res.Asked != nil {
		pub.Head, pub.Base, pub.MayPush = res.Asked.Head, res.Asked.Base, res.Asked.MayPush
	}
	if sight.Origin {
		pub.NoDecision, pub.Decision = res.NoDecision, res.Decision
	}
	if op.Origin != core.OpByRun && op.Origin != core.OpByApproval {
		return
	}
	if !sight.Origin {
		v.ByAgent = op.Origin == core.OpByRun
		return
	}
	m := f.Merge
	v.AskedBy, v.Ask, v.ChatThreadID, v.RunID, v.DecisionID = strPtr(op.AskedBy), &m.Ask, strPtr(string(m.ChatThreadID)), strPtr(m.RunID), strPtr(m.DecisionID)
	v.Origin = op.Origin
}

// guard: the tree is live and made, at the head and the base the merge was
// asked for, its source ready and its policy as it was asked under, no run
// in the tree and no merge unresolved in the checkout, and the task may be
// merged (taskGuard); before the push, the push may still be made too.
func (a merging) guard(c *cx, tree core.Worktree, to seam.StepName) (*opRefusal, error) {
	op, m := *a.op, a.m
	switch {
	case tree.EndState == core.TreeLost:
		return refuseOp("tree_lost", "the worktree was lost"), nil
	case tree.EndState != "":
		return refuseOp("changed_since", "the worktree ended %s", tree.EndState), nil
	case tree.Disk == core.DiskUnknown:
		return refuseOp("tree_unknown", "what is on disk of the worktree is not known"), nil
	case tree.Disk != core.DiskMade:
		return refuseOp("tree_missing", "the worktree is not on disk"), nil
	case tree.RunHead != m.Head:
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
	case src.State != core.SourceReady || src.CheckedBinding != tree.Binding:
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
	if no, err := c.taskGuard(op, m); err != nil || no != nil {
		return no, err
	}
	// A push forbidden since the merge was asked leaves it done, not pushed.
	if to == seam.StepPushingBefore && !mayPush(m, src) {
		return refuseOp("changed_since", "the merge may not push: the project does not push after a merge"), nil
	}
	return nil, nil
}

// next: a merge's steps are one line.
func (merging) next(from seam.StepName) []seam.StepName {
	order := []seam.StepName{seam.StepNone, seam.StepChecked, seam.StepMergingBefore, seam.StepMerged, seam.StepPushingBefore, seam.StepPushed}
	if i := slices.Index(order, from); i >= 0 && i+1 < len(order) {
		return order[i+1 : i+2]
	}
	return nil
}

func (a merging) unproven(_, to seam.StepName, f seam.StepFacts) *seam.Refused {
	m, checked, merged := a.m, a.facts(seam.StepChecked).Checked, a.facts(seam.StepMerged).Merged
	switch to {
	case seam.StepChecked:
		if c := f.Checked; c == nil || c.Head != m.Head || c.BaseBefore == "" || c.PreviewTree == "" {
			return lacks(to, "the base before, the merge's head and the preview's tree")
		}
	case seam.StepMerged:
		if r := f.Merged; r == nil || checked == nil || r.OID == "" || r.Tree == "" || !slices.Equal(r.Parents, []string{checked.BaseBefore, m.Head}) {
			return lacks(to, "the merge commit, its tree, and the base before and the head as its parents")
		}
	case seam.StepPushingBefore:
		if p := f.Push; p == nil || merged == nil || p.URL == "" || p.Expected == "" || p.Base != m.Base || p.Result != merged.OID {
			return lacks(to, "where, the remote tip expected, and the merge's base and result")
		}
	case seam.StepPushed:
		if f.Pushed == nil {
			return lacks(to, "the push's proof")
		}
	}
	return nil
}

// doneMerge are the outcomes of a merge done.
var doneMerge = []string{seam.MergedPushed, seam.MergedNotPushed, seam.MergedPushUnknown, seam.AlreadyIn, seam.Asked}

func (a merging) endRefusal(o seam.Outcome) *seam.Refused {
	last := a.last()
	if o.State == seam.OpFailed {
		if o.Reason == seam.ReasonMergeAborted && last == seam.StepMergingBefore {
			return nil // the runner verified the abort: the checkout as before
		}
		return a.noEvidence("failed " + o.Reason + " after an act begun")
	}
	if !slices.Contains(doneMerge, o.Outcome) {
		return refused("bad_args", "a merge ends done %v, not %q", doneMerge, o.Outcome)
	}
	// A merge that did not push says why, as the runner found it; no other
	// done merge gives a reason; a count of commits no merge made is
	// base_ahead's alone.
	notPushed := o.Outcome == seam.MergedNotPushed || o.Outcome == seam.MergedPushUnknown
	if notPushed != (o.Reason != "") || notPushed && !slices.Contains(core.NotPushedWhys, o.Reason) {
		return refused("bad_args", "a merge done %s gives reason %q (a merge not pushed: one of %v; any other, none)", o.Outcome, o.Reason, core.NotPushedWhys)
	}
	if o.BaseAhead < 0 || o.BaseAhead > 0 && o.Reason != core.NotPushedBaseAhead {
		return refused("bad_args", "base_ahead %d with reason %q", o.BaseAhead, o.Reason)
	}
	checked := a.facts(seam.StepChecked).Checked
	switch o.Outcome {
	case seam.AlreadyIn:
		// The head read in the base before anything was done.
		if last == seam.StepChecked && checked != nil && checked.Head == a.m.Head {
			return nil
		}
	case seam.Asked:
		if a.op.Origin != core.OpByRun {
			return refused("bad_args", "only a run's --ask ends asked")
		}
		if last == seam.StepNone || last == seam.StepChecked {
			return nil
		}
	case seam.MergedNotPushed:
		switch last {
		case seam.StepMerged:
			return nil
		case seam.StepMergingBefore:
			// Recovered (H19): the base tip this operation's merge of the
			// head into the base before.
			if r := o.Recovered; r != nil && r.Merged != nil && r.Merged.OID != "" && checked != nil &&
				slices.Equal(r.Merged.Parents, []string{checked.BaseBefore, a.m.Head}) && r.Merged.Trailer == a.op.ID {
				return nil
			}
		case seam.StepPushingBefore:
			// After the push's intent, only a push proven refused.
			if o.Reason == core.NotPushedRefused {
				return nil
			}
		}
	case seam.MergedPushUnknown:
		if last == seam.StepPushingBefore {
			return nil
		}
	case seam.MergedPushed:
		if last == seam.StepPushed ||
			last == seam.StepPushingBefore && o.Recovered != nil && o.Recovered.RemoteTip != "" && a.facts(seam.StepPushingBefore).Push != nil {
			return nil
		}
	}
	return a.noEvidence(o.Outcome)
}

// place is the merge's: with the base it was asked for, the push it may
// make now, and what its project's git signs in with.
func (a merging) place(r *Runner, src core.ProjectSource) seam.OpSource {
	s := mergeSource(src, a.m)
	if tok, err := r.sourceGitToken(src); err != nil {
		s.AuthMissing = true
	} else {
		s.AuthToken = tok
	}
	return s
}

func (a merging) queued(p *pendingRead, q *seam.QueuedOp) error {
	var err error
	q.Merge, err = p.mergeAsked(*a.op, a.m)
	return err
}

// ending: a merge not pushed keeps why, as the runner gave it (endRefusal
// holds it to core.NotPushedWhys), and base_ahead's count; one asked is put
// to a person.
func (a merging) ending(c *cx, o seam.Outcome, res *opResult) error {
	if o.State != seam.OpDone {
		return nil
	}
	switch o.Outcome {
	case seam.MergedPushed:
		res.PushedCommits = o.PushedCommits
	case seam.MergedNotPushed, seam.MergedPushUnknown:
		res.Reason, res.BaseAhead = o.Reason, o.BaseAhead
	case seam.Asked:
		res.Asked = &mergeTuple{Head: a.m.Head, Base: a.m.Base, MayPush: a.m.MayPush}
		var err error
		res.Decision, res.NoDecision, err = c.askMerge(*a.op, a.m)
		return err
	}
	return nil
}

// ended: how it ended is told, and a tree merged has ended.
func (a merging) ended(c *cx, o seam.Outcome, tree core.Worktree) error {
	if err := c.tellMerge(*a.op, a.m, o.Reason, o.Paths); err != nil {
		return err
	}
	if o.State != seam.OpDone || o.Outcome == seam.Asked || !tree.Live() {
		return nil
	}
	if _, err := c.setTree(tree.ID, map[string]any{"end_state": core.TreeMerged, "ended_at": c.at, "end_words": "merged into " + a.m.Base}); err != nil {
		return err
	}
	if err := c.mergedDone(a.op.TaskID); err != nil {
		return err
	}
	return c.closeMergeDecisions(store.Eq("worktree_id", tree.ID), "tree_ended")
}

func (a merging) refused(c *cx, reason string) error {
	if err := c.tellMerge(*a.op, a.m, reason, nil); err != nil || reason != "not_reviewed" {
		return err
	}
	return c.reviewAfterMerge(a.op.TaskID)
}

// canceled: the chat that asked hears that an approval expired; the review
// a person gave up to merge at once is asked for again.
func (a merging) canceled(c *cx, why string) error {
	switch {
	case why == "expired":
		return c.tellApproval(*a.op, a.m, why, nil)
	case a.m.Unreviewed:
		return c.reviewAfterMerge(a.op.TaskID)
	}
	return nil
}

// close asks the holder to read the base's tip (Key "request"): its answer
// closes the merge, merged when the tip holds it (answerOpClose).
func (a merging) close(c *cx, _ operationCloseArgs) error {
	var src core.ProjectSource
	if err := c.tx.Get(c.ctx, &src, store.Eq("id", a.op.SourceID)); err != nil {
		return err
	}
	// An op_close names its workspace, not its project (only a source's
	// requests do: the host_requests CHECK).
	q, err := askHost(c.ctx, c.tx, c.at, c.actor.UserID, c.ws, "", core.RequestOpClose,
		seam.OpCloseArgs{Op: a.op.ID, Source: mergeSource(src, a.m), Head: a.m.Head})
	if err != nil {
		return err
	}
	c.ref, c.key = q.ID, "request"
	return nil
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
	if _, under, err := c.reads().improving(t.ID); err != nil || under {
		return refuseOp("not_done", "%s is still being improved", t.Key), err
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

// mergeAsked is a queued merge's own facts: its task's key, its head, the
// chat's claim when the run that asked holds one here, and the done
// merges of the same checkout and base.
func (p *pendingRead) mergeAsked(o core.Operation, m core.OperationMerge) (*seam.MergeAsked, error) {
	r, db := p.r, p.db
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
	if had, ok := p.earlier[key]; ok {
		asked.Earlier = had
		return asked, nil
	}
	ems, err := r.earlierMerges(db, m.SourceID, m.Base)
	asked.Earlier, p.earlier[key] = ems, ems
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

// mergeAbroad says a merge decision on a chat is about a task that not all
// the chat's readers may read: one of another project than the chat's (a
// chat of no project: any task's), or, in a person's own chat, of a project
// that person does not reach.
func mergeAbroad(ctx context.Context, db store.DB, chatThread core.ThreadID, taskProject string) (bool, error) {
	var chat core.Chat
	there, err := store.Find(ctx, db, &chat, store.Eq("thread_id", chatThread))
	if err != nil || !there {
		return there, err
	}
	if chat.PersonID == "" {
		return chat.ProjectID != taskProject, nil
	}
	var reader core.Member
	there, err = store.Find(ctx, db, &reader, store.Eq("user_id", chat.PersonID), store.Null("removed_at"))
	return !there || !reader.Scope.MayRead(taskProject), err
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
