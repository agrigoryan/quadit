// Package seamtest is a recording fake of seam.Engine, for tests only:
// it keeps every call, each operation's steps and outcome, and fails a
// step or a finish when a test says so. It decides nothing an engine
// decides beyond what a test sets.
package seamtest

import (
	"fmt"
	"slices"
	"sync"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/runner/seam"
)

// Call is one call the fake took.
type Call struct {
	Method  string
	Op      string
	From    seam.StepName
	To      seam.StepName
	Facts   seam.StepFacts
	Outcome seam.Outcome
	Start   seam.OpStart
	// The payloads of the claim's calls, as they were given.
	Accept   *seam.Accepted
	Items    *seam.ItemsWrite
	End      *seam.Ended
	Taken    []string
	Since    int64 // Quiet's
	DiskFrom seam.Disk
	DiskTo   seam.Disk
	Tree     seam.TreeFacts
	Name     string // BranchTaken's name, Unprepared's reason, Observed's owner, Models' program
	Err      error  // what the call was answered, of those Fail may fail
	// The holder's: a source check's facts, a request's answer, a tree's
	// facts as Observed was given them, a quarantine's row.
	Source     *seam.SourceFacts
	SourceRef  *seam.SourceRef // SourceChecked's ref, as it was given back
	Answer     *seam.Answer
	Observed   *seam.WorktreeFacts
	Quarantine *seam.QuarantineRow
	Models     []core.Model // as the program listed them
	Limits     []core.PlanLimit
}

// Engine is the fake. Its zero value is ready; set the hooks before use.
type Engine struct {
	mu    sync.Mutex
	calls []Call
	steps map[string][]Call
	ends  map[string]seam.Outcome

	// FailStep, when set, is asked before a step is recorded: an error
	// leaves it unrecorded and is answered.
	FailStep func(op string, to seam.StepName) error
	// FailStart and FailFinish likewise.
	FailStart  func(seam.OpStart) error
	FailFinish func(op string, o seam.Outcome) error
	// Fence is the fence the engine holds; a call with another is
	// answered ErrFence. 0: any fence.
	Fence seam.Fence

	// GrantFor, when set, answers Grant; nil: a Wait.
	GrantFor func(claimID string) (*seam.Grant, seam.Wait, error)
	// Work, when set, answers Pending; nil: nothing pending.
	Work func() seam.Work
	// Setup is the setup ProbeBegin answers.
	Setup string
	// Disk, when set, answers Observed; nil: DiskUnknown.
	Disk func(tree string, facts seam.WorktreeFacts) seam.Disk
	// SourceFor, when set, answers SourceBegin with the place recorded;
	// nil: no place.
	SourceFor func(source string) seam.SourceRef
	// RecoveryFor, when set, answers Recovery's page at cursor; nil: an
	// empty last page.
	RecoveryFor func(cursor string) seam.RecoveryPage
	// AnswerErr, when set, is asked before an answer is recorded: an
	// error is answered, and the answer not recorded.
	AnswerErr func(request string, a seam.Answer) error
	// GiveFor, when set, answers Give; nil: nothing waits.
	GiveFor func(ref seam.ClaimRef) []seam.Item
	// Fail, when set, is asked for each call of a claim's (Abandon,
	// Preparing, WorktreeStep, BranchTaken, History, Unprepared, Launched, Accept,
	// Items, Give, Taken, Quiet, End, Reaped, Quarantine, SourceChecked) before it is answered: an error is
	// answered, and recorded with the call.
	Fail func(c Call) error
}

// claimCall records a call of a claim's, asking Fail first; it answers
// seam.ErrFence for another fence.
func (e *Engine) claimCall(f seam.Fence, c Call) error {
	err := e.fenced(f)
	e.mu.Lock()
	fail := e.Fail
	e.mu.Unlock()
	if err == nil && fail != nil {
		err = fail(c)
	}
	c.Err = err
	e.record(c)
	return err
}

// SetFail sets Fail while the engine is in use (a test's fault from now
// on).
func (e *Engine) SetFail(fail func(c Call) error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.Fail = fail
}

// Of are the calls of method taken, in order.
func (e *Engine) Of(method string) []Call {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []Call
	for _, c := range e.calls {
		if c.Method == method {
			out = append(out, c)
		}
	}
	return out
}

// Methods are the names of the calls taken whose Op is op, in order.
func (e *Engine) Methods(op string) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []string
	for _, c := range e.calls {
		if c.Op == op {
			out = append(out, c.Method)
		}
	}
	return out
}

var _ seam.Engine = (*Engine)(nil)

// record records its call; it answers seam.ErrFence for another fence.
func (e *Engine) record(c Call) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls = append(e.calls, c)
}

// fenced records its call; it answers seam.ErrFence for another fence.
func (e *Engine) fenced(f seam.Fence) error {
	if e.Fence != 0 && f != e.Fence {
		return seam.ErrFence
	}
	return nil
}

// Calls is every call taken, in order.
func (e *Engine) Calls() []Call {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.calls)
}

// Steps are the steps recorded for op, in order.
func (e *Engine) Steps(op string) []seam.StepName {
	e.mu.Lock()
	defer e.mu.Unlock()
	var names []seam.StepName
	for _, c := range e.steps[op] {
		names = append(names, c.To)
	}
	return names
}

// StepFacts are the facts recorded with op's step to.
func (e *Engine) StepFacts(op string, to seam.StepName) (seam.StepFacts, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, c := range e.steps[op] {
		if c.To == to {
			return c.Facts, true
		}
	}
	return seam.StepFacts{}, false
}

// Outcome is op's recorded finish.
func (e *Engine) Outcome(op string) (seam.Outcome, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	o, ok := e.ends[op]
	return o, ok
}

// Start records its call; it answers seam.ErrFence for another fence.
func (e *Engine) Start(f seam.Fence, op seam.OpStart) error {
	if err := e.fenced(f); err != nil {
		return err
	}
	if e.FailStart != nil {
		if err := e.FailStart(op); err != nil {
			return err
		}
	}
	e.record(Call{Method: "Start", Op: op.ID, Start: op})
	return nil
}

// Step records a step, cumulative: from must be the last step recorded.
func (e *Engine) Step(f seam.Fence, op string, from, to seam.StepName, facts seam.StepFacts) error {
	if err := e.fenced(f); err != nil {
		return err
	}
	if e.FailStep != nil {
		if err := e.FailStep(op, to); err != nil {
			return err
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	last := seam.StepNone
	if s := e.steps[op]; len(s) > 0 {
		last = s[len(s)-1].To
	}
	if last != from {
		return fmt.Errorf("step %s → %s, but the last step is %q", from, to, last)
	}
	if _, ended := e.ends[op]; ended {
		return &seam.Refused{Reason: "ended"}
	}
	c := Call{Method: "Step", Op: op, From: from, To: to, Facts: facts}
	e.calls = append(e.calls, c)
	if e.steps == nil {
		e.steps = map[string][]Call{}
	}
	e.steps[op] = append(e.steps[op], c)
	return nil
}

// Finish records the outcome once.
func (e *Engine) Finish(f seam.Fence, op string, o seam.Outcome) error {
	if err := e.fenced(f); err != nil {
		return err
	}
	if e.FailFinish != nil {
		if err := e.FailFinish(op, o); err != nil {
			return err
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ends == nil {
		e.ends = map[string]seam.Outcome{}
	}
	if _, ended := e.ends[op]; ended {
		return &seam.Refused{Reason: "ended"}
	}
	e.ends[op] = o
	e.calls = append(e.calls, Call{Method: "Finish", Op: op, Outcome: o})
	return nil
}

// The claim's calls record their call (Op: the claim id, of a tree's the
// tree id) and answer what Fail says; the others answer nothing.

// Grant records its call, and answers GrantFor's grant.
func (e *Engine) Grant(f seam.Fence, claimID string) (*seam.Grant, seam.Wait, error) {
	e.record(Call{Method: "Grant", Op: claimID})
	if err := e.fenced(f); err != nil {
		return nil, seam.Wait{}, err
	}
	if e.GrantFor != nil {
		return e.GrantFor(claimID)
	}
	return nil, seam.Wait{}, nil
}

// Abandon records its call.
func (e *Engine) Abandon(f seam.Fence, claimID string) error {
	return e.claimCall(f, Call{Method: "Abandon", Op: claimID})
}

// Preparing records its call.
func (e *Engine) Preparing(ref seam.ClaimRef) error {
	return e.claimCall(ref.Fence, Call{Method: "Preparing", Op: ref.ClaimID})
}

// WorktreeStep records its call.
func (e *Engine) WorktreeStep(ref seam.ClaimRef, tree string, from, to seam.Disk, facts seam.TreeFacts) error {
	return e.claimCall(ref.Fence, Call{Method: "WorktreeStep", Op: tree, DiskFrom: from, DiskTo: to, Tree: facts})
}

// BranchTaken records its call; it answers name with -2 after it.
func (e *Engine) BranchTaken(ref seam.ClaimRef, tree, name string) (string, error) {
	if err := e.claimCall(ref.Fence, Call{Method: "BranchTaken", Op: tree, Name: name}); err != nil {
		return "", err
	}
	return name + "-2", nil
}

// History records its call; it answers no page.
func (e *Engine) History(ref seam.ClaimRef, _ string, _ int) (seam.HistoryPage, error) {
	return seam.HistoryPage{}, e.claimCall(ref.Fence, Call{Method: "History", Op: ref.ClaimID})
}

// Unprepared records its call.
func (e *Engine) Unprepared(ref seam.ClaimRef, reason string) error {
	return e.claimCall(ref.Fence, Call{Method: "Unprepared", Op: ref.ClaimID, Name: reason})
}

// Launched records its call.
func (e *Engine) Launched(ref seam.ClaimRef) error {
	return e.claimCall(ref.Fence, Call{Method: "Launched", Op: ref.ClaimID})
}

// Accept records its call; it answers the accept given.
func (e *Engine) Accept(ref seam.ClaimRef, a seam.Accepted) (seam.Accepted, error) {
	return a, e.claimCall(ref.Fence, Call{Method: "Accept", Op: ref.ClaimID, Accept: &a})
}

// Items records its call.
func (e *Engine) Items(ref seam.ClaimRef, w seam.ItemsWrite) error {
	return e.claimCall(ref.Fence, Call{Method: "Items", Op: ref.ClaimID, Items: &w})
}

// Give records its call, and answers GiveFor's items.
func (e *Engine) Give(ref seam.ClaimRef) ([]seam.Item, error) {
	if err := e.claimCall(ref.Fence, Call{Method: "Give", Op: ref.ClaimID}); err != nil || e.GiveFor == nil {
		return nil, err
	}
	return e.GiveFor(ref), nil
}

// Taken records its call.
func (e *Engine) Taken(ref seam.ClaimRef, items []string) error {
	return e.claimCall(ref.Fence, Call{Method: "Taken", Op: ref.ClaimID, Taken: slices.Clone(items)})
}

// Quiet records its call.
func (e *Engine) Quiet(ref seam.ClaimRef, since int64) error {
	return e.claimCall(ref.Fence, Call{Method: "Quiet", Op: ref.ClaimID, Since: since})
}

// End records its call.
func (e *Engine) End(ref seam.ClaimRef, end seam.Ended) error {
	return e.claimCall(ref.Fence, Call{Method: "End", Op: ref.ClaimID, End: &end})
}

// Reaped records its call.
func (e *Engine) Reaped(f seam.Fence, claimID string) error {
	return e.claimCall(f, Call{Method: "Reaped", Op: claimID})
}

// Pending records its call, and answers Work's.
func (e *Engine) Pending(f seam.Fence) (seam.Work, error) {
	e.record(Call{Method: "Pending"})
	if err := e.fenced(f); err != nil {
		return seam.Work{}, err
	}
	if e.Work != nil {
		return e.Work(), nil
	}
	return seam.Work{}, nil
}

// Settle records its call; it answers seam.ErrFence for another fence,
// and Fail's error.
func (e *Engine) Settle(f seam.Fence) error {
	return e.claimCall(f, Call{Method: "Settle"})
}

// Take records its call; it answers seam.ErrFence for another fence.
func (e *Engine) Take(f seam.Fence, request string) error {
	e.record(Call{Method: "Take", Op: request})
	return e.fenced(f)
}

// Answer records its call, with the answer; it answers seam.ErrFence for
// another fence, and AnswerErr's error.
func (e *Engine) Answer(f seam.Fence, request string, a seam.Answer) error {
	if err := e.fenced(f); err != nil {
		return err
	}
	if e.AnswerErr != nil {
		if err := e.AnswerErr(request, a); err != nil {
			e.record(Call{Method: "Answer", Op: request, Err: err})
			return err
		}
	}
	e.record(Call{Method: "Answer", Op: request, Answer: &a})
	return nil
}

// Answers are request's answers recorded.
func (e *Engine) Answers(request string) []seam.Answer {
	var out []seam.Answer
	for _, c := range e.Of("Answer") {
		if c.Op == request && c.Answer != nil {
			out = append(out, *c.Answer)
		}
	}
	return out
}

// SourceBegin records its call, and answers SourceFor's place; it answers
// seam.ErrFence for another fence.
func (e *Engine) SourceBegin(f seam.Fence, source string) (seam.SourceRef, error) {
	e.record(Call{Method: "SourceBegin", Op: source})
	ref := seam.SourceRef{Source: source}
	if e.SourceFor != nil {
		ref = e.SourceFor(source)
	}
	ref.Fence, ref.Source, ref.Observation = f, source, 1
	return ref, e.fenced(f)
}

// SourceChecked records its call, with the facts, asking Fail first; it
// answers seam.ErrFence for another fence.
func (e *Engine) SourceChecked(ref seam.SourceRef, facts seam.SourceFacts) error {
	return e.claimCall(ref.Fence, Call{Method: "SourceChecked", Op: ref.Source, Source: &facts, SourceRef: &ref})
}

// ProbeBegin records its call; it answers seam.ErrFence for another fence.
func (e *Engine) ProbeBegin(f seam.Fence) (seam.ProbeRef, error) {
	e.record(Call{Method: "ProbeBegin"})
	return seam.ProbeRef{Fence: f, Observation: 1, Setup: e.Setup}, e.fenced(f)
}

// Programs records its call; it answers seam.ErrFence for another fence.
func (e *Engine) Programs(ref seam.ProbeRef, _ []seam.Found) error {
	e.record(Call{Method: "Programs"})
	return e.fenced(ref.Fence)
}

// Models records its call; it answers seam.ErrFence for another fence.
func (e *Engine) Models(f seam.Fence, program string, models []core.Model, _ bool) error {
	e.record(Call{Method: "Models", Name: program, Models: models})
	return e.fenced(f)
}

// PlanRead records its call; it answers seam.ErrFence for another fence.
func (e *Engine) PlanRead(f seam.Fence, program, _ string, limits []core.PlanLimit) error {
	e.record(Call{Method: "PlanRead", Name: program, Limits: limits})
	return e.fenced(f)
}

// Arrived records its call: the tree, and the branch as its name.
func (e *Engine) Arrived(f seam.Fence, tree, branch string) error {
	e.record(Call{Method: "Arrived", Op: tree, Name: branch})
	return e.fenced(f)
}

// Observed records its call, and answers Disk's.
func (e *Engine) Observed(f seam.Fence, tree string, _ int64, facts seam.WorktreeFacts, owner string) (seam.Disk, error) {
	e.record(Call{Method: "Observed", Op: tree, Name: owner, Observed: &facts})
	if err := e.fenced(f); err != nil {
		return "", err
	}
	if e.Disk != nil {
		return e.Disk(tree, facts), nil
	}
	return seam.DiskUnknown, nil
}

// Quarantine records its call.
func (e *Engine) Quarantine(f seam.Fence, q seam.QuarantineRow) error {
	return e.claimCall(f, Call{Method: "Quarantine", Op: q.Record.ID, Quarantine: &q})
}

// Unquarantined records its call; it answers seam.ErrFence for another fence.
func (e *Engine) Unquarantined(f seam.Fence, record string) error {
	e.record(Call{Method: "Unquarantined", Op: record})
	return e.fenced(f)
}

// Recovery records its call; it answers seam.ErrFence for another fence.
func (e *Engine) Recovery(f seam.Fence, cursor string) (seam.RecoveryPage, error) {
	e.record(Call{Method: "Recovery", Op: cursor})
	if err := e.fenced(f); err != nil {
		return seam.RecoveryPage{}, err
	}
	if e.RecoveryFor != nil {
		return e.RecoveryFor(cursor), nil
	}
	return seam.RecoveryPage{}, nil
}
