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
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia := w.person("mia")
		alpha := w.agent("alpha")
		beta := w.agent("beta")
		gamma := w.agent("gamma")
		for range 2 {
			w.do(mia, "task.create", M{"project": "SVA", "title": "Port a level"})
		}
		w.do(mia, "message.create", M{"task": "SVA-1", "body": "@alpha draw it"})
		claim := w.claim(w.ready("SVA"))
		now := w.e.Now()
		hour := time.Hour.Milliseconds()

		// Four of beta's on the task, a second apart: one more once the
		// oldest has left the hour.
		w.ownRunsOf(beta, "SVA-1", 4, 1)
		if _, err := w.asRun(alpha, claim.Run.ID, "message.create", M{"task": "SVA-1", "body": "@beta your turn"}); err != nil {
			t.Fatal(err)
		}
		r := w.runsOf(beta)
		if last := r[len(r)-1]; last.Reason != core.RunCapped || last.ResetsAt != now-4000+hour+1 {
			t.Fatalf("past the cap on the task: %+v, want it to lift at %d", last, now-4000+hour+1)
		}
		o, err := w.e.RunOutlook(w.ctx(), w.db(), w.member(beta), mia, true, engine.TaskWork(w.task("SVA-1")), w.e.Now())
		if err != nil || o.Outlook != core.RunCapped || o.Until != now-4000+hour+1 {
			t.Fatalf("the outlook past the cap: %+v, %v", o, err)
		}

		// Forty of gamma's on another task: one more once the oldest has.
		w.ownRunsOf(gamma, "SVA-2", outcomeCapForTest, 1)
		if _, err := w.asRun(alpha, claim.Run.ID, "message.create", M{"task": "SVA-1", "body": "@gamma your turn"}); err != nil {
			t.Fatal(err)
		}
		r = w.runsOf(gamma)
		if last := r[len(r)-1]; last.Reason != core.RunCapped || last.ResetsAt != now-outcomeCapForTest*1000+hour+1 {
			t.Fatalf("past the agent's cap: %+v, want it to lift at %d", last, now-outcomeCapForTest*1000+hour+1)
		}

		// A millisecond before the time said, the cap on the task still
		// holds; at the time said, an agent's words start beta.
		k.pass(time.Duration(now-4000+hour-w.e.Now()) * time.Millisecond)
		o, err = w.e.RunOutlook(w.ctx(), w.db(), w.member(beta), mia, true, engine.TaskWork(w.task("SVA-1")), w.e.Now())
		if err != nil || o.Outlook != core.RunCapped {
			t.Fatalf("a millisecond before the cap lifts: %+v, %v", o, err)
		}
		k.pass(time.Millisecond)
		o, err = w.e.RunOutlook(w.ctx(), w.db(), w.member(beta), mia, true, engine.TaskWork(w.task("SVA-1")), w.e.Now())
		if err != nil || o.Outlook == core.RunCapped {
			t.Fatalf("at the time the cap lifts: %+v, %v", o, err)
		}
	})
}

// TestACapReadAfterItsRunsStoppedCounting: the cap is read from the runs
// that count as they are when it is read: runs that stopped counting (never
// claimed after all) leave no cap and no time, and the read never fails.
func TestACapReadAfterItsRunsStoppedCounting(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia := w.person("mia")
		beta := w.agent("beta")
		w.do(mia, "task.create", M{"project": "SVA", "title": "Port a level"})
		w.ownRunsOf(beta, "SVA-1", 12, 1)
		o, err := w.e.RunOutlook(w.ctx(), w.db(), w.member(beta), mia, true, engine.TaskWork(w.task("SVA-1")), w.e.Now())
		if err != nil || o.Outlook != core.RunCapped {
			t.Fatalf("past both caps: %+v, %v", o, err)
		}
		// All but three stop counting: below both caps, nothing is said.
		var runs []core.Run
		if err := w.db().List(w.ctx(), &runs, store.Q{Where: []store.Cond{store.Eq("agent_id", beta)}, Order: "requested_at,id"}); err != nil {
			t.Fatal(err)
		}
		for _, run := range runs[:9] {
			if _, err := w.db().Update(w.ctx(), "runs", map[string]any{"claimed_at": nil, "state": core.RunStopped}, store.Eq("id", run.ID)); err != nil {
				t.Fatal(err)
			}
		}
		o, err = w.e.RunOutlook(w.ctx(), w.db(), w.member(beta), mia, true, engine.TaskWork(w.task("SVA-1")), w.e.Now())
		if err != nil || o.Outlook == core.RunCapped || o.Until != 0 {
			t.Fatalf("with three runs counting: %+v, %v", o, err)
		}
	})
}
