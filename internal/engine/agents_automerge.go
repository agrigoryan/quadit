// A task's merge by itself (ruling C19ai): a task no chat handed off is
// merged when its agent finishes, under the source's merge policy auto.

package engine

import (
	"context"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
)

// MergeFor is the person a merge by itself is told to: whom its task's
// last run that ended done by the time it was queued was for (the run
// whose end queued it, or the one before a person marked the task done).
// "" for any other operation.
func MergeFor(ctx context.Context, db store.DB, op core.Operation) (string, error) {
	if op.Kind != core.OpMerge || op.Origin != core.OpBySystem {
		return "", nil
	}
	var t core.Task
	if there, err := store.Find(ctx, db, &t, store.Eq("id", op.TaskID)); err != nil || !there {
		return "", err
	}
	var done []core.Run
	if err := db.List(ctx, &done, store.Q{Where: []store.Cond{store.Eq("thread_id", t.ThreadID), store.Eq("state", core.RunDone),
		store.Lte("ended_at", op.CreatedAt)}, Order: "-ended_at, id", Limit: 1}); err != nil || len(done) == 0 {
		return "", err
	}
	return done[0].AskedBy, nil
}

// mergeWhenDone queues task t's merge by itself, in the write that ended
// its run done (run) or marked it done (run nil), when all hold: the task
// is done, no chat handed it off, no run of it is open, its latest tree is
// live, made and of this binding with a head a run ended at, nothing is
// open on the tree, and its live source is ready here with merge policy
// auto. Otherwise nothing: with policy ask a person merges it (Merge), and
// a task a chat handed off is its chat's to merge. It pushes as the
// source's push policy says. The change's answer is kept.
func (c *cx) mergeWhenDone(t core.Task, run *core.Run) error {
	var st core.Status
	if err := c.tx.Get(c.ctx, &st, store.Eq("id", t.StatusID)); err != nil || st.Category != core.CatDone {
		return err
	}
	if n, err := c.tx.Count(c.ctx, "handoffs", store.Eq("task_id", t.ID)); err != nil || n > 0 {
		return err
	}
	if n, err := c.tx.Count(c.ctx, "runs", store.Eq("thread_id", t.ThreadID), store.In("state", core.OpenRunStates)); err != nil || n > 0 {
		return err
	}
	hold, err := heldBy(c.ctx, c.e.st.Install())
	if err != nil || hold.HostID == "" {
		return err
	}
	var latest []core.Worktree
	if err := c.tx.List(c.ctx, &latest, store.Q{Where: []store.Cond{store.Eq("task_id", t.ID)}, Order: "-generation", Limit: 1}); err != nil ||
		len(latest) == 0 {
		return err
	}
	tree := latest[0]
	if !tree.Live() || tree.Disk != core.DiskMade || tree.Binding != hold.Binding || tree.RunHead == "" {
		return nil
	}
	if ok, err := c.headOfDone(tree); err != nil || !ok {
		return err
	}
	if n, err := c.tx.Count(c.ctx, "operations", store.Eq("worktree_id", tree.ID), store.In("state", core.OpenOpStates)); err != nil || n > 0 {
		return err
	}
	src, there, err := c.liveSource(tree.SourceID)
	if err != nil || !there || src.Mode != core.FolderWorktree || src.State != core.SourceReady || src.CheckedBinding != hold.Binding ||
		src.MergePolicy != core.MergeAuto {
		return err
	}
	in := map[string]any{"task": t.ID}
	if run != nil {
		in["run"] = run.ID
	}
	op := core.Operation{ID: id.New(), WorkspaceID: c.ws, Kind: core.OpMerge, Origin: core.OpBySystem, SourceID: src.ID, WorktreeID: tree.ID,
		TaskID: t.ID, Binding: hold.Binding, State: core.OpQueued, RequestID: id.New(), Intent: intentOf(in), CreatedAt: c.at}
	m := core.OperationMerge{OperationID: op.ID, Kind: core.OpMerge, Origin: core.OpBySystem, WorkspaceID: c.ws, WorktreeID: tree.ID,
		SourceID: src.ID, SourceRev: src.Rev, Branch: tree.Branch, Head: tree.RunHead, Base: tree.Base,
		MayPush: src.PushPolicy == core.PushAfterMerge, ChatKind: core.ThreadChat}
	ref, key := c.ref, c.key
	err = c.insertOp(op, &m)
	c.ref, c.key = ref, key
	return err
}

// headOfDone says the tree's head is a done run's: the last run of the
// task that ended working in the tree (its own source) ended done, and
// reported the head as it ended (run_head_at is its end). A failed run's
// head, or an older run's under a later one that reported none, is never
// merged by the system (S7).
func (c *cx) headOfDone(tree core.Worktree) (bool, error) {
	var own []core.RunSource
	if err := c.tx.List(c.ctx, &own, store.Where(store.Eq("worktree_id", tree.ID), store.Eq("role", core.SourceOwn))); err != nil || len(own) == 0 {
		return false, err
	}
	ids := make([]string, len(own))
	for i, s := range own {
		ids[i] = s.RunID
	}
	var last []core.Run
	if err := c.tx.List(c.ctx, &last, store.Q{Where: []store.Cond{store.In("id", ids), store.In("state", core.EndedRunStates)},
		Order: "-ended_at, -id", Limit: 1}); err != nil || len(last) == 0 {
		return false, err
	}
	return last[0].State == core.RunDone && last[0].EndedAt == tree.RunHeadAt, nil
}

// doneBySave is saveTask's caller of mergeWhenDone: a task moved to a
// status by a change (a person marking it done, most often).
func (c *cx) doneBySave(t core.Task, p *patch) error {
	to, moved := p.set["status_id"].(string)
	if !moved || c.quiet {
		return nil
	}
	t.StatusID = to
	return c.mergeWhenDone(t, nil)
}

// tellMerge says on the task's thread, in fixed words, how a merge by
// itself ended (done or failed), as the tree's agent, and tells the person
// its run was for. A failed one leaves the tree live: the next run of the
// task that ends done tries again.
func (c *cx) tellMerge(op core.Operation, why string, paths []string) error {
	if op.Kind != core.OpMerge || op.Origin != core.OpBySystem || (op.State != core.OpDone && op.State != core.OpFailed) {
		return nil
	}
	m, err := c.opMerge(op)
	if err != nil {
		return err
	}
	var task core.Task
	if there, err := store.Find(c.ctx, c.tx, &task, store.Eq("id", op.TaskID), store.Live); err != nil || !there {
		return err
	}
	t := TaskWork(task)
	what := t.Key + " (" + m.Branch + " at " + shortOID(m.Head) + ") into " + m.Base
	var body string
	switch op.Outcome {
	case seam.MergedPushed:
		body = "Quadit merged " + what + " and pushed it to origin, as the task finished."
	case seam.MergedNotPushed, seam.MergedPushUnknown:
		body = "Quadit merged " + what + " as the task finished; " + PushWords(why, m.Base) + "."
	case seam.AlreadyIn:
		body = "Quadit found " + what + " merged already."
	default:
		body = "Quadit did not merge " + what + ": " + mergeWhy(why, m.Base, paths) + ". The next run of the task that ends done tries again."
	}
	if err := c.asOp(op); err != nil {
		return err
	}
	cm := core.Message{ID: id.New(), WorkspaceID: c.ws, Kind: core.MessagePlain, AuthorID: c.actor.UserID, Body: body, CreatedAt: c.at}
	ref, key := c.ref, c.key
	defer func() { c.ref, c.key = ref, key }()
	if err := c.workMessage(cm, t, commentCreateArgs{Body: body}); err != nil {
		return err
	}
	asker, err := MergeFor(c.ctx, c.tx, op)
	if err != nil {
		return err
	}
	return c.notifyTask(asker, core.NoteComment, t, about{entity: "message", id: cm.ID, text: body})
}

// PushWords say, in a sentence a person can act on, why a merge into base
// did not push (core.NotPushedWhys).
func PushWords(why, base string) string {
	switch why {
	case core.NotPushedNever:
		return "the project does not push after a merge, so Quadit did not push: push " + base + " yourself when you want it on origin"
	case core.NotPushedNoRemote:
		return "the source has no origin to push to"
	case core.NotPushedBaseAhead:
		return base + " has commits that no task made, so Quadit did not push: push it yourself"
	case core.NotPushedDestination:
		return "the source's push settings send it somewhere Quadit does not push to: push " + base + " yourself"
	case core.NotPushedOriginMoved:
		return "origin's " + base + " moved and the merge is not on top of it, so Quadit did not push: pull, then push " + base + " yourself"
	case core.NotPushedUnreadable:
		return "origin could not be read, so Quadit did not push: push " + base + " yourself once it can be"
	case core.NotPushedRefused:
		return "origin or a hook refused the push: see why in the operation's diagnostics, then push " + base + " yourself"
	case core.NotPushedOutOfTime:
		return "the merge ran out of time before the push: push " + base + " yourself"
	case core.NotPushedInterrupted:
		return "Quadit stopped before the push was proven: check origin's " + base + ", and push it yourself if it is not there"
	case core.NotPushedUnknown:
		return "whether the push went through is not known: check origin's " + base + ", and push it yourself if it is not there"
	}
	return "Quadit did not push it: push " + base + " yourself"
}

// mergeWhy is why a merge by itself did not merge, in fixed words.
func mergeWhy(reason, base string, paths []string) string {
	const shown = 10
	in := ""
	if len(paths) > 0 {
		list := paths[:min(len(paths), shown)]
		in = " in " + strings.Join(list, ", ")
		if len(paths) > shown {
			in += " and more"
		}
	}
	switch reason {
	case "conflict":
		return "its changes conflict with " + base + in
	case "checkout_dirty":
		return "the main checkout has changes of its own" + in
	case "checkout_busy":
		return "the main checkout is busy, or not on " + base
	case "branch_moved":
		return "the task's branch moved after its run ended"
	case "base_missing":
		return "the base branch " + base + " is missing"
	case "tree_missing":
		return "the task's worktree is missing"
	case "merge_aborted":
		return "the merge was cut short and undone"
	case "range_too_large":
		return "there are too many commits to check"
	case "merge_unresolved":
		return "an earlier merge into this checkout is unresolved"
	case "changed_since":
		return "the task, its worktree or the project's source changed since"
	case "source_not_ready":
		return "the project's source is not ready"
	case "tree_busy":
		return "a run of the task is under way"
	case "not_done":
		return "the task is no longer done"
	case "":
		return "it failed"
	}
	return "it failed (" + strings.ReplaceAll(reason, "_", " ") + ")"
}
