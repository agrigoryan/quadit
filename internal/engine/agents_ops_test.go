package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/wire"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// The commits of the scene: the base the tree was cut from, the head its
// run ended at, the merge commit.
var (
	baseB0  = strings.Repeat("0", 40)
	headH1  = strings.Repeat("1", 40)
	mergeM1 = strings.Repeat("2", 40)
	// previewT1 is the preview's tree, and the merge commit's.
	previewT1 = strings.Repeat("3", 40)
)

// mergeScene is a chat's run, running, that handed off a done task whose
// tree is live and made under the hold, with a head its run ended at.
type mergeScene struct {
	*seamWorld
	alpha string
	chat  string // the chat's key
	run   *seam.Grant
	key   string // the task's
	tree  string
}

func mergeWorld(t *testing.T, st store.Store) *mergeScene {
	t.Helper()
	sw := held(t, st, "SVA")
	sw.worktrees(host{}, "SVA")
	sw.install("project_sources", map[string]any{"checked_binding": sw.h.Binding(), "merge_policy": core.MergeAuto}, store.Eq("project_id", sw.projectID("SVA")))
	var alpha core.Member
	sw.ok("alpha", sw.db().Get(sw.ctx(), &alpha, store.Eq("handle", "alpha")))
	ms := &mergeScene{seamWorld: sw, alpha: alpha.UserID}
	ms.chat = sw.chat(sw.owner.ID, "@alpha", "Draw the boss, then merge it")
	sw.k.pass(engine.HoldQuiet + time.Second)
	ms.run = sw.grant()
	sw.ok("preparing", sw.r.Preparing(ms.run.Ref))
	sw.ok("launched", sw.r.Launched(ms.run.Ref))
	_, err := sw.r.Accept(ms.run.Ref, seam.Accepted{ID: id.New(), ProgramSession: id.New(), Fresh: true, SessionGen: ms.run.Session.Generation})
	sw.ok("accept", err)
	res, err := sw.asRun(ms.alpha, ms.run.Ref.Run, "task.create", M{"project": "SVA", "title": "Draw the boss"})
	sw.ok("the chat's task", err)
	ms.key = res.Key
	sw.do(sw.owner.ID, "task.update", M{"id": ms.key, "status": "Done"})
	sw.tree(host{}, ms.key, 2, false, false)
	var tree core.Worktree
	sw.ok("the tree", sw.db().Get(sw.ctx(), &tree, store.Eq("task_id", sw.task(ms.key).ID)))
	ms.tree = tree.ID
	sw.install("worktrees", map[string]any{"binding": sw.h.Binding(), "run_head": headH1, "run_head_at": 1, "base_oid": baseB0}, store.Eq("id", tree.ID))
	return ms
}

func (ms *mergeScene) op(opID string) core.Operation {
	ms.t.Helper()
	var op core.Operation
	ms.ok("the operation", ms.db().Get(ms.ctx(), &op, store.Eq("id", opID)))
	return op
}

func (ms *mergeScene) worktree() core.Worktree {
	ms.t.Helper()
	var tree core.Worktree
	ms.ok("the tree", ms.db().Get(ms.ctx(), &tree, store.Eq("id", ms.tree)))
	return tree
}

// merge asks the merge as the chat's run.
func (ms *mergeScene) merge(ask bool, request string) (*engine.Result, error) {
	return ms.asRun(ms.alpha, ms.run.Ref.Run, "task.merge", M{"task": ms.key, "ask": ask, "request_id": request})
}

// queued is the scan's operation opID.
func (ms *mergeScene) queued(opID string) seam.QueuedOp {
	ms.t.Helper()
	for _, q := range ms.pending().Operations {
		if q.ID == opID {
			return q
		}
	}
	ms.t.Fatalf("operation %s is not pending", opID)
	return seam.QueuedOp{}
}

// TestAMergeIsAskedApprovedAndMerged: a chat's run asks a merge of the task
// it handed off, the source's policy ask turning it into an --ask; the
// same request id joins it and another intent is refused; the holder
// lists it with its chat's claim, starts it, checks it and ends it asked,
// which puts a merge decision to the chat's person. The generic answer is
// refused; the merge's own queues the approved merge, which merges: the
// tree ends merged, and the clean-up obligation starts.
func TestAMergeIsAskedApprovedAndMerged(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ms := mergeWorld(t, st)
		ms.install("project_sources", map[string]any{"merge_policy": core.MergeAsk}, store.Eq("project_id", ms.projectID("SVA")))
		req := id.New()
		res, err := ms.merge(false, req)
		ms.ok("merge", err)
		ask := res.Ref
		if again, err := ms.merge(false, req); err != nil || again.Ref != ask {
			t.Fatalf("the same request again: %v, %v", again, err)
		}
		if _, err := ms.merge(true, req); err == nil || !strings.Contains(err.Error(), "another request") {
			t.Fatalf("another intent under the same request id: %v", err)
		}
		if _, err := ms.asRun(ms.alpha, ms.run.Ref.Run, "task.merge", M{"task": ms.key, "request_id": id.New()}); err == nil {
			t.Fatal("a second merge while one is open")
		}

		q := ms.queued(ask)
		if q.Kind != seam.OpMerge || q.Tree != ms.tree || q.Merge == nil || !q.Merge.Ask || q.Merge.Head != headH1 || q.Merge.Key != ms.key ||
			q.Merge.Chat != ms.run.Ref.ClaimID || q.BaseOID != baseB0 || !q.Made {
			t.Fatalf("the queued merge: %+v %+v", q, q.Merge)
		}
		ms.ok("start", ms.r.Start(ms.fence(), seam.OpStart{ID: ask, Kind: seam.OpMerge, Tree: ms.tree, Version: q.Version}))
		ms.ok("start again", ms.r.Start(ms.fence(), seam.OpStart{ID: ask, Kind: seam.OpMerge, Tree: ms.tree, Version: q.Version}))
		if _, ok := seam.AsRefused(ms.r.Step(ms.fence(), ask, seam.StepNone, seam.StepInspected, seam.StepFacts{})); !ok {
			t.Fatal("a removal's step in a merge")
		}
		ms.ok("checked", ms.r.Step(ms.fence(), ask, seam.StepNone, seam.StepChecked, seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: baseB0, Head: headH1, PreviewTree: previewT1}}))
		if _, ok := seam.AsRefused(ms.r.Finish(ms.fence(), ask, seam.Outcome{State: seam.OpDone, Outcome: seam.MergedNotPushed, Reason: core.NotPushedNever})); !ok {
			t.Fatal("merged without the step that shows it")
		}
		ms.ok("asked", ms.r.Finish(ms.fence(), ask, seam.Outcome{State: seam.OpDone, Outcome: seam.Asked}))
		ms.ok("asked again", ms.r.Finish(ms.fence(), ask, seam.Outcome{State: seam.OpDone, Outcome: seam.Asked}))
		op := ms.op(ask)
		var result struct {
			Decision string `json:"decision"`
		}
		_ = json.Unmarshal(op.Result, &result)
		if op.State != core.OpDone || op.Outcome != seam.Asked || result.Decision == "" || !ms.worktree().Live() {
			t.Fatalf("the --ask's end: %+v", op)
		}
		var d core.Decision
		ms.ok("the merge decision", ms.db().Get(ms.ctx(), &d, store.Eq("id", result.Decision)))
		if d.Kind != core.DecisionMerge || d.AskedID != ms.owner.ID || d.State != core.StateOpen || d.ThreadID != ms.threadOf(ms.chat) {
			t.Fatalf("the merge decision: %+v", d)
		}
		for typ, args := range map[string]M{"decision.pick": {"id": d.ID, "option": "yes"}, "decision.close": {"id": d.ID}} {
			if no := ms.refused(engine.CodeInvalid, ms.owner.ID, typ, args); no.Reason != engine.ReasonMergeDecision {
				t.Fatalf("%s of a merge decision: %+v", typ, no)
			}
		}

		picked := ms.do(ms.owner.ID, "decision.merge.pick", M{"id": d.ID, "answer": "yes"})
		if picked.Key != "queued" {
			t.Fatalf("the approval: %+v", picked)
		}
		var approved []core.Operation
		ms.ok("the approved merge", ms.db().List(ms.ctx(), &approved, store.Where(store.Eq("origin", core.OpByApproval))))
		if len(approved) != 1 || approved[0].State != core.OpQueued || approved[0].AskedBy != ms.owner.ID {
			t.Fatalf("the approved merge: %+v", approved)
		}
		merge := approved[0].ID
		q = ms.queued(merge)
		if q.Merge == nil || q.Merge.Ask {
			t.Fatalf("the approved merge as queued: %+v", q.Merge)
		}
		ms.ok("start", ms.r.Start(ms.fence(), seam.OpStart{ID: merge, Kind: seam.OpMerge, Tree: ms.tree, Version: q.Version}))
		ms.ok("checked", ms.r.Step(ms.fence(), merge, seam.StepNone, seam.StepChecked, seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: baseB0, Head: headH1, PreviewTree: previewT1}}))
		ms.ok("merging", ms.r.Step(ms.fence(), merge, seam.StepChecked, seam.StepMergingBefore, seam.StepFacts{}))
		ms.ok("merged", ms.r.Step(ms.fence(), merge, seam.StepMergingBefore, seam.StepMerged, seam.StepFacts{Merged: &seam.MergeResult{OID: mergeM1, Tree: previewT1, Parents: []string{baseB0, headH1}}}))
		runsBefore, err := ms.db().Count(ms.ctx(), "runs")
		ms.ok("the runs", err)
		ms.ok("finish", ms.r.Finish(ms.fence(), merge, seam.Outcome{State: seam.OpDone, Outcome: seam.MergedNotPushed, Reason: core.NotPushedNever}))
		// The chat it was asked from says how it ended, as its agent, in
		// the words a merge by itself uses; the agent hears it with the
		// chat's next run, which it does not start; and the person who
		// approved is told, since it did not push.
		chatThread := ms.threadOf(ms.chat)
		var said []core.Message
		ms.ok("the chat's messages", ms.db().List(ms.ctx(), &said, store.Q{Where: []store.Cond{store.Eq("thread_id", chatThread)}, Order: "created_seq"}))
		last := said[len(said)-1]
		want := "Quadit merged " + ms.key + " (" + ms.worktree().Branch + " at " + headH1[:12] + ") into main as approved; "
		if last.AuthorID != ms.alpha || !strings.HasPrefix(last.Body, want) {
			t.Fatalf("the chat's last message: %+v, want %q…", last, want)
		}
		var items []core.Notification
		ms.ok("the items", ms.db().List(ms.ctx(), &items, store.Where(store.Eq("entity_id", last.ID))))
		heard := map[string]core.Notification{}
		for _, n := range items {
			heard[n.UserID] = n
		}
		if n, ok := heard[ms.alpha]; !ok || n.ThreadID != chatThread || n.AskedBy != ms.owner.ID || n.RunID != "" {
			t.Fatalf("the agent's item: %+v", items)
		}
		if _, ok := heard[ms.owner.ID]; !ok {
			t.Fatalf("the approver's item: %+v", items)
		}
		var chat core.Chat
		ms.ok("the chat", ms.db().Get(ms.ctx(), &chat, store.Eq("thread_id", chatThread)))
		if waits, err := engine.AsksOf(ms.ctx(), ms.db(), engine.ChatWork(chat), ms.k.now().UnixMilli()); err != nil || !slices.Contains(waits[last.ID], engine.Ask{Agent: ms.alpha, State: engine.AskWaiting}) {
			t.Fatalf("the outcome waits for the chat's next run: %v %v", waits, err)
		}
		if n, err := ms.db().Count(ms.ctx(), "runs"); err != nil || n != runsBefore {
			t.Fatalf("runs after the merge's end: %d, were %d (%v)", n, runsBefore, err)
		}
		if tree := ms.worktree(); tree.EndState != core.TreeMerged || tree.Disk != core.DiskMade {
			t.Fatalf("the tree after the merge: %+v", tree)
		}
		if op := ms.op(merge); op.State != core.OpDone || op.Outcome != seam.MergedNotPushed {
			t.Fatalf("the merge's end: %+v", op)
		}
		// A merge of a tree merged already is in.
		if res, err := ms.merge(false, id.New()); err != nil || res.Key != seam.AlreadyIn {
			t.Fatalf("a merge again: %+v, %v", res, err)
		}

		// The clean-up is due; a risk holds it until a person's removal.
		work := ms.pending()
		if len(work.Cleanups) != 1 || work.Cleanups[0].Tree != ms.tree {
			t.Fatalf("the clean-ups: %+v", work.Cleanups)
		}
		clean := id.New()
		ms.ok("the clean-up", ms.r.Start(ms.fence(), seam.OpStart{ID: clean, Kind: seam.OpCleanup, Tree: ms.tree, Version: work.Cleanups[0].Version}))
		branch := ms.worktree().Branch
		inv := &seam.InventoryRecord{ID: id.New(), Mode: "tree", Digest: strings.Repeat("c", 64), FolderID: "f1", AdminID: "a1",
			Branch: branch, OID: headH1, AtRisk: true, Facts: []byte(`{"dirty":1}`)}
		ms.ok("inspected", ms.r.Step(ms.fence(), clean, seam.StepNone, seam.StepInspected, seam.StepFacts{Inventory: inv}))
		if no, _ := seam.AsRefused(ms.r.Step(ms.fence(), clean, seam.StepInspected, seam.StepMovingBefore, seam.StepFacts{})); no == nil ||
			no.Reason != seam.ReasonNeedsConfirmation {
			t.Fatalf("an act on work at risk no one confirmed: %+v", no)
		}
		ms.ok("at risk", ms.r.Finish(ms.fence(), clean, seam.Outcome{State: seam.OpFailed, Reason: seam.ReasonNeedsConfirmation, Inventory: inv.ID}))
		if op := ms.op(clean); op.Origin != core.OpBySystem || op.State != core.OpFailed || op.Outcome != "needs_confirmation" {
			t.Fatalf("the clean-up's end: %+v", op)
		}
		if work := ms.pending(); len(work.Cleanups) != 0 {
			t.Fatalf("a clean-up held by its risk: %+v", work.Cleanups)
		}

		// The person confirms what was found.
		var found core.Inventory
		ms.ok("the inventory", ms.db().Get(ms.ctx(), &found, store.Eq("operation_id", clean)))
		removal := ms.do(ms.owner.ID, "worktree.remove", M{"worktree": ms.tree, "request_id": id.New(), "confirms": found.ID}).Ref
		q = ms.queued(removal)
		if q.Kind != seam.OpRemoval || q.Confirms == nil || q.Confirms.Digest != inv.Digest || q.Confirms.FolderID != "f1" || !q.Confirms.AtRisk ||
			!strings.Contains(strings.ReplaceAll(string(q.Confirms.Facts), " ", ""), `{"dirty":1}`) {
			t.Fatalf("the confirming removal: %+v %+v", q, q.Confirms)
		}
		ms.ok("start", ms.r.Start(ms.fence(), seam.OpStart{ID: removal, Kind: seam.OpRemoval, Tree: ms.tree, Version: q.Version}))
		again := *inv
		again.ID = id.New()
		ms.ok("inspected", ms.r.Step(ms.fence(), removal, seam.StepNone, seam.StepInspected, seam.StepFacts{Inventory: &again}))
		refusedStep := func(why string, from, to seam.StepName, f seam.StepFacts) {
			t.Helper()
			if err := ms.r.Step(ms.fence(), removal, from, to, f); err == nil {
				t.Fatalf("%s: %s → %s written", why, from, to)
			}
		}
		other := again
		other.Digest = strings.Repeat("e", 64)
		refusedStep("a replay with another inventory", seam.StepNone, seam.StepInspected, seam.StepFacts{Inventory: &other})
		refusedStep("the move skipped", seam.StepInspected, seam.StepMoved, seam.StepFacts{})
		verified := &seam.Identities{Digest: inv.Digest, FolderID: "f1", AdminID: "a1"}
		ms.ok("moving", ms.r.Step(ms.fence(), removal, seam.StepInspected, seam.StepMovingBefore, seam.StepFacts{}))
		if err := ms.r.Finish(ms.fence(), removal, seam.Outcome{State: seam.OpFailed, Reason: seam.ReasonOutOfTime}); err == nil {
			t.Fatal("failed out_of_time after the move's intent")
		}
		ms.ok("moved", ms.r.Step(ms.fence(), removal, seam.StepMovingBefore, seam.StepMoved, seam.StepFacts{}))
		refusedStep("verified without its facts", seam.StepMoved, seam.StepVerified, seam.StepFacts{})
		refusedStep("verified as another folder", seam.StepMoved, seam.StepVerified, seam.StepFacts{Verified: &seam.Identities{Digest: inv.Digest, FolderID: "f2", AdminID: "a1"}})
		ms.ok("verified", ms.r.Step(ms.fence(), removal, seam.StepMoved, seam.StepVerified, seam.StepFacts{Verified: verified}))
		ms.ok("removing", ms.r.Step(ms.fence(), removal, seam.StepVerified, seam.StepRemovingBefore, seam.StepFacts{}))
		ms.ok("folder removed", ms.r.Step(ms.fence(), removal, seam.StepRemovingBefore, seam.StepFolderRemoved, seam.StepFacts{}))
		if err := ms.r.Finish(ms.fence(), removal, seam.Outcome{State: seam.OpDone, Outcome: seam.Removed}); err == nil {
			t.Fatal("a tree removed with its branch outstanding")
		}
		refusedStep("the branch at another oid", seam.StepFolderRemoved, seam.StepDeletingBefore, seam.StepFacts{Branch: &seam.BranchAt{Branch: branch, OID: mergeM1}})
		ms.ok("deleting", ms.r.Step(ms.fence(), removal, seam.StepFolderRemoved, seam.StepDeletingBefore, seam.StepFacts{Branch: &seam.BranchAt{Branch: branch, OID: headH1}}))
		ms.ok("branch deleted", ms.r.Step(ms.fence(), removal, seam.StepDeletingBefore, seam.StepBranchDeleted, seam.StepFacts{}))
		ms.ok("removed", ms.r.Finish(ms.fence(), removal, seam.Outcome{State: seam.OpDone, Outcome: seam.Removed}))
		if tree := ms.worktree(); tree.EndState != core.TreeMerged || tree.Disk != core.DiskGone {
			t.Fatalf("the tree after its removal: %+v", tree)
		}
	})
}

// TestAMergeRefusedAtItsStartEnds: a merge whose task is no longer done
// is refused at its start, and ends failed there, started and ended at
// once; one whose run ended is canceled; a queued one is canceled by its
// held call's caller leaving.
func TestAMergeRefusedAtItsStartEnds(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ms := mergeWorld(t, st)
		res, err := ms.merge(false, id.New())
		ms.ok("merge", err)
		ms.do(ms.owner.ID, "task.update", M{"id": ms.key, "status": "Todo"})
		q := ms.queued(res.Ref)
		no, ok := seam.AsRefused(ms.r.Start(ms.fence(), seam.OpStart{ID: res.Ref, Kind: seam.OpMerge, Tree: ms.tree, Version: q.Version}))
		if !ok || no.Reason != "not_done" {
			t.Fatalf("the start of a merge of a task not done: %v", no)
		}
		if op := ms.op(res.Ref); op.State != core.OpFailed || op.Outcome != "not_done" || op.StartedAt == 0 || op.StartedAt != op.EndedAt {
			t.Fatalf("refused at its start: %+v", op)
		}
		ms.do(ms.owner.ID, "task.update", M{"id": ms.key, "status": "Done"})

		res, err = ms.merge(false, id.New())
		ms.ok("merge again", err)
		op := ms.op(res.Ref)
		ms.ok("caller left", ms.e.CallerLeft(ms.ctx(), ms.ws.ID, op))
		if op := ms.op(res.Ref); op.State != core.OpCanceled || op.Outcome != "caller_left" {
			t.Fatalf("its caller left: %+v", op)
		}

		res, err = ms.merge(false, id.New())
		ms.ok("merge a third time", err)
		ms.do(ms.owner.ID, "run.stop", M{"id": ms.run.Ref.Run})
		if no, ok := seam.AsRefused(ms.r.Start(ms.fence(), seam.OpStart{ID: res.Ref, Kind: seam.OpMerge, Tree: ms.tree})); !ok || no.Reason != "run_ended" {
			t.Fatalf("the start after the run's stop: %v", no)
		}
		if op := ms.op(res.Ref); op.State != core.OpCanceled || op.Outcome != "run_ended" || op.StartedAt != 0 {
			t.Fatalf("canceled as its run ended: %+v", op)
		}
	})
}

// TestAPersonRemovesAbandonsAndClosesTrees: a removal is a project admin's
// and names the tree; a member's is refused; a live tree with nothing on
// disk ends at once; an unresolved removal is asked again; a queued one
// is canceled; abandon takes the version seen; a lost tree's loss is
// accepted once.
func TestAPersonRemovesAbandonsAndClosesTrees(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ms := mergeWorld(t, st)
		mia := ms.person("mia")
		ms.refused(engine.CodeForbidden, mia, "worktree.remove", M{"worktree": ms.tree, "request_id": id.New()})
		first := ms.do(ms.owner.ID, "worktree.remove", M{"worktree": ms.tree, "request_id": id.New()}).Ref
		ms.refused(engine.CodeTreeBusy, ms.owner.ID, "worktree.remove", M{"worktree": ms.tree, "request_id": id.New()})
		ms.do(ms.owner.ID, "operation.cancel", M{"id": first})
		if op := ms.op(first); op.State != core.OpCanceled || op.Outcome != "by_person" {
			t.Fatalf("canceled: %+v", op)
		}

		second := ms.do(ms.owner.ID, "worktree.remove", M{"worktree": ms.tree, "request_id": id.New()}).Ref
		q := ms.queued(second)
		ms.ok("start", ms.r.Start(ms.fence(), seam.OpStart{ID: second, Kind: seam.OpRemoval, Tree: ms.tree, Version: q.Version}))
		ms.ok("inspected", ms.r.Step(ms.fence(), second, seam.StepNone, seam.StepInspected, seam.StepFacts{Inventory: &seam.InventoryRecord{
			ID: id.New(), Mode: "tree", Digest: strings.Repeat("d", 64), Facts: []byte(`{}`)}}))
		ms.ok("moving", ms.r.Step(ms.fence(), second, seam.StepInspected, seam.StepMovingBefore, seam.StepFacts{}))
		ms.ok("unresolved", ms.r.Finish(ms.fence(), second, seam.Outcome{State: seam.OpUnresolved, Reason: "act_failed", Words: "the move failed"}))
		if tree := ms.worktree(); tree.Disk != core.DiskUnknown {
			t.Fatalf("after an unresolved removal: %+v", tree)
		}
		third := ms.do(ms.owner.ID, "operation.close", M{"id": second}).Ref
		if op := ms.op(second); op.State != core.OpClosed || third == second || ms.op(third).State != core.OpQueued {
			t.Fatalf("asked again: %+v", op)
		}
		ms.do(ms.owner.ID, "operation.cancel", M{"id": third})

		tree := ms.worktree()
		ms.refused(engine.CodeStale, ms.owner.ID, "worktree.abandon", M{"worktree": ms.tree, "expect": M{"version": tree.UpdatedSeq + 7}})
		ms.do(ms.owner.ID, "worktree.abandon", M{"worktree": ms.tree, "expect": M{"version": tree.UpdatedSeq}, "words": "kept for later"})
		if tree := ms.worktree(); tree.EndState != core.TreeAbandoned || tree.EndedBy != ms.owner.ID || tree.EndWords != "kept for later" {
			t.Fatalf("abandoned: %+v", tree)
		}

		ms.refused(engine.CodeConflict, ms.owner.ID, "worktree.accept_loss", M{"worktree": ms.tree})
		ms.install("worktrees", map[string]any{"end_state": core.TreeLost, "disk": core.DiskGone, "ended_by": nil}, store.Eq("id", ms.tree))
		ms.refused(engine.CodeTreeLost, ms.owner.ID, "worktree.remove", M{"worktree": ms.tree, "request_id": id.New()})
		ms.do(ms.owner.ID, "worktree.accept_loss", M{"worktree": ms.tree})
		if tree := ms.worktree(); tree.EndedBy != ms.owner.ID {
			t.Fatalf("its loss accepted: %+v", tree)
		}
	})
}

// merges sends the changes of merges and worktrees in the scenario of
// every change type: a chat's run (sent as "merging run", its token in
// runs) asks merges of a done task it handed off, and the person answers
// and closes the merge decisions its --asks put; then the tree is
// removed, its removal closed, the tree abandoned, and its loss accepted.
func merges(t *testing.T, e *engine.Engine, st store.Store, ws string, runs map[string]engine.Actor, do func(string, M) *engine.Result,
	as func(string, string, map[string]any) *engine.Result) {
	t.Helper()
	ctx := context.Background()
	db := st.In(ws)
	h := holdOn(t, e, st)
	r := e.Runner(ctx, h)
	fence := seam.Fence(h.Fence())
	ok := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	apply := func(actor engine.Actor, typ string, args M) *engine.Result {
		t.Helper()
		raw, _ := json.Marshal(args)
		res, err := e.Apply(ctx, ws, actor, engine.Change{ID: id.New(), Type: typ, Args: raw})
		ok(typ, err)
		return res
	}
	var owner core.Member
	ok("the owner", db.Get(ctx, &owner, store.Eq("role", string(core.RoleOwner))))
	person := engine.Actor{UserID: owner.UserID, InstallAdmin: true}
	apply(person, "project.create", M{"key": "MRG", "name": "Merges"})
	testdb.Agents(t, st, ws, "MRG")
	var p core.Project
	ok("MRG", db.Get(ctx, &p, store.Eq("key", "MRG")))
	ok("its source", st.Write(ctx, ws, func(tx store.Tx) error {
		_, err := tx.Update(ctx, "project_sources", map[string]any{"mode": core.FolderWorktree, "base": "main", "merge_policy": core.MergeAuto,
			"push_policy": core.PushNever, "common_dir": "/src/MRG/.git", "common_id": "2:MRG", "base_ref": "refs/heads/main", "checked_binding": h.Binding()},
			store.Eq("project_id", p.ID), store.Null("retired_at"))
		return err
	}))
	apply(person, "agent.create", M{"program": "claude", "name": "Merger", "handle": "merger", "role": "member"})
	ch, _, err := engine.MainChat(ctx, db, p.ID, "")
	ok("its main chat", err)
	chat := ch.Key()
	apply(person, "chat.set_agent", M{"id": chat, "agent": "@merger"})
	apply(person, "message.create", M{"chat": chat, "body": "Draw it, then merge it"})
	g := launch(t, e, st)
	if g.Chat.Key != chat {
		t.Fatalf("the merging chat's grant: %+v", g)
	}
	var token core.APIToken
	ok("its token", db.Get(ctx, &token, store.Eq("run_id", g.Ref.Run)))
	var run core.Run
	ok("its run", db.Get(ctx, &run, store.Eq("id", g.Ref.Run)))
	runs["merging run"] = engine.Actor{UserID: run.AgentID, Run: run.ID, Token: token.ID}
	key := apply(runs["merging run"], "task.create", M{"project": "MRG", "title": "Draw the gate"}).Key
	apply(person, "task.update", M{"id": key, "status": "Done"})
	var task core.Task
	ok("the task", db.Get(ctx, &task, store.Eq("key", key)))
	var src core.ProjectSource
	ok("the source", db.Get(ctx, &src, store.Eq("project_id", p.ID), store.Null("retired_at")))
	now := e.Now()
	tree := core.Worktree{ID: id.New(), WorkspaceID: ws, ProjectID: p.ID, SourceID: src.ID, SourceRev: src.Rev, Binding: h.Binding(), TaskID: task.ID,
		Generation: 1, Slot: 1, AgentID: run.AgentID, Branch: "quadit/" + key + "-gate", Base: "main", BaseOID: baseB0, Setup: "none", Isolation: core.IsolationHost, Disk: core.DiskMade,
		RunHead: headH1, RunHeadAt: now, SeenAt: now, CreatedAt: now, OpenedAt: now, UpdatedSeq: 1}
	ok("the tree", st.Write(ctx, ws, func(tx store.Tx) error { return tx.Insert(ctx, tree) }))

	merge := as("merging run", "task.merge", M{"task": key, "ask": false, "request_id": id.New()}).Ref
	do("operation.cancel", M{"id": merge})
	// An --ask, checked and ended asked: its merge decision.
	asked := func() string {
		t.Helper()
		op := apply(runs["merging run"], "task.merge", M{"task": key, "ask": true, "request_id": id.New()}).Ref
		ok("start", r.Start(fence, seam.OpStart{ID: op, Kind: seam.OpMerge, Tree: tree.ID}))
		ok("checked", r.Step(fence, op, seam.StepNone, seam.StepChecked, seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: baseB0, Head: headH1, PreviewTree: previewT1}}))
		ok("asked", r.Finish(fence, op, seam.Outcome{State: seam.OpDone, Outcome: seam.Asked}))
		var link core.MergeApproval
		ok("the merge decision", db.Get(ctx, &link, store.Eq("ask_operation_id", op)))
		return link.DecisionID
	}
	do("decision.merge.pick", M{"id": asked(), "answer": "no"})
	do("decision.merge.close", M{"id": asked()})

	do("worktree.inspect", M{"worktree": tree.ID})
	removal := do("worktree.remove", M{"worktree": tree.ID, "request_id": id.New()}).Ref
	// Another machine's now: closed by its row.
	ok("foreign", st.Write(ctx, ws, func(tx store.Tx) error {
		_, err := tx.Update(ctx, "operations", map[string]any{"binding": h.Binding() + 100}, store.Eq("id", removal))
		return err
	}))
	do("operation.close", M{"id": removal, "words": "that machine is gone"})
	var now2 core.Worktree
	ok("the tree", db.Get(ctx, &now2, store.Eq("id", tree.ID)))
	do("worktree.abandon", M{"worktree": tree.ID, "expect": M{"version": now2.UpdatedSeq}, "words": "kept"})
	ok("lost", st.Write(ctx, ws, func(tx store.Tx) error {
		_, err := tx.Update(ctx, "worktrees", map[string]any{"end_state": core.TreeLost, "disk": core.DiskGone, "ended_by": nil}, store.Eq("id", tree.ID))
		return err
	}))
	do("worktree.accept_loss", M{"worktree": tree.ID})
	// A verdict is a review's run's: this one stands in for it.
	rv := core.Review{ID: id.New(), WorkspaceID: ws, TaskID: task.ID, WorktreeID: tree.ID, Head: headH1, Round: 1, ReviewerID: run.AgentID,
		BuilderID: run.AgentID, AskedBy: owner.UserID, Why: core.ReviewWhyAsked, State: core.ReviewAsked, CreatedAt: now, UpdatedSeq: 1}
	reviewing := func(reviewID any) {
		t.Helper()
		ok("reviewing", st.Write(ctx, ws, func(tx store.Tx) error {
			_, err := tx.Update(ctx, "runs", map[string]any{"review_id": reviewID}, store.Eq("id", run.ID))
			return err
		}))
	}
	ok("a review", st.Write(ctx, ws, func(tx store.Tx) error { return tx.Insert(ctx, rv) }))
	reviewing(rv.ID)
	as("merging run", "review.finish", M{"verdict": "pass", "body": "The gate opens."})
	reviewing(nil)
	// The chat's run ends, and its claim is let go: the agents' places are
	// the install's.
	ok("the end", r.End(g.Ref, seam.Ended{ID: id.New(), State: wire.StateDone, Final: "Merged.", SessionGen: g.Session.Generation}))
	ok("the reap", r.Reaped(fence, g.Ref.ClaimID))

	// What a check of a goal found is its run's to say.
	epic := do("epic.create", M{"project": "MRG", "name": "The gate"}).Ref
	do("goal.agree", M{"epic": epic, "promises": []M{{"text": "The gate opens"}}})
	do("goal.check", M{"epic": epic})
	var checked core.Epic
	ok("the goal", db.Get(ctx, &checked, store.Eq("id", epic)))
	var check core.Task
	ok("its check", db.Get(ctx, &check, store.Eq("id", checked.Goal.Check.TaskID)))
	for g = launch(t, e, st); g.Task.Key != check.Key; g = launch(t, e, st) { // the chat hears of its task meanwhile
		ok("the chat's run", errors.Join(r.End(g.Ref, seam.Ended{ID: id.New(), State: wire.StateDone, Final: "Heard.", SessionGen: g.Session.Generation}), r.Reaped(fence, g.Ref.ClaimID)))
	}
	ok("its token", db.Get(ctx, &token, store.Eq("run_id", g.Ref.Run)))
	runs["checking run"] = engine.Actor{UserID: token.UserID, Run: g.Ref.Run, Token: token.ID}
	as("checking run", "goal.result", M{"promise": 1, "verdict": "fail", "note": "It sticks"})
	ok("the check's end", r.End(g.Ref, seam.Ended{ID: id.New(), State: wire.StateDone, Final: "It sticks.", SessionGen: g.Session.Generation}))
	ok("its reap", r.Reaped(fence, g.Ref.ClaimID))

	// An improvement: its agent says how to measure and what it tries, in its
	// runs; the rest is its person's.
	better := do("improve.start", M{"project": "MRG", "what": "Make the gate open faster", "agent": "@merger"})
	improving := func() *seam.Grant {
		t.Helper()
		g := launch(t, e, st)
		for g.Task.Key != better.Key {
			ok("another's run", errors.Join(r.End(g.Ref, seam.Ended{ID: id.New(), State: wire.StateDone, Final: "Heard.", SessionGen: g.Session.Generation}), r.Reaped(fence, g.Ref.ClaimID)))
			g = launch(t, e, st)
		}
		ok("its token", db.Get(ctx, &token, store.Eq("run_id", g.Ref.Run)))
		runs["improving run"] = engine.Actor{UserID: token.UserID, Run: g.Ref.Run, Token: token.ID}
		return g
	}
	ended := func(g *seam.Grant, state string) {
		t.Helper()
		ok("the end", r.End(g.Ref, seam.Ended{ID: id.New(), State: state, Final: "Done.", SessionGen: g.Session.Generation}))
		ok("the reap", r.Reaped(fence, g.Ref.ClaimID))
	}
	g = improving()
	as("improving run", "improve.propose", M{"what": "Time to open", "better": "lower", "script": "echo 9 > \"$QUADIT_MEASURED\"", "always": []string{"It opens"}})
	ended(g, core.RunDone)
	work, err := r.Pending(fence)
	ok("the work", err)
	for _, q := range work.Operations {
		if q.Kind != seam.OpMeasure {
			continue
		}
		ok("start", r.Start(fence, seam.OpStart{ID: q.ID, Kind: q.Kind, Tree: q.Tree, Version: q.Version}))
		ok("saved", r.Step(fence, q.ID, seam.StepNone, seam.StepSaved, seam.StepFacts{Saved: baseB0}))
		ok("measured", r.Step(fence, q.ID, seam.StepSaved, seam.StepMeasured, seam.StepFacts{Measured: &seam.Measurement{Values: []float64{9, 9, 9, 9, 9}}}))
		ok("finish", r.Finish(fence, q.ID, seam.Outcome{State: seam.OpDone, Outcome: seam.Measured}))
	}
	do("improve.limits", M{"id": better.Ref, "limits": M{"tries": 5}})
	do("improve.approve", M{"id": better.Ref})
	g = improving()
	as("improving run", "improve.try", M{"idea": "Oil the hinges"})
	do("improve.stop", M{"id": better.Ref})
	ended(g, core.RunStopped)
}

// TestAnOperationsHostFactsAreItsHostReaders: the steps' facts and a
// removal's own inventory are read with Host sight alone; a reader of the
// diagnostics without it reads the steps' names and times.
func TestAnOperationsHostFactsAreItsHostReaders(t *testing.T) {
	inv := core.Inventory{ID: id.New(), Mode: "folder", Digest: "d", At: 5,
		Facts: json.RawMessage(`{"record":{"folder_id":"dev:ino"},"facts":{"untracked":[{"path":"a"}]}}`)}
	f := engine.OpFacts{Op: core.Operation{ID: id.New(), Kind: core.OpRemove, Diagnostics: "why"}, Own: &inv, Inventory: &inv,
		Steps: []core.OperationStep{{N: 1, Step: "inspected", At: 5, Data: json.RawMessage(`{"inventory":{"folder_id":"dev:ino"}}`)}}}
	diag := engine.ViewOperation(f, engine.OperationSight{Diagnostics: true})
	if diag.Inventory != nil || len(diag.Steps) != 1 || diag.Steps[0].Data != nil || diag.Diagnostics == nil {
		t.Fatalf("with diagnostics alone: %+v", diag)
	}
	host := engine.ViewOperation(f, engine.OperationSight{Diagnostics: true, Host: true})
	if host.Inventory == nil || string(host.Inventory.Facts) != `{"untracked":[{"path":"a"}]}` || host.Steps[0].Data == nil {
		t.Fatalf("with the host's sight: %+v", host)
	}
}

// TestAnOperationThatLostARowIsNotRead: a merge without what was asked
// merged says so, instead of being shown as if nothing were missing.
func TestAnOperationThatLostARowIsNotRead(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ms := mergeWorld(t, st)
		res, err := ms.merge(false, id.New())
		ms.ok("merge", err)
		ms.ok("lose its row", st.Atomic(ms.ctx(), func(db store.DB) error {
			_, err := db.Delete(ms.ctx(), "operation_merges", store.Eq("operation_id", res.Ref))
			return err
		}))
		if f, _, err := ms.e.OperationFacts(ms.ctx(), ms.ws.ID, res.Ref); err == nil {
			t.Fatalf("it is read as %+v", f)
		}
	})
}

// TestAMergeActsOnWhatItWasAskedFor (S1, S2): a merge merges into the base
// it was asked for, whatever its project's base is now; it pushes only
// when asked with its push and its project still pushes after a merge: a
// push forbidden since is refused at its intent, and the merge ends done,
// not pushed, saying why.
func TestAMergeActsOnWhatItWasAskedFor(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ms := mergeWorld(t, st)
		project := store.Eq("project_id", ms.projectID("SVA"))
		ms.install("project_sources", map[string]any{"push_policy": core.PushAfterMerge}, project)
		res, err := ms.merge(false, id.New())
		ms.ok("merge", err)
		if q := ms.queued(res.Ref); q.Source.Base != "main" || q.Source.Push != core.PushAfterMerge {
			t.Fatalf("the merge's place: %+v", q.Source)
		}
		ms.install("project_sources", map[string]any{"base": "release", "push_policy": core.PushNever}, project)
		q := ms.queued(res.Ref)
		if q.Source.Base != "main" || q.Source.Push != core.PushNever {
			t.Fatalf("the merge's place after its project changed: %+v", q.Source)
		}
		ms.ok("start", ms.r.Start(ms.fence(), seam.OpStart{ID: res.Ref, Kind: seam.OpMerge, Tree: ms.tree, Version: q.Version}))
		ms.ok("checked", ms.r.Step(ms.fence(), res.Ref, seam.StepNone, seam.StepChecked,
			seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: baseB0, Head: headH1, PreviewTree: previewT1}}))
		ms.ok("merging", ms.r.Step(ms.fence(), res.Ref, seam.StepChecked, seam.StepMergingBefore, seam.StepFacts{}))
		ms.ok("merged", ms.r.Step(ms.fence(), res.Ref, seam.StepMergingBefore, seam.StepMerged,
			seam.StepFacts{Merged: &seam.MergeResult{OID: mergeM1, Tree: previewT1, Parents: []string{baseB0, headH1}}}))
		if err := ms.r.Step(ms.fence(), res.Ref, seam.StepMerged, seam.StepPushingBefore,
			seam.StepFacts{Push: &seam.PushIntent{URL: "origin", Base: "main", Expected: baseB0, Result: mergeM1}}); err == nil {
			t.Fatal("a push its project no longer makes")
		}
		ms.ok("not pushed", ms.r.Finish(ms.fence(), res.Ref, seam.Outcome{State: seam.OpDone, Outcome: seam.MergedNotPushed, Reason: core.NotPushedNever}))
		if op := ms.op(res.Ref); op.Outcome != seam.MergedNotPushed || !strings.Contains(string(op.Result), core.NotPushedNever) {
			t.Fatalf("the merge's end: %+v %s", op, op.Result)
		}
	})
}

// TestNoOperationStartsWhileNoWorkIsAdmitted (S9): while the app's quit
// pauses the agents, an admin pauses them or turns them off, a queued
// merge is not listed and its start is refused, and it stays queued; once
// work is admitted it starts.
func TestNoOperationStartsWhileNoWorkIsAdmitted(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ms := mergeWorld(t, st)
		res, err := ms.merge(false, id.New())
		ms.ok("merge", err)
		q := ms.queued(res.Ref)
		start := seam.OpStart{ID: res.Ref, Kind: seam.OpMerge, Tree: ms.tree, Version: q.Version}
		settings := func(set map[string]any) {
			ms.t.Helper()
			if _, err := ms.st.Update(ms.ctx(), "agent_settings", set, store.Eq("id", 1)); err != nil {
				ms.t.Fatal(err)
			}
		}
		for _, c := range []struct {
			why        string
			stop, back func()
		}{
			{core.WaitsPaused, func() { ms.e.QuitPaused = func() bool { return true } }, func() { ms.e.QuitPaused = nil }},
			{core.WaitsPaused, func() { settings(map[string]any{"paused": true}) }, func() { settings(map[string]any{"paused": false}) }},
			{core.WaitsAgentsOff, func() { settings(map[string]any{"enabled": false}) }, func() { settings(map[string]any{"enabled": true}) }},
		} {
			c.stop()
			if work := ms.pending(); len(work.Operations) != 0 {
				t.Fatalf("%s: listed %+v", c.why, work.Operations)
			}
			if no, _ := seam.AsRefused(ms.r.Start(ms.fence(), start)); no == nil || no.Reason != c.why {
				t.Fatalf("%s: the start: %+v", c.why, no)
			}
			if op := ms.op(res.Ref); op.State != core.OpQueued {
				t.Fatalf("%s: the merge left %s", c.why, op.State)
			}
			c.back()
		}
		ms.ok("start", ms.r.Start(ms.fence(), start))
	})
	// Nor in the quiet after a rebind: a merge moved to the new binding
	// waits for it to end.
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ms := mergeWorld(t, st)
		res, err := ms.merge(false, id.New())
		ms.ok("merge", err)
		old := ms.h
		old.Close()
		ms.host = id.New()
		h, err := ms.e.RebindHold(ms.ctx(), engine.HoldOptions{Host: ms.host}, old.Host(), old.Fence())
		ms.ok("rebind", err)
		t.Cleanup(h.Close)
		ms.h, ms.r = h, ms.e.Runner(ms.ctx(), h)
		for _, table := range []string{"project_sources", "worktrees", "operations"} {
			col := "binding"
			if table == "project_sources" {
				col = "checked_binding"
			}
			ms.install(table, map[string]any{col: h.Binding()}, store.Eq(col, old.Binding()))
		}
		if work := ms.pending(); len(work.Operations) != 0 {
			t.Fatalf("listed in the quiet: %+v", work.Operations)
		}
		start := seam.OpStart{ID: res.Ref, Kind: seam.OpMerge, Tree: ms.tree, Version: ms.op(res.Ref).UpdatedSeq}
		if no, _ := seam.AsRefused(ms.r.Start(ms.fence(), start)); no == nil || no.Reason != core.WaitsQuiet {
			t.Fatalf("the start in the quiet: %+v", no)
		}
		ms.k.pass(engine.HoldQuiet + time.Second)
		q := ms.queued(res.Ref)
		start.Version = q.Version
		ms.ok("start", ms.r.Start(ms.fence(), start))
	})
}

// TestAnUnresolvedMergeIsClosedThroughTheHolder (S10): an unresolved
// merge of this binding is closed by a request the holder takes and
// answers with the base's tip: the merge closed, its tree merged when the
// tip holds the head; an answer once the merge is no longer unresolved is
// refused not_found.
func TestAnUnresolvedMergeIsClosedThroughTheHolder(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ms := mergeWorld(t, st)
		unresolved := func() string {
			t.Helper()
			res, err := ms.merge(false, id.New())
			ms.ok("merge", err)
			q := ms.queued(res.Ref)
			ms.ok("start", ms.r.Start(ms.fence(), seam.OpStart{ID: res.Ref, Kind: seam.OpMerge, Tree: ms.tree, Version: q.Version}))
			ms.ok("checked", ms.r.Step(ms.fence(), res.Ref, seam.StepNone, seam.StepChecked,
				seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: baseB0, Head: headH1, PreviewTree: previewT1}}))
			ms.ok("merging", ms.r.Step(ms.fence(), res.Ref, seam.StepChecked, seam.StepMergingBefore, seam.StepFacts{}))
			ms.ok("unresolved", ms.r.Finish(ms.fence(), res.Ref, seam.Outcome{State: seam.OpUnresolved, Reason: "act_failed", Words: "git stopped"}))
			return res.Ref
		}
		op := unresolved()
		asked := ms.do(ms.owner.ID, "operation.close", M{"id": op})
		if asked.Key != "request" {
			t.Fatalf("the close: %+v", asked)
		}
		ms.ok("take", ms.r.Take(ms.fence(), asked.Ref))
		ms.ok("answer", ms.r.Answer(ms.fence(), asked.Ref, seam.Answer{State: seam.AnswerDone, Body: json.RawMessage(`{"tip":"` + mergeM1 + `","contains":true}`)}))
		if o := ms.op(op); o.State != core.OpClosed || o.EndedBy != ms.owner.ID {
			t.Fatalf("closed: %+v", o)
		}
		if tree := ms.worktree(); tree.EndState != core.TreeMerged {
			t.Fatalf("the tree: %+v", tree)
		}
		q, there, err := ms.e.HostRequest(ms.ctx(), asked.Ref)
		if err != nil || !there || q.State != core.RequestDone || q.ProjectID != "" {
			t.Fatalf("the request: %+v %v %v", q, there, err)
		}
	})
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ms := mergeWorld(t, st)
		res, err := ms.merge(false, id.New())
		ms.ok("merge", err)
		q := ms.queued(res.Ref)
		ms.ok("start", ms.r.Start(ms.fence(), seam.OpStart{ID: res.Ref, Kind: seam.OpMerge, Tree: ms.tree, Version: q.Version}))
		ms.ok("checked", ms.r.Step(ms.fence(), res.Ref, seam.StepNone, seam.StepChecked,
			seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: baseB0, Head: headH1, PreviewTree: previewT1}}))
		ms.ok("merging", ms.r.Step(ms.fence(), res.Ref, seam.StepChecked, seam.StepMergingBefore, seam.StepFacts{}))
		ms.ok("unresolved", ms.r.Finish(ms.fence(), res.Ref, seam.Outcome{State: seam.OpUnresolved, Reason: "act_failed", Words: "git stopped"}))
		asked := ms.do(ms.owner.ID, "operation.close", M{"id": res.Ref}).Ref
		ms.ok("take", ms.r.Take(ms.fence(), asked))
		// The merge closed meanwhile (its row, as another machine's is).
		ms.install("operations", map[string]any{"state": core.OpClosed, "ended_at": 1, "ended_by": ms.owner.ID}, store.Eq("id", res.Ref))
		ms.ok("answer", ms.r.Answer(ms.fence(), asked, seam.Answer{State: seam.AnswerDone, Body: json.RawMessage(`{"tip":"x","contains":false}`)}))
		if q, _, err := ms.e.HostRequest(ms.ctx(), asked); err != nil || q.State != core.RequestRefused || q.Reason != "not_found" {
			t.Fatalf("a stale answer: %+v %v", q, err)
		}
	})
}

// TestAWorkspaceWithAMergeAskedIsPurged (S13): a workspace whose chat
// asked a merge, and so holds its approval, is purged for good: the
// merges let go of the approval before its ask's chat.
func TestAWorkspaceWithAMergeAskedIsPurged(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ms := mergeWorld(t, st)
		ms.install("project_sources", map[string]any{"merge_policy": core.MergeAsk}, store.Eq("project_id", ms.projectID("SVA")))
		res, err := ms.merge(false, id.New())
		ms.ok("merge", err)
		q := ms.queued(res.Ref)
		ms.ok("start", ms.r.Start(ms.fence(), seam.OpStart{ID: res.Ref, Kind: seam.OpMerge, Tree: ms.tree, Version: q.Version}))
		ms.ok("checked", ms.r.Step(ms.fence(), res.Ref, seam.StepNone, seam.StepChecked,
			seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: baseB0, Head: headH1, PreviewTree: previewT1}}))
		ms.ok("asked", ms.r.Finish(ms.fence(), res.Ref, seam.Outcome{State: seam.OpDone, Outcome: seam.Asked}))
		if n, err := ms.db().Count(ms.ctx(), "merge_approvals"); err != nil || n != 1 {
			t.Fatalf("the approval: %d %v", n, err)
		}
		ms.ok("end", ms.r.End(ms.run.Ref, seam.Ended{ID: id.New(), State: core.RunDone, Final: "Asked.", SessionGen: ms.run.Session.Generation}))
		ms.ok("reaped", ms.r.Reaped(ms.fence(), ms.run.Ref.ClaimID))
		ms.do(ms.owner.ID, "workspace.delete", M{"confirm": ms.ws.Slug})
		prefixes, err := ms.e.PurgeWorkspaces(ms.ctx(), -time.Hour)
		if err != nil || len(prefixes) != 1 {
			t.Fatalf("the purge: %v %v", prefixes, err)
		}
		if n, err := st.In("").Count(ms.ctx(), "operation_merges", store.Eq("workspace_id", ms.ws.ID)); err != nil || n != 0 {
			t.Fatalf("merges left: %d %v", n, err)
		}
	})
}

// scanless is a store whose install-wide scan (Install().Pending, outside
// any write) fails while off is set.
type scanless struct {
	store.Store
	off *atomic.Bool
}

func (s scanless) Install() store.Install { return scanlessInstall{s.Store.Install(), s.off} }

type scanlessInstall struct {
	store.Install
	off *atomic.Bool
}

func (in scanlessInstall) Pending(ctx context.Context, binding int64, lapse store.Lapse) (store.Pending, error) {
	if in.off.Load() {
		return store.Pending{}, errors.New("the install-wide scan was read")
	}
	return in.Install.Pending(ctx, binding, lapse)
}

// TestACleanUpStartsOnItsTreeAlone (S32): a clean-up's start reads its own
// tree's eligibility in its write, not the holder's whole scan.
func TestACleanUpStartsOnItsTreeAlone(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		off := &atomic.Bool{}
		ms := mergeWorld(t, scanless{st, off})
		res, err := ms.merge(false, id.New())
		ms.ok("merge", err)
		q := ms.queued(res.Ref)
		ms.ok("start", ms.r.Start(ms.fence(), seam.OpStart{ID: res.Ref, Kind: seam.OpMerge, Tree: ms.tree, Version: q.Version}))
		ms.ok("checked", ms.r.Step(ms.fence(), res.Ref, seam.StepNone, seam.StepChecked,
			seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: baseB0, Head: headH1, PreviewTree: previewT1}}))
		ms.ok("merging", ms.r.Step(ms.fence(), res.Ref, seam.StepChecked, seam.StepMergingBefore, seam.StepFacts{}))
		ms.ok("merged", ms.r.Step(ms.fence(), res.Ref, seam.StepMergingBefore, seam.StepMerged,
			seam.StepFacts{Merged: &seam.MergeResult{OID: mergeM1, Tree: previewT1, Parents: []string{baseB0, headH1}}}))
		ms.ok("finish", ms.r.Finish(ms.fence(), res.Ref, seam.Outcome{State: seam.OpDone, Outcome: seam.MergedNotPushed, Reason: core.NotPushedNever}))
		work := ms.pending()
		if len(work.Cleanups) != 1 {
			t.Fatalf("the clean-ups: %+v", work.Cleanups)
		}
		off.Store(true)
		defer off.Store(false)
		clean := seam.OpStart{ID: id.New(), Kind: seam.OpCleanup, Tree: ms.tree, Version: work.Cleanups[0].Version}
		if err := ms.r.Start(ms.fence(), seam.OpStart{ID: id.New(), Kind: seam.OpCleanup, Tree: ms.tree, Version: clean.Version + 1}); err == nil {
			t.Fatal("a clean-up at another version")
		}
		ms.ok("the clean-up", ms.r.Start(ms.fence(), clean))
	})
}

// TestAnApprovedMergeExpiresByTheClock (S28): an approved merge no holder
// started within the day is canceled expired by the clock, never started
// nor stepped.
func TestAnApprovedMergeExpiresByTheClock(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ms := mergeWorld(t, st)
		ms.install("project_sources", map[string]any{"merge_policy": core.MergeAsk}, store.Eq("project_id", ms.projectID("SVA")))
		ms.install("worktrees", map[string]any{"agent_id": ms.alpha}, store.Eq("id", ms.tree))
		res, err := ms.merge(false, id.New())
		ms.ok("merge", err)
		q := ms.queued(res.Ref)
		ms.ok("start", ms.r.Start(ms.fence(), seam.OpStart{ID: res.Ref, Kind: seam.OpMerge, Tree: ms.tree, Version: q.Version}))
		ms.ok("checked", ms.r.Step(ms.fence(), res.Ref, seam.StepNone, seam.StepChecked,
			seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: baseB0, Head: headH1, PreviewTree: previewT1}}))
		ms.ok("asked", ms.r.Finish(ms.fence(), res.Ref, seam.Outcome{State: seam.OpDone, Outcome: seam.Asked}))
		var result struct {
			Decision string `json:"decision"`
		}
		_ = json.Unmarshal(ms.op(res.Ref).Result, &result)
		// The decision is the chat's: in the result for whoever reaches
		// it, and for no other reader (A2).
		f, _, err := ms.e.OperationFacts(ms.ctx(), ms.ws.ID, res.Ref)
		ms.ok("the facts", err)
		for _, origin := range []bool{true, false} {
			var pub struct {
				Decision *string `json:"decision"`
			}
			_ = json.Unmarshal(engine.ViewOperation(f, engine.OperationSight{Origin: origin}).Result, &pub)
			if (pub.Decision != nil) != origin || origin && *pub.Decision != result.Decision {
				t.Fatalf("the decision in the result, read by the chat's readers %v: %v", origin, pub.Decision)
			}
		}
		ms.do(ms.owner.ID, "decision.merge.pick", M{"id": result.Decision, "answer": "yes"})
		var approved []core.Operation
		ms.ok("the approved merge", ms.db().List(ms.ctx(), &approved, store.Where(store.Eq("origin", core.OpByApproval))))
		if len(approved) != 1 {
			t.Fatalf("approved: %+v", approved)
		}
		// Its events are told as the tree's agent's, not the approver's (A6).
		var told []core.Event
		ms.ok("its events", ms.db().List(ms.ctx(), &told, store.Where(store.Eq("entity_id", approved[0].ID))))
		for _, ev := range told {
			if ev.ActorID != ms.worktree().AgentID || ev.ActorID == ms.owner.ID {
				t.Fatalf("%s told as %s", ev.Type, ev.ActorID)
			}
		}
		if len(told) == 0 {
			t.Fatal("no event of the approved merge")
		}
		ms.ok("the clock", ms.e.ExpireRuns(ms.ctx()))
		if op := ms.op(approved[0].ID); op.State != core.OpQueued {
			t.Fatalf("expired within its day: %+v", op)
		}
		ms.k.pass(25 * time.Hour)
		ms.ok("the clock", ms.e.ExpireRuns(ms.ctx()))
		if op := ms.op(approved[0].ID); op.State != core.OpCanceled || op.Outcome != "expired" || op.StartedAt != 0 || op.Steps != 0 {
			t.Fatalf("after the day: %+v", op)
		}
		// The chat that asked hears it did not merge, and so does the
		// person who approved.
		var said []core.Message
		ms.ok("the chat's messages", ms.db().List(ms.ctx(), &said, store.Q{Where: []store.Cond{store.Eq("thread_id", ms.threadOf(ms.chat))}, Order: "created_seq"}))
		if last := said[len(said)-1]; !strings.HasPrefix(last.Body, "Quadit did not merge "+ms.key) || !strings.HasSuffix(last.Body, "ask again.") {
			t.Fatalf("the chat's last message: %q", last.Body)
		} else if n, err := ms.db().Count(ms.ctx(), "notifications", store.Eq("entity_id", last.ID), store.Eq("user_id", ms.owner.ID)); err != nil || n != 1 {
			t.Fatalf("the approver's item: %d %v", n, err)
		}
	})
}

// TestAMergeIsGivenTheMergesBeforeIt (S30): a queued merge carries the
// done merges of its checkout and base, oldest first, each with its base
// commit, the tip before it and what it made, read in bounded queries.
func TestAMergeIsGivenTheMergesBeforeIt(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ms := mergeWorld(t, st)
		// merged runs one merge of a done task of the chat to its end.
		merged := func(key, tree, head, before, result string) {
			res, err := ms.asRun(ms.alpha, ms.run.Ref.Run, "task.merge", M{"task": key, "request_id": id.New()})
			ms.ok("merge "+key, err)
			q := ms.queued(res.Ref)
			ms.ok("start", ms.r.Start(ms.fence(), seam.OpStart{ID: res.Ref, Kind: seam.OpMerge, Tree: tree, Version: q.Version}))
			ms.ok("checked", ms.r.Step(ms.fence(), res.Ref, seam.StepNone, seam.StepChecked,
				seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: before, Head: head, PreviewTree: previewT1}}))
			ms.ok("merging", ms.r.Step(ms.fence(), res.Ref, seam.StepChecked, seam.StepMergingBefore, seam.StepFacts{}))
			ms.ok("merged", ms.r.Step(ms.fence(), res.Ref, seam.StepMergingBefore, seam.StepMerged,
				seam.StepFacts{Merged: &seam.MergeResult{OID: result, Tree: previewT1, Parents: []string{before, head}}}))
			ms.ok("finish", ms.r.Finish(ms.fence(), res.Ref, seam.Outcome{State: seam.OpDone, Outcome: seam.MergedNotPushed, Reason: core.NotPushedNever}))
			ms.k.pass(time.Second)
		}
		// another is a second done task of the chat with a made tree.
		another := func(title, head string) (string, string) {
			res, err := ms.asRun(ms.alpha, ms.run.Ref.Run, "task.create", M{"project": "SVA", "title": title})
			ms.ok(title, err)
			ms.do(ms.owner.ID, "task.update", M{"id": res.Key, "status": "Done"})
			ms.seamWorld.tree(host{}, res.Key, 1, false, false)
			var tree core.Worktree
			ms.ok("the tree", ms.db().Get(ms.ctx(), &tree, store.Eq("task_id", ms.task(res.Key).ID)))
			ms.install("worktrees", map[string]any{"binding": ms.h.Binding(), "run_head": head, "run_head_at": 1, "base_oid": baseB0}, store.Eq("id", tree.ID))
			return res.Key, tree.ID
		}
		h2, h3 := strings.Repeat("2", 40), strings.Repeat("4", 40)
		m2 := strings.Repeat("5", 40)
		key2, tree2 := another("Draw the ship", h2)
		key3, _ := another("Draw the moon", h3)
		merged(ms.key, ms.tree, headH1, baseB0, mergeM1)
		merged(key2, tree2, h2, mergeM1, m2)
		res, err := ms.asRun(ms.alpha, ms.run.Ref.Run, "task.merge", M{"task": key3, "request_id": id.New()})
		ms.ok("the third", err)
		want := []seam.EarlierMerge{
			{BaseCommit: baseB0, Before: baseB0, Head: headH1, Result: mergeM1, MergeCommit: true},
			{BaseCommit: baseB0, Before: mergeM1, Head: h2, Result: m2, MergeCommit: true},
		}
		if q := ms.queued(res.Ref); q.Merge == nil || !slices.Equal(q.Merge.Earlier, want) {
			t.Fatalf("the merges before it: %+v", q.Merge)
		}
	})
}
