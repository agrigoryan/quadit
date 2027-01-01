package engine

import (
	"slices"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/runner/seam"
)

// TestAnActionKeepsToItsOwnOriginsStepsAndOutcomes: what the tables' CHECKs
// once held of each kind, its action holds.
func TestAnActionKeepsToItsOwnOriginsStepsAndOutcomes(t *testing.T) {
	anyFailure := []string{"interrupted", "out_of_time", "changed_since", "source_not_ready", "source_busy", "tree_busy", "in_use", "tree_unknown", "tree_lost"}
	kinds := map[string]struct {
		origins, steps, done, failed []string
	}{
		core.OpMerge: {
			origins: []string{"run", "approval", "person", "system"},
			steps:   []string{"checked", "merging:before", "merged", "pushing:before", "pushed"},
			done:    []string{"merged_pushed", "merged_not_pushed", "merged_push_unknown", "already_in", "asked"},
			failed: []string{"merge_aborted", "tree_missing", "branch_moved", "base_missing", "checkout_dirty", "checkout_busy", "conflict", "not_done",
				"not_handed_off", "no_reach", "expired", "merge_unresolved", "range_too_large"},
		},
		core.OpRemove: {
			origins: []string{"person", "system"},
			steps: []string{"inspected", "moving:before", "moved", "verified", "removing:before", "folder_removed", "deleting_branch:before",
				"branch_deleted"},
			done:   []string{"removed"},
			failed: []string{"needs_confirmation", "digest_changed", "too_large", "unsafe", "branch_checked_out"},
		},
		core.OpMeasure: {
			origins: []string{"system"},
			steps:   []string{"saved", "measured"},
			done:    []string{"kept", "undone", "broken"}, // a try's
			failed:  []string{"cannot_measure", "not_wanted", "tree_missing"},
		},
	}
	if len(kinds) != len(actionKinds) || len(kinds) != len(core.OpKinds) {
		t.Fatalf("%d kinds are held to their own, of %d with an action and %d named", len(kinds), len(actionKinds), len(core.OpKinds))
	}
	var steps, reasons []string
	for _, k := range kinds {
		steps = append(steps, k.steps...)
		reasons = append(reasons, k.failed...)
		reasons = append(reasons, k.done...)
	}
	for _, k := range actionKinds {
		for reason := range k.failures.closest {
			reasons = append(reasons, reason)
		}
	}
	reasons = append(reasons, "bored", "")
	for kind, own := range kinds {
		k := actionKinds[kind]
		if !slices.Equal(k.origins, own.origins) {
			t.Errorf("a %s is asked by %v, want %v", kind, k.origins, own.origins)
		}
		for _, reason := range reasons {
			if got := k.failures.outcome(reason); !slices.Contains(anyFailure, got) && !slices.Contains(own.failed, got) {
				t.Errorf("a %s failed for %q ends %q", kind, reason, got)
			}
		}
		for _, mode := range []string{"tree", "folder", "admin_dir", "branch"} {
			r := opRecord{op: &core.Operation{ID: "op1", Kind: kind, Origin: core.OpByPerson}}
			act := map[string]action{
				core.OpMerge:   merging{opRecord: r},
				core.OpRemove:  removing{opRecord: r, own: &seam.InventoryRecord{Mode: mode, OID: "1"}},
				core.OpMeasure: measuring{opRecord: r, of: core.OperationMeasure{Of: core.MeasureTry}},
			}[kind]
			for _, from := range append(steps, "") {
				for _, to := range act.next(seam.StepName(from)) {
					if !slices.Contains(own.steps, string(to)) {
						t.Errorf("a %s goes from %q to %q", kind, from, to)
					}
				}
			}
			for _, outcome := range append(reasons, "merged") {
				if slices.Contains(own.done, outcome) {
					continue
				}
				if why := act.endRefusal(seam.Outcome{State: seam.OpDone, Outcome: outcome}); why == nil || why.Reason != "bad_args" {
					t.Errorf("a %s ends done %q: %v", kind, outcome, why)
				}
			}
		}
	}
}

// TestAnOperationOfNoKindOrOfAnothersOriginIsNotWritten: the writer of
// operations refuses what no action is.
func TestAnOperationOfNoKindOrOfAnothersOriginIsNotWritten(t *testing.T) {
	for _, op := range []core.Operation{
		{Kind: "polish", Origin: core.OpBySystem},
		{Kind: "", Origin: core.OpBySystem},
		{Kind: core.OpRemove, Origin: core.OpByRun},
		{Kind: core.OpRemove, Origin: core.OpByApproval},
		{Kind: core.OpMerge, Origin: "clock"},
	} {
		if err := (&cx{}).addOp(op); err == nil {
			t.Errorf("a %q asked by %q was written", op.Kind, op.Origin)
		}
	}
	if act, err := openAction(t.Context(), nil, opRecord{op: &core.Operation{Kind: "polish"}}); err == nil {
		t.Errorf("an operation of no kind has the action %+v", act)
	}
}
