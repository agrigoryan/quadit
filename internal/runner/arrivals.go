// Work that was merged into one branch and that a task waits to see in
// another (seam.Arrival): whether it got there. Only a yes is told: until
// then it is looked for again each round.

package runner

import (
	"context"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/place"
	"github.com/agrigoryan/quadit/internal/runner/seam"
)

// arrivalFetch is how often, at most, a branch that work is awaited in is
// fetched from origin: it may be merged there by others.
const arrivalFetch = time.Minute

// checkArrival looks for a's work in its branch and tells the engine once it
// is there: in the branch as last seen here, and then, now and again, in
// what work that goes into it would start from, origin asked.
func (r *Runner) checkArrival(ctx context.Context, a seam.Arrival) {
	if err := opSourceCheck(a.Source)(); err != nil {
		return // not the repository the work is in: the source's own check says so
	}
	g := r.gitRun("arrival/"+a.Tree, nil).In(a.Source.Path, r.env)
	holds := func(b place.Base, err error) bool {
		return err == nil && g.OK(ctx, "merge-base", "--is-ancestor", a.Head, b.Commit)
	}
	if !holds(place.FindBase(ctx, g, a.Branch)) {
		if place.HasOrigin(ctx, g) && (a.Source.AuthMissing || !r.fetchDue(a.Source.ID+" "+a.Branch)) {
			return
		}
		if err := r.registerGitToken(a.Source.AuthToken); err != nil {
			r.log.Warn("a branch was not fetched", "branch", a.Branch, "err", err)
			return
		}
		fetch := g
		fetch.AuthToken = a.Source.AuthToken
		if !holds(place.StartOf(ctx, fetch, a.Branch, a.Source.Base, func(name string, err error) {
			r.log.Debug("a branch was not fetched", "branch", name, "err", place.GitWords(err))
		})) {
			return
		}
	}
	if err := r.retry(ctx, "arrived", func() error { return r.eng.Arrived(r.d.Fence, a.Tree, a.Branch) }); err != nil {
		r.log.Warn("that work reached its branch was not written", "tree", a.Tree, "branch", a.Branch, "err", err)
	}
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
