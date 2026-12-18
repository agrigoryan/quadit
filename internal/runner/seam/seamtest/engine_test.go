package seamtest

import (
	"errors"
	"testing"

	"github.com/agrigoryan/quadit/internal/runner/seam"
)

func TestStepsAreCumulativeAndFailuresLeaveNothing(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	e := &Engine{Fence: 3, FailStep: func(_ string, to seam.StepName) error {
		if to == seam.StepMoved {
			return boom
		}
		return nil
	}}
	if err := e.Step(3, "op", seam.StepNone, seam.StepInspected, seam.StepFacts{}); err != nil {
		t.Fatal(err)
	}
	if err := e.Step(3, "op", seam.StepNone, seam.StepMovingBefore, seam.StepFacts{}); err == nil {
		t.Fatal("a step not after the last one was taken")
	}
	if err := e.Step(4, "op", seam.StepInspected, seam.StepMovingBefore, seam.StepFacts{}); !errors.Is(err, seam.ErrFence) {
		t.Fatalf("another fence: %v", err)
	}
	if err := e.Step(3, "op", seam.StepInspected, seam.StepMovingBefore, seam.StepFacts{}); err != nil {
		t.Fatal(err)
	}
	if err := e.Step(3, "op", seam.StepMovingBefore, seam.StepMoved, seam.StepFacts{}); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if got := e.Steps("op"); len(got) != 2 || got[1] != seam.StepMovingBefore || !got[1].IsIntent() || got[0].IsIntent() {
		t.Fatalf("steps %v", got)
	}
	if err := e.Finish(3, "op", seam.Outcome{State: seam.OpUnresolved}); err != nil {
		t.Fatal(err)
	}
	if err := e.Finish(3, "op", seam.Outcome{State: seam.OpDone}); err == nil {
		t.Fatal("finished twice")
	}
	if o, _ := e.Outcome("op"); o.State != seam.OpUnresolved {
		t.Fatalf("%+v", o)
	}
}
