package runner

import (
	"errors"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/seam/seamtest"
)

// R23: a fence refused on any call (here a new branch name's) stops the
// whole runner, not only the claim that made it.
func TestAFenceRefusedOnAnyCallStopsTheRunner(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	g, repo := w.treeGrant("SVA-12")
	git(t, repo, "branch", g.Tree.Branch) // the name is git's already: BranchTaken is asked
	w.eng.SetFail(func(c seamtest.Call) error {
		if c.Method == "BranchTaken" {
			return seam.ErrFence
		}
		return nil
	})
	w.request(g)
	w.serve()
	select {
	case err := <-w.done:
		w.cancel = nil
		if !errors.Is(err, seam.ErrFence) {
			t.Fatalf("Run answered %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the runner went on after a refused fence")
	}
}

// R24: the abandonment of a grant of unknown result is joined: Run does
// not return while it may still write.
func TestAnAbandonmentInFlightIsJoinedBeforeRunReturns(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "claude", working)
	w.eng.GrantFor = func(string) (*seam.Grant, seam.Wait, error) {
		return nil, seam.Wait{}, errors.New("the connection dropped")
	}
	inAbandon, release := make(chan struct{}), make(chan struct{})
	w.eng.SetFail(func(c seamtest.Call) error {
		if c.Method == "Abandon" {
			select {
			case inAbandon <- struct{}{}:
			default:
			}
			<-release
		}
		return nil
	})
	w.serve()
	select {
	case <-inAbandon:
	case <-time.After(10 * time.Second):
		t.Fatal("no abandonment")
	}
	w.cancel()
	w.cancel = nil
	select {
	case <-w.done:
		close(release)
		t.Fatal("Run returned with an abandonment writing")
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	select {
	case <-w.done:
	case <-time.After(10 * time.Second):
		t.Fatal("the runner did not stop")
	}
}
