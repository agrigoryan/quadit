// Package seamtest is a recording fake of seam.Engine, for tests only:
// it keeps every call, each operation's steps and outcome, and fails a
// step or a finish when a test says so. It decides nothing an engine
// decides beyond what a test sets.
package seamtest

import (
	"fmt"
	"slices"
	"sync"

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

// The other methods record their call and answer nothing.

// Grant records its call; it answers seam.ErrFence for another fence.
func (e *Engine) Grant(f seam.Fence, claimID string) (*seam.Grant, seam.Wait, error) {
	e.record(Call{Method: "Grant", Op: claimID})
	return nil, seam.Wait{}, e.fenced(f)
}

// Abandon records its call; it answers seam.ErrFence for another fence.
func (e *Engine) Abandon(f seam.Fence, claimID string) error {
	e.record(Call{Method: "Abandon", Op: claimID})
	return e.fenced(f)
}

// Preparing records its call; it answers seam.ErrFence for another fence.
func (e *Engine) Preparing(ref seam.ClaimRef) error {
	e.record(Call{Method: "Preparing", Op: ref.ClaimID})
	return e.fenced(ref.Fence)
}

// WorktreeStep records its call; it answers seam.ErrFence for another fence.
func (e *Engine) WorktreeStep(ref seam.ClaimRef, tree string, _, _ seam.Disk, _ seam.TreeFacts) error {
	e.record(Call{Method: "WorktreeStep", Op: tree})
	return e.fenced(ref.Fence)
}

// BranchTaken records its call; it answers seam.ErrFence for another fence.
func (e *Engine) BranchTaken(ref seam.ClaimRef, tree, name string) (string, error) {
	e.record(Call{Method: "BranchTaken", Op: tree})
	return name + "-2", e.fenced(ref.Fence)
}

// History records its call; it answers seam.ErrFence for another fence.
func (e *Engine) History(ref seam.ClaimRef, _ string, _ int) (seam.HistoryPage, error) {
	e.record(Call{Method: "History", Op: ref.ClaimID})
	return seam.HistoryPage{}, e.fenced(ref.Fence)
}

// Launched records its call; it answers seam.ErrFence for another fence.
func (e *Engine) Launched(ref seam.ClaimRef) error {
	e.record(Call{Method: "Launched", Op: ref.ClaimID})
	return e.fenced(ref.Fence)
}

// Accept records its call; it answers seam.ErrFence for another fence.
func (e *Engine) Accept(ref seam.ClaimRef, a seam.Accepted) (seam.Accepted, error) {
	e.record(Call{Method: "Accept", Op: ref.ClaimID})
	return a, e.fenced(ref.Fence)
}

// Items records its call; it answers seam.ErrFence for another fence.
func (e *Engine) Items(ref seam.ClaimRef, _ seam.ItemsWrite) error {
	e.record(Call{Method: "Items", Op: ref.ClaimID})
	return e.fenced(ref.Fence)
}

// End records its call; it answers seam.ErrFence for another fence.
func (e *Engine) End(ref seam.ClaimRef, _ seam.Ended) error {
	e.record(Call{Method: "End", Op: ref.ClaimID})
	return e.fenced(ref.Fence)
}

// Reaped records its call; it answers seam.ErrFence for another fence.
func (e *Engine) Reaped(f seam.Fence, claimID string) error {
	e.record(Call{Method: "Reaped", Op: claimID})
	return e.fenced(f)
}

// Pending records its call; it answers seam.ErrFence for another fence.
func (e *Engine) Pending(f seam.Fence) (seam.Work, error) {
	e.record(Call{Method: "Pending"})
	return seam.Work{}, e.fenced(f)
}

// Settle records its call; it answers seam.ErrFence for another fence.
func (e *Engine) Settle(f seam.Fence) error {
	e.record(Call{Method: "Settle"})
	return e.fenced(f)
}

// Take records its call; it answers seam.ErrFence for another fence.
func (e *Engine) Take(f seam.Fence, request string) error {
	e.record(Call{Method: "Take", Op: request})
	return e.fenced(f)
}

// Answer records its call; it answers seam.ErrFence for another fence.
func (e *Engine) Answer(f seam.Fence, request string, _ seam.Answer) error {
	e.record(Call{Method: "Answer", Op: request})
	return e.fenced(f)
}

// SourceBegin records its call; it answers seam.ErrFence for another fence.
func (e *Engine) SourceBegin(f seam.Fence, source string) (seam.SourceRef, error) {
	e.record(Call{Method: "SourceBegin", Op: source})
	return seam.SourceRef{Fence: f, Source: source, Observation: 1}, e.fenced(f)
}

// SourceChecked records its call; it answers seam.ErrFence for another fence.
func (e *Engine) SourceChecked(ref seam.SourceRef, _ seam.SourceFacts) error {
	e.record(Call{Method: "SourceChecked", Op: ref.Source})
	return e.fenced(ref.Fence)
}

// ProbeBegin records its call; it answers seam.ErrFence for another fence.
func (e *Engine) ProbeBegin(f seam.Fence) (seam.ProbeRef, error) {
	e.record(Call{Method: "ProbeBegin"})
	return seam.ProbeRef{Fence: f, Observation: 1}, e.fenced(f)
}

// Programs records its call; it answers seam.ErrFence for another fence.
func (e *Engine) Programs(ref seam.ProbeRef, _ []seam.Found) error {
	e.record(Call{Method: "Programs"})
	return e.fenced(ref.Fence)
}

// Observed records its call; it answers seam.ErrFence for another fence.
func (e *Engine) Observed(f seam.Fence, tree string, _ int64, _ seam.WorktreeFacts, _ string) (seam.Disk, error) {
	e.record(Call{Method: "Observed", Op: tree})
	return seam.DiskUnknown, e.fenced(f)
}

// Quarantine records its call; it answers seam.ErrFence for another fence.
func (e *Engine) Quarantine(f seam.Fence, q seam.QuarantineRow) error {
	e.record(Call{Method: "Quarantine", Op: q.Record.ID})
	return e.fenced(f)
}

// Unquarantined records its call; it answers seam.ErrFence for another fence.
func (e *Engine) Unquarantined(f seam.Fence, record string) error {
	e.record(Call{Method: "Unquarantined", Op: record})
	return e.fenced(f)
}

// Recovery records its call; it answers seam.ErrFence for another fence.
func (e *Engine) Recovery(f seam.Fence, cursor string) (seam.RecoveryPage, error) {
	e.record(Call{Method: "Recovery", Op: cursor})
	return seam.RecoveryPage{}, e.fenced(f)
}
