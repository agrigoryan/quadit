// Asking a program which models it offers and which reasoning levels each
// takes. The program is the only one that knows: the models depend on its
// version and on who is signed in. How it is asked is each program's own
// (Program.ListModels, Program.Models); what is common is here.

package agent

import (
	"context"
	"fmt"

	"github.com/agrigoryan/quadit/internal/core"
)

// ReadModels asks prog, at path, which models it offers, for at most
// p.Within, and whether it is signed in as it says so: signed out, a
// program names fewer than its person has.
func ReadModels(ctx context.Context, prog Program, path string, p Prober) ([]core.Model, bool, error) {
	in, _, err := signedIn(ctx, prog, path, p)
	in = in && err == nil
	models, err := listModels(ctx, prog, path, p)
	return models, in, err
}

func listModels(ctx context.Context, prog Program, path string, p Prober) ([]core.Model, error) {
	var models []core.Model
	err := ask(ctx, prog, path, p, prog.ListModels, func(ask Asking) (err error) {
		models, err = prog.Models(ask)
		return err
	})
	switch {
	case err != nil:
		return nil, fmt.Errorf("%s did not say which models it offers: %w", prog.Title(), err)
	case len(models) == 0:
		return nil, fmt.Errorf("%s named no model", prog.Title())
	}
	return models, nil
}
