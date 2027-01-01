// The order of an operation's steps and the evidence each carries (design
// note v3.2, 3.7, G19, H19, H23): what Step writes and what Finish ends
// an operation by, as its last durable step permits.

package engine

import (
	"bytes"
	"encoding/json"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/runner/seam"
)

// opEvidence is what an operation's rows say of it: the steps it wrote, and
// what its action keeps.
type opEvidence struct {
	opRecord
	act action
}

// opEvidence reads op's evidence in the write.
func (c *cx) opEvidence(op *core.Operation) (opEvidence, error) {
	steps, err := opSteps(c.ctx, c.tx, op.ID)
	if err != nil {
		return opEvidence{}, err
	}
	r := opRecord{op: op, steps: steps}
	act, err := openAction(c.ctx, c.tx, r)
	return opEvidence{opRecord: r, act: act}, err
}

// acted says an intent was written: something irreversible may have
// begun.
func (ev opEvidence) acted() bool {
	return slices.ContainsFunc(ev.steps, func(s seam.StepRecord) bool { return s.Name.IsIntent() })
}

// stepRefusal is why the step from → to with facts may not be written:
// out of order, or without the facts it carries. nil when it may.
func (ev opEvidence) stepRefusal(from, to seam.StepName, f seam.StepFacts) *seam.Refused {
	if !slices.Contains(ev.act.next(from), to) {
		return refused("bad_args", "no step %q after %q in this %s", to, from, ev.op.Kind)
	}
	return ev.act.unproven(from, to, f)
}

// lacks refuses a step without the facts it carries.
func lacks(to seam.StepName, what string) *seam.Refused {
	return refused("bad_args", "the %s step carries %s", to, what)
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
	switch o.State {
	case seam.OpUnresolved:
		if o.Reason == "" {
			return refused("bad_args", "an unresolved operation says why")
		}
		return nil
	case seam.OpFailed:
		if o.Reason == "" {
			return refused("bad_args", "a failed operation says why")
		}
		if !ev.acted() {
			return nil
		}
	case seam.OpDone:
	default:
		return refused("bad_args", "an operation ends done, failed or unresolved, not %q", o.State)
	}
	return ev.act.endRefusal(o)
}
