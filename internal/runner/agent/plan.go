// Asking a program how much of its person's plan is used. Each program
// tells it officially, in its own way (Program.AskPlan, Program.Plan), and
// without spending any of it; Quadit reads no sign-in for it and asks no
// provider itself.

package agent

import (
	"context"
	"errors"
	"fmt"

	"github.com/agrigoryan/quadit/internal/core"
)

// ErrPlanUnasked is a program of a version that cannot be asked about the
// plan without using some of it.
var ErrPlanUnasked = errors.New("this version of the program cannot be asked how much of the plan is used")

// ReadPlan asks prog, at path and of version, for the limits of its
// person's plan, for at most p.Within.
func ReadPlan(ctx context.Context, prog Program, path, version string, p Prober) ([]core.PlanLimit, error) {
	args, can := prog.AskPlan(version)
	if !can {
		return nil, ErrPlanUnasked
	}
	var limits []core.PlanLimit
	err := ask(ctx, prog, path, p, func(string) []string { return args }, func(ask Asking) (err error) {
		limits, err = prog.Plan(ask)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("%s did not say how much of the plan is used: %w", prog.Title(), err)
	}
	return limits, nil
}
