// Work that was merged into one branch and that a task waits to see in
// another (seam.Arrival): whether it got there. Only a yes is told: until
// then it is looked for again each round.

package runner

import (
	"context"
	"errors"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
)

// arrivalFetch is how often, at most, a branch that work is awaited in is
// fetched from origin: it may be merged there by others.
const arrivalFetch = time.Minute

// checkArrival looks for a's work in its branch, as last seen here and then
// as origin has it, and tells the engine once it is there.
func (r *Runner) checkArrival(ctx context.Context, a seam.Arrival) {
	g := r.gitRun("arrival/"+a.Tree, nil).In(a.Source.Path, r.env)
	there := holds(ctx, g, a)
	if !there && r.fetchDue(a.Source.ID+" "+a.Branch) && r.fetchArrival(ctx, g, a) {
		there = holds(ctx, g, a)
	}
	if !there || ctx.Err() != nil {
		return
	}
	if err := r.retry(ctx, "arrived", func() error { return r.eng.Arrived(r.d.Fence, a.Tree, a.Branch) }); err != nil {
		r.log.Warn("that work reached its branch was not written", "tree", a.Tree, "branch", a.Branch, "err", err)
	}
}

// holds says whether the branch a is awaited in holds its work: the one a
// tree of it would start from, so for one not there yet, its project's.
func holds(ctx context.Context, g place.GitCall, a seam.Arrival) bool {
	b, err := place.FindBase(ctx, g, a.Branch)
	if errors.Is(err, place.ErrNoBranch) {
		b, err = place.FindBase(ctx, g, a.Source.Base)
	}
	return err == nil && g.OK(ctx, "merge-base", "--is-ancestor", a.Head, b.Commit)
}

// fetchArrival fetches the branch a is awaited in; it says whether it did.
func (r *Runner) fetchArrival(ctx context.Context, g place.GitCall, a seam.Arrival) bool {
	if a.Source.AuthMissing || !place.HasOrigin(ctx, g) {
		return false
	}
	if a.Source.AuthToken != "" {
		if err := r.registerGitToken(a.Source.AuthToken); err != nil {
			r.log.Warn("a branch was not fetched", "branch", a.Branch, "err", err)
			return false
		}
		g.AuthToken = a.Source.AuthToken
	}
	if err := place.FetchBase(ctx, g, a.Branch); err != nil {
		// Off the network, or a branch that is here alone: looked at as it is.
		r.log.Debug("a branch was not fetched", "branch", a.Branch, "err", place.GitWords(err))
		return false
	}
	return true
}

// fetchDue says whether what key names may be fetched again, and marks it
// fetched now.
func (r *Runner) fetchDue(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.d.Clock.Now()
	if last, ok := r.fetched[key]; ok && now.Sub(last) < arrivalFetch {
		return false
	}
	r.fetched[key] = now
	return true
}
