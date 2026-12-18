// The recovery pass (§4.2). It runs on every take of the hold, as Run
// begins, before anything is admitted: nothing else runs during it. Each
// row is isolated: an error on one is that row's, and the pass goes on.
//
//  1. Reap: every group record left gets the Infra ladder (its leader
//     checked as ours first), then whatever still holds its hold file,
//     then both proofs. Gone: kept for step 2. Not: Quarantine.
//  2. Settle; then Reaped for each claim whose groups are all proven
//     gone, and only then their records removed (H9).
//  3. Sources: each one due is checked (§8).
//  4. Operations: Recovery's pages, each one Classify'd and Finish'ed.
//  5. Worktrees: Observed for each tree Recovery lists.
//
// The probe and admission follow, in Run.

package runner

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/locks"
	"github.com/agrigoryan/quadit/internal/runner/ops"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/system"
)

// errSkipped is an inspection whose tree's turn is busy: skipped (§6.2).
var errSkipped = errors.New("the tree's turn is busy: the inspection is skipped")

// recoverPass runs the pass. It says whether the hold stands.
func (r *Runner) recoverPass(ctx context.Context) bool {
	gone, left := r.reapRecords(ctx)
	if r.holdLost() {
		return false
	}
	if err := r.retry(ctx, "settle", func() error { return r.d.Engine.Settle(r.d.Fence) }); err != nil {
		if r.holdLost() {
			return false
		}
		r.log.Warn("settle did not commit: the pass goes on", "err", err)
	}
	w, err := r.d.Engine.Pending(r.d.Fence)
	if r.fenced(err) {
		return false
	}
	if err != nil {
		r.log.Warn("pending could not be read in the pass", "err", err)
	}
	r.settleRecords(ctx, gone, left, w.Ending)
	for _, s := range w.Sources {
		if !r.checkSource(ctx, s) {
			return false
		}
	}
	trees, ok := r.recoverOps(ctx)
	if !ok {
		return false
	}
	for _, t := range trees {
		if _, _, err := r.observeTree(ctx, t, ""); r.fenced(err) {
			return false
		}
	}
	return !r.holdLost()
}

// reapRecords stops what each group record names and proves it gone, or
// quarantines it: the records proven gone, and those not.
func (r *Runner) reapRecords(ctx context.Context) (gone, left []system.GroupRecord) {
	entries, holdsAlone, err := r.groups.List()
	if err != nil {
		r.log.Error("the group records could not be read", "err", err)
		return nil, nil
	}
	for _, e := range entries {
		if e.Err != nil {
			r.log.Error("a group record cannot be read: it is left as it is", "record", e.ID, "err", e.Err)
			continue
		}
		rec := e.Record
		r.stopLeft(rec)
		if r.groups.Gone(rec) == nil {
			gone = append(gone, rec)
			continue
		}
		left = append(left, rec)
		err := r.retry(ctx, "quarantine", func() error {
			return r.d.Engine.Quarantine(r.d.Fence, seam.QuarantineRow{Record: rec, Why: "not_gone"})
		})
		if r.holdLost() {
			return gone, left
		}
		if err != nil {
			r.log.Warn("a group not gone could not be quarantined", "record", rec.ID, "err", err)
		}
	}
	for _, id := range holdsAlone {
		_ = r.groups.RemoveHoldAlone(id) // one still held stays, and names nothing
	}
	return gone, left
}

// stopLeft runs the Infra ladder on a recorded group whose leader is still
// the one recorded, then on each process that still holds its hold file,
// each checked to be that process right before each signal.
func (r *Runner) stopLeft(rec system.GroupRecord) {
	g := system.LeftGroup(rec.Pgid, rec.LeaderStart)
	if g.Check() == system.ProcessOurs {
		r.t.ladders.Ladder(g, r.t.ladders.Infra, nil)
	}
	r.stopHolders(r.groups.HoldPath(rec.ID))
}

// stopHolders signals what holds the hold file at path, step by step of
// the Infra ladder, until nothing does. Where holders cannot be found
// (macOS, Windows) nothing is signaled: the proofs decide.
func (r *Runner) stopHolders(path string) {
	for _, step := range r.t.ladders.Infra {
		holders, err := system.HoldHolders(path)
		if err != nil || len(holders) == 0 {
			return
		}
		for _, h := range holders {
			h.Signal(step.Sig)
		}
		deadline := time.Now().Add(step.Within)
		for time.Now().Before(deadline) {
			if now, err := system.HoldHolders(path); err == nil && len(now) == 0 {
				return
			}
			time.Sleep(r.t.ladders.Poll)
		}
	}
}

// claimOfOwner is the claim id a group's owner names (run/<run>/<claim>),
// "" for another owner (op/<op>, probe, source).
func claimOfOwner(owner string) string {
	parts := strings.Split(owner, "/")
	if len(parts) == 3 && parts[0] == "run" {
		return parts[2]
	}
	return ""
}

// settleRecords writes what step 1 proved, after Settle: a quarantine
// closed for each record gone (Unquarantined: none is open for most);
// Reaped for each claim whose groups are all gone, and for each claim
// Pending ends that has none left; then the records of those removed. A
// claim with a group left keeps its place among the reservations.
func (r *Runner) settleRecords(ctx context.Context, gone, left []system.GroupRecord, ending []seam.Ending) {
	kept := map[string]bool{}
	for _, rec := range left {
		if c := claimOfOwner(rec.Owner); c != "" {
			kept[c] = true
		}
	}
	reaped := map[string]bool{}
	reap := func(claimID string) bool {
		if done, tried := reaped[claimID]; tried {
			return done
		}
		err := r.retry(ctx, "reaped", func() error { return r.d.Engine.Reaped(r.d.Fence, claimID) })
		if _, refused := seam.AsRefused(err); err != nil && !refused {
			r.log.Warn("a claim's reap was not written", "claim", claimID, "err", err)
			reaped[claimID] = false
			return false
		}
		reaped[claimID] = true
		return true
	}
	for _, rec := range gone {
		if r.holdLost() {
			return
		}
		err := r.retry(ctx, "unquarantined", func() error { return r.d.Engine.Unquarantined(r.d.Fence, rec.ID) })
		if _, refused := seam.AsRefused(err); err != nil && !refused {
			continue // the record stays for the next pass
		}
		if c := claimOfOwner(rec.Owner); c != "" && (kept[c] || !reap(c)) {
			continue
		}
		if err := r.groups.Remove(rec.ID); err != nil {
			r.log.Warn("a group record gone was not removed", "record", rec.ID, "err", err)
		}
	}
	for _, e := range ending {
		if !kept[e.ClaimID] && !r.holdLost() {
			reap(e.ClaimID)
		}
	}
	r.mu.Lock()
	for c := range kept {
		r.reserved[c] = nil // it keeps its place until its groups are gone
		r.kept[c] = true
	}
	r.mu.Unlock()
}

// recoverOps pages Recovery: each running operation of this binding gets
// one class from Classify, applied with Finish. It gives the trees to
// observe, and whether the hold stands.
func (r *Runner) recoverOps(ctx context.Context) ([]seam.TreeToSee, bool) {
	var trees []seam.TreeToSee
	cursor := ""
	for {
		page, err := r.d.Engine.Recovery(r.d.Fence, cursor)
		if r.fenced(err) {
			return nil, false
		}
		if err != nil {
			r.log.Warn("recovery could not be read: its operations wait for the next pass", "err", err)
			return trees, true
		}
		for _, op := range page.Operations {
			c := ops.Classify(ctx, ops.Recovering{Op: op.ID, Kind: op.Kind, Steps: op.Steps, Git: r.gitRun("op/"+op.ID, nil), Env: r.env,
				Dir: op.Source.Path, FolderID: op.Source.FolderID, CommonID: op.Source.CommonID, Base: op.Source.Base})
			out := c.Outcome
			if out.Recovered == nil {
				out.Recovered = c.Recovered
			}
			out.Words = r.d.Masker.Text(out.Words)
			err := r.retry(ctx, "finish", func() error { return r.d.Engine.Finish(r.d.Fence, op.ID, out) })
			if r.holdLost() {
				return nil, false
			}
			if err != nil {
				r.log.Warn("a recovered operation's finish was not written", "op", op.ID, "err", err)
			}
		}
		trees = append(trees, page.Trees...)
		if page.Next == "" {
			return trees, true
		}
		cursor = page.Next
	}
}

// observeTree is an inspection (§5.1): under turn(wt) T (busy: skipped,
// errSkipped), the tree's facts read and Observed, with owner. It gives
// the disk the engine decided and the facts.
func (r *Runner) observeTree(ctx context.Context, t seam.TreeToSee, owner string) (seam.Disk, place.WorktreeFacts, error) {
	var held []system.HeldLock
	if admin := r.adminOf(t.Tree, t.Source.Common); admin != "" {
		turn := locks.Turn(admin)
		h, err := r.locks.Acquire(ctx, 0, locks.Want{Path: turn, Mode: locks.Exclusive})
		if err != nil {
			return "", place.WorktreeFacts{}, errSkipped
		}
		defer h.Release()
		held = []system.HeldLock{{Path: turn, Mode: system.LockExclusive, Place: system.Place{Source: t.Source.ID, Tree: t.Tree}}}
	}
	facts := place.ObserveWorktree(ctx, place.InspectInput{Git: r.gitRun("tree/"+t.Tree, held), ID: t.Tree, WorkDir: r.path(dirWork), WorkID: r.workID,
		RemovedDir: r.path(dirRemoved), RemovedID: r.removedID, Common: t.Source.Common, CommonID: t.Source.CommonID, Branch: t.Branch, Env: place.GitEnv(r.env)})
	var disk seam.Disk
	err := r.retry(ctx, "observed", func() error {
		var err error
		disk, err = r.d.Engine.Observed(r.d.Fence, t.Tree, t.Version, facts, owner)
		return err
	})
	return disk, facts, err
}
