// The fence guard (§4.2): every call to the engine goes through it. A
// call after the hold was lost is not made (seam.ErrFence at once), and
// a refused fence on any call fail-stops the runner then and there,
// whoever made it, before its caller acts on anything else.

package runner

import (
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/runner/seam"
)

// guarded is the runner's engine: d.Engine behind the fence guard.
type guarded struct {
	e seam.Engine
	r *Runner
}

var _ seam.Engine = guarded{}

// lost is ErrFence when the hold is lost: no call is made then.
func (g guarded) lost() error {
	if g.r.holdLost() {
		return seam.ErrFence
	}
	return nil
}

// seenAs passes err of the engine's method on, fail-stopping on a
// refused fence; a refusal of anything else is said in the server's log
// (WARN), what refused and why.
func (g guarded) seenAs(method string, err error) error {
	if g.r.fenced(err) {
		return err
	}
	if ref, ok := seam.AsRefused(err); ok && g.r.refusalNew(method, ref.Reason) {
		g.r.log.Warn("the engine refused a call", "call", method, "reason", ref.Reason, "err", err)
	}
	return err
}

// refusalQuiet is how long the same refusal of the same call is not said
// again: one asked each round would fill the log.
const refusalQuiet = 10 * time.Minute

// refusalNew says whether a refusal of method for reason is to be said:
// not when it was said within refusalQuiet.
func (r *Runner) refusalNew(method, reason string) bool {
	r.saidMu.Lock()
	defer r.saidMu.Unlock()
	key, now := method+"/"+reason, time.Now()
	if at, ok := r.refusalsSaid[key]; ok && now.Sub(at) < refusalQuiet {
		return false
	}
	if r.refusalsSaid == nil {
		r.refusalsSaid = map[string]time.Time{}
	}
	r.refusalsSaid[key] = now
	return true
}

func (g guarded) Grant(fence seam.Fence, claimID string) (*seam.Grant, seam.Wait, error) {
	if err := g.lost(); err != nil {
		return nil, seam.Wait{}, err
	}
	v0, v1, err := g.e.Grant(fence, claimID)
	return v0, v1, g.seenAs("Grant", err)
}

func (g guarded) Abandon(fence seam.Fence, claimID string) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seenAs("Abandon", g.e.Abandon(fence, claimID))
}

func (g guarded) Preparing(ref seam.ClaimRef) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seenAs("Preparing", g.e.Preparing(ref))
}

func (g guarded) WorktreeStep(ref seam.ClaimRef, tree string, from, to seam.Disk, facts seam.TreeFacts) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seenAs("WorktreeStep", g.e.WorktreeStep(ref, tree, from, to, facts))
}

func (g guarded) BranchTaken(ref seam.ClaimRef, tree, name string) (string, error) {
	if err := g.lost(); err != nil {
		return "", err
	}
	v0, err := g.e.BranchTaken(ref, tree, name)
	return v0, g.seenAs("BranchTaken", err)
}

func (g guarded) History(ref seam.ClaimRef, cursor string, maxBytes int) (seam.HistoryPage, error) {
	if err := g.lost(); err != nil {
		return seam.HistoryPage{}, err
	}
	v0, err := g.e.History(ref, cursor, maxBytes)
	return v0, g.seenAs("History", err)
}

func (g guarded) Unprepared(ref seam.ClaimRef, reason string) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seenAs("Unprepared", g.e.Unprepared(ref, reason))
}

func (g guarded) Launched(ref seam.ClaimRef) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seenAs("Launched", g.e.Launched(ref))
}

func (g guarded) Accept(ref seam.ClaimRef, a seam.Accepted) (seam.Accepted, error) {
	if err := g.lost(); err != nil {
		return seam.Accepted{}, err
	}
	v0, err := g.e.Accept(ref, a)
	return v0, g.seenAs("Accept", err)
}

func (g guarded) Items(ref seam.ClaimRef, w seam.ItemsWrite) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seenAs("Items", g.e.Items(ref, w))
}

func (g guarded) Give(ref seam.ClaimRef) ([]seam.Item, error) {
	if err := g.lost(); err != nil {
		return nil, err
	}
	v0, err := g.e.Give(ref)
	return v0, g.seenAs("Give", err)
}

func (g guarded) Taken(ref seam.ClaimRef, items []string) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seenAs("Taken", g.e.Taken(ref, items))
}

func (g guarded) Quiet(ref seam.ClaimRef, since int64) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seenAs("Quiet", g.e.Quiet(ref, since))
}

func (g guarded) End(ref seam.ClaimRef, e seam.Ended) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seenAs("End", g.e.End(ref, e))
}

func (g guarded) Reaped(fence seam.Fence, claimID string) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seenAs("Reaped", g.e.Reaped(fence, claimID))
}

func (g guarded) Pending(fence seam.Fence) (seam.Work, error) {
	if err := g.lost(); err != nil {
		return seam.Work{}, err
	}
	v0, err := g.e.Pending(fence)
	return v0, g.seenAs("Pending", err)
}

func (g guarded) Settle(fence seam.Fence) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seenAs("Settle", g.e.Settle(fence))
}

func (g guarded) Take(fence seam.Fence, request string) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seenAs("Take", g.e.Take(fence, request))
}

func (g guarded) Answer(fence seam.Fence, request string, a seam.Answer) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seenAs("Answer", g.e.Answer(fence, request, a))
}

func (g guarded) SourceBegin(fence seam.Fence, source string) (seam.SourceRef, error) {
	if err := g.lost(); err != nil {
		return seam.SourceRef{}, err
	}
	v0, err := g.e.SourceBegin(fence, source)
	return v0, g.seenAs("SourceBegin", err)
}

func (g guarded) SourceChecked(ref seam.SourceRef, f seam.SourceFacts) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seenAs("SourceChecked", g.e.SourceChecked(ref, f))
}

func (g guarded) ProbeBegin(fence seam.Fence) (seam.ProbeRef, error) {
	if err := g.lost(); err != nil {
		return seam.ProbeRef{}, err
	}
	v0, err := g.e.ProbeBegin(fence)
	return v0, g.seenAs("ProbeBegin", err)
}

func (g guarded) Programs(ref seam.ProbeRef, found []seam.Found) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seenAs("Programs", g.e.Programs(ref, found))
}

func (g guarded) Models(fence seam.Fence, program string, models []core.Model, signedIn bool) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seenAs("Models", g.e.Models(fence, program, models, signedIn))
}

func (g guarded) PlanRead(fence seam.Fence, program, setup string, limits []core.PlanLimit) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seenAs("PlanRead", g.e.PlanRead(fence, program, setup, limits))
}

func (g guarded) Observed(fence seam.Fence, tree string, version int64, facts seam.WorktreeFacts, owner string) (seam.Disk, error) {
	if err := g.lost(); err != nil {
		return "", err
	}
	v0, err := g.e.Observed(fence, tree, version, facts, owner)
	return v0, g.seenAs("Observed", err)
}

func (g guarded) Arrived(fence seam.Fence, tree, branch string) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seenAs("Arrived", g.e.Arrived(fence, tree, branch))
}

func (g guarded) Start(fence seam.Fence, op seam.OpStart) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seenAs("Start", g.e.Start(fence, op))
}

func (g guarded) Step(fence seam.Fence, op string, from, to seam.StepName, facts seam.StepFacts) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seenAs("Step", g.e.Step(fence, op, from, to, facts))
}

func (g guarded) Finish(fence seam.Fence, op string, o seam.Outcome) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seenAs("Finish", g.e.Finish(fence, op, o))
}

func (g guarded) Quarantine(fence seam.Fence, q seam.QuarantineRow) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seenAs("Quarantine", g.e.Quarantine(fence, q))
}

func (g guarded) Unquarantined(fence seam.Fence, record string) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seenAs("Unquarantined", g.e.Unquarantined(fence, record))
}

func (g guarded) Recovery(fence seam.Fence, cursor string) (seam.RecoveryPage, error) {
	if err := g.lost(); err != nil {
		return seam.RecoveryPage{}, err
	}
	v0, err := g.e.Recovery(fence, cursor)
	return v0, g.seenAs("Recovery", err)
}
