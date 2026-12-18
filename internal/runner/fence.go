// The fence guard (§4.2): every call to the engine goes through it. A
// call after the hold was lost is not made (seam.ErrFence at once), and
// a refused fence on any call fail-stops the runner then and there,
// whoever made it, before its caller acts on anything else.

package runner

import "github.com/agrigoryan/quadit/internal/runner/seam"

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

// seen passes err on, fail-stopping on a refused fence.
func (g guarded) seen(err error) error {
	g.r.fenced(err)
	return err
}

func (g guarded) Grant(fence seam.Fence, claimID string) (*seam.Grant, seam.Wait, error) {
	if err := g.lost(); err != nil {
		return nil, seam.Wait{}, err
	}
	v0, v1, err := g.e.Grant(fence, claimID)
	return v0, v1, g.seen(err)
}

func (g guarded) Abandon(fence seam.Fence, claimID string) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seen(g.e.Abandon(fence, claimID))
}

func (g guarded) Preparing(ref seam.ClaimRef) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seen(g.e.Preparing(ref))
}

func (g guarded) WorktreeStep(ref seam.ClaimRef, tree string, from, to seam.Disk, facts seam.TreeFacts) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seen(g.e.WorktreeStep(ref, tree, from, to, facts))
}

func (g guarded) BranchTaken(ref seam.ClaimRef, tree, name string) (string, error) {
	if err := g.lost(); err != nil {
		return "", err
	}
	v0, err := g.e.BranchTaken(ref, tree, name)
	return v0, g.seen(err)
}

func (g guarded) History(ref seam.ClaimRef, cursor string, maxBytes int) (seam.HistoryPage, error) {
	if err := g.lost(); err != nil {
		return seam.HistoryPage{}, err
	}
	v0, err := g.e.History(ref, cursor, maxBytes)
	return v0, g.seen(err)
}

func (g guarded) Unprepared(ref seam.ClaimRef, reason string) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seen(g.e.Unprepared(ref, reason))
}

func (g guarded) Launched(ref seam.ClaimRef) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seen(g.e.Launched(ref))
}

func (g guarded) Accept(ref seam.ClaimRef, a seam.Accepted) (seam.Accepted, error) {
	if err := g.lost(); err != nil {
		return seam.Accepted{}, err
	}
	v0, err := g.e.Accept(ref, a)
	return v0, g.seen(err)
}

func (g guarded) Items(ref seam.ClaimRef, w seam.ItemsWrite) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seen(g.e.Items(ref, w))
}

func (g guarded) End(ref seam.ClaimRef, e seam.Ended) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seen(g.e.End(ref, e))
}

func (g guarded) Reaped(fence seam.Fence, claimID string) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seen(g.e.Reaped(fence, claimID))
}

func (g guarded) Pending(fence seam.Fence) (seam.Work, error) {
	if err := g.lost(); err != nil {
		return seam.Work{}, err
	}
	v0, err := g.e.Pending(fence)
	return v0, g.seen(err)
}

func (g guarded) Settle(fence seam.Fence) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seen(g.e.Settle(fence))
}

func (g guarded) Take(fence seam.Fence, request string) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seen(g.e.Take(fence, request))
}

func (g guarded) Answer(fence seam.Fence, request string, a seam.Answer) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seen(g.e.Answer(fence, request, a))
}

func (g guarded) SourceBegin(fence seam.Fence, source string) (seam.SourceRef, error) {
	if err := g.lost(); err != nil {
		return seam.SourceRef{}, err
	}
	v0, err := g.e.SourceBegin(fence, source)
	return v0, g.seen(err)
}

func (g guarded) SourceChecked(ref seam.SourceRef, f seam.SourceFacts) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seen(g.e.SourceChecked(ref, f))
}

func (g guarded) ProbeBegin(fence seam.Fence) (seam.ProbeRef, error) {
	if err := g.lost(); err != nil {
		return seam.ProbeRef{}, err
	}
	v0, err := g.e.ProbeBegin(fence)
	return v0, g.seen(err)
}

func (g guarded) Programs(ref seam.ProbeRef, found []seam.Found) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seen(g.e.Programs(ref, found))
}

func (g guarded) Observed(fence seam.Fence, tree string, version int64, facts seam.WorktreeFacts, owner string) (seam.Disk, error) {
	if err := g.lost(); err != nil {
		return "", err
	}
	v0, err := g.e.Observed(fence, tree, version, facts, owner)
	return v0, g.seen(err)
}

func (g guarded) Start(fence seam.Fence, op seam.OpStart) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seen(g.e.Start(fence, op))
}

func (g guarded) Step(fence seam.Fence, op string, from, to seam.StepName, facts seam.StepFacts) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seen(g.e.Step(fence, op, from, to, facts))
}

func (g guarded) Finish(fence seam.Fence, op string, o seam.Outcome) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seen(g.e.Finish(fence, op, o))
}

func (g guarded) Quarantine(fence seam.Fence, q seam.QuarantineRow) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seen(g.e.Quarantine(fence, q))
}

func (g guarded) Unquarantined(fence seam.Fence, record string) error {
	if err := g.lost(); err != nil {
		return err
	}
	return g.seen(g.e.Unquarantined(fence, record))
}

func (g guarded) Recovery(fence seam.Fence, cursor string) (seam.RecoveryPage, error) {
	if err := g.lost(); err != nil {
		return seam.RecoveryPage{}, err
	}
	v0, err := g.e.Recovery(fence, cursor)
	return v0, g.seen(err)
}
