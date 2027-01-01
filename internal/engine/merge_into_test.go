package engine_test

import (
	"errors"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// mergedApart is a task of @alpha's done and merged into the branch faster,
// and another that waits for it and goes into the project's: as.key and the
// second's key.
func mergedApart(t *testing.T, st store.Store) (*autoScene, string) {
	t.Helper()
	as := autoWorld(t, st, core.MergeAuto)
	as.end(core.RunDone)
	as.reaped()
	as.key = as.do(as.owner.ID, "task.create", M{"project": "SVA", "title": "Load faster", "merge_into": "faster", "assignee": "@alpha"}).Key
	as.start()
	if as.g.Tree.Base != "faster" {
		t.Fatalf("its work starts from %q", as.g.Tree.Base)
	}
	next := as.do(as.owner.ID, "task.create", M{"project": "SVA", "title": "Write it up", "blocked_by": []string{as.key}, "assignee": "@alpha"}).Key
	as.do(as.owner.ID, "task.update", M{"id": as.key, "status": "Done"})
	as.end(core.RunDone)
	as.reaped()
	op := as.merges()[0]
	q, there := as.pendingOp(op.ID)
	if !there || q.Source.Base != "faster" {
		t.Fatalf("its merge as listed: %+v", q)
	}
	as.ok("start", as.r.Start(as.fence(), seam.OpStart{ID: op.ID, Kind: seam.OpMerge, Tree: q.Tree, Version: q.Version}))
	as.ok("checked", as.r.Step(as.fence(), op.ID, seam.StepNone, seam.StepChecked, seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: baseB0, Head: headH1, PreviewTree: previewT1}}))
	as.ok("merging", as.r.Step(as.fence(), op.ID, seam.StepChecked, seam.StepMergingBefore, seam.StepFacts{}))
	as.ok("merged", as.r.Step(as.fence(), op.ID, seam.StepMergingBefore, seam.StepMerged,
		seam.StepFacts{Merged: &seam.MergeResult{OID: mergeM1, Tree: previewT1, Parents: []string{baseB0, headH1}, Commits: 2}}))
	as.ok("finish", as.r.Finish(as.fence(), op.ID, seam.Outcome{State: seam.OpDone, Outcome: seam.MergedNotPushed, Reason: core.NotPushedNever}))
	return as, next
}

// waitOf is why the run asked of the task with key does not start.
func (as *autoScene) waitOf(key string) engine.WaitsFor {
	as.t.Helper()
	var run core.Run
	as.ok("the run", as.db().Get(as.ctx(), &run, store.Eq("thread_id", as.threadOf(key)), store.Eq("state", core.RunRequested)))
	waits, err := as.e.RunsWaitFor(as.ctx(), as.db(), []core.Run{run}, as.e.Now())
	as.ok("what it waits for", err)
	return waits[run.ID]
}

// A task that waits for another starts only once that one's work is in the
// branch its own work goes into: merged into another, it is not there yet,
// and the runner is asked to look until it is.
func TestATaskWaitsUntilWorkReachesItsOwnBranch(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		as, next := mergedApart(t, st)
		if w := as.waitOf(next); w.Reason != core.WaitsBlocked || w.Cause != core.BlockedElsewhere || w.Task != as.key || w.Apart == nil || *w.Apart != (engine.Apart{From: "faster", Into: "main"}) {
			t.Fatalf("waits for %+v", w)
		}
		// Where it went is what counts, not where the task would go next.
		as.do(as.owner.ID, "task.update", M{"id": as.key, "merge_into": nil})
		look := as.pending().Arrivals
		if len(look) != 1 || look[0].Head != headH1 || look[0].Branch != "main" || look[0].Source.Base != "main" {
			t.Fatalf("the runner looks for %+v", look)
		}
		as.ok("arrived", as.r.Arrived(as.fence(), look[0].Tree, "main"))
		if again := as.pending().Arrivals; len(again) != 0 {
			t.Fatalf("looked for again: %+v", again)
		}
		as.start()
		if as.g.Tree.Base != "main" {
			t.Fatalf("it starts from %q", as.g.Tree.Base)
		}
	})
}

// A task that goes into the same branch as the one it waits for starts as
// soon as that is merged.
func TestTasksThatGoIntoOneBranchFollowEachOther(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		as, next := mergedApart(t, st)
		as.do(as.owner.ID, "task.update", M{"id": next, "merge_into": "faster"})
		if look := as.pending().Arrivals; len(look) != 0 {
			t.Fatalf("the runner looks for %+v", look)
		}
		as.start()
		if as.g.Tree.Base != "faster" {
			t.Fatalf("it starts from %q", as.g.Tree.Base)
		}
	})
}

// The branch is a name git takes, not an agent's own, and nothing where
// agents work in the project's folder itself; the project's own branch is
// no other. Work that started stays with the one it started from.
func TestTheBranchATaskGoesIntoIsChosenBeforeItsWork(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		as := autoWorld(t, st, core.MergeAuto)
		as.refused(engine.CodeConflict, as.owner.ID, "task.update", M{"id": as.key, "merge_into": "faster"})
		key := as.do(as.owner.ID, "task.create", M{"project": "SVA", "title": "Load faster"}).Key
		for _, bad := range []string{"-f", "a..b", "a b", "quadit/SVA-1-x"} {
			as.refused(engine.CodeInvalid, as.owner.ID, "task.update", M{"id": key, "merge_into": bad})
		}
		for _, step := range []struct {
			said any
			want string
		}{{"origin/faster", "faster"}, {"main", ""}, {"faster", "faster"}, {"default", ""}, {"faster", "faster"}, {nil, ""}} {
			as.do(as.owner.ID, "task.update", M{"id": key, "merge_into": step.said})
			if got := as.task(key).MergeInto; got != step.want {
				t.Fatalf("said %v: goes into %q, want %q", step.said, got, step.want)
			}
		}
		as.install("project_sources", map[string]any{"mode": core.FolderInPlace, "base": nil, "merge_policy": nil, "push_policy": nil}, store.Eq("project_id", as.projectID("SVA")))
		as.refused(engine.CodeInvalid, as.owner.ID, "task.update", M{"id": key, "merge_into": "faster"})
	})
}

// A worktree given to a task but never made starts from the branch chosen
// since.
func TestAWorktreeNotMadeYetTakesTheBranchChosen(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		as := autoWorld(t, st, core.MergeAuto)
		as.end(core.RunDone)
		as.reaped()
		as.key = as.do(as.owner.ID, "task.create", M{"project": "SVA", "title": "Load faster", "assignee": "@alpha"}).Key
		g := as.grant()
		as.ok("not prepared", as.r.Abandon(as.fence(), g.Ref.ClaimID))
		as.do(as.owner.ID, "task.update", M{"id": as.key, "merge_into": "faster"})
		as.start()
		if as.g.Tree.ID != g.Tree.ID || as.g.Tree.Base != "faster" {
			t.Fatalf("the worktree %+v, given before as %+v", as.g.Tree, g.Tree)
		}
	})
}

// The branch a person chose is not an agent's to take back, by itself: not
// by changing it, and not by moving the task away.
func TestAnAgentDoesNotTakeBackTheBranchAPersonChose(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		as := autoWorld(t, st, core.MergeAuto)
		as.do(as.owner.ID, "project.create", M{"key": "WEB", "name": "Website"})
		key := as.do(as.owner.ID, "task.create", M{"project": "SVA", "title": "Load faster", "merge_into": "faster"}).Key
		agent := as.run(as.g.Ref.Run).AgentID
		for typ, args := range map[string]M{"task.update": {"id": key, "merge_into": "default"}, "task.move": {"id": key, "project": "WEB"}} {
			_, err := as.asRun(agent, as.g.Ref.Run, typ, args)
			var no *engine.Error
			if !errors.As(err, &no) || no.Code != engine.CodeForbidden {
				t.Errorf("%s by an agent: %v", typ, err)
			}
		}
		moved := as.do(as.owner.ID, "task.move", M{"id": key, "project": "WEB"}).Key
		if into := as.task(moved).MergeInto; into != "" {
			t.Fatalf("moved by a person, it goes into %q", into)
		}
	})
}
