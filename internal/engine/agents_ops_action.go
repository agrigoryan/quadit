// What Quadit itself does in a task's folder. An operation is the part all
// of it shares: it takes the folder (one is open on a worktree at a time,
// which is what makes it busy), waits in the queue, writes each step before
// and after its act, is recovered after a crash, and ends once. What one
// kind of operation is besides that, a merge or a removal, is its action.
// The shared part (agents_ops.go) asks the action and knows no kind.

package engine

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
)

// actionKinds are the kinds of operation there are. Another is a line here
// and one in the runner's own table, with its file on each side.
var actionKinds = map[string]actionKind{
	core.OpMerge:   mergeKind,
	core.OpRemove:  removalKind,
	core.OpMeasure: measureKind,
}

// actionKind is what holds of every operation of a kind.
type actionKind struct {
	// origins are who may ask it.
	origins []string
	// inCheckout says it works in the project's own checkout: while one is
	// open no run works there, and one unresolved keeps it closed.
	inCheckout bool
	// failures are the outcomes it can fail with.
	failures failures
	// open reads an operation's action: what the kind keeps beside its row.
	open func(ctx context.Context, db store.DB, r opRecord) (action, error)
	// show fills in what the readers of operations of the kind are shown.
	show func(ctx context.Context, db store.DB, facts []*OpFacts) error
	// view adds what a reader with sight sees of an operation of the kind:
	// to it, and to its result, of which res is what is kept.
	view func(f OpFacts, sight OperationSight, res opResult, v *OperationView, pub *publicResult)
}

// action is one operation, as its kind does it.
type action interface {
	// guard is why it may not take the step to now, nil when it may: asked
	// when it is submitted and started (seam.StepNone), and again before
	// each act that cannot be undone.
	guard(c *cx, tree core.Worktree, to seam.StepName) (*opRefusal, error)

	// kind is its kind as the runner names it.
	kind() seam.OpKind
	// place is where the runner does it, src its source.
	place(r *Runner, src core.ProjectSource) seam.OpSource
	// queued fills in what the runner needs besides to do it.
	queued(p *pendingRead, q *seam.QueuedOp) error

	// next are the steps that may follow from.
	next(from seam.StepName) []seam.StepName
	// unproven is why the step from → to may not be written with facts: they
	// do not show what the step says. nil when they do.
	unproven(from, to seam.StepName, facts seam.StepFacts) *seam.Refused
	// wrote keeps what a step written found, besides the step.
	wrote(c *cx, to seam.StepName, facts seam.StepFacts) error
	// endRefusal is why it may not end done as o says, or failed once an act
	// has begun: its last step does not show it. nil when it may.
	endRefusal(o seam.Outcome) *seam.Refused

	// ending fills in the result it ends with, before its row is written.
	ending(c *cx, o seam.Outcome, res *opResult) error
	// ended does what follows from its end, its row written.
	ended(c *cx, o seam.Outcome, tree core.Worktree) error
	// refused does what follows from its start being refused.
	refused(c *cx, reason string) error
	// canceled does what follows from its being canceled while queued, by a
	// person or by the clock (why: by_person, expired).
	canceled(c *cx, why string) error
	// close closes it for a person while it is unresolved.
	close(c *cx, a operationCloseArgs) error
}

// opRecord is what every operation keeps: its row and its steps. An action
// is built on it, and has nothing to do where it adds nothing.
type opRecord struct {
	op    *core.Operation
	steps []seam.StepRecord
}

func (opRecord) wrote(*cx, seam.StepName, seam.StepFacts) error      { return nil }
func (opRecord) refused(*cx, string) error                           { return nil }
func (opRecord) canceled(*cx, string) error                          { return nil }
func (opRecord) place(_ *Runner, s core.ProjectSource) seam.OpSource { return opSource(s) }

// last is the last step written.
func (r opRecord) last() seam.StepName { return seam.StepName(r.op.Step) }

// facts are the facts of the step named, the zero value without it.
func (r opRecord) facts(name seam.StepName) seam.StepFacts {
	for _, s := range r.steps {
		if s.Name == name {
			return s.Facts
		}
	}
	return seam.StepFacts{}
}

// noEvidence refuses an end the last step does not show.
func (r opRecord) noEvidence(what string) *seam.Refused {
	return refused("no_evidence", "%s without the step that shows it (last step %q)", what, r.last())
}

// openAction reads the action of an operation, r's steps left out where
// they are not asked about.
func openAction(ctx context.Context, db store.DB, r opRecord) (action, error) {
	k, there := actionKinds[r.op.Kind]
	if !there {
		return nil, fmt.Errorf("operation %s: no kind %q", r.op.ID, r.op.Kind)
	}
	return k.open(ctx, db, r)
}

// failures are how operations of a kind fail: the outcomes their rows take
// besides every kind's (failedAny), and the runner's other reasons, each
// with the outcome closest to it.
type failures struct {
	own     []string
	closest map[string]string
}

// failedAny are the outcomes an operation of any kind can fail with.
var failedAny = []string{"interrupted", "out_of_time", "changed_since", "source_not_ready", "source_busy", "tree_busy", "in_use", "tree_unknown", "tree_lost"}

// outcome is the row's outcome of a failure for the runner's reason, which
// the result keeps when it is another word.
func (f failures) outcome(reason string) string {
	if slices.Contains(failedAny, reason) || slices.Contains(f.own, reason) {
		return reason
	}
	return cmp.Or(f.closest[reason], "changed_since")
}
