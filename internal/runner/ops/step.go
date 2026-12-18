package ops

import (
	"errors"
	"fmt"

	"github.com/agrigoryan/quadit/internal/runner/seam"
)

// stepper writes one attempt's steps: the last one written, and whether
// an intent was.
type stepper struct {
	engine seam.Engine
	fence  seam.Fence
	op     string
	last   seam.StepName
	intent bool
}

// errStop ends an operation where it is, with its outcome.
type errStop struct {
	out seam.Outcome
	err error // seam.ErrFence: the dispatcher fail-stops, Finish is not called
}

func (e *errStop) Error() string { return fmt.Sprintf("stopped: %+v", e.out) }

// stopped turns an errStop into its outcome.
func stopped(out seam.Outcome, err error) (seam.Outcome, error) {
	if stop, ok := errors.AsType[*errStop](err); ok {
		return stop.out, stop.err
	}
	return out, err
}

// step writes a step. Not written: nothing more is done; the outcome is
// failed before any intent (the engine's refusal reason, or
// interrupted), unresolved after one. The merge decides for itself past
// merged (H23).
func (s *stepper) step(to seam.StepName, facts seam.StepFacts) error {
	err := s.write(to, facts)
	if err == nil || errors.Is(err, seam.ErrFence) {
		return stopFence(err)
	}
	if s.intent {
		return &errStop{out: unresolved(reasonOf(err), err.Error())}
	}
	return &errStop{out: failed(reasonOf(err), err.Error())}
}

// write writes a step, and gives the engine's error as it is.
func (s *stepper) write(to seam.StepName, facts seam.StepFacts) error {
	if err := s.engine.Step(s.fence, s.op, s.last, to, facts); err != nil {
		return err
	}
	s.last = to
	s.intent = s.intent || to.IsIntent()
	return nil
}

// stopFence is nil for nil, and stops on the fence.
func stopFence(err error) error {
	if err == nil {
		return nil
	}
	return &errStop{err: seam.ErrFence}
}

// reasonOf is the reason a step's failure gives: the engine's refusal
// reason, or interrupted.
func reasonOf(err error) string {
	if r, ok := seam.AsRefused(err); ok {
		return r.Reason
	}
	return seam.ReasonInterrupted
}

// inconsistent ends the operation on an observation that does not fit:
// failed before any intent, unresolved after one.
func (s *stepper) inconsistent(reason, words string) error {
	if s.intent {
		return &errStop{out: unresolved(reason, words)}
	}
	return &errStop{out: failed(reason, words)}
}

func failed(reason, words string) seam.Outcome {
	return seam.Outcome{State: seam.OpFailed, Reason: reason, Words: words}
}

func unresolved(reason, words string) seam.Outcome {
	return seam.Outcome{State: seam.OpUnresolved, Reason: reason, Words: words}
}
