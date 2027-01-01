package runner

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/locks"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/system"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// doneTree is a repository made for the test with a task's worktree at
// work/<tree> whose branch holds one commit of its own: what a merge
// merges. It gives the source as an operation names it, the tree, its
// branch and its head.
func (w *world) doneTree(key string) (src seam.OpSource, tree, branch, head string) {
	w.t.Helper()
	repo, err := filepath.EvalSymlinks(gitRepo(w.t, map[string]string{"README.md": "# game\n"}))
	if err != nil {
		w.t.Fatal(err)
	}
	git(w.t, repo, "branch", "-M", "main")
	common := filepath.Join(repo, ".git")
	folderID, _ := system.FolderIdentity(repo)
	commonID, _ := system.FolderIdentity(common)
	src = seam.OpSource{ID: "s-repo", Path: repo, FolderID: folderID, Common: common, CommonID: commonID, Base: "main", Push: wire.PushNever}
	tree, branch = id.New(), "quadit/"+key+"-a-task"
	if err := os.MkdirAll(filepath.Join(w.dir, dirWork), 0o700); err != nil {
		w.t.Fatal(err)
	}
	dir := filepath.Join(w.dir, dirWork, tree)
	git(w.t, repo, "worktree", "add", "-q", "-b", branch, dir, "main")
	write(w.t, filepath.Join(dir, "hello.txt"), "hello\n")
	git(w.t, dir, "add", "-A")
	git(w.t, dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "hello")
	return src, tree, branch, gitOut(w.t, dir, "rev-parse", "HEAD")
}

// mergeOf is the queued merge of a done tree's head.
func mergeOf(src seam.OpSource, tree, branch, head, key string) seam.QueuedOp {
	return seam.QueuedOp{ID: id.New(), Kind: seam.OpMerge, Tree: tree, Version: 3, Source: src, Branch: branch,
		Made: true, Merge: &seam.MergeAsked{Key: key, Head: head}}
}

// queue lists op in Pending, and wakes the runner.
func (w *world) queue(op seam.QueuedOp) {
	w.mu.Lock()
	w.ops = append(w.ops, op)
	w.mu.Unlock()
	if w.r != nil {
		w.r.Wake()
	}
}

// await is a held call's wait on op, in the background.
func (w *world) await(op string) <-chan seam.Outcome {
	got := make(chan seam.Outcome, 1)
	go func() {
		for w.runner() == nil {
			time.Sleep(time.Millisecond)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		o, err := w.runner().Await(ctx, op)
		if err != nil {
			o = seam.Outcome{State: "await: " + seam.OpState(err.Error())}
		}
		got <- o
	}()
	return got
}

func (w *world) runner() *Runner {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.r
}

// outcome waits for a held call's answer.
func outcome(t *testing.T, got <-chan seam.Outcome) seam.Outcome {
	t.Helper()
	select {
	case o := <-got:
		return o
	case <-time.After(30 * time.Second):
		t.Fatal("the held call was not answered")
		return seam.Outcome{}
	}
}

// groupsOf are the group records left with owner.
func groupsOf(t *testing.T, w *world, owner string) []system.GroupRecord {
	t.Helper()
	gs, err := system.OpenGroups(filepath.Join(w.dir, dirGroups))
	if err != nil {
		t.Fatal(err)
	}
	entries, _, err := gs.List()
	if err != nil {
		t.Fatal(err)
	}
	var out []system.GroupRecord
	for _, e := range entries {
		if e.Record.Owner == owner {
			out = append(out, e.Record)
		}
	}
	return out
}

// lockFree says whether path's lock can be taken now, exclusive: no one
// holds it.
func lockFree(t *testing.T, path string) bool {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	return system.TryLock(f) == nil
}

// A queued merge is the dispatcher's: Start, its steps in order, Finish,
// and the held call waiting on it answered with the outcome. Its git ran
// as recorded groups of its own (op/<id>), gone and their records
// removed; its locks are let go after Finish.
func TestAQueuedMergeRunsStartToFinishAndAnswersItsHeldCall(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	src, tree, branch, head := w.doneTree("SVA-12")
	op := mergeOf(src, tree, branch, head, "SVA-12")
	w.queue(op)
	got := w.await(op.ID)
	w.serve()
	o := outcome(t, got)
	if o.State != seam.OpDone || o.Outcome != seam.MergedNotPushed {
		t.Fatalf("the outcome %+v", o)
	}
	if calls := w.eng.Methods(op.ID); !inOrder(calls, "Start", "Step", "Finish") {
		t.Fatalf("the calls %v", calls)
	}
	if steps := w.eng.Steps(op.ID); !slices.Equal(steps, []seam.StepName{seam.StepChecked, seam.StepMergingBefore, seam.StepMerged}) {
		t.Fatalf("the steps %v", steps)
	}
	if gitOut(t, src.Path, "merge-base", "--is-ancestor", head, "main") != "" {
		t.Fatal("the base does not hold the head")
	}
	if left := groupsOf(t, w, "op/"+op.ID); len(left) != 0 {
		t.Fatalf("its groups left %+v", left)
	}
	if !lockFree(t, locks.Repository(src.Common)) || !lockFree(t, locks.Turn(src.Common)) {
		t.Fatal("its locks are still held")
	}
	if strings.Contains(w.logs.String(), "panic") {
		t.Fatal(w.logs.String())
	}
}

// A merge into a branch the project's folder is not on is done in a folder
// of its own, which is gone once it ended; the project's folder stays as it
// was.
func TestAMergeIntoABranchNotCheckedOutLeavesNoFolder(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	src, tree, branch, head := w.doneTree("SVA-12")
	git(t, src.Path, "branch", "faster")
	src.Base = "faster"
	op := mergeOf(src, tree, branch, head, "SVA-12")
	w.queue(op)
	got := w.await(op.ID)
	w.serve()
	if o := outcome(t, got); o.State != seam.OpDone || o.Outcome != seam.MergedNotPushed {
		t.Fatalf("the outcome %+v", o)
	}
	git(t, src.Path, "merge-base", "--is-ancestor", head, "faster")
	if on := gitOut(t, src.Path, "rev-parse", "--abbrev-ref", "HEAD"); on != "main" || dirThere(filepath.Join(src.Path, "hello.txt")) {
		t.Fatalf("the project's folder is on %s", on)
	}
	w.waitFor(t, "its folder gone", func() bool {
		left, err := os.ReadDir(filepath.Join(w.dir, dirApart))
		return err == nil && len(left) == 0
	})
	if trees := gitOut(t, src.Path, "worktree", "list"); strings.Contains(trees, dirApart) {
		t.Fatalf("git still has it: %s", trees)
	}
}

// One wait, then tries (§6.2): a merge whose repository another holds
// waits for it within its budget, lets everything go, and stays queued,
// never started; once the lock is free it runs.
func TestAMergeWhoseRepositoryIsBusyStaysQueuedUntilItIsFree(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	src, tree, branch, head := w.doneTree("SVA-12")
	other, err := os.OpenFile(locks.Repository(src.Common), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := system.TryLock(other); err != nil {
		t.Fatal(err)
	}
	op := mergeOf(src, tree, branch, head, "SVA-12")
	w.queue(op)
	w.serve()
	w.waitFor(t, "a few rounds", func() bool { return len(w.eng.Of("Pending")) > 10 })
	if calls := w.eng.Methods(op.ID); len(calls) != 0 {
		t.Fatalf("a busy merge was started: %v", calls)
	}
	other.Close()
	w.waitFor(t, "the merge's finish", func() bool { _, ok := w.eng.Outcome(op.ID); return ok })
	if o, _ := w.eng.Outcome(op.ID); o.State != seam.OpDone {
		t.Fatalf("the outcome %+v", o)
	}
}

// A merge asked by a chat that holds turn(main) borrows the chat's own
// references on the checkout (§6.4): it runs while the chat runs, where
// any other merge would find the checkout busy.
func TestAMergeAskedByAChatInTheMainCheckoutBorrowsItsLocks(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	src, tree, branch, head := w.doneTree("SVA-12")
	g := w.grant("SVA-1")
	g.Task, g.Chat = wire.ClaimOwner{}, wire.ClaimOwner{ID: id.New(), Key: "C-3", Title: "Plan", ProjectKey: "SVA", ProjectID: "p-SVA", ThreadID: id.New()}
	g.Sources = []seam.GrantSource{{ID: src.ID, Project: "SVA", Path: src.Path, FolderID: src.FolderID, Common: src.Common, CommonID: src.CommonID,
		Base: "main", Mode: wire.ModeWorktree, Main: true}}
	chat := w.request(g)
	w.serve()
	w.waitFor(t, "the chat's accept", func() bool { return w.accepted(chat) != nil })
	// Another merge, of no chat: the checkout is the chat's.
	busy := mergeOf(src, tree, branch, head, "SVA-12")
	w.queue(busy)
	w.waitFor(t, "a few rounds", func() bool { return len(w.eng.Of("Pending")) > 15 })
	if calls := w.eng.Methods(busy.ID); len(calls) != 0 {
		t.Fatalf("a merge took the chat's checkout: %v", calls)
	}
	w.mu.Lock()
	w.ops = nil
	w.mu.Unlock()
	asked := mergeOf(src, tree, branch, head, "SVA-12")
	asked.Merge.Chat = w.claimOf(chat)
	w.queue(asked)
	got := w.await(asked.ID)
	if o := outcome(t, got); o.State != seam.OpDone || o.Outcome != seam.MergedNotPushed {
		t.Fatalf("the chat's merge %+v", o)
	}
	w.askStop(chat, true)
	w.waitReaped(t, chat)
}

// A merge that waits for a chat's checkout holds nothing meanwhile: the
// chat's own merge takes the repository's lock and is done, long before
// the other's wait is over; the other follows once the chat has ended.
func TestAMergeWaitingForAChatsCheckoutDoesNotHoldUpTheChatsOwn(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	w.times.opLockWait = time.Minute
	src, tree, branch, head := w.doneTree("SVA-12")
	g := w.grant("SVA-1")
	g.Task, g.Chat = wire.ClaimOwner{}, wire.ClaimOwner{ID: id.New(), Key: "C-3", Title: "Plan", ProjectKey: "SVA", ProjectID: "p-SVA", ThreadID: id.New()}
	g.Sources = []seam.GrantSource{{ID: src.ID, Project: "SVA", Path: src.Path, FolderID: src.FolderID, Common: src.Common, CommonID: src.CommonID,
		Base: "main", Mode: wire.ModeWorktree, Main: true}}
	chat := w.request(g)
	w.serve()
	w.waitFor(t, "the chat's accept", func() bool { return w.accepted(chat) != nil })
	other := mergeOf(src, tree, branch, head, "SVA-12")
	w.queue(other)
	rounds := len(w.eng.Of("Pending"))
	w.waitFor(t, "a few rounds", func() bool { return len(w.eng.Of("Pending")) > rounds+10 })
	asked := mergeOf(src, tree, branch, head, "SVA-12")
	asked.Merge.Chat = w.claimOf(chat)
	w.queue(asked)
	if o := outcome(t, w.await(asked.ID)); o.State != seam.OpDone || o.Outcome != seam.MergedNotPushed {
		t.Fatalf("the chat's merge %+v", o)
	}
	if calls := w.eng.Methods(other.ID); len(calls) != 0 {
		t.Fatalf("a merge took the chat's checkout: %v", calls)
	}
	w.askStop(chat, true)
	w.waitReaped(t, chat)
	w.waitFor(t, "the other merge's finish", func() bool { _, ok := w.eng.Outcome(other.ID); return ok })
}

// A tree Pending lists as due is cleaned up by a clean-up of the
// runner's own, with a fresh id and the tree's version; one that did not
// end done is not started again for that tree before its backoff.
func TestADueTreeIsCleanedUpUnderAFreshIDAndBacksOff(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	src, tree, branch, _ := w.doneTree("SVA-12")
	// Its work is in: nothing at risk (its COMMIT_EDITMSG is its commit's
	// own message, git's).
	git(t, src.Path, "merge", "-q", "--ff-only", branch)
	var refusedStarts atomic.Int32
	w.eng.FailStart = func(s seam.OpStart) error {
		if s.Tree == "refused" {
			refusedStarts.Add(1)
			return &seam.Refused{Reason: "tree_owned"}
		}
		return nil
	}
	// The refused one's source is a folder in no repository: no lock is
	// shared with the first, whose repository's lock it would wait for.
	gam := w.source("GAM", true)
	elsewhere := seam.OpSource{ID: gam.ID, Path: gam.Path, FolderID: gam.FolderID}
	w.mu.Lock()
	w.due = []seam.DueTree{{Tree: tree, Version: 9, Source: src, Branch: branch}, {Tree: "refused", Version: 1, Source: elsewhere, Branch: "quadit/x"}}
	w.mu.Unlock()
	w.serve()
	w.waitFor(t, "the clean-up's finish", func() bool {
		for _, c := range w.eng.Of("Start") {
			if c.Start.Tree == tree {
				_, ok := w.eng.Outcome(c.Op)
				return ok
			}
		}
		return false
	})
	var starts []seam.OpStart
	for _, c := range w.eng.Of("Start") {
		starts = append(starts, c.Start)
	}
	if len(starts) != 1 || starts[0].Kind != seam.OpCleanup || starts[0].Version != 9 || !id.Valid(starts[0].ID) {
		t.Fatalf("the starts %+v", starts)
	}
	if o, _ := w.eng.Outcome(starts[0].ID); o.State != seam.OpDone || o.Outcome != seam.Removed {
		t.Fatalf("the clean-up %+v", o)
	}
	if dirThere(filepath.Join(w.dir, dirWork, tree)) {
		t.Fatal("the tree is still there")
	}
	rounds := len(w.eng.Of("Pending"))
	w.waitFor(t, "more rounds", func() bool { return len(w.eng.Of("Pending")) > rounds+10 })
	if n := refusedStarts.Load(); n != 1 {
		t.Fatalf("the refused clean-up was started %d times", n)
	}
	w.r.mu.Lock()
	b := w.r.cleanups["refused"]
	w.r.mu.Unlock()
	if b == nil || b.running || b.wait != cleanupFirst {
		t.Fatalf("the refused clean-up's backoff %+v", b)
	}
}

// Once the runner stops, a held call whose operation is still queued is
// answered interrupted (§4.3), and so is one that comes after.
func TestAHeldCallOfAQueuedOperationIsAnsweredInterruptedAtTheStop(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	w.serve()
	w.waitFor(t, "the loop", func() bool { return len(w.eng.Of("Pending")) > 0 })
	got := w.await("op-never-listed")
	w.waitFor(t, "the wait", func() bool {
		w.r.mu.Lock()
		defer w.r.mu.Unlock()
		return w.r.waits["op-never-listed"] != nil
	})
	if err := w.stop(); err != nil {
		t.Fatal(err)
	}
	if o := outcome(t, got); o.State != seam.OpFailed || o.Reason != seam.ReasonInterrupted {
		t.Fatalf("the answer %+v", o)
	}
	if o := outcome(t, w.await("op-after")); o.Reason != seam.ReasonInterrupted {
		t.Fatalf("a later call's answer %+v", o)
	}
}

// A plain folder, its admin dir gone: its removal takes the repository's
// lock alone, as no lock of the tree can be taken in a dir that is not
// there, and runs.
func TestAPlainFoldersRemovalTakesItsLocksWithoutItsAdminDir(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude")
	src, tree, branch, _ := w.doneTree("SVA-12")
	git(t, src.Path, "merge", "-q", "--ff-only", branch)
	if err := os.RemoveAll(filepath.Join(src.Common, "worktrees", tree)); err != nil {
		t.Fatal(err)
	}
	op := seam.QueuedOp{ID: id.New(), Kind: seam.OpRemoval, Tree: tree, Version: 3, Source: src, Branch: branch, Made: true}
	w.queue(op)
	w.serve()
	w.waitFor(t, "the removal's end", func() bool { _, ok := w.eng.Outcome(op.ID); return ok })
	if o, _ := w.eng.Outcome(op.ID); o.State != seam.OpFailed || o.Reason != seam.ReasonNeedsConfirmation {
		t.Fatalf("the removal %+v", o)
	}
	ins, _ := w.eng.StepFacts(op.ID, seam.StepInspected)
	if ins.Inventory == nil || ins.Inventory.Mode != "folder" {
		t.Fatalf("found as %+v", ins.Inventory)
	}
}
