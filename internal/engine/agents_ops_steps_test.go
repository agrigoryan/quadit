package engine

import (
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
)

// TestAnOperationsStepsAndEndsNeedTheirEvidence (G19, H23): a step only
// after the one before it, with the facts it carries; an end only as the
// last durable step permits it, with what shows it.
func TestAnOperationsStepsAndEndsNeedTheirEvidence(t *testing.T) {
	base, head, result, tree := strings.Repeat("0", 40), strings.Repeat("1", 40), strings.Repeat("2", 40), strings.Repeat("3", 40)
	m := &core.OperationMerge{Head: head, Base: "main", MayPush: true}
	checked := seam.StepRecord{Name: seam.StepChecked, Facts: seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: base, Head: head, PreviewTree: tree}}}
	merged := seam.StepRecord{Name: seam.StepMerged, Facts: seam.StepFacts{Merged: &seam.MergeResult{OID: result, Tree: tree, Parents: []string{base, head}}}}
	intent := seam.StepRecord{Name: seam.StepPushingBefore, Facts: seam.StepFacts{Push: &seam.PushIntent{URL: "u", Base: "main", Expected: base, Result: result}}}
	merge := func(last seam.StepName, steps ...seam.StepRecord) opEvidence {
		r := opRecord{op: &core.Operation{ID: "op1", Kind: core.OpMerge, Origin: core.OpByPerson, Step: string(last)}, steps: steps}
		return opEvidence{opRecord: r, act: merging{opRecord: r, m: *m}}
	}
	steps := []struct {
		name     string
		ev       opEvidence
		from, to seam.StepName
		f        seam.StepFacts
		ok       bool
	}{
		{"none to pushed", merge(seam.StepNone), seam.StepNone, seam.StepPushed, seam.StepFacts{Pushed: &seam.PushResult{}}, false},
		{"checked with no preview", merge(seam.StepNone), seam.StepNone, seam.StepChecked, seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: base, Head: head}}, false},
		{"checked of another head", merge(seam.StepNone), seam.StepNone, seam.StepChecked, seam.StepFacts{Checked: &seam.MergeChecked{BaseBefore: base, Head: result, PreviewTree: tree}}, false},
		{"checked", merge(seam.StepNone), seam.StepNone, seam.StepChecked, checked.Facts, true},
		{"merged with other parents", merge(seam.StepMergingBefore, checked), seam.StepMergingBefore, seam.StepMerged,
			seam.StepFacts{Merged: &seam.MergeResult{OID: result, Tree: tree, Parents: []string{head, base}}}, false},
		{"merged", merge(seam.StepMergingBefore, checked), seam.StepMergingBefore, seam.StepMerged, merged.Facts, true},
		{"a push of another result", merge(seam.StepMerged, checked, merged), seam.StepMerged, seam.StepPushingBefore,
			seam.StepFacts{Push: &seam.PushIntent{URL: "u", Base: "main", Expected: base, Result: head}}, false},
		{"a push into another base", merge(seam.StepMerged, checked, merged), seam.StepMerged, seam.StepPushingBefore,
			seam.StepFacts{Push: &seam.PushIntent{URL: "u", Base: "release", Expected: base, Result: result}}, false},
		{"pushing", merge(seam.StepMerged, checked, merged), seam.StepMerged, seam.StepPushingBefore, intent.Facts, true},
		{"pushed with no proof", merge(seam.StepPushingBefore, checked, merged, intent), seam.StepPushingBefore, seam.StepPushed, seam.StepFacts{}, false},
	}
	for _, s := range steps {
		if why := s.ev.stepRefusal(s.from, s.to, s.f); (why == nil) != s.ok {
			t.Errorf("%s: %v", s.name, why)
		}
	}

	recovered := func(trailer string) *seam.Recovered {
		return &seam.Recovered{Merged: &seam.MergeResult{OID: result, Tree: tree, Parents: []string{base, head}, Trailer: trailer}}
	}
	ends := []struct {
		name string
		ev   opEvidence
		o    seam.Outcome
		ok   bool
	}{
		{"already in before anything was read", merge(seam.StepNone), seam.Outcome{State: seam.OpDone, Outcome: seam.AlreadyIn}, false},
		{"already in, read", merge(seam.StepChecked, checked), seam.Outcome{State: seam.OpDone, Outcome: seam.AlreadyIn}, true},
		{"recovered, another's merge", merge(seam.StepMergingBefore, checked),
			seam.Outcome{State: seam.OpDone, Outcome: seam.MergedNotPushed, Reason: core.NotPushedNever, Recovered: recovered("op2")}, false},
		{"recovered, an empty merge", merge(seam.StepMergingBefore, checked),
			seam.Outcome{State: seam.OpDone, Outcome: seam.MergedNotPushed, Reason: core.NotPushedNever, Recovered: &seam.Recovered{Merged: &seam.MergeResult{}}}, false},
		{"recovered", merge(seam.StepMergingBefore, checked), seam.Outcome{State: seam.OpDone, Outcome: seam.MergedNotPushed, Reason: core.NotPushedNever, Recovered: recovered("op1")}, true},
		{"not pushed, no reason", merge(seam.StepMerged, checked, merged), seam.Outcome{State: seam.OpDone, Outcome: seam.MergedNotPushed}, false},
		{"not pushed, a reason of no list", merge(seam.StepMerged, checked, merged), seam.Outcome{State: seam.OpDone, Outcome: seam.MergedNotPushed, Reason: "bored"}, false},
		{"not pushed, base ahead", merge(seam.StepMerged, checked, merged),
			seam.Outcome{State: seam.OpDone, Outcome: seam.MergedNotPushed, Reason: core.NotPushedBaseAhead, BaseAhead: 3}, true},
		{"a count of another reason", merge(seam.StepMerged, checked, merged),
			seam.Outcome{State: seam.OpDone, Outcome: seam.MergedNotPushed, Reason: core.NotPushedNever, BaseAhead: 3}, false},
		{"not pushed after the push's intent, not proven", merge(seam.StepPushingBefore, checked, merged, intent),
			seam.Outcome{State: seam.OpDone, Outcome: seam.MergedNotPushed, Reason: core.NotPushedUnreadable}, false},
		{"not pushed, the push refused", merge(seam.StepPushingBefore, checked, merged, intent),
			seam.Outcome{State: seam.OpDone, Outcome: seam.MergedNotPushed, Reason: core.NotPushedRefused}, true},
		{"pushed with no proof", merge(seam.StepPushingBefore, checked, merged, intent), seam.Outcome{State: seam.OpDone, Outcome: seam.MergedPushed}, false},
		{"pushed, recovered", merge(seam.StepPushingBefore, checked, merged, intent),
			seam.Outcome{State: seam.OpDone, Outcome: seam.MergedPushed, Recovered: &seam.Recovered{RemoteTip: result}}, true},
		{"failed after the merge's intent", merge(seam.StepMergingBefore, checked, seam.StepRecord{Name: seam.StepMergingBefore}),
			seam.Outcome{State: seam.OpFailed, Reason: seam.ReasonOutOfTime}, false},
	}
	for _, e := range ends {
		if why := e.ev.endRefusal(e.o); (why == nil) != e.ok {
			t.Errorf("%s: %v", e.name, why)
		}
	}

	// A confirming removal acts only on the inventory confirmed.
	own := &seam.InventoryRecord{ID: "i2", Mode: "folder", Digest: "sha256:d", FolderID: "f1"}
	removal := func(confirms *seam.InventoryRecord) opEvidence {
		r := opRecord{op: &core.Operation{Kind: core.OpRemove, Step: string(seam.StepInspected)}}
		return opEvidence{opRecord: r, act: removing{opRecord: r, own: own, confirms: confirms}}
	}
	if why := removal(&seam.InventoryRecord{ID: "i1", Mode: "folder", Digest: "sha256:e", FolderID: "f1"}).stepRefusal(seam.StepInspected,
		seam.StepRemovingBefore, seam.StepFacts{}); why == nil || why.Reason != seam.ReasonDigestChanged {
		t.Errorf("a confirmation of another inventory: %v", why)
	}
	if why := removal(&seam.InventoryRecord{ID: "i1", Mode: "folder", Digest: "d", FolderID: "f1"}).stepRefusal(seam.StepInspected,
		seam.StepRemovingBefore, seam.StepFacts{}); why != nil {
		t.Errorf("a confirmation of the inventory found: %v", why)
	}
	if why := removal(nil).stepRefusal(seam.StepInspected, seam.StepDeletingBefore, seam.StepFacts{}); why == nil {
		t.Error("a folder's removal deleting a branch first")
	}

	// An inventory's id is a UUID, as every reader sees it.
	r := opRecord{op: &core.Operation{Kind: core.OpRemove}}
	fresh := opEvidence{opRecord: r, act: removing{opRecord: r}}
	for invID, ok := range map[string]bool{id.New(): true, strings.Repeat("ab", 16): false} {
		why := fresh.stepRefusal(seam.StepNone, seam.StepInspected, seam.StepFacts{Inventory: &seam.InventoryRecord{ID: invID, Mode: "tree", Digest: "d"}})
		if (why == nil) != ok {
			t.Errorf("an inventory of id %s: %v", invID, why)
		}
	}
}
