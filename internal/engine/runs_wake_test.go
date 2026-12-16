package engine_test

import (
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestACapSaysWhenItLifts: a run an agent asked for past a cap does not
// start, and says when enough of the runs counted will have left the hour
// for one more: the cap on the task, and the cap on the agent in all; the
// outlook of an agent's words says the same.
func TestACapSaysWhenItLifts(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia := w.person("mia")
		alpha := w.agent("alpha")
		beta := w.agent("beta")
		gamma := w.agent("gamma")
		for range 2 {
			w.do(mia, "task.create", M{"project": "SVA", "title": "Port a level"})
		}
		w.do(mia, "comment.create", M{"task": "SVA-1", "body": "@alpha draw it"})
		claim := w.claim(w.computer(mia, "SVA"))
		now := w.e.Now()
		hour := time.Hour.Milliseconds()

		// Four of beta's on the task, a second apart: one more once the
		// oldest has left the hour.
		w.ownRunsOf(beta, "SVA-1", 4, 1)
		if _, err := w.asRun(alpha, claim.Run.ID, "comment.create", M{"task": "SVA-1", "body": "@beta your turn"}); err != nil {
			t.Fatal(err)
		}
		r := w.runsOf(beta)
		if last := r[len(r)-1]; last.Reason != core.RunCapped || last.ResetsAt != now-4000+hour {
			t.Fatalf("past the cap on the task: %+v, want it to lift at %d", last, now-4000+hour)
		}
		o, err := engine.RunOutlook(w.ctx(), w.db(), w.member(beta), mia, true, w.task("SVA-1"), w.e.Now())
		if err != nil || o.Outlook != core.RunCapped || o.Until != now-4000+hour {
			t.Fatalf("the outlook past the cap: %+v, %v", o, err)
		}

		// Twelve of gamma's on another task: one more once the oldest has.
		w.ownRunsOf(gamma, "SVA-2", 12, 1)
		if _, err := w.asRun(alpha, claim.Run.ID, "comment.create", M{"task": "SVA-1", "body": "@gamma your turn"}); err != nil {
			t.Fatal(err)
		}
		r = w.runsOf(gamma)
		if last := r[len(r)-1]; last.Reason != core.RunCapped || last.ResetsAt != now-12000+hour {
			t.Fatalf("past the agent's cap: %+v, want it to lift at %d", last, now-12000+hour)
		}
	})
}
