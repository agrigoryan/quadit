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
	"sync/atomic"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/locks"
	"github.com/agrigoryan/quadit/internal/runner/ops"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/system"
)

// errSkipped is an inspection whose tree's turn is busy: skipped (§6.2).
var errSkipped = errors.New("the tree's turn is busy: the inspection is skipped")

// errNotSettled is a Settle that did not commit: nothing is reaped
// without it.
var errNotSettled = errors.New("the engine's settle did not commit")

// passTally counts what a recovery pass found, for the one line the
// server's log says of it.
type passTally struct {
	claims, groups, quarantined, ops atomic.Int64
}

// tallied counts into the pass running, when one is.
func (r *Runner) tallied(f func(*passTally)) {
	if t := r.passing.Load(); t != nil {
		f(t)
	}
}

// recoverPass runs the pass. It says whether it finished (false: a group
// record cannot be read, and the pass is run again later, nothing
// admitted meanwhile), and an error that stops the runner: the hold lost
// (seam.ErrFence), or a Settle refused.
func (r *Runner) recoverPass(ctx context.Context) (bool, error) {
	tally := &passTally{}
	r.passing.Store(tally)
	defer r.passing.Store(nil)
	readable := r.stopRecords()
	if r.holdLost() {
		return false, seam.ErrFence
	}
	if err := r.retry(ctx, "settle", func() error { return r.eng.Settle(r.d.Fence) }); err != nil {
		if r.holdLost() {
			return false, seam.ErrFence
		}
		if ctx.Err() != nil {
			return false, nil // stopped as it began: nothing to report
		}
		return false, errors.Join(errNotSettled, err)
	}
	if !readable {
		r.log.Error("a group record cannot be read: nothing is reaped or admitted until it can; the pass runs again")
		return false, nil
	}
	w, err := r.eng.Pending(r.d.Fence)
	if r.fenced(err) {
		return false, seam.ErrFence
	}
	if err != nil {
		r.log.Warn("pending could not be read in the pass", "err", err)
	}
	if !r.settleRecords(ctx, w.Ending) {
		return false, nil
	}
	for _, s := range w.Sources {
		if !r.checkSource(ctx, s) {
			return false, seam.ErrFence
		}
	}
	trees, ok := r.recoverOps(ctx)
	if !ok {
		return false, seam.ErrFence
	}
	for _, t := range trees {
		if _, _, err := r.observeTree(ctx, t, ""); r.fenced(err) {
			return false, seam.ErrFence
		}
	}
	if r.holdLost() {
		return false, seam.ErrFence
	}
	if n := tally.claims.Load() + tally.groups.Load() + tally.quarantined.Load() + tally.ops.Load(); n > 0 {
		r.log.Info("the recovery pass found what an earlier holder left", "claims_reaped", tally.claims.Load(), "groups_stopped", tally.groups.Load(),
			"records_quarantined", tally.quarantined.Load(), "operations_classified", tally.ops.Load())
	}
	return true, nil
}

// stopRecords runs the Infra ladder on what each group record names,
// and takes away the hold files no record names. It says whether every
// record could be read: one that cannot keeps everything (it may be
// anyone's).
func (r *Runner) stopRecords() bool {
	entries, holdsAlone, err := r.groups.List()
	if err != nil {
		r.log.Error("the group records could not be read", "err", err)
		return false
	}
	readable := true
	for _, e := range entries {
		if e.Err != nil {
			r.log.Error("a group record cannot be read: it is left as it is, and nothing is admitted", "record", e.ID, "err", e.Err)
			readable = false
			// A person sees it: its quarantine names the record alone.
			r.fenced(r.eng.Quarantine(r.d.Fence, seam.QuarantineRow{Record: system.GroupRecord{ID: e.ID}, Why: "unreadable"}))
			r.tallied(func(t *passTally) { t.quarantined.Add(1) })
			continue
		}
		r.stopLeft(e.Record)
		r.tallied(func(t *passTally) { t.groups.Add(1) })
	}
	for _, id := range holdsAlone {
		_ = r.groups.RemoveHoldAlone(id) // one still held stays, and names nothing
	}
	if err := system.ReapContainers(r.tools.Docker, r.env, r.dirTag()); err != nil {
		r.log.Warn("orphaned managed containers could not all be reaped", "err", err)
	}
	return readable
}

// stopLeft runs the Infra ladder on a recorded group whose leader is still
// the one recorded, stops any recorded managed container, then signals each
// process that still holds its hold file, each checked to be that process
// right before each signal.
func (r *Runner) stopLeft(rec system.GroupRecord) {
	if rec.Container != "" {
		if err := system.StopContainer(r.tools.Docker, r.env, rec.Container); err != nil {
			r.log.Warn("a recorded container could not be stopped during recovery", "container", rec.Container, "err", err)
		}
	}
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
	_, claim := runOwner(owner)
	return claim
}

// runOfOwner is the run id a claim's owner names, "" for another owner.
func runOfOwner(owner string) string {
	run, _ := runOwner(owner)
	return run
}

func runOwner(owner string) (run, claim string) {
	parts := strings.Split(owner, "/")
	if len(parts) == 3 && parts[0] == "run" {
		return parts[1], parts[2]
	}
	return "", ""
}

// settleRecords, after Settle, lets go of what an earlier holder left,
// owner by owner (retain.go): each claim's groups proven gone, their
// quarantines closed, the claim Reaped, then its records removed; each
// other owner's records alike, with no Reaped. One not gone is
// quarantined and kept, a claim among the reservations, tried each
// round. Each claim Pending ends with no record left is Reaped the same
// way. It says whether the records could be read.
func (r *Runner) settleRecords(ctx context.Context, ending []seam.Ending) bool {
	entries, _, err := r.groups.List()
	if err != nil {
		return false
	}
	owners := map[string]*retained{}
	for _, e := range entries {
		if e.Err != nil {
			return false
		}
		owner := e.Record.Owner
		if c := claimOfOwner(owner); c != "" {
			if owners["claim/"+c] == nil {
				owners["claim/"+c] = &retained{key: "claim/" + c, owns: ownedByClaim(c), claimID: c, closeAll: true}
			}
			continue
		}
		if owners["rec/"+owner] == nil {
			owners["rec/"+owner] = &retained{key: "rec/" + owner, owns: ownedBy(owner), closeAll: true}
		}
	}
	for _, e := range ending {
		if owners["claim/"+e.ClaimID] == nil {
			owners["claim/"+e.ClaimID] = &retained{key: "claim/" + e.ClaimID, owns: ownedByClaim(e.ClaimID), claimID: e.ClaimID, closeAll: true}
		}
	}
	for _, k := range owners {
		if r.holdLost() {
			return true
		}
		if !r.settle(ctx, k) {
			r.retain(k)
		}
	}
	return true
}

// recoverOps pages Recovery: each running operation of this binding gets
// one class from Classify, applied with Finish. It gives the trees to
// observe, and whether the hold stands.
func (r *Runner) recoverOps(ctx context.Context) ([]seam.TreeToSee, bool) {
	var trees []seam.TreeToSee
	cursor := ""
	for {
		page, err := r.eng.Recovery(r.d.Fence, cursor)
		if r.fenced(err) {
			return nil, false
		}
		if err != nil {
			r.log.Warn("recovery could not be read: its operations wait for the next pass", "err", err)
			return trees, true
		}
		for _, op := range page.Operations {
			if op.Source.AuthMissing {
				r.log.Warn("recovery git authentication secret could not be loaded", "op", op.ID)
			}
			if op.Source.AuthToken != "" {
				if err := r.registerGitToken(op.Source.AuthToken); err != nil {
					r.log.Warn("recovery git token could not be masked", "op", op.ID, "err", err)
					continue
				}
			}
			c := ops.Classify(ctx, ops.Recovering{Op: op.ID, Kind: op.Kind, Steps: op.Steps, Git: r.gitRun("op/"+op.ID, nil), Env: r.env,
				AuthToken: op.Source.AuthToken, Dir: op.Source.Path, FolderID: op.Source.FolderID, CommonID: op.Source.CommonID, Base: op.Source.Base})
			out := c.Outcome
			if out.Recovered == nil {
				out.Recovered = c.Recovered
			}
			out.Words = r.d.Masker.Text(out.Words)
			r.removeAparts(ctx, op.ID, op.Source)
			err := r.retry(ctx, "finish", func() error { return r.eng.Finish(r.d.Fence, op.ID, out) })
			if r.holdLost() {
				return nil, false
			}
			if err != nil {
				r.log.Warn("a recovered operation's finish was not written", "op", op.ID, "err", err)
			}
			r.tallied(func(t *passTally) { t.ops.Add(1) })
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
	var turn string
	if t.Isolation == "container" {
		turn, _ = locks.ContainerTree(r.path(dirLocks), t.Tree)
	} else {
		admin, err := r.adminOf(t.Tree, t.Source.Common)
		if err != nil {
			return "", place.WorktreeFacts{}, errSkipped // its turn cannot be known: not observed now
		}
		if admin != "" {
			turn = locks.Turn(admin)
		}
	}
	if turn != "" {
		h, err := r.locks.Acquire(ctx, 0, locks.Want{Path: turn, Mode: locks.Exclusive})
		if err != nil {
			return "", place.WorktreeFacts{}, errSkipped
		}
		defer h.Release()
		held = []system.HeldLock{{Path: turn, Mode: system.LockExclusive, Place: system.Place{Source: t.Source.ID, Tree: t.Tree}}}
	}
	facts := place.ObserveWorktree(ctx, place.InspectInput{Git: r.gitRun("tree/"+t.Tree, held), ID: t.Tree, WorkDir: r.path(dirWork), WorkID: r.workID,
		RemovedDir: r.path(dirRemoved), RemovedID: r.removedID, Common: t.Source.Common, CommonID: t.Source.CommonID, Branch: t.Branch, Isolation: t.Isolation, Env: place.GitEnv(r.env)})
	var disk seam.Disk
	err := r.retry(ctx, "observed", func() error {
		var err error
		disk, err = r.eng.Observed(r.d.Fence, t.Tree, t.Version, facts, owner)
		return err
	})
	return disk, facts, err
}
