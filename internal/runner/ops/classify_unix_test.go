//go:build unix

package ops

import (
	"context"
	"errors"
	"testing"

	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/seam/seamtest"
)

// recorded are the step records the engine kept for op.
func recorded(e *seamtest.Engine, op string) []Step {
	var steps []Step
	for _, name := range e.Steps(op) {
		facts, _ := e.StepFacts(op, name)
		steps = append(steps, Step{Name: name, Facts: facts})
	}
	return steps
}

// failingAt is an engine that does not take the step at.
func failingAt(at seam.StepName) *seamtest.Engine {
	return &seamtest.Engine{FailStep: func(_ string, to seam.StepName) error {
		if to == at {
			return errors.New("the holder died")
		}
		return nil
	}}
}

func (r *repo) recovering(kind seam.OpKind, steps []Step) Recovering {
	return Recovering{Op: "op1", Kind: kind, Steps: steps, Git: place.Ungrouped(place.GitRun{Exe: r.exe}), Env: r.env, Dir: r.main,
		FolderID: r.id(r.main), CommonID: r.in.CommonID, Base: "main"}
}

func wantClass(t *testing.T, got Classified, state seam.OpState, outcome string, evidence bool) {
	t.Helper()
	// A done merge that did not push says why, by its code.
	why := map[string]string{seam.MergedNotPushed: seam.NotPushedInterrupted, seam.MergedPushUnknown: seam.NotPushedUnknown}[outcome]
	if got.Outcome.State != state || got.Outcome.Outcome != outcome || (got.Recovered != nil) != evidence || state == seam.OpDone && got.Outcome.Reason != why {
		t.Fatalf("want %s %s (evidence %v): %+v %+v", state, outcome, evidence, got.Outcome, got.Recovered)
	}
}

// A merge, each cell of the table.
func TestClassifyAMerge(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("nothing or checked: nothing done", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t)
		wantClass(t, Classify(ctx, r.recovering(seam.OpMerge, nil)), seam.OpFailed, "", false)
		r.commitIn(r.tree, "task.txt", "task\n")
		e := failingAt(seam.StepMergingBefore)
		r.runMerge(r.merge(e, false))
		got := Classify(ctx, r.recovering(seam.OpMerge, recorded(e, "op1")))
		wantClass(t, got, seam.OpFailed, "", false)
		if got.Outcome.Reason != seam.ReasonInterrupted {
			t.Fatalf("%+v", got.Outcome)
		}
	})

	t.Run("merging:before, the merge proven by its tip", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t)
		r.commitIn(r.tree, "task.txt", "task\n")
		e := failingAt(seam.StepMerged)
		r.runMerge(r.merge(e, false))
		got := Classify(ctx, r.recovering(seam.OpMerge, recorded(e, "op1")))
		wantClass(t, got, seam.OpDone, seam.MergedNotPushed, true)
		if got.Recovered.Merged.OID != r.tip(r.main, "main") || got.Recovered.Merged.Trailer != "op1" || got.Outcome.Merged.Commits != 1 {
			t.Fatalf("%+v", got.Recovered.Merged)
		}
	})

	t.Run("merging:before, the tip unchanged, another trailer or another checkout", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t)
		r.commitIn(r.tree, "task.txt", "task\n")
		head := r.tip(r.tree, "HEAD")
		before := r.tip(r.main, "main")
		steps := []Step{
			{Name: seam.StepChecked, Facts: seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: before, Head: head}}},
			{Name: seam.StepMergingBefore},
		}
		wantClass(t, Classify(ctx, r.recovering(seam.OpMerge, steps)), seam.OpUnresolved, "", false)
		r.git(r.main, "merge", "-q", "--no-ff", "-m", "by hand", "-m", "Quadit-Operation: another", head)
		wantClass(t, Classify(ctx, r.recovering(seam.OpMerge, steps)), seam.OpUnresolved, "", false)
		other := r.recovering(seam.OpMerge, steps)
		other.Op, other.FolderID = "another", "elsewhere"
		wantClass(t, Classify(ctx, other), seam.OpUnresolved, "", false)
		other.FolderID = r.id(r.main)
		wantClass(t, Classify(ctx, other), seam.OpDone, seam.MergedNotPushed, true)
	})

	t.Run("merged", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t)
		r.withOrigin()
		r.commitIn(r.tree, "task.txt", "task\n")
		e := failingAt(seam.StepPushingBefore)
		r.runMerge(r.merge(e, true))
		got := Classify(ctx, r.recovering(seam.OpMerge, recorded(e, "op1")))
		wantClass(t, got, seam.OpDone, seam.MergedNotPushed, false)
		if got.Outcome.Merged == nil || got.Outcome.Merged.OID != r.tip(r.main, "main") || got.Outcome.Merged.Commits != 1 || got.Outcome.PushedCommits != nil {
			t.Fatalf("%+v", got.Outcome)
		}
	})

	t.Run("pushing:before, the remote at the result or a descendant", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t)
		origin := r.withOrigin()
		r.commitIn(r.tree, "task.txt", "task\n")
		e := failingAt(seam.StepPushed)
		r.runMerge(r.merge(e, true))
		got := Classify(ctx, r.recovering(seam.OpMerge, recorded(e, "op1")))
		wantClass(t, got, seam.OpDone, seam.MergedPushed, true)
		if got.Recovered.RemoteTip != r.tip(origin, "main") || got.Outcome.PushedCommits == nil || *got.Outcome.PushedCommits != 2 {
			t.Fatalf("%+v %v", got.Recovered, got.Outcome.PushedCommits)
		}
		r.commitIn(r.main, "later.txt", "later\n")
		r.git(r.main, "push", "-q", "origin", "main")
		wantClass(t, Classify(ctx, r.recovering(seam.OpMerge, recorded(e, "op1"))), seam.OpDone, seam.MergedPushed, true)
	})

	t.Run("pushing:before, the remote not proven", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t)
		origin := r.withOrigin()
		r.commitIn(r.tree, "task.txt", "task\n")
		e := failingAt(seam.StepPushingBefore)
		r.runMerge(r.merge(e, true))
		steps := recorded(e, "op1")
		result := r.tip(r.main, "main")
		steps = append(steps, Step{Name: seam.StepPushingBefore, Facts: seam.StepFacts{Push: &seam.PushIntent{
			URL: origin, Base: "main", Expected: r.tip(origin, "main"), Result: result}}})
		wantClass(t, Classify(ctx, r.recovering(seam.OpMerge, steps)), seam.OpDone, seam.MergedPushUnknown, false)
		steps[len(steps)-1].Facts.Push.URL = origin + "-gone"
		wantClass(t, Classify(ctx, r.recovering(seam.OpMerge, steps)), seam.OpDone, seam.MergedPushUnknown, false)
	})

	t.Run("pushed", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t)
		r.withOrigin()
		r.commitIn(r.tree, "task.txt", "task\n")
		e := &seamtest.Engine{}
		r.runMerge(r.merge(e, true))
		got := Classify(ctx, r.recovering(seam.OpMerge, recorded(e, "op1")))
		wantClass(t, got, seam.OpDone, seam.MergedPushed, false)
		if got.Outcome.Merged.Commits != 1 || got.Outcome.PushedCommits == nil || *got.Outcome.PushedCommits != 2 {
			t.Fatalf("%+v %v", got.Outcome.Merged, got.Outcome.PushedCommits)
		}
	})
}

// A removal, each cell: nothing done before its first intent; done only
// at its mode's last after-step; unresolved everywhere else.
func TestClassifyARemoval(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r := newRepo(t)
	e := &seamtest.Engine{}
	r.remove(e)
	steps := recorded(e, "op1")
	for i := range steps {
		got := Classify(ctx, r.recovering(seam.OpRemoval, steps[:i+1]))
		switch name := steps[i].Name; name {
		case seam.StepInspected:
			wantClass(t, got, seam.OpFailed, "", false)
		case seam.StepBranchDeleted:
			wantClass(t, got, seam.OpDone, seam.Removed, false)
		default:
			if got.Outcome.State != seam.OpUnresolved {
				t.Fatalf("after %s: %+v", name, got.Outcome)
			}
		}
	}
	wantClass(t, Classify(ctx, r.recovering(seam.OpCleanup, nil)), seam.OpFailed, "", false)

	// A mode with no branch: done at folder_removed.
	noBranch := []Step{
		{Name: seam.StepInspected, Facts: seam.StepFacts{Inventory: &seam.InventoryRecord{Mode: "folder"}}},
		{Name: seam.StepRemovingBefore},
		{Name: seam.StepFolderRemoved},
	}
	wantClass(t, Classify(ctx, r.recovering(seam.OpRemoval, noBranch)), seam.OpDone, seam.Removed, false)
	wantClass(t, Classify(ctx, r.recovering(seam.OpRemoval, noBranch[:2])), seam.OpUnresolved, "", false)
	// With a branch, folder_removed is not the end.
	noBranch[0].Facts.Inventory.OID = "abc"
	wantClass(t, Classify(ctx, r.recovering(seam.OpRemoval, noBranch)), seam.OpUnresolved, "", false)
}
