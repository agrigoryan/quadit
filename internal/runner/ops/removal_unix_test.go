//go:build unix

package ops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/seam/seamtest"
)

var fullRemoval = []seam.StepName{seam.StepInspected, seam.StepMovingBefore, seam.StepMoved, seam.StepVerified,
	seam.StepRemovingBefore, seam.StepFolderRemoved, seam.StepDeletingBefore, seam.StepBranchDeleted}

func (r *repo) removal(e *seamtest.Engine) *Removal {
	return &Removal{Engine: e, Fence: 1, Op: "op1", In: r.in, Made: true}
}

func (r *repo) remove(e *seamtest.Engine) seam.Outcome {
	r.t.Helper()
	out, err := r.removal(e).Run(context.Background())
	if err != nil {
		r.t.Fatal(err)
	}
	if why := removalRefused(e, "op1", out); why != "" {
		r.t.Fatalf("the engine would refuse it: %s: %+v", why, out)
	}
	return out
}

// A registered tree with nothing at risk, and our lock file in its admin
// dir (#21): moved, verified, removed with its admin dir, its branch
// deleted by its oid.
func TestARegisteredTreeIsMovedVerifiedRemovedAndItsBranchDeleted(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	admin := r.git(r.tree, "rev-parse", "--absolute-git-dir")
	r.write(admin, "quadit-present.lock", "")
	e := &seamtest.Engine{}
	if out := r.remove(e); out.State != seam.OpDone || out.Outcome != seam.Removed {
		t.Fatalf("%+v", out)
	}
	if got := e.Steps("op1"); !slices.Equal(got, fullRemoval) {
		t.Fatalf("steps %v", got)
	}
	if there(r.tree) || there(filepath.Join(r.in.RemovedDir, "t1")) || there(admin) || r.branchThere() {
		t.Fatal("something of the tree is left")
	}
	facts, _ := e.StepFacts("op1", seam.StepInspected)
	if facts.Inventory == nil || facts.Inventory.Mode != "tree" || facts.Inventory.AtRisk || !id.Valid(facts.Inventory.ID) {
		t.Fatalf("inventory %+v", facts.Inventory)
	}
	v, _ := e.StepFacts("op1", seam.StepVerified)
	if v.Verified == nil || v.Verified.Digest != facts.Inventory.Digest {
		t.Fatal("the second digest is not recorded equal")
	}
	b, _ := e.StepFacts("op1", seam.StepDeletingBefore)
	if b.Branch == nil || b.Branch.OID != facts.Inventory.OID {
		t.Fatalf("the branch's intent %+v", b.Branch)
	}
}

// Something at risk ends needs_confirmation, naming the inventory, with
// nothing touched; the confirming removal acts; one that finds another
// digest ends digest_changed before any intent step. #17: tracked files deleted from the folder
// go with it once confirmed.
func TestARemovalAtRiskNeedsConfirmationAndAChangedOneIsRefused(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	if err := os.Remove(filepath.Join(r.tree, "base.txt")); err != nil {
		t.Fatal(err)
	}
	e := &seamtest.Engine{}
	out := r.remove(e)
	facts, _ := e.StepFacts("op1", seam.StepInspected)
	if out.State != seam.OpFailed || out.Reason != seam.ReasonNeedsConfirmation || out.Inventory != facts.Inventory.ID || !facts.Inventory.AtRisk {
		t.Fatalf("%+v", out)
	}
	if !there(r.tree) || !r.branchThere() || len(e.Steps("op1")) != 1 {
		t.Fatal("a removal needing confirmation acted")
	}

	r.write(r.tree, "new.txt", "changed since\n")
	changed := &seamtest.Engine{}
	m := r.removal(changed)
	m.Op, m.Confirms = "op2", facts.Inventory
	out, err := m.Run(context.Background())
	fresh, _ := changed.StepFacts("op2", seam.StepInspected)
	if err != nil || out.State != seam.OpFailed || out.Reason != seam.ReasonDigestChanged || fresh.Inventory == nil ||
		fresh.Inventory.Digest == facts.Inventory.Digest || out.Inventory != fresh.Inventory.ID {
		t.Fatalf("%+v, %v", out, err)
	}
	// Ended by the runner itself, before any intent step: the fresh
	// inspection alone is written, and nothing is touched.
	if got := changed.Steps("op2"); !slices.Equal(got, []seam.StepName{seam.StepInspected}) {
		t.Fatalf("steps %v", got)
	}
	if !there(filepath.Join(r.tree, "new.txt")) || !r.branchThere() || there(filepath.Join(r.in.RemovedDir, "t1")) {
		t.Fatal("a changed tree was acted on")
	}

	if err := os.Remove(filepath.Join(r.tree, "new.txt")); err != nil {
		t.Fatal(err)
	}
	confirmed := &seamtest.Engine{}
	m = r.removal(confirmed)
	m.Op, m.Confirms = "op3", facts.Inventory
	if out, _ := m.Run(context.Background()); out.State != seam.OpDone {
		t.Fatalf("%+v", out)
	}
	if there(r.tree) || r.branchThere() {
		t.Fatal("the confirmed removal left the tree")
	}
}

// #20: with something already at removed/<id>, which git would move the
// tree into, no mode fits: nothing moves.
func TestATargetAlreadyThereStopsTheRemoval(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	if err := os.Mkdir(filepath.Join(r.in.RemovedDir, "t1"), 0o700); err != nil {
		t.Fatal(err)
	}
	e := &seamtest.Engine{}
	if out := r.remove(e); out.State != seam.OpFailed || out.Reason != ReasonTreeUnclear {
		t.Fatalf("%+v", out)
	}
	if !there(filepath.Join(r.tree, "base.txt")) || len(e.Steps("op1")) != 0 {
		t.Fatal("something moved")
	}
}

// A plain folder: renamed out, verified, deleted by a walk that follows
// no link; what a link names outside is untouched.
func TestAPlainFolderIsRenamedVerifiedAndDeletedWithoutFollowingLinks(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.git(r.main, "worktree", "remove", r.tree)
	r.git(r.main, "branch", "-D", r.branch)
	outside := t.TempDir()
	r.write(outside, "keep.txt", "keep\n")
	r.write(r.tree, "a/b.txt", "b\n")
	if err := os.Symlink(outside, filepath.Join(r.tree, "a", "out")); err != nil {
		t.Fatal(err)
	}
	e := &seamtest.Engine{}
	m := r.removal(e)
	out, _ := m.Run(context.Background())
	facts, _ := e.StepFacts("op1", seam.StepInspected)
	if out.Reason != seam.ReasonNeedsConfirmation || facts.Inventory.Mode != "folder" {
		t.Fatalf("a folder with files: %+v", out)
	}
	m = r.removal(&seamtest.Engine{})
	m.Confirms = facts.Inventory
	if out, _ := m.Run(context.Background()); out.State != seam.OpDone {
		t.Fatalf("%+v", out)
	}
	if there(r.tree) || there(filepath.Join(r.in.RemovedDir, "t1")) || !there(filepath.Join(outside, "keep.txt")) {
		t.Fatal("the folder is left, or what its link names is gone")
	}
}

// #19: the folder gone, its registration left: the admin dir is
// deleted, then the branch.
func TestAnAdminDirAloneIsDeletedThenItsBranch(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	admin := r.git(r.tree, "rev-parse", "--absolute-git-dir")
	if err := os.RemoveAll(r.tree); err != nil {
		t.Fatal(err)
	}
	e := &seamtest.Engine{}
	if out := r.remove(e); out.State != seam.OpDone {
		t.Fatalf("%+v", out)
	}
	want := []seam.StepName{seam.StepInspected, seam.StepRemovingBefore, seam.StepFolderRemoved, seam.StepDeletingBefore, seam.StepBranchDeleted}
	if got := e.Steps("op1"); !slices.Equal(got, want) {
		t.Fatalf("steps %v", got)
	}
	if there(admin) || r.branchThere() {
		t.Fatal("the admin dir or the branch is left")
	}
}

// A branch alone: deleted when the tree was made and nothing is at risk;
// of an allocation never made, always at risk (H21). Nothing: done at
// inspected.
func TestABranchAloneAndNothing(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.git(r.main, "worktree", "remove", r.tree)
	never := &seamtest.Engine{}
	m := r.removal(never)
	m.Made = false
	if out, _ := m.Run(context.Background()); out.Reason != seam.ReasonNeedsConfirmation {
		t.Fatalf("a branch alone never made: %+v", out)
	}
	e := &seamtest.Engine{}
	if out := r.remove(e); out.State != seam.OpDone || r.branchThere() {
		t.Fatalf("%+v", out)
	}
	if got := e.Steps("op1"); !slices.Equal(got, []seam.StepName{seam.StepInspected, seam.StepDeletingBefore, seam.StepBranchDeleted}) {
		t.Fatalf("steps %v", got)
	}
	nothing := &seamtest.Engine{}
	if out := r.remove(nothing); out.State != seam.OpDone || !slices.Equal(nothing.Steps("op1"), []seam.StepName{seam.StepInspected}) {
		t.Fatalf("nothing: %+v %v", out, nothing.Steps("op1"))
	}
}

// Q23: a branch checked out between the folder's removal and its own is
// left, and the removal is unresolved.
func TestABranchCheckedOutMeanwhileLeavesTheRemovalUnresolved(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	e := &seamtest.Engine{FailStep: func(_ string, to seam.StepName) error {
		if to == seam.StepFolderRemoved {
			r.git(r.main, "checkout", "-q", r.branch)
		}
		return nil
	}}
	if out := r.remove(e); out.State != seam.OpUnresolved || out.Reason != ReasonBranchChanged {
		t.Fatalf("%+v", out)
	}
	if !r.branchThere() {
		t.Fatal("the branch checked out was deleted")
	}
}

// The crash points: a step the engine does not take stops the removal
// there. Before the first intent it failed and nothing was done; after
// it, unresolved, and the disk shows exactly the acts whose intent was
// written.
func TestEachStepNotTakenStopsTheRemovalThere(t *testing.T) {
	t.Parallel()
	for i, at := range fullRemoval {
		t.Run(string(at), func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			e := &seamtest.Engine{FailStep: func(_ string, to seam.StepName) error {
				if to == at {
					return errors.New("the engine is gone")
				}
				return nil
			}}
			out := r.remove(e)
			if got := e.Steps("op1"); !slices.Equal(got, fullRemoval[:i]) {
				t.Fatalf("steps %v", got)
			}
			intent := slices.ContainsFunc(fullRemoval[:i], seam.StepName.IsIntent)
			if intent && out.State != seam.OpUnresolved || !intent && (out.State != seam.OpFailed || out.Reason != seam.ReasonInterrupted) {
				t.Fatalf("%+v", out)
			}
			atWork := there(filepath.Join(r.tree, "base.txt"))
			atRemoved := there(filepath.Join(r.in.RemovedDir, "t1", "base.txt"))
			moved := i > slices.Index(fullRemoval, seam.StepMovingBefore)
			gone := i > slices.Index(fullRemoval, seam.StepRemovingBefore)
			branchGone := i > slices.Index(fullRemoval, seam.StepDeletingBefore)
			if atWork != !moved || atRemoved != (moved && !gone) || r.branchThere() == branchGone {
				t.Fatalf("on disk: work %v, removed %v, branch %v", atWork, atRemoved, r.branchThere())
			}
		})
	}
}

// A refusal of an intent by the engine (a guard) ends the removal failed
// with that reason before any act.
func TestARefusedIntentEndsFailedWithItsReason(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	e := &seamtest.Engine{FailStep: func(_ string, to seam.StepName) error {
		if to == seam.StepMovingBefore {
			return &seam.Refused{Reason: "tree_busy"}
		}
		return nil
	}}
	if out := r.remove(e); out.State != seam.OpFailed || out.Reason != "tree_busy" || !there(r.tree) {
		t.Fatalf("%+v", out)
	}
	fenced := &seamtest.Engine{Fence: 9}
	if _, err := r.removal(fenced).Run(context.Background()); !errors.Is(err, seam.ErrFence) {
		t.Fatalf("another fence: %v", err)
	}
}

// R5: the holder stopped (the hold lost by another of its acts) while a
// removal's intent was written: the folder it announces is not removed,
// and the removal is unresolved.
func TestNoRemovalActsOnceStoppedWhileItsIntentWasWritten(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.git(r.main, "worktree", "remove", r.tree) // a plain folder: os.RemoveAll is its act
	r.git(r.main, "branch", "-D", r.branch)
	if err := os.MkdirAll(r.tree, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	e := &seamtest.Engine{FailStep: func(_ string, to seam.StepName) error {
		if to == seam.StepRemovingBefore {
			stop() // as the hold lost elsewhere ends every context of work
		}
		return nil
	}}
	out, err := r.removal(e).Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if out.State != seam.OpUnresolved || out.Reason != seam.ReasonInterrupted {
		t.Fatalf("%+v", out)
	}
	if !there(filepath.Join(r.in.RemovedDir, "t1")) {
		t.Fatal("the folder was removed after the holder stopped")
	}
}

// The steps carry what the engine compares against the record (its
// step-evidence rule): the verified digest and identities the record's,
// and the branch deleted the record's, by its short name and oid, in
// each mode that deletes a branch.
func TestTheStepsCarryTheRecordsBranchAndDigestInEachMode(t *testing.T) {
	t.Parallel()
	modes := map[string]func(r *repo){
		"tree": func(*repo) {},
		"folder": func(r *repo) {
			r.git(r.main, "worktree", "remove", r.tree)
			if err := os.Mkdir(r.tree, 0o700); err != nil {
				t.Fatal(err)
			}
		},
		"admin_dir": func(r *repo) {
			if err := os.RemoveAll(r.tree); err != nil {
				t.Fatal(err)
			}
		},
		"branch": func(r *repo) { r.git(r.main, "worktree", "remove", r.tree) },
	}
	for mode, set := range modes {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			oid := r.git(r.main, "rev-parse", "refs/heads/"+r.branch)
			set(r)
			e := &seamtest.Engine{}
			if out := r.remove(e); out.State != seam.OpDone || r.branchThere() {
				t.Fatalf("%+v", out)
			}
			ins, _ := e.StepFacts("op1", seam.StepInspected)
			rec := ins.Inventory
			if rec == nil || rec.Mode != mode || rec.Branch != r.branch || rec.OID != oid {
				t.Fatalf("the record %+v", rec)
			}
			if slices.Contains(e.Steps("op1"), seam.StepVerified) {
				v, _ := e.StepFacts("op1", seam.StepVerified)
				if v.Verified == nil || v.Verified.Digest != rec.Digest || v.Verified.FolderID != rec.FolderID || v.Verified.AdminID != rec.AdminID {
					t.Fatalf("verified %+v, the record %+v", v.Verified, rec)
				}
			}
			b, _ := e.StepFacts("op1", seam.StepDeletingBefore)
			if b.Branch == nil || *b.Branch != (seam.BranchAt{Branch: rec.Branch, OID: rec.OID}) {
				t.Fatalf("the branch's intent %+v, the record %+v", b.Branch, rec)
			}
		})
	}
}
