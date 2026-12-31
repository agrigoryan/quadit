package engine_test

import (
	"fmt"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// toldCircles is how many times mia's inbox says now that agents go in
// circles.
func (w *world) toldCircles(person string) int {
	return w.rows("notifications", store.Eq("user_id", person), store.Eq("type", core.NoteCircles), store.Null("archived_at"))
}

// pass has whoever is at work on the task key pass it to the other, until no
// run starts: how many runs that took.
func (w *world) pass(comp host, key string, other map[string]string) int {
	w.t.Helper()
	for n := 0; ; n++ {
		c, _ := w.grant()
		if c == nil {
			return n
		}
		if n > 40 {
			w.t.Fatal("the agents go on without end")
		}
		run := w.run(c.Run.ID)
		if _, err := w.asRun(run.AgentID, run.ID, "message.create", M{"task": key, "body": other[run.AgentID] + " your turn"}); err != nil {
			w.t.Fatal(err)
		}
		w.finish(comp, c, "Passed on.")
	}
}

// TestAgentsPassingATaskRoundAreStopped: two agents that keep waking each
// other on a task are stopped; the person it was for is told once, and
// Continue lets them go on as long again.
func TestAgentsPassingATaskRoundAreStopped(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia, alpha, beta := w.person("mia"), w.agent("alpha"), w.agent("beta")
		key := w.do(mia, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		comp := w.ready("SVA")
		other := map[string]string{alpha: "@beta", beta: "@alpha"}
		if n := w.pass(comp, key, other); n != 13 { // mia's own and twelve that agents asked for
			t.Fatalf("they passed it %d times", n)
		}
		var stopped []core.Run
		if err := w.db().List(w.ctx(), &stopped, store.Where(store.Eq("reason", core.RunCircles))); err != nil {
			t.Fatal(err)
		}
		if len(stopped) != 1 || stopped[0].State != core.RunNotStarted || w.toldCircles(mia) != 1 {
			t.Fatalf("stopped: %+v, told %d times", stopped, w.toldCircles(mia))
		}
		if _, err := w.try(w.owner.ID, "run.retry", M{"id": stopped[0].ID}); err == nil {
			t.Fatal("someone it was not for said to go on")
		}
		w.do(mia, "run.retry", M{"id": stopped[0].ID})
		if w.toldCircles(mia) != 0 {
			t.Fatal("it goes on, and the inbox still says it is stopped")
		}
		if n := w.pass(comp, key, other); n != 13 || w.toldCircles(mia) != 1 {
			t.Fatalf("told to go on, they passed it %d more times, told %d", n, w.toldCircles(mia))
		}
	})
}

// TestWorkThatMovesIsNotInCircles: a line of work in which something new was
// committed since, one of another person's words, and one with many runs
// spread over tasks, go on.
func TestWorkThatMovesIsNotInCircles(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia, beta := w.person("mia"), w.agent("beta")
		w.agent("alpha")
		key := w.do(mia, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		c := w.claim(w.ready("SVA"))
		asks := func(title string) core.Run {
			t.Helper()
			res, err := w.asRun(w.run(c.Run.ID).AgentID, c.Run.ID, "task.create", M{"project": "SVA", "title": title, "assignee": "@beta"})
			if err != nil {
				t.Fatal(err)
			}
			for _, run := range w.runsOf(beta) {
				if run.ThreadID == w.task(res.Key).ThreadID {
					return run
				}
			}
			t.Fatal("nothing was asked")
			return core.Run{}
		}
		for i := range 15 { // twelve to a task, 180 in all, and those of another line
			sub := w.do(mia, "task.create", M{"project": "SVA", "title": fmt.Sprint("Part ", i)}).Key
			w.roundsOf(beta, sub, 12, c.Run.ID)
			w.roundsOf(beta, sub, 12, id.New())
		}
		if run := asks("One more"); run.State != core.RunRequested || run.Root != c.Run.ID {
			t.Fatalf("a busy project was stopped: %+v", run)
		}
		w.roundsOf(beta, key, 20, c.Run.ID)
		if run := asks("Another"); run.Reason != core.RunCircles {
			t.Fatalf("two hundred runs and nothing new: %+v", run)
		}
		moved := w.runsOf(beta)[0]
		if _, err := w.db().Update(w.ctx(), "runs", map[string]any{"moved": true, "root": c.Run.ID, "ended_at": w.e.Now()}, store.Eq("id", moved.ID)); err != nil {
			t.Fatal(err)
		}
		if run := asks("And another"); run.State != core.RunRequested {
			t.Fatalf("something new was committed: %+v", run)
		}
		// Even one that commits is not without end.
		w.roundsOf(beta, key, 800, c.Run.ID)
		if run := asks("The last"); run.Reason != core.RunCircles || w.toldCircles(mia) != 1 {
			t.Fatalf("a thousand runs from one word: %+v, told %d", run, w.toldCircles(mia))
		}
	})
}

// TestAChatInCirclesGoesOnWithAllOfIt: what a chat hears in a line that goes
// in circles is told to its person instead, waits, and starts with one
// Continue, as does the rest that was stopped in the line.
func TestAChatInCirclesGoesOnWithAllOfIt(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		o := newOutcomeWorld(t, st)
		w := o.world
		c := o.claimOf("SVA-1")
		root := w.run(c.Run.ID).Root
		if first := w.runsOf(o.alpha)[0]; root != first.ID {
			t.Fatalf("the task's line %s, the chat's first run %s", root, first.ID)
		}
		w.roundsOf(o.beta, "SVA-2", 200, root)
		if _, err := w.asRun(o.beta, c.Run.ID, "task.create", M{"project": "SVA", "title": "The moat", "assignee": "@beta"}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.asRun(o.beta, c.Run.ID, "task.update", M{"id": "SVA-1", "status": "Done"}); err != nil {
			t.Fatal(err)
		}
		w.finish(o.r, c, "Built.")
		w.expire()
		w.expire()
		var stopped []core.Run
		if err := w.db().List(w.ctx(), &stopped, store.Q{Where: []store.Cond{store.Eq("reason", core.RunCircles)}, Order: "requested_at,id"}); err != nil {
			t.Fatal(err)
		}
		if len(stopped) != 2 || w.toldCircles(o.mia) != 1 {
			t.Fatalf("stopped %+v, told %d times", stopped, w.toldCircles(o.mia))
		}
		w.do(o.mia, "run.retry", M{"id": stopped[0].ID})
		open := map[string]bool{}
		for _, agent := range []string{o.alpha, o.beta} {
			for _, run := range w.runsOf(agent) {
				open[run.RetryOf] = open[run.RetryOf] || run.Open()
			}
		}
		if !open[stopped[0].ID] || !open[stopped[1].ID] || w.toldCircles(o.mia) != 0 {
			t.Fatalf("one Continue started %v of %+v, still told %d", open, stopped, w.toldCircles(o.mia))
		}
	})
}

// TestARunLeftNotStartedByTheOldLimitStarts: one an hourly limit of an older
// version stopped is asked again by its person.
func TestARunLeftNotStartedByTheOldLimitStarts(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia, alpha := w.person("mia"), w.agent("alpha")
		w.do(mia, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		run := w.openRun(alpha)
		if _, err := w.db().Update(w.ctx(), "runs", map[string]any{"state": core.RunNotStarted, "reason": core.RunCapped, "by_agent": true, "root": nil, "ended_at": w.e.Now()},
			store.Eq("id", run.ID)); err != nil {
			t.Fatal(err)
		}
		w.do(mia, "run.retry", M{"id": run.ID})
		if again := w.openRun(alpha); again.RetryOf != run.ID || again.Root != again.ID {
			t.Fatalf("asked again: %+v", again)
		}
	})
}

// TestARunThatCommitsMovesItsLine: a run that ends with a new commit on its
// task's branch is marked so, and one that adds none is not.
func TestARunThatCommitsMovesItsLine(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, nil)
		run := rs.g.Ref.Run
		rs.built(headH1, 30)
		if !rs.run(run).Moved {
			t.Fatal("it committed, and is not marked")
		}
		rs.do(rs.owner.ID, "message.create", M{"task": rs.key, "body": "@alpha is that all?"})
		rs.start()
		run = rs.g.Ref.Run
		rs.built(headH1, 30)
		if rs.run(run).Moved {
			t.Fatal("it committed nothing, and is marked")
		}
	})
}
