// Measuring a version of an improvement: its start, a try, or at the end its
// best beside its start. When it may go on, what the runner needs to do it,
// what shows each of its steps and its end, and what follows from it.

package engine

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/improve"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
)

// How long the script may take: the start, of which nothing is known yet,
// startWithin; any other version, withinTimes what the slowest measurement
// of the start took, and never less than leastWithin.
const (
	startWithin = 30 * time.Minute
	leastWithin = time.Minute
	withinTimes = 3
)

// measureKind is what every measurement is.
var measureKind = actionKind{
	origins: []string{core.OpBySystem},
	failures: failures{
		own:     []string{"cannot_measure", "not_wanted", "tree_missing"},
		closest: map[string]string{"unreadable": "changed_since"},
	},
	open: openMeasure,
	show: func(context.Context, store.DB, []*OpFacts) error { return nil },
	view: func(OpFacts, OperationSight, opResult, *OperationView, *publicResult) {},
}

// measuring is a measurement: its operation, and the improvement and what of
// it is measured; neither is there once its task is gone for good.
type measuring struct {
	opRecord
	of  core.OperationMeasure
	imp core.Improvement
}

func openMeasure(ctx context.Context, db store.DB, r opRecord) (action, error) {
	a := measuring{opRecord: r}
	if there, err := store.Find(ctx, db, &a.of, store.Eq("operation_id", r.op.ID)); err != nil || !there {
		return a, err
	}
	return a, db.Get(ctx, &a.imp, store.Eq("id", a.of.ImprovementID))
}

// measure queues the measurement of imp that next says.
// Without a worktree to measure in, or a computer that runs the agents, it
// waits for the clock to ask again.
func (c *cx) measure(imp core.Improvement, t core.Task, next improveStep) error {
	of, try := next.of, next.try.ID
	tree, there, err := c.liveTreeOf(t.ID)
	if err != nil {
		return err
	}
	hold, err := heldBy(c.ctx, c.e.st.Install())
	if err != nil || hold.HostID == "" {
		return err
	}
	if !there {
		// What it was measured in was given up: nothing can be any more.
		p := newPatch()
		p.put("failures", imp.Failures, failuresMost)
		return c.saveImprovement(&imp, t, p)
	}
	if tree.Binding != hold.Binding {
		return nil
	}
	if of == core.MeasureStart {
		// Who proposed it is who asks for its approval.
		if agent, err := c.isAgent(t.AssigneeID); err != nil || !agent {
			return err
		}
	}
	op := core.Operation{ID: id.New(), WorkspaceID: c.ws, Kind: core.OpMeasure, Origin: core.OpBySystem, SourceID: tree.SourceID, WorktreeID: tree.ID, TaskID: t.ID,
		Binding: hold.Binding, State: core.OpQueued, RequestID: id.New(), Intent: intentOf(map[string]any{"improvement": imp.ID, "of": of, "try": try}), CreatedAt: c.at}
	return c.aside(func() error {
		return c.insertOp(op, core.OperationMeasure{OperationID: op.ID, WorkspaceID: c.ws, ImprovementID: imp.ID, TryID: try, Of: of})
	})
}

// liveTreeOf is the worktree task taskID is worked on in now.
func (c *cx) liveTreeOf(taskID string) (core.Worktree, bool, error) {
	var tree core.Worktree
	there, err := store.Find(c.ctx, c.tx, &tree, store.Eq("task_id", taskID), store.Eq("end_state", ""))
	return tree, there, err
}

func (measuring) kind() seam.OpKind { return seam.OpMeasure }

// guard: the worktree is live and made and no run is in it, its source is
// ready, and the improvement still wants it.
func (a measuring) guard(c *cx, tree core.Worktree, _ seam.StepName) (*opRefusal, error) {
	switch {
	case a.imp.ID == "" || a.imp.State == core.ImproveEnded:
		return refuseOp("not_wanted", "the improvement ended"), nil
	case !tree.Live():
		return refuseOp("changed_since", "the worktree ended %s", tree.EndState), nil
	case tree.Disk != core.DiskMade:
		return refuseOp("tree_missing", "the worktree is not on disk"), nil
	}
	src, there, err := c.liveSource(tree.SourceID)
	if err != nil {
		return nil, err
	}
	if !there || src.State != core.SourceReady || src.CheckedBinding != tree.Binding {
		return refuseOp("source_not_ready", "the project's source is not ready here"), nil
	}
	if busy, err := c.treeBusy(tree.ID); err != nil || busy {
		return refuseOp("tree_busy", "a run of the task is still under way in the worktree"), err
	}
	return nil, nil
}

// queued is what the runner is to measure. A try is measured against the
// best so far; what an attempt before, cut short, had measured is not
// measured again.
func (a measuring) queued(p *pendingRead, q *seam.QueuedOp) error {
	r := runReads{ctx: p.r.ctx, db: p.db}
	imp := a.imp
	tries, err := r.triesOf(imp.ID)
	if err != nil {
		return err
	}
	best, values := imp.Best(tries)
	var t core.Task
	if err := p.db.Get(r.ctx, &t, store.Eq("id", a.op.TaskID)); err != nil {
		return err
	}
	m := &seam.MeasureAsked{Key: t.Key, Keep: a.of.ImprovementID, Message: "Before improving", WithinMS: max(leastWithin.Milliseconds(), withinTimes*imp.SlowestMS)}
	switch a.of.Of {
	case core.MeasureStart:
		if imp.Asked != nil {
			m.Script = imp.Asked.Measure.Script
		}
		m.Times, m.WithinMS = improve.StartRuns, startWithin.Milliseconds()
	case core.MeasureTry:
		m.Keep, m.Beside = a.of.TryID, best
		for _, t := range tries {
			if t.ID == a.of.TryID {
				m.Message = "Try " + strconv.Itoa(t.N) + ": " + snippet(t.Idea, 60)
			}
		}
		m.Try = &seam.TryAsked{Better: imp.Measure.Better, Best: improve.Middle(values), Start: imp.Start}
		if m.Head, m.Found, err = a.before(r); err != nil {
			return err
		}
	case core.MeasureEnd:
		m.Message, m.Head, m.Beside, m.Times = "Left as it ended", best, imp.StartHead, improve.EndRuns(append(everMeasured(tries), imp.Start)...)
	}
	if imp.Measure != nil {
		m.Script, m.Start = imp.Measure.Script, imp.StartHead
	}
	if q.Isolation == core.IsolationContainer {
		if m.Container, err = r.measuringContainer(a.op.TaskID); err != nil {
			return err
		}
	}
	q.Measure = m
	return nil
}

// everMeasured is what was measured of each version at every try.
func everMeasured(tries []core.Try) [][]float64 {
	var out [][]float64
	for _, t := range tries {
		for _, values := range [][]float64{t.Values, t.BestValues} {
			if len(values) > 0 {
				out = append(out, values)
			}
		}
	}
	return out
}

// before is what the last attempt at the same try had measured, and the
// commit it is of; nothing when it had not.
func (a measuring) before(r runReads) (string, *seam.Measurement, error) {
	var of []core.OperationMeasure
	if err := r.db.List(r.ctx, &of, store.Where(store.Eq("try_id", a.of.TryID), store.Ne("operation_id", a.op.ID))); err != nil || len(of) == 0 {
		return "", nil, err
	}
	ids := make([]string, len(of))
	for i, m := range of {
		ids[i] = m.OperationID
	}
	slices.Sort(ids) // as they were asked
	steps, err := opStepsOf(r.ctx, r.db, ids)
	if err != nil {
		return "", nil, err
	}
	for _, op := range slices.Backward(ids) {
		s := steps[op]
		was := opRecord{steps: s}
		if found := was.facts(seam.StepMeasured).Measured; found != nil {
			return was.facts(seam.StepSaved).Saved, found, nil
		}
	}
	return "", nil, nil
}

// measuringContainer is the container the agents' work on a task runs in.
func (r runReads) measuringContainer(taskID string) (*seam.GrantContainer, error) {
	settings, err := r.agentSettings()
	if err != nil {
		return nil, err
	}
	var t core.Task
	if there, err := store.Find(r.ctx, r.db, &t, store.Eq("id", taskID)); err != nil || !there {
		return nil, err
	}
	var last []core.Run
	if err := r.db.List(r.ctx, &last, store.Q{Where: []store.Cond{store.Eq("thread_id", t.ThreadID), store.NotNull("account_id")}, Order: "-requested_at,-id", Limit: 1}); err != nil {
		return nil, err
	}
	var account core.Account
	if len(last) > 0 {
		if _, err := store.Find(r.ctx, r.db, &account, store.Eq("id", last[0].AccountID)); err != nil {
			return nil, err
		}
	}
	return &seam.GrantContainer{Image: cmp.Or(account.ContainerImage, settings.ContainerImage)}, nil
}

func (measuring) next(from seam.StepName) []seam.StepName {
	switch from {
	case seam.StepNone:
		return []seam.StepName{seam.StepSaved}
	case seam.StepSaved:
		return []seam.StepName{seam.StepMeasured}
	}
	return nil
}

func (measuring) unproven(_, to seam.StepName, f seam.StepFacts) *seam.Refused {
	switch {
	case to == seam.StepSaved && f.Saved == "":
		return lacks(to, "the commit measured")
	case to == seam.StepMeasured && (f.Measured == nil || len(f.Measured.Values) == 0 && f.Measured.Broken == "" && !f.Measured.Same):
		return lacks(to, "what was measured")
	}
	return nil
}

func (a measuring) endRefusal(o seam.Outcome) *seam.Refused {
	ends := []string{seam.Measured, seam.MeasuredBroken}
	if a.of.Of == core.MeasureTry {
		ends = []string{seam.MeasuredKept, seam.MeasuredUndone, seam.MeasuredBroken}
	}
	switch {
	case !slices.Contains(ends, o.Outcome):
		return refused("bad_args", "this measurement ends done %v, not %q", ends, o.Outcome)
	case a.last() != seam.StepMeasured:
		return a.noEvidence(o.Outcome)
	}
	return nil
}

func (measuring) ending(*cx, seam.Outcome, *opResult) error { return nil }

// ended takes what was measured into the improvement, and goes on with it.
func (a measuring) ended(c *cx, o seam.Outcome, tree core.Worktree) error {
	if o.Tree != nil {
		// At the end it is on the best version, which is what is reviewed and
		// merged.
		now := treeSeen(*o.Tree, c.at)
		if a.of.Of == core.MeasureEnd && o.State == seam.OpDone {
			now["run_head"], now["run_head_at"] = o.Tree.Head, c.at
		}
		if _, err := c.setTree(tree.ID, now); err != nil {
			return err
		}
	}
	return a.over(c, func(imp *core.Improvement, t core.Task) error {
		p := newPatch()
		if imp.State == core.ImproveRunning {
			p.put("worked_ms", imp.WorkedMS, imp.WorkedMS+o.WorkedMS)
		}
		if o.State != seam.OpDone {
			// One cut short as Quadit stopped is asked again at once.
			if o.Reason != seam.ReasonInterrupted {
				p.put("failures", imp.Failures, imp.Failures+1)
			}
			return c.saveImprovement(imp, t, p)
		}
		p.put("failures", imp.Failures, 0)
		saved, found := a.facts(seam.StepSaved).Saved, *a.facts(seam.StepMeasured).Measured
		switch a.of.Of {
		case core.MeasureStart:
			return a.started(c, imp, t, p, saved, found)
		case core.MeasureTry:
			return a.tried(c, imp, t, p, o.Outcome, saved, found)
		}
		if o.Outcome == seam.MeasuredBroken {
			p.put("failures", imp.Failures, failuresMost) // it ends with what was known
		} else {
			p.put("end_values", imp.End, found.Values)
			p.put("start_again", imp.StartAgain, found.Beside)
		}
		return c.saveImprovement(imp, t, p)
	})
}

// started: the start was measured, and its person is asked to approve how;
// or it gave no number, and its agent is to propose again.
func (a measuring) started(c *cx, imp *core.Improvement, t core.Task, p *patch, saved string, found seam.Measurement) error {
	if imp.State != core.ImprovePreparing || imp.Asked == nil {
		return c.saveImprovement(imp, t, p)
	}
	if found.Broken != "" {
		ask := *imp.Asked
		ask.Broken = found.Broken
		p.put("asked", imp.Asked, &ask)
		p.put("failures", imp.Failures, a.imp.Failures+1)
		return c.saveImprovement(imp, t, p)
	}
	p.put("start_head", imp.StartHead, saved)
	p.put("start_values", imp.Start, found.Values)
	p.put("slowest_ms", imp.SlowestMS, found.SlowestMS)
	if err := c.saveImprovement(imp, t, p); err != nil {
		return err
	}
	// Given to a person meanwhile, it waits until an agent has it again.
	if agent, err := c.isAgent(t.AssigneeID); err != nil || !agent {
		return err
	}
	return c.askMeasure(*imp, t)
}

// tried: the try is kept, and is the best from now on, or is undone.
func (a measuring) tried(c *cx, imp *core.Improvement, t core.Task, p *patch, outcome, saved string, found seam.Measurement) error {
	var try core.Try
	if err := c.tx.Get(c.ctx, &try, store.Eq("id", a.of.TryID)); err != nil {
		return err
	}
	// Stopped while it was measured, it is dropped as every try under way is.
	if try.EndedAt == 0 && imp.State == core.ImproveRunning {
		states := map[string]string{seam.MeasuredKept: core.TryKept, seam.MeasuredUndone: core.TryUndone, seam.MeasuredBroken: core.TryBroken}
		q := newPatch()
		q.put("state", try.State, states[outcome])
		q.put("head", try.Head, saved)
		q.put("measured", try.Values, found.Values)
		q.put("best_measured", try.BestValues, found.Beside)
		q.put("note", try.Note, found.Broken)
		q.put("ended_at", try.EndedAt, c.at)
		if err := c.saveTry(&try, t, q); err != nil {
			return err
		}
		if outcome == seam.MeasuredKept {
			p.putRef("best_try_id", imp.BestTryID, try.ID)
		}
	}
	return c.saveImprovement(imp, t, p)
}

// refused: what it was refused for may pass; it is asked again.
func (a measuring) refused(c *cx, _ string) error {
	return a.over(c, func(imp *core.Improvement, t core.Task) error {
		p := newPatch()
		p.put("failures", imp.Failures, imp.Failures+1)
		return c.saveImprovement(imp, t, p)
	})
}

// canceled: whoever canceled it, the improvement goes on, as it is stopped
// with a stop of its own.
func (a measuring) canceled(c *cx, _ string) error { return a.refused(c, "") }

// close: nothing it does is left half done that the next does not put right.
func (a measuring) close(c *cx, _ operationCloseArgs) error {
	c.answerOp(*a.op)
	if err := c.setOp(a.op, map[string]any{"state": core.OpClosed, "ended_by": c.actor.UserID, "ended_at": c.at}, store.Eq("state", core.OpUnresolved)); err != nil {
		return err
	}
	return a.refused(c, "")
}

// over takes a measurement that is over into the improvement with take, and
// then does what follows for it. An improvement that ended, or whose task is
// gone, hears of it no more.
func (a measuring) over(c *cx, take func(imp *core.Improvement, t core.Task) error) error {
	imp := a.imp
	var t core.Task
	if imp.ID == "" || imp.State == core.ImproveEnded {
		return nil
	}
	if there, err := store.Find(c.ctx, c.tx, &t, store.Eq("id", imp.TaskID), store.Live); err != nil || !there {
		return err
	}
	// What follows is the improvement's agent's doing, whoever ended this.
	return c.asAgent(cmp.Or(t.AssigneeID, c.actor.UserID), func() error {
		return c.aside(func() error {
			if err := take(&imp, t); err != nil {
				return err
			}
			return c.improveOn(imp, t)
		})
	})
}
