package ops

import (
	"cmp"
	"context"
	"errors"

	"github.com/agrigoryan/quadit/internal/improve"
	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/wire"
)

// The reasons a measurement fails for.
const (
	// ReasonCannotMeasure: the version it is measured beside, which gave a
	// number before, gives none now: it says nothing of the one measured.
	ReasonCannotMeasure = "cannot_measure"
	// ReasonTreeChanged: somebody changed the worktree while its version was
	// measured. It stays as they left it, and that is measured next.
	ReasonTreeChanged = "tree_changed"
)

// Bench is where versions are measured.
type Bench interface {
	// Measure runs the script on the version at commit, in a folder of its
	// own that is made and prepared the first time. A *BrokenError is a
	// version that gives no number; any other error is not the version's.
	Measure(ctx context.Context, commit string) (value float64, tookMS int64, err error)
}

// BrokenError is a version that gives no number: why, in words to be read.
type BrokenError struct{ Words string }

func (e *BrokenError) Error() string { return e.Words }

// Measuring is one measurement: what the tree holds is saved as a commit, a
// version is measured at its bench, and the tree then put, on its own branch
// whatever it was on before, on the version that is to stay. It
// does nothing that cannot be done again, so one cut short at any step is
// simply asked again, with what it had found.
type Measuring struct {
	Engine seam.Engine
	Fence  seam.Fence
	Op     string
	Asked  seam.MeasureAsked
	Bench  Bench

	Git    place.GitRun
	Env    []string
	Tree   string // the task's worktree
	Branch string // its branch, by its short name
	Base   string // the branch it was cut from
	// Apart says the tree is a clone of its own, cut from BaseOID.
	Apart   bool
	BaseOID string

	steps stepper
	held  string // the commit that holds what the tree held
}

// Run measures, and says how it ended.
func (m *Measuring) Run(ctx context.Context) (seam.Outcome, error) {
	m.steps = stepper{engine: m.Engine, fence: m.Fence, op: m.Op, stop: ctx}
	return stopped(m.run(ctx))
}

func (m *Measuring) run(ctx context.Context) (seam.Outcome, error) {
	head, err := m.save(ctx)
	if err != nil {
		return m.failure(ctx, err)
	}
	if err := m.steps.step(seam.StepSaved, seam.StepFacts{Saved: head}); err != nil {
		return seam.Outcome{}, err
	}
	found := m.Asked.Found
	if found == nil {
		if found, err = m.measure(ctx, head); err != nil {
			return m.failure(ctx, err)
		}
	}
	if err := m.steps.step(seam.StepMeasured, seam.StepFacts{Measured: found}); err != nil {
		return seam.Outcome{}, err
	}
	outcome, on := m.verdict(head, *found)
	if err := m.putOn(ctx, on); err != nil {
		return m.failure(ctx, err)
	}
	return seam.Outcome{State: seam.OpDone, Outcome: outcome, Tree: m.left(ctx)}, nil
}

// failure is the outcome of err, which is not the version's.
func (m *Measuring) failure(ctx context.Context, err error) (seam.Outcome, error) {
	if stop, ok := errors.AsType[*errStop](err); ok {
		return seam.Outcome{}, stop
	}
	if ctx.Err() != nil {
		return failed(seam.ReasonInterrupted, "the holder stopped while it measured"), nil //nolint:nilerr // the outcome says it
	}
	return failed(ReasonUnreadable, place.GitWords(err)), nil
}

// left is the worktree as it is left, nil when it cannot be read: what was
// measured holds all the same.
func (m *Measuring) left(ctx context.Context) *wire.Tree {
	t, err := place.TreeAtEnd(ctx, place.InventoryInput{Git: m.Git, Tree: m.Tree, Branch: m.Branch, Env: m.Env, Standalone: m.Apart, BaseOID: m.BaseOID}, m.Base)
	if err != nil && t.Head == "" {
		return nil
	}
	return &t
}

// git runs in the tree.
func (m *Measuring) git() place.GitCall { return m.Git.In(m.Tree, m.Env) }

// save keeps what the tree holds as a commit under a name of its own, so that
// it can be looked at whatever becomes of it, and is the commit to measure.
// What an earlier attempt found holds while the tree is on that version or
// was put back already; anything else in it is measured anew.
func (m *Measuring) save(ctx context.Context) (string, error) {
	g := m.git()
	// On another branch than its own, the commit is nobody's but this one's.
	if on, code, err := g.RunCode(ctx, "symbolic-ref", "--quiet", "HEAD"); err != nil && code != 1 {
		return "", err
	} else if code == 0 && string(on) != "refs/heads/"+m.Branch+"\n" {
		if _, err := g.Run(ctx, "switch", "--quiet", "--detach"); err != nil {
			return "", err
		}
	}
	if _, err := g.Run(ctx, "add", "--all"); err != nil {
		return "", err
	}
	if _, code, err := g.RunCode(ctx, "diff", "--cached", "--quiet", "--no-ext-diff"); err != nil {
		if code != 1 {
			return "", err
		}
		identity, err := place.MergeIdentity(ctx, g)
		if err != nil {
			return "", err
		}
		if _, err := place.WithIdentity(g, identity).Run(ctx, "commit", "--quiet", "--no-verify", "--no-gpg-sign", "--message", m.Asked.Message); err != nil {
			return "", err
		}
	}
	held, err := g.Line(ctx, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", err
	}
	m.held = held
	if m.Asked.Found != nil {
		if held == m.Asked.Head || held == m.Asked.Beside {
			return m.Asked.Head, nil
		}
		m.Asked.Head, m.Asked.Found = "", nil
	}
	_, err = g.Run(ctx, "update-ref", "refs/quadit/tries/"+m.Asked.Keep, held)
	return cmp.Or(m.Asked.Head, held), err
}

// measure measures head, and the version beside it in turns with it.
func (m *Measuring) measure(ctx context.Context, head string) (*seam.Measurement, error) {
	found := &seam.Measurement{}
	if m.Asked.Try != nil {
		if same, err := m.sameFiles(ctx, head, m.Asked.Beside); err != nil || same {
			found.Same = same
			return found, err
		}
	}
	for {
		switch m.next(*found) {
		case improve.MeasureTry:
			v, took, err := m.Bench.Measure(ctx, head)
			if broken, ok := errors.AsType[*BrokenError](err); ok {
				return &seam.Measurement{Broken: broken.Words}, nil
			}
			if err != nil {
				return nil, err
			}
			found.Values, found.SlowestMS = append(found.Values, v), max(found.SlowestMS, took)
		case improve.MeasureBest:
			v, took, err := m.Bench.Measure(ctx, m.Asked.Beside)
			if broken, ok := errors.AsType[*BrokenError](err); ok {
				if m.Asked.Try == nil {
					return &seam.Measurement{Broken: broken.Words}, nil // nothing to judge: only to be told
				}
				return nil, m.steps.inconsistent(ReasonCannotMeasure, broken.Words)
			}
			if err != nil {
				return nil, err
			}
			found.Beside, found.SlowestMS = append(found.Beside, v), max(found.SlowestMS, took)
		default:
			return found, nil
		}
	}
}

// next is what is to be measured next, anything else once nothing is.
func (m *Measuring) next(found seam.Measurement) improve.Step {
	if try := m.Asked.Try; try != nil {
		return improve.Next(try.Better, try.Best, improve.Measured{Start: try.Start, Best: found.Beside, Try: found.Values})
	}
	switch {
	case m.Asked.Beside != "" && len(found.Beside) < len(found.Values):
		return improve.MeasureBest
	case len(found.Values) < m.Asked.Times:
		return improve.MeasureTry
	}
	return ""
}

// verdict is how the measurement ends with what was found, and the version
// the tree is put on.
func (m *Measuring) verdict(head string, found seam.Measurement) (outcome, on string) {
	switch {
	case m.Asked.Try == nil && found.Broken != "":
		return seam.MeasuredBroken, head
	case m.Asked.Try == nil:
		return seam.Measured, head
	case found.Broken != "":
		return seam.MeasuredBroken, m.Asked.Beside
	case !found.Same && m.next(found) == improve.Keep:
		return seam.MeasuredKept, head
	}
	return seam.MeasuredUndone, m.Asked.Beside
}

// sameFiles is whether two commits hold the very same files.
func (m *Measuring) sameFiles(ctx context.Context, a, b string) (bool, error) {
	_, code, err := m.git().RunCode(ctx, "diff", "--quiet", "--no-ext-diff", a, b, "--")
	if code == 1 {
		return false, nil
	}
	return err == nil, err
}

// putOn puts the tree, its index and its branch on commit. What the tree held
// was saved before, and nothing came to it since; what git ignores stays.
func (m *Measuring) putOn(ctx context.Context, commit string) error {
	g := m.git()
	now, err := g.Line(ctx, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return err
	}
	changed, err := g.Run(ctx, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return err
	}
	if now != m.held || len(changed) > 0 {
		return m.steps.inconsistent(ReasonTreeChanged, "the worktree was changed while it was measured")
	}
	if _, err := g.Run(ctx, "reset", "--quiet", "--hard"); err != nil {
		return err
	}
	_, err = g.Run(ctx, "switch", "--quiet", "--discard-changes", "--force-create", m.Branch, commit)
	return err
}
