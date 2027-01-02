// A task's merge by itself (ruling C19ai): a task no chat handed off is
// merged when its agent finishes, under the source's merge policy auto.

package engine

import (
	"context"
	"encoding/json"
	"strconv"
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
		store.Null("review_id"), store.Lte("ended_at", op.CreatedAt)}, Order: "-ended_at, id", Limit: 1}); err != nil || len(done) == 0 {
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
	err = c.insertOp(op, m)
	c.ref, c.key = ref, key
	return err
}

// headOfDone says the tree's head is a done run's: the last run of the
// task that ended working in the tree (its own source) ended done, and
// reported the head as it ended (run_head_at is its end). A failed run's
// head, or an older run's under a later one that reported none, is never
// merged by the system (S7). A reviewer's run changes nothing and counts
// for nothing. An improvement's is its best version and no other, until a
// run asked after it ended changed that.
func (c *cx) headOfDone(tree core.Worktree) (bool, error) {
	last, there, err := c.lastIn(tree)
	if err != nil {
		return false, err
	}
	imp, improves, err := c.reads().improvementOn(tree.TaskID)
	if err != nil {
		return false, err
	}
	if improves && (!there || last.RequestedAt <= imp.EndedAt || imp.EndedAt == 0) {
		tries, err := c.reads().triesOf(imp.ID)
		best, _ := imp.Best(tries)
		return imp.EndedAt != 0 && imp.BestTryID != "" && tree.RunHead == best, err
	}
	return there && last.State == core.RunDone && last.EndedAt == tree.RunHeadAt, nil
}

// doneBySave is saveTask's caller of settleDone: a task moved to a status
// by a change (a person marking it done, most often), or whether it is
// reviewed was said.
func (c *cx) doneBySave(t core.Task, p *patch) error {
	_, moved := p.set["status_id"]
	_, said := p.set["review"]
	if _, by := p.set["review_by"]; !moved && !said && !by {
		return nil
	}
	if moved {
		if err := c.improveClosed(t); err != nil {
			return err
		}
	}
	if t.CompletedAt != 0 && moved {
		// Called done once more, a review that could not be carried out is
		// tried again.
		if err := c.reviewAgain(t); err != nil {
			return err
		}
	}
	return c.settleDone(t, nil)
}

// tellMerge says how a merge ended (done or failed) where nobody waits for
// its answer: a merge by itself on the task, an approved one on its chat.
// One that met a conflict goes back to be worked out, whoever had it
// merged but a person, who reads that in the answer and says what follows.
func (c *cx) tellMerge(op core.Operation, m core.OperationMerge, why string, paths []string) error {
	if op.State != core.OpDone && op.State != core.OpFailed || op.Origin == core.OpByPerson {
		return nil
	}
	said := ""
	var err error
	switch op.Origin {
	case core.OpByApproval:
		err = c.tellApproval(op, m, why, paths)
	case core.OpBySystem:
		said, err = c.tellTaskMerged(op, m, why, paths)
	}
	if err != nil || why != "conflict" {
		return err
	}
	return c.conflicted(op, m, paths, said)
}

// tellTaskMerged says on the task's thread, in fixed words, how a merge by
// itself ended, as the tree's agent, and tells the person its run was for.
// A failed one leaves the tree live: the next run of the task that ends
// done tries again. It returns the message, "" for a task that is gone.
func (c *cx) tellTaskMerged(op core.Operation, m core.OperationMerge, why string, paths []string) (string, error) {
	var task core.Task
	if there, err := store.Find(c.ctx, c.tx, &task, store.Eq("id", op.TaskID), store.Live); err != nil || !there {
		return "", err
	}
	t := TaskWork(task)
	body := mergeWords(op, m, t.Key, why, baseAhead(op), paths)
	if err := c.asOp(op); err != nil {
		return "", err
	}
	mid, err := c.claimID("id", "message", "")
	if err != nil {
		return "", err
	}
	cm := core.Message{ID: mid, WorkspaceID: c.ws, Kind: core.MessagePlain, AuthorID: c.actor.UserID, Body: body, CreatedAt: c.at}
	ref, key := c.ref, c.key
	defer func() { c.ref, c.key = ref, key }()
	if err := c.workMessage(cm, t, commentCreateArgs{Body: body}); err != nil {
		return "", err
	}
	asker, err := MergeFor(c.ctx, c.tx, op)
	if err != nil {
		return "", err
	}
	return mid, c.notifyTask(asker, core.NoteComment, t, about{entity: "message", id: cm.ID, text: body})
}

// conflicted sends a change that does not fit its base back to the agent
// that made it, reviewed or not: what comes of it is settled as any end of
// the task is. said is the message of the task that says so, "" when none
// was written yet.
func (c *cx) conflicted(op core.Operation, m core.OperationMerge, paths []string, said string) error {
	var task core.Task
	if there, err := store.Find(c.ctx, c.tx, &task, store.Eq("id", op.TaskID), store.Live); err != nil || !there {
		return err
	}
	var tree core.Worktree
	if err := c.tx.Get(c.ctx, &tree, store.Eq("id", m.WorktreeID)); err != nil {
		return err
	}
	// The task's readers are told as the tree's agent: who approved the
	// merge, or had their chat ask it, is that chat's readers' alone (A6).
	actor := c.actor
	defer func() { c.actor = actor }()
	if err := c.as(tree.AgentID); err != nil {
		return err
	}
	if said == "" {
		var err error
		if said, err = c.tellTask(task, mergeWords(op, m, task.Key, "conflict", 0, paths), ""); err != nil {
			return err
		}
	}
	builder, _, person, err := c.workedBy(task, tree)
	if err != nil {
		return err
	}
	return c.sendBack(task, builder, person, said)
}

// mergeWords say how merge op of task key ended, in fixed words: a merge
// by itself "as the task finished", an approval's "as approved".
func mergeWords(op core.Operation, m core.OperationMerge, key, why string, ahead int, paths []string) string {
	what := key + " (" + m.Branch + " at " + shortOID(m.Head) + ") into " + m.Base
	as, again := "as the task finished", " The next run of the task that ends done tries again."
	switch op.Origin {
	case core.OpByApproval:
		as, again = "as approved", ""
	case core.OpByRun:
		again = "" // its chat hears of the task's end, and merges it then
	}
	switch op.Outcome {
	case seam.MergedPushed:
		return "Quadit merged " + what + " and pushed it to origin, " + as + "."
	case seam.MergedNotPushed, seam.MergedPushUnknown:
		return "Quadit merged " + what + " " + as + "; " + PushWords(why, m.Base, ahead) + "."
	case seam.AlreadyIn:
		return "Quadit found " + what + " merged already."
	}
	return "Quadit did not merge " + what + ": " + mergeWhy(why, m.Base, paths) + "." + again
}

// baseAhead is base_ahead's count in op's result, 0 for none.
func baseAhead(op core.Operation) int {
	var res opResult
	_ = json.Unmarshal(op.Result, &res)
	return res.BaseAhead
}

// commits is n commits, in words.
func commits(n int) string {
	if n == 1 {
		return "1 commit"
	}
	return strconv.Itoa(n) + " commits"
}

// tellApproval says on the chat an approved merge was asked from, in
// mergeWords, how it ended (done, failed, or expired by the clock): posted by the engine as the
// chat's agent, for whoever sees the chat; an item to the agent, for the
// person who approved, that waits for their next run there and starts
// none; and, when it did not merge or did not push, told to that person.
func (c *cx) tellApproval(op core.Operation, m core.OperationMerge, why string, paths []string) error {
	if m.ChatThreadID == "" {
		return nil // the chat was purged: there is nowhere to say it
	}
	var task core.Task
	if there, err := store.Find(c.ctx, c.tx, &task, store.Eq("id", op.TaskID)); err != nil || !there {
		return err
	}
	var chat core.Chat
	if there, err := store.Find(c.ctx, c.tx, &chat, store.Eq("thread_id", m.ChatThreadID)); err != nil || !there || chat.AgentID == "" {
		return err
	}
	body := mergeWords(op, m, task.Key, why, baseAhead(op), paths)
	actor, system, pend := c.actor, c.system, c.pendFor
	ref, key := c.ref, c.key
	defer func() { c.actor, c.system, c.pendFor, c.ref, c.key = actor, system, pend, ref, key }()
	if err := c.as(chat.AgentID); err != nil {
		return err
	}
	c.system = true
	w := ChatWork(chat)
	mid, err := c.claimID("id", "message", "")
	if err != nil {
		return err
	}
	cm := core.Message{ID: mid, WorkspaceID: c.ws, Kind: core.MessagePlain, AuthorID: chat.AgentID, Body: body, CreatedAt: c.at}
	if err := c.workMessage(cm, w, commentCreateArgs{Body: body}); err != nil {
		return err
	}
	// The items are of the approval: its person is their actor, so the
	// agent's asks it (an agent's own words ask it nothing).
	if err := c.as(op.AskedBy); err != nil {
		return err
	}
	what := about{entity: "message", id: cm.ID, text: body}
	selfNotify := c.selfNotify
	defer func() { c.selfNotify = selfNotify }()
	c.selfNotify, c.pendFor = true, op.AskedBy
	err = c.notifyTask(chat.AgentID, core.NoteComment, w, what)
	c.pendFor = ""
	if err != nil || op.Outcome == seam.MergedPushed || op.Outcome == seam.AlreadyIn {
		return err
	}
	return c.notifyTask(op.AskedBy, core.NoteComment, w, what)
}

// PushWords say, in a sentence a person can act on, why a merge into base
// did not push (core.NotPushedWhys); ahead is base_ahead's count, 0 when
// not known.
func PushWords(why, base string, ahead int) string {
	switch why {
	case core.NotPushedNever:
		return "the project does not push after a merge, so Quadit did not push: push " + base + " yourself when you want it on origin"
	case core.NotPushedNoRemote:
		return "the source has no origin to push to"
	case core.NotPushedBaseAhead:
		if ahead > 0 {
			return base + " has " + commits(ahead) + " that no task made, so Quadit did not push: push it yourself"
		}
		return base + " has commits that no task made, so Quadit did not push: push it yourself"
	case core.NotPushedRangeTooBig:
		return "a push would publish more commits than Quadit can check, so it did not push: push " + base + " yourself"
	case core.NotPushedNoBase:
		return "origin has no branch " + base + ", so Quadit did not push: push " + base + " to origin yourself to make it"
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
		return "the main checkout is busy, or " + base + " is checked out in another folder"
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
	case "not_reviewed":
		return "it has not passed its review"
	case "not_done":
		return "the task is no longer done"
	case "expired":
		return "the approval is more than a day old: ask again"
	case "no_reach":
		return "the person who approved may no longer write in its project"
	case "not_handed_off":
		return "the chat that asked no longer hands it off"
	case "tree_lost":
		return "the task's worktree was lost"
	case "tree_unknown":
		return "the task's worktree is not known to be as Quadit made it"
	case "":
		return "it failed"
	}
	return "it failed (" + strings.ReplaceAll(reason, "_", " ") + ")"
}
