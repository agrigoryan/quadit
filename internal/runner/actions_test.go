package runner

import (
	"context"
	"testing"

	"github.com/agrigoryan/quadit/internal/runner/ops"
	"github.com/agrigoryan/quadit/internal/runner/seam"
)

// TestEveryActionIsRecoveredAfterACrash: an operation the runner does is
// classed when it was left running after its first act.
func TestEveryActionIsRecoveredAfterACrash(t *testing.T) {
	for kind, a := range actions {
		if a.run == nil {
			t.Errorf("a %s does not run", kind)
		}
		begun := []seam.StepRecord{{Name: "act:before"}}
		if c := ops.Classify(context.Background(), ops.Recovering{Op: "op1", Kind: kind, Steps: begun}); c.Outcome.State != seam.OpUnresolved {
			t.Errorf("a %s left in its act is %+v", kind, c.Outcome)
		}
	}
}
