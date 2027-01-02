// Improvements (core.Improvement): what happens next, try by try. A try is
// an ordinary run of the task's agent, asked by nobody's words but the
// improvement's (causeImprove), followed by a measurement, which Quadit does
// itself (agents_ops_measure.go).
//
// improveOn looks at where an improvement is and does the one thing that
// follows. It is asked whenever something of it ended or changed, and by the
// clock (GoOnImproving), and does nothing while something is under way, so
// that nothing needs to remember what was to come.

package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/improve"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
)

// causeImprove is the cause of a run the improvement itself asks: no inbox
// item does.
const causeImprove = "improve"

const (
	// failuresMost is how many runs and measurements may fail in a row; the
	// next waits failureWait, four times longer each time, longestWait at most.
	failuresMost = 5
	failureWait  = time.Minute
	longestWait  = time.Hour
	// freshTries is how many tries one conversation of the agent's holds: it
	// then starts anew, from what Quadit kept of each, before it is so long
	// that it costs more than it helps.
	freshTries = 10
)

// improvementOn is the improvement task taskID is, if it is one.
func (r runReads) improvementOn(taskID string) (core.Improvement, bool, error) {
	var imp core.Improvement
	there, err := store.Find(r.ctx, r.db, &imp, store.Eq("task_id", taskID))
	return imp, there, err
}

// improving is the improvement under way on task taskID.
func (r runReads) improving(taskID string) (core.Improvement, bool, error) {
	imp, there, err := r.improvementOn(taskID)
	return imp, there && imp.State != core.ImproveEnded, err
}

// triesOf are the tries of an improvement, in order.
func (r runReads) triesOf(improvementID string) ([]core.Try, error) {
	var tries []core.Try
	err := r.db.List(r.ctx, &tries, store.Q{Where: []store.Cond{store.Eq("improvement_id", improvementID)}, Order: "n"})
	return tries, err
}

// progressOf is how far an improvement is, by its tries.
func progressOf(imp core.Improvement, tries []core.Try) core.ImproveProgress {
	_, best := imp.Best(tries)
	p := core.ImproveProgress{Best: improve.Middle(best), WorkedMS: imp.WorkedMS}
	for _, t := range tries {
		switch {
		case t.EndedAt == 0:
			continue
		case t.State == core.TryKept:
			p.Stale = 0
		default:
			p.Stale++
		}
		p.Tries++
	}
	return p
}

// wantsRun says whether a run an improvement asked still has something to
// do for it.
func wantsRun(imp core.Improvement) bool {
	return imp.State == core.ImproveRunning || imp.State == core.ImprovePreparing
}

// improveAsker asks the runs that prepare an improvement and make its tries.
var improveAsker = asker{
	asked:   func(run core.Run) bool { return run.CauseType == causeImprove },
	asks:    runReads.improvementsAsk,
	answers: runReads.answersMeanwhile,
}

// improvementsAsk says, for each of runs the improvement of its task asked,
// by run, whether it still does.
func (r runReads) improvementsAsk(runs []core.Run, works map[core.ThreadID]Work) (map[string]bool, error) {
	tasks := make([]string, len(runs))
	for i, run := range runs {
		tasks[i] = works[run.ThreadID].ID
	}
	imps, err := store.ListIn[core.Improvement](r.ctx, r.db, "task_id", tasks)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, run := range runs {
		w := works[run.ThreadID]
		out[run.ID] = w.Task != nil && w.AssigneeID == run.AgentID && slices.ContainsFunc(imps, func(i core.Improvement) bool { return i.TaskID == w.ID && wantsRun(i) })
	}
	return out, nil
}

// answersMeanwhile says whether run was handed something somebody wrote: its
// last message answers that. What it proposed, and what its try measured,
// say the rest.
func (r runReads) answersMeanwhile(run core.Run) (bool, error) {
	line := core.LineOf(run)
	items, err := r.lineItems([]string{line})
	return slices.ContainsFunc(items[line], func(n core.Notification) bool { return n.Type != core.NoteAssigned }), err
}

// answersImproving is answersMeanwhile for a run its agent was given the
// task with, when the task is an improvement under way; any other's answers.
func (r runReads) answersImproving(run core.Run) (bool, error) {
	w, there, err := WorkOf(r.ctx, r.db, run.ThreadID)
	if err != nil || !there || w.IsChat() {
		return true, err
	}
	if _, under, err := r.improving(w.ID); err != nil || !under {
		return true, err
	}
	return r.answersMeanwhile(run)
}

// grantImprove is what run, on t, is told of the improvement t is; nil for
// none, and for one that ended, which is a task like any other then: only a
// review is told of it still.
func (c *cx) grantImprove(run *core.Run, t Work) (*seam.GrantImprove, error) {
	if t.IsChat() {
		return nil, nil
	}
	imp, there, err := c.reads().improvementOn(t.ID)
	if err != nil || !there || imp.Measure == nil && run.ReviewID != "" || imp.State == core.ImproveEnded && run.ReviewID == "" {
		return nil, err
	}
	tries, err := c.reads().triesOf(imp.ID)
	return &seam.GrantImprove{Of: imp, Tries: tries, Aside: run.ReviewID == "" && run.AgentID != t.AssigneeID}, err
}

// improveStep is the one thing an improvement does next.
type improveStep struct {
	do  func(c *cx, imp core.Improvement, t core.Task, next improveStep) error // nil: nothing now
	of  string                                                                 // what is measured (core.MeasureStart…)
	try core.Try                                                               // the one it is about
	why string                                                                 // why it ends
}

// nextOf says what follows for imp, of task t, as it stands: nothing while
// something of it is under way, or waits for its person or a failure's
// pause.
func (r runReads) nextOf(imp core.Improvement, t core.Task) (improveStep, error) {
	var nothing improveStep
	if imp.State == core.ImproveEnded || imp.State == core.ImproveAsked {
		return nothing, nil
	}
	if busy, err := r.improveBusy(t); err != nil || busy {
		return nothing, err
	}
	last, err := r.lastOf(t, imp)
	if err != nil || last.waits(imp, r.at) {
		return nothing, err
	}
	tries, err := r.triesOf(imp.ID)
	if err != nil {
		return nothing, err
	}
	var try core.Try // the one under way
	if now := core.TryUnderWay(tries); now != nil {
		try = *now
	}
	often := imp.Failures >= failuresMost
	switch imp.State {
	case core.ImprovePreparing:
		switch asked := imp.Asked; {
		case often:
			return improveStep{do: (*cx).askHowToMeasure}, nil
		case asked != nil && asked.Broken == "":
			return improveStep{do: (*cx).measure, of: core.MeasureStart}, nil
		case t.WaitingOnID == imp.PersonID:
			return nothing, nil // told that it could not be worked out, they are to say how
		case asked != nil && last.op.EndedAt > last.run.EndedAt, last.run.State == core.RunFailed && !cutShort(last.run):
			return improveStep{do: (*cx).improveRun}, nil
		}
		return nothing, nil // its agent asked something, or is to be told something
	case core.ImproveFinishing:
		if imp.BestTryID != "" && len(imp.End) == 0 && !often {
			return improveStep{do: (*cx).measure, of: core.MeasureEnd}, nil
		}
		return improveStep{do: (*cx).endImproving}, nil
	}
	ran := try.ID != "" && last.run.RequestedAt >= try.CreatedAt // its run ended
	switch {
	case often && last.op.EndedAt > last.run.EndedAt:
		return improveStep{do: (*cx).stopTrying, why: core.ImproveNotViable}, nil
	case often:
		return improveStep{do: (*cx).stopTrying, why: core.ImproveFailed}, nil
	case try.ID == "":
		if why := imp.Limits.Over(imp.Measure.Better, progressOf(imp, tries)); why != "" {
			return improveStep{do: (*cx).stopTrying, why: why}, nil
		}
		return improveStep{do: (*cx).nextTry, try: core.Try{N: len(tries) + 1}}, nil
	case ran && last.run.State == core.RunDone:
		return improveStep{do: (*cx).measureTry, of: core.MeasureTry, try: try}, nil
	case ran && (last.run.State == core.RunStopped || last.run.StopRequestedAt != 0):
		return improveStep{do: (*cx).stopTrying, why: core.ImproveByPerson}, nil
	case ran && cutShort(last.run):
		return nothing, nil // it goes on with its person's Continue
	}
	return improveStep{do: (*cx).improveRun, try: try}, nil
}

// improveOn does what follows for imp, of task t, as they are now.
func (c *cx) improveOn(imp core.Improvement, t core.Task) error {
	var now core.Improvement
	if err := c.tx.Get(c.ctx, &now, store.Eq("id", imp.ID)); err != nil {
		return err
	}
	var task core.Task
	if there, err := store.Find(c.ctx, c.tx, &task, store.Eq("id", t.ID), store.Live); err != nil || !there {
		return err
	}
	next, err := c.reads().nextOf(now, task)
	if err != nil || next.do == nil {
		return err
	}
	return next.do(c, now, task, next)
}

// nextTry begins the next try, and has its agent make it.
func (c *cx) nextTry(imp core.Improvement, t core.Task, next improveStep) error {
	if may, err := c.improves(imp, t); err != nil || !may {
		return err
	}
	next.try = core.Try{ID: id.New(), WorkspaceID: c.ws, ImprovementID: imp.ID, TaskID: t.ID, N: next.try.N, AgentID: t.AssigneeID, State: core.TryChanging, CreatedAt: c.at}
	if err := ClaimID(c.ctx, c.tx, c.ws, "try", next.try.ID); err != nil {
		return err
	}
	seq := c.tx.NextSeq()
	next.try.UpdatedSeq = seq
	if err := c.tx.Insert(c.ctx, next.try); err != nil {
		return err
	}
	if err := c.aside(func() error { return c.created(seq, "try", next.try.ID, inTask(t), next.try) }); err != nil {
		return err
	}
	if next.try.N > 1 && (next.try.N-1)%freshTries == 0 {
		if err := c.forgetSessions(store.Eq("thread_id", t.ThreadID), store.Eq("agent_id", t.AssigneeID), store.Null("review_id")); err != nil {
			return err
		}
	}
	return c.improveRun(imp, t, next)
}

// measureTry has what the try's run left measured. An agent that did not say
// what it tried said it with its last words.
func (c *cx) measureTry(imp core.Improvement, t core.Task, next improveStep) error {
	p := newPatch()
	p.put("state", next.try.State, core.TryMeasuring)
	if next.try.Idea == "" {
		last, err := c.reads().lastOf(t, imp)
		if err != nil {
			return err
		}
		p.put("idea", next.try.Idea, cmp.Or(last.run.Summary, "Said nothing of what it changed"))
	}
	if err := c.saveTry(&next.try, t, p); err != nil {
		return err
	}
	return c.measure(imp, t, next)
}

func (c *cx) stopTrying(imp core.Improvement, t core.Task, next improveStep) error {
	return c.endFor(imp, t, next.why)
}

// endFor has imp, running, stop trying for why: its agent is stopped, what
// Quadit itself does of it ends first.
func (c *cx) endFor(imp core.Improvement, t core.Task, why string) error {
	p := newPatch()
	p.put("state", imp.State, core.ImproveFinishing)
	p.put("ended_for", imp.EndedFor, why)
	p.put("failures", imp.Failures, 0)
	if err := c.saveImprovement(&imp, t, p); err != nil {
		return err
	}
	if err := c.stopOpenRuns(TaskWork(t)); err != nil {
		return err
	}
	return c.improveOn(imp, t)
}

// endImproving ends imp, measured for the last time: a try left over is cut
// off.
func (c *cx) endImproving(imp core.Improvement, t core.Task, _ improveStep) error {
	if err := c.cutOff(imp, t); err != nil {
		return err
	}
	p := newPatch()
	p.put("state", imp.State, core.ImproveEnded)
	p.put("ended_at", imp.EndedAt, c.at)
	if err := c.saveImprovement(&imp, t, p); err != nil {
		return err
	}
	tries, err := c.reads().triesOf(imp.ID)
	if err != nil {
		return err
	}
	return c.improved(imp, t, tries)
}

// cutOff ends the try under way, if one is: nothing says what it was worth.
func (c *cx) cutOff(imp core.Improvement, t core.Task) error {
	tries, err := c.reads().triesOf(imp.ID)
	now := core.TryUnderWay(tries)
	if err != nil || now == nil {
		return err
	}
	last, p := *now, newPatch()
	p.put("state", last.State, core.TryCutOff)
	p.put("ended_at", last.EndedAt, c.at)
	return c.saveTry(&last, t, p)
}

// improved tells how imp ended, and hands on what it gained as the work of
// any task is: done, it is reviewed and merges as its project says. What a
// person stopped waits for their word first, as does what was not seen to be
// better once more at the end; and what gained nothing leaves nothing to
// merge.
func (c *cx) improved(imp core.Improvement, t core.Task, tries []core.Try) error {
	words := improvedWords(imp, tries)
	if _, err := c.tellTask(t, words, ""); err != nil {
		return err
	}
	if err := c.tx.Get(c.ctx, &t, store.Eq("id", t.ID)); err != nil {
		return err
	}
	const sayWhich = " Mark the task done to have it merged, or cancel it to drop it."
	switch {
	case imp.BestTryID != "" && len(imp.End) == 0:
		return c.toPerson(t, imp.PersonID, words+" It could not be measured once more at the end, so look at it first."+sayWhich)
	case imp.BestTryID != "" && imp.Measure.Better.Gain(improve.Middle(imp.StartAgain), improve.Middle(imp.End)) <= 0:
		return c.toPerson(t, imp.PersonID, words+" Measured once more at the end, it was no better than the start, so look at it first."+sayWhich)
	case t.CompletedAt != 0: // its person called it done as it ran: that is their word
		if err := c.aside(func() error { return c.settleDone(t, nil) }); err != nil {
			return err
		}
	case imp.BestTryID == "":
		if err := c.moveTask(t, core.CatCanceled); err != nil {
			return err
		}
	case imp.EndedFor == core.ImproveByPerson:
		return c.toPerson(t, imp.PersonID, words+sayWhich)
	default:
		if err := c.moveTask(t, core.CatDone); err != nil {
			return err
		}
	}
	return c.aside(func() error {
		return c.notifyTask(imp.PersonID, core.NoteComment, TaskWork(t), about{entity: "task", id: t.ID, text: words})
	})
}

// endedWords say why an improvement ended.
var endedWords = map[string]string{
	core.ImproveReached:   "It reached its target.",
	core.ImproveNoTries:   "It made as many tries as it may.",
	core.ImproveNoTime:    "Its time was up.",
	core.ImproveNoGain:    "The last tries gained nothing more.",
	core.ImproveByPerson:  "You stopped it.",
	core.ImproveNotViable: "It could not be measured any more.",
	core.ImproveFailed:    "Its agent failed several times in a row.",
}

// improvedWords say what imp gained, and why it ended.
func improvedWords(imp core.Improvement, tries []core.Try) string {
	n, kept := 0, 0 // one cut off was no try
	for _, t := range tries {
		if t.State != core.TryCutOff {
			n++
		}
		if t.State == core.TryKept {
			kept++
		}
	}
	made := strconv.Itoa(n) + " tries"
	if n == 1 {
		made = "1 try"
	}
	what := imp.Measure.What
	if kept == 0 {
		return fmt.Sprintf("Nothing made “%s” better in %s: it stays at %s. %s", what, made, improve.Amount(improve.Middle(imp.Start), imp.Measure.Unit), endedWords[imp.EndedFor])
	}
	was, now := imp.StartAgain, imp.End
	if len(now) == 0 {
		was = imp.Start
		_, now = imp.Best(tries)
	}
	from, to := improve.Middle(was), improve.Middle(now)
	if n > 1 {
		made += fmt.Sprintf(", %d of them kept", kept)
	}
	return fmt.Sprintf("“%s” went from %s to %s%s in %s. %s", what, improve.Amount(from, imp.Measure.Unit), improve.Amount(to, imp.Measure.Unit), share(from, to),
		made, endedWords[imp.EndedFor])
}

// share is how far to lies from from in percent, in brackets; "" where that
// says nothing.
func share(from, to float64) string {
	if from == 0 {
		return ""
	}
	return fmt.Sprintf(" (%+.0f%%)", (to-from)/math.Abs(from)*100)
}

// askHowToMeasure leaves an improvement whose preparing keeps failing to its
// person.
func (c *cx) askHowToMeasure(imp core.Improvement, t core.Task, _ improveStep) error {
	p := newPatch()
	p.put("failures", imp.Failures, 0)
	p.put("asked", imp.Asked, (*core.ImproveAsk)(nil))
	if err := c.saveImprovement(&imp, t, p); err != nil {
		return err
	}
	return c.toPerson(t, imp.PersonID, "How to measure this could not be worked out: what was tried failed every time. Say how you would measure it, or stop it.")
}

// lastDone is what ended last of an improvement: a run, and a measurement.
type lastDone struct {
	run core.Run
	op  core.Operation
}

// waits says that imp does not go on yet, as what ended last failed.
func (l lastDone) waits(imp core.Improvement, now int64) bool {
	failed := l.run.State == core.RunFailed
	if l.op.EndedAt > l.run.EndedAt {
		failed = l.op.State != core.OpDone
	}
	if imp.Failures == 0 || !failed || imp.Failures >= failuresMost {
		return false
	}
	wait := failureWait
	for range imp.Failures - 1 {
		wait = min(wait*4, longestWait)
	}
	return max(l.run.EndedAt, l.op.EndedAt)+wait.Milliseconds() > now
}

// lastOf is what ended last of imp, of the agent that works on it now.
func (r runReads) lastOf(t core.Task, imp core.Improvement) (lastDone, error) {
	var out lastDone
	var runs []core.Run
	if err := r.db.List(r.ctx, &runs, store.Q{Where: []store.Cond{store.Eq("thread_id", t.ThreadID), store.Eq("agent_id", t.AssigneeID), store.Null("review_id"),
		store.In("state", core.EndedRunStates)},
		Order: "-requested_at,-id", Limit: 1}); err != nil {
		return out, err
	}
	if len(runs) > 0 {
		out.run = runs[0]
	}
	var err error
	out.op, err = r.lastMeasured(imp.ID)
	return out, err
}

// lastMeasured is the last measurement asked of an improvement.
func (r runReads) lastMeasured(improvementID string) (core.Operation, error) {
	var of []core.OperationMeasure
	if err := r.db.List(r.ctx, &of, store.Where(store.Eq("improvement_id", improvementID))); err != nil || len(of) == 0 {
		return core.Operation{}, err
	}
	ids := make([]string, len(of))
	for i, m := range of {
		ids[i] = m.OperationID
	}
	ops, err := store.ListIn[core.Operation](r.ctx, r.db, "id", ids)
	if err != nil || len(ops) == 0 {
		return core.Operation{}, err
	}
	return slices.MaxFunc(ops, func(a, b core.Operation) int { return int(a.UpdatedSeq - b.UpdatedSeq) }), nil
}

// improveBusy says whether something is under way on t, or is to be: a run
// of it, or what Quadit itself does in its worktree.
func (r runReads) improveBusy(t core.Task) (bool, error) {
	if working, err := r.worksOn(t); err != nil || working {
		return working, err
	}
	n, err := r.db.Count(r.ctx, "operations", store.Eq("task_id", t.ID), store.In("state", core.OpenOpStates))
	return n > 0, err
}

// improves says whether imp's agent may work on it now. One that may not is
// asked once it may, by the clock.
func (c *cx) improves(imp core.Improvement, t core.Task) (bool, error) {
	if agent, err := c.isAgent(t.AssigneeID); err != nil || !agent {
		return false, err
	}
	return c.reads().goOn(core.Run{WorkspaceID: c.ws, ThreadID: t.ThreadID, AgentID: t.AssigneeID, ProjectID: t.ProjectID, AskedBy: imp.PersonID})
}

// improveRun opens the run that goes on with imp, in its agent's session.
func (c *cx) improveRun(imp core.Improvement, t core.Task, _ improveStep) error {
	if may, err := c.improves(imp, t); err != nil || !may {
		return err
	}
	conv, err := c.session(t.AssigneeID, TaskWork(t))
	if err != nil {
		return err
	}
	// A line of its own each time: an improvement is no going round in
	// circles, however many tries it makes.
	return c.aside(func() error {
		return c.openRun(c.newRun(conv, t.ProjectID, imp.PersonID, "", false, 0, causeImprove, verdict{}))
	})
}

// improveRunEnded is what follows once run, of task t, ended, when t is an
// improvement under way: workedMS is how long it worked, and taken says
// nothing else is to follow.
func (c *cx) improveRunEnded(t core.Task, run core.Run, workedMS int64) (taken bool, err error) {
	imp, there, err := c.reads().improving(t.ID)
	if err != nil || !there {
		return false, err
	}
	p := newPatch()
	if imp.State == core.ImproveRunning {
		p.put("worked_ms", imp.WorkedMS, imp.WorkedMS+workedMS)
	}
	// A limit that lifts, a stop and a cut are no failures of its agent's.
	if run.AgentID == t.AssigneeID && run.State == core.RunFailed && run.StopRequestedAt == 0 && run.Reason != core.RunInterrupted && run.Reason != core.RunUsageLimit && run.Reason != core.RunNotSignedIn {
		p.put("failures", imp.Failures, imp.Failures+1)
	}
	return true, c.aside(func() error {
		if err := c.saveImprovement(&imp, t, p); err != nil {
			return err
		}
		return c.improveOn(imp, t)
	})
}

// improveClosed is what follows for the improvement that task t is as its
// status changed: canceled, it is dropped, and called done while it runs, it
// stops, and its best version is what was done. Only a person does either.
func (c *cx) improveClosed(t core.Task) error {
	if t.CompletedAt == 0 && t.CanceledAt == 0 {
		return nil
	}
	imp, under, err := c.reads().improving(t.ID)
	if err != nil || !under {
		return err
	}
	if c.run != nil {
		return conflictErr("%s is an improvement under way: it ends by itself, or when a person stops it", t.Key)
	}
	if t.CanceledAt != 0 || imp.State != core.ImproveRunning {
		return c.dropImprovement(t)
	}
	return c.aside(func() error { return c.endFor(imp, t, core.ImproveByPerson) })
}

// dropImprovement ends the improvement under way that task t is, where it is:
// nothing of it is wanted.
func (c *cx) dropImprovement(t core.Task) error {
	imp, under, err := c.reads().improving(t.ID)
	if err != nil || !under {
		return err
	}
	p := newPatch()
	p.put("state", imp.State, core.ImproveEnded)
	p.put("ended_for", imp.EndedFor, cmp.Or(imp.EndedFor, core.ImproveByPerson))
	p.put("ended_at", imp.EndedAt, c.at)
	p.put("asked", imp.Asked, (*core.ImproveAsk)(nil))
	return c.aside(func() error {
		if err := c.cutOff(imp, t); err != nil {
			return err
		}
		if err := c.saveImprovement(&imp, t, p); err != nil {
			return err
		}
		return c.stopOpenRuns(TaskWork(t))
	})
}

// askMeasure puts how imp is measured, and what its start measured, to its
// person, as its agent does.
func (c *cx) askMeasure(imp core.Improvement, t core.Task) error {
	ask := *imp.Asked
	d, err := c.propose("task", t.ID, improveApprove, "Start improving “"+ask.Measure.What+"”?", measureText(imp), imp.PersonID, map[string]any{"id": imp.ID})
	if err != nil {
		return err
	}
	ask.DecisionID = d.ID
	p := newPatch()
	p.put("asked", imp.Asked, &ask)
	p.put("state", imp.State, core.ImproveAsked)
	return c.saveImprovement(&imp, t, p)
}

// measureText is what a person approves, in words, for whoever reads the
// decision without its page.
func measureText(imp core.Improvement) string {
	m, l := imp.Asked.Measure, imp.Asked.Limits
	var b strings.Builder
	fmt.Fprintf(&b, "It measures %s now; %s is better.\n", improve.Amount(improve.Middle(imp.Start), m.Unit), m.Better)
	if len(m.Always) > 0 {
		b.WriteString("\nWhatever is tried, this stays true:\n")
		for _, s := range m.Always {
			b.WriteString("- " + s + "\n")
		}
	}
	switch {
	case l.Endless:
		b.WriteString("\nIt goes on until you stop it.")
	default:
		fmt.Fprintf(&b, "\nIt makes at most %d tries and works at most %s", l.Tries, worded(l.Minutes))
		if l.Target != nil {
			b.WriteString(", or ends once it measures " + improve.Amount(*l.Target, m.Unit))
		}
		b.WriteString(".")
	}
	if imp.Asked.Why != "" {
		b.WriteString(" " + imp.Asked.Why)
	}
	return b.String()
}

// worded is a number of minutes as it is said.
func worded(minutes int) string {
	said := func(n int, unit string) string {
		if n == 1 {
			return "1 " + unit
		}
		return strconv.Itoa(n) + " " + unit + "s"
	}
	h, m := minutes/60, minutes%60
	switch {
	case h == 0:
		return said(m, "minute")
	case m == 0:
		return said(h, "hour")
	}
	return said(h, "hour") + " and " + said(m, "minute")
}

// startedTask moves t, open and not started, to started.
func (c *cx) startedTask(t core.Task) error {
	if t.StartedAt != 0 {
		return nil
	}
	return c.moveTask(t, core.CatStarted)
}

// moveTask moves t to its project's first status of category, when it has
// one and t is in none of them.
func (c *cx) moveTask(t core.Task, category string) error {
	if err := c.tx.Get(c.ctx, &t, store.Eq("id", t.ID)); err != nil {
		return err
	}
	var now core.Status
	if err := c.tx.Get(c.ctx, &now, store.Eq("id", t.StatusID)); err != nil || now.Category == category {
		return err
	}
	var pr core.Project
	if err := c.tx.Get(c.ctx, &pr, store.Eq("id", t.ProjectID)); err != nil {
		return err
	}
	st, err := c.status(pr, "status", category)
	if err != nil || st.Category != category {
		if isRefusal(err) {
			return nil
		}
		return err
	}
	p := newPatch()
	c.setStatus(p, &t, st)
	return c.asEngine(func() error {
		if err := c.saveOther(t, p, core.EventData{}); err != nil || core.OpenCategory(category) {
			return err
		}
		return c.settleClosedTask(t)
	})
}

func (c *cx) saveImprovement(imp *core.Improvement, t core.Task, p *patch) error {
	if err := c.save(p, target{table: "improvements", entity: "improvement", id: imp.ID, place: inTask(t), extra: core.EventData{Key: &t.Key}}); err != nil {
		return err
	}
	c.key = t.Key
	var now core.Improvement
	err := c.tx.Get(c.ctx, &now, store.Eq("id", imp.ID))
	*imp = now
	return err
}

func (c *cx) saveTry(try *core.Try, t core.Task, p *patch) error {
	if err := c.save(p, target{table: "tries", entity: "try", id: try.ID, place: inTask(t), extra: core.EventData{Key: &t.Key}}); err != nil {
		return err
	}
	var now core.Try
	err := c.tx.Get(c.ctx, &now, store.Eq("id", try.ID))
	*try = now
	return err
}

// GoOnImproving is the clock's look at every improvement under way: one that
// nothing is at, as its agent could not work then or something of it failed a
// while ago, goes on. What it does is decided again inside its write.
func (e *Engine) GoOnImproving(ctx context.Context) error {
	var wss []core.Workspace
	if err := e.st.List(ctx, &wss, store.Where(store.Live)); err != nil {
		return err
	}
	var failed []error
	for _, ws := range wss {
		r := runReads{ctx: ctx, db: e.st.In(ws.ID), at: e.now().UnixMilli()}
		var under []core.Improvement
		if err := r.db.List(ctx, &under, store.Where(store.In("state", []string{core.ImprovePreparing, core.ImproveRunning, core.ImproveFinishing}))); err != nil {
			failed = append(failed, err)
			continue
		}
		for _, imp := range under {
			if err := e.goOnImproving(r, ws.ID, imp); err != nil {
				failed = append(failed, fmt.Errorf("the improvement %s: %w", imp.ID, err))
			}
		}
	}
	return errors.Join(failed...)
}

func (e *Engine) goOnImproving(r runReads, workspaceID string, imp core.Improvement) error {
	var t core.Task
	if there, err := store.Find(r.ctx, r.db, &t, store.Eq("id", imp.TaskID), store.Live); err != nil || !there || t.AssigneeID == "" {
		return err
	}
	if next, err := r.nextOf(imp, t); err != nil || next.do == nil {
		return err
	}
	return e.runWrite(r.ctx, workspaceID, "improve.on", func(c *cx) error {
		if err := c.as(t.AssigneeID); err != nil {
			return err
		}
		return c.aside(func() error { return c.improveOn(imp, t) })
	})
}
