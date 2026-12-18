// The order of an operation's steps and the evidence each carries (design
// note v3.2, 3.7, G19, H19, H23): what Step writes and what Finish ends
// an operation by, as its last durable step permits.

package engine

import (
	"bytes"
	"encoding/json"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
)

// opEvidence is what an operation's rows say of it: its merge, its steps,
// and a removal's own inventory and the one it confirms.
type opEvidence struct {
	op       core.Operation
	m        *core.OperationMerge
	steps    []seam.StepRecord
	own      *seam.InventoryRecord
	confirms *seam.InventoryRecord
}

// opEvidence reads op's evidence in the write.
func (c *cx) opEvidence(op core.Operation) (opEvidence, error) {
	ev := opEvidence{op: op}
	var err error
	if ev.m, err = c.opMerge(op); err != nil {
		return ev, err
	}
	if ev.steps, err = opSteps(c.ctx, c.tx, op.ID); err != nil {
		return ev, err
	}
	if op.Kind != core.OpRemove {
		return ev, nil
	}
	var own core.Inventory
	if there, err := store.Find(c.ctx, c.tx, &own, store.Eq("operation_id", op.ID)); err != nil {
		return ev, err
	} else if there {
		ev.own = inventoryRecord(own)
	}
	if op.InventoryID != "" {
		var named core.Inventory
		if err := c.tx.Get(c.ctx, &named, store.Eq("id", op.InventoryID)); err != nil {
			return ev, err
		}
		ev.confirms = inventoryRecord(named)
	}
	return ev, nil
}

// facts are the facts of the step named, the zero value without it.
func (ev opEvidence) facts(name seam.StepName) seam.StepFacts {
	for _, s := range ev.steps {
		if s.Name == name {
			return s.Facts
		}
	}
	return seam.StepFacts{}
}

// acted says an intent was written: something irreversible may have
// begun.
func (ev opEvidence) acted() bool {
	return slices.ContainsFunc(ev.steps, func(s seam.StepRecord) bool { return s.Name.IsIntent() })
}

// next are the steps that may follow from: a merge's one line; a
// removal's by its inventory's mode (none: nothing follows inspected), a
// tree or folder moved out of work/ first unless already in removed/, the
// branch deleted last when the inventory bound one.
func (ev opEvidence) next(from seam.StepName) []seam.StepName {
	if ev.op.Kind == core.OpMerge {
		order := []seam.StepName{seam.StepNone, seam.StepChecked, seam.StepMergingBefore, seam.StepMerged, seam.StepPushingBefore, seam.StepPushed}
		if i := slices.Index(order, from); i >= 0 && i+1 < len(order) {
			return order[i+1 : i+2]
		}
		return nil
	}
	inv := ev.own
	switch from {
	case seam.StepNone:
		return []seam.StepName{seam.StepInspected}
	case seam.StepInspected:
		if inv == nil {
			return nil
		}
		switch inv.Mode {
		case "tree", "folder":
			return []seam.StepName{seam.StepMovingBefore, seam.StepRemovingBefore}
		case "admin_dir":
			return []seam.StepName{seam.StepRemovingBefore}
		case "branch":
			return []seam.StepName{seam.StepDeletingBefore}
		}
	case seam.StepMovingBefore:
		return []seam.StepName{seam.StepMoved}
	case seam.StepMoved:
		return []seam.StepName{seam.StepVerified}
	case seam.StepVerified:
		return []seam.StepName{seam.StepRemovingBefore}
	case seam.StepRemovingBefore:
		return []seam.StepName{seam.StepFolderRemoved}
	case seam.StepFolderRemoved:
		if inv != nil && inv.OID != "" {
			return []seam.StepName{seam.StepDeletingBefore}
		}
	case seam.StepDeletingBefore:
		return []seam.StepName{seam.StepBranchDeleted}
	}
	return nil
}

// stepRefusal is why the step from → to with facts may not be written:
// out of order, or without the facts it carries. nil when it may.
func (ev opEvidence) stepRefusal(from, to seam.StepName, f seam.StepFacts) *seam.Refused {
	if !slices.Contains(ev.next(from), to) {
		return refused("bad_args", "no step %q after %q in this %s", to, from, ev.op.Kind)
	}
	bad := func(what string) *seam.Refused { return refused("bad_args", "the %s step carries %s", to, what) }
	m, checked, merged := ev.m, ev.facts(seam.StepChecked).Checked, ev.facts(seam.StepMerged).Merged
	switch to {
	case seam.StepChecked:
		if c := f.Checked; c == nil || c.Head != m.Head || c.BaseBefore == "" || c.PreviewTree == "" {
			return bad("the base before, the merge's head and the preview's tree")
		}
	case seam.StepMerged:
		if r := f.Merged; r == nil || checked == nil || r.OID == "" || r.Tree == "" || !slices.Equal(r.Parents, []string{checked.BaseBefore, m.Head}) {
			return bad("the merge commit, its tree, and the base before and the head as its parents")
		}
	case seam.StepPushingBefore:
		if p := f.Push; p == nil || merged == nil || p.URL == "" || p.Expected == "" || p.Base != m.Base || p.Result != merged.OID {
			return bad("where, the remote tip expected, and the merge's base and result")
		}
	case seam.StepPushed:
		if f.Pushed == nil {
			return bad("the push's proof")
		}
	case seam.StepInspected:
		if inv := f.Inventory; inv != nil && (!id.Valid(inv.ID) || inv.Digest == "" || !slices.Contains([]string{"tree", "folder", "admin_dir", "branch"}, inv.Mode)) {
			return bad("an inventory with its id (a UUID), digest and mode")
		}
	case seam.StepVerified:
		v, inv := f.Verified, ev.own
		if v == nil || inv == nil || v.Digest != runnerDigest(inv.Digest) || v.FolderID != inv.FolderID || v.AdminID != inv.AdminID {
			return bad("the inventory's digest and identities, read again where it was moved")
		}
	case seam.StepDeletingBefore:
		if b := f.Branch; b == nil || ev.own == nil || b.OID != ev.own.OID || b.OID == "" || b.Branch != ev.own.Branch {
			return bad("the branch and the oid the inventory bound")
		}
	}
	if from == seam.StepInspected && ev.own != nil {
		return ev.confirmRefusal()
	}
	return nil
}

// confirmRefusal is why a removal may not act on what it inspected: work
// at risk no one confirmed (needs_confirmation), or a confirmation of
// another inventory than the one found now (digest_changed).
func (ev opEvidence) confirmRefusal() *seam.Refused {
	own, c := ev.own, ev.confirms
	switch {
	case c == nil && own.AtRisk:
		return refused(seam.ReasonNeedsConfirmation, "the removal finds work at risk: a person confirms its inventory first")
	case c != nil && (runnerDigest(c.Digest) != runnerDigest(own.Digest) || c.Mode != own.Mode || c.FolderID != own.FolderID || c.AdminID != own.AdminID):
		return refused(seam.ReasonDigestChanged, "what the removal finds is not the inventory confirmed")
	}
	return nil
}

// sameReplay says a step written again carries the facts it was written
// with.
func (ev opEvidence) sameReplay(to seam.StepName, f seam.StepFacts) bool {
	for _, s := range slices.Backward(ev.steps) {
		if s.Name == to {
			was, _ := json.Marshal(s.Facts)
			now, _ := json.Marshal(f)
			return bytes.Equal(was, now)
		}
	}
	return false
}

// endRefusal is G19 and H23: an outcome only as the last durable step
// permits it, with the evidence that shows it. nil when it may end so.
func (ev opEvidence) endRefusal(o seam.Outcome) *seam.Refused {
	op, m := ev.op, ev.m
	last := seam.StepName(op.Step)
	noEvidence := func(what string) *seam.Refused {
		return refused("no_evidence", "%s without the step that shows it (last step %q)", what, last)
	}
	switch o.State {
	case seam.OpUnresolved:
		if o.Reason == "" {
			return refused("bad_args", "an unresolved operation says why")
		}
		return nil
	case seam.OpFailed:
		switch {
		case o.Reason == "":
			return refused("bad_args", "a failed operation says why")
		case !ev.acted():
			return nil
		case op.Kind == core.OpMerge && o.Reason == seam.ReasonMergeAborted && last == seam.StepMergingBefore:
			return nil // the runner verified the abort: the checkout as before
		}
		return noEvidence("failed " + o.Reason + " after an act begun")
	case seam.OpDone:
	default:
		return refused("bad_args", "an operation ends done, failed or unresolved, not %q", o.State)
	}
	if op.Kind == core.OpRemove {
		switch {
		case o.Outcome != seam.Removed:
			return refused("bad_args", "a removal ends done removed, not %q", o.Outcome)
		case last == seam.StepInspected && ev.own == nil && slices.ContainsFunc(ev.steps, func(s seam.StepRecord) bool { return s.Name == seam.StepInspected }),
			last == seam.StepBranchDeleted,
			last == seam.StepFolderRemoved && ev.own != nil && ev.own.OID == "":
			return nil
		}
		return noEvidence("removed")
	}
	if !slices.Contains(opDoneMerge, o.Outcome) {
		return refused("bad_args", "a merge ends done %v, not %q", opDoneMerge, o.Outcome)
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
	checked := ev.facts(seam.StepChecked).Checked
	switch o.Outcome {
	case seam.AlreadyIn:
		// The head read in the base before anything was done.
		if last == seam.StepChecked && checked != nil && checked.Head == m.Head {
			return nil
		}
	case seam.Asked:
		if op.Origin != core.OpByRun {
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
				slices.Equal(r.Merged.Parents, []string{checked.BaseBefore, m.Head}) && r.Merged.Trailer == op.ID {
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
			last == seam.StepPushingBefore && o.Recovered != nil && o.Recovered.RemoteTip != "" && ev.facts(seam.StepPushingBefore).Push != nil {
			return nil
		}
	}
	return noEvidence(o.Outcome)
}
