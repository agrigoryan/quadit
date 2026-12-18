//go:build unix

package ops

import (
	"fmt"
	"slices"

	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/seam/seamtest"
)

// The engine's step and end rules (engine agents_ops_steps.go, stepRefusal
// and endRefusal), as the runner must meet them: every merge and removal
// these tests run is held to them, so an end the engine would refuse
// fails here first.

// notPushedWhys are the codes a merge that did not push gives.
var notPushedWhys = []string{seam.NotPushedNever, seam.NotPushedNoRemote, seam.NotPushedBaseAhead, seam.NotPushedRangeTooBig, seam.NotPushedNoBase,
	seam.NotPushedDestination,
	seam.NotPushedOriginMoved, seam.NotPushedUnreadable, seam.NotPushedRefused, seam.NotPushedOutOfTime, seam.NotPushedInterrupted, seam.NotPushedUnknown}

// lastOf is the last step taken, StepNone before any.
func lastOf(steps []seam.StepName) seam.StepName {
	if len(steps) == 0 {
		return seam.StepNone
	}
	return steps[len(steps)-1]
}

func acted(steps []seam.StepName) bool { return slices.ContainsFunc(steps, seam.StepName.IsIntent) }

// mergeRefused is why the engine would refuse a merge's steps or its end
// out, "" when it would take them.
func mergeRefused(e *seamtest.Engine, m *Merge, out seam.Outcome) string {
	steps := e.Steps(m.Op)
	facts := func(s seam.StepName) seam.StepFacts { f, _ := e.StepFacts(m.Op, s); return f }
	checked, merged := facts(seam.StepChecked).Checked, facts(seam.StepMerged).Merged
	for _, s := range steps {
		f := facts(s)
		switch s {
		case seam.StepChecked:
			if c := f.Checked; c == nil || c.Head != m.Head || c.BaseBefore == "" || c.PreviewTree == "" {
				return fmt.Sprintf("checked %+v", c)
			}
		case seam.StepMerged:
			if r := f.Merged; r == nil || checked == nil || r.OID == "" || r.Tree == "" || !slices.Equal(r.Parents, []string{checked.BaseBefore, m.Head}) {
				return fmt.Sprintf("merged %+v", r)
			}
		case seam.StepPushingBefore:
			if p := f.Push; p == nil || merged == nil || p.URL == "" || p.Expected == "" || p.Base != m.Base || p.Result != merged.OID {
				return fmt.Sprintf("pushing:before %+v", p)
			}
		case seam.StepPushed:
			if f.Pushed == nil {
				return "pushed without its proof"
			}
		}
	}
	last := lastOf(steps)
	switch out.State {
	case seam.OpUnresolved:
		if out.Reason == "" {
			return "unresolved without a reason"
		}
		return ""
	case seam.OpFailed:
		switch {
		case out.Reason == "":
			return "failed without a reason"
		case !acted(steps), out.Reason == seam.ReasonMergeAborted && last == seam.StepMergingBefore:
			return ""
		}
		return "failed " + out.Reason + " after an act begun"
	case seam.OpDone:
	default:
		return "no end " + string(out.State)
	}
	notPushed := out.Outcome == seam.MergedNotPushed || out.Outcome == seam.MergedPushUnknown
	switch {
	case notPushed && !slices.Contains(notPushedWhys, out.Reason):
		return fmt.Sprintf("%s with no code (%q)", out.Outcome, out.Reason)
	case !notPushed && out.Reason != "":
		return fmt.Sprintf("%s with a reason %q", out.Outcome, out.Reason)
	}
	switch out.Outcome {
	case seam.AlreadyIn:
		if last == seam.StepChecked && checked != nil && checked.Head == m.Head {
			return ""
		}
	case seam.Asked:
		if last == seam.StepNone || last == seam.StepChecked {
			return ""
		}
	case seam.MergedNotPushed:
		switch last {
		case seam.StepMerged:
			return ""
		case seam.StepMergingBefore:
			if r := out.Recovered; r != nil && r.Merged != nil && r.Merged.OID != "" && checked != nil &&
				slices.Equal(r.Merged.Parents, []string{checked.BaseBefore, m.Head}) && r.Merged.Trailer == m.Op {
				return ""
			}
		case seam.StepPushingBefore:
			if out.Reason == seam.NotPushedRefused {
				return ""
			}
		}
	case seam.MergedPushUnknown:
		if last == seam.StepPushingBefore {
			return ""
		}
	case seam.MergedPushed:
		if last == seam.StepPushed || last == seam.StepPushingBefore && out.Recovered != nil && out.Recovered.RemoteTip != "" {
			return ""
		}
	}
	return fmt.Sprintf("%s without the step that shows it (last %q)", out.Outcome, last)
}

// removalRefused is why the engine would refuse a removal's steps or its
// end out, "" when it would take them.
func removalRefused(e *seamtest.Engine, op string, out seam.Outcome) string {
	steps := e.Steps(op)
	ins, _ := e.StepFacts(op, seam.StepInspected)
	own := ins.Inventory
	for _, s := range steps {
		f, _ := e.StepFacts(op, s)
		switch s {
		case seam.StepInspected:
			if inv := f.Inventory; inv != nil && (inv.ID == "" || inv.Digest == "" || !slices.Contains([]string{"tree", "folder", "admin_dir", "branch"}, inv.Mode)) {
				return fmt.Sprintf("inspected %+v", inv)
			}
		case seam.StepVerified:
			if v := f.Verified; v == nil || own == nil || v.Digest != own.Digest || v.FolderID != own.FolderID || v.AdminID != own.AdminID {
				return fmt.Sprintf("verified %+v, the inventory %+v", f.Verified, own)
			}
		case seam.StepDeletingBefore:
			if b := f.Branch; b == nil || own == nil || b.OID == "" || b.OID != own.OID || b.Branch != own.Branch {
				return fmt.Sprintf("deleting:before %+v, the inventory %+v", f.Branch, own)
			}
		}
	}
	last := lastOf(steps)
	switch out.State {
	case seam.OpUnresolved:
		if out.Reason == "" {
			return "unresolved without a reason"
		}
		return ""
	case seam.OpFailed:
		if out.Reason == "" {
			return "failed without a reason"
		}
		if acted(steps) {
			return "failed " + out.Reason + " after an act begun"
		}
		return ""
	}
	switch {
	case out.State != seam.OpDone || out.Outcome != seam.Removed:
		return fmt.Sprintf("a removal ends %s %s", out.State, out.Outcome)
	case last == seam.StepInspected && own == nil,
		last == seam.StepBranchDeleted,
		last == seam.StepFolderRemoved && own != nil && own.OID == "":
		return ""
	}
	return fmt.Sprintf("removed without the step that shows it (last %q)", last)
}
