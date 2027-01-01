package engine_test

import (
	"fmt"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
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
// other on a task are stopped; the person it was for is told, and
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
		if n := w.pass(comp, key, other); n < 13 || n > 14 { // mia's own, twelve that agents asked for, and one at work as the twelfth ended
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
		if n := w.pass(comp, key, other); n < 13 || n > 14 || w.toldCircles(mia) != 1 {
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
		if run := asks("The last"); run.Reason != core.RunCircles || w.toldCircles(mia) != 2 { // each task stopped says so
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
		if len(stopped) != 2 || w.toldCircles(o.mia) != 2 {
			t.Fatalf("stopped %+v, told %d times", stopped, w.toldCircles(o.mia))
		}
		w.do(o.mia, "run.retry", M{"id": stopped[0].ID})
		open := map[string]bool{}
		for _, agent := range []string{o.alpha, o.beta} {
			for _, run := range w.runsOf(agent) {
				open[run.SessionID] = open[run.SessionID] || run.Open()
			}
		}
		if !open[stopped[0].SessionID] || !open[stopped[1].SessionID] || w.toldCircles(o.mia) != 0 {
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

// TestWhatStoppedInCirclesIsNotLost: what waits in a line that goes in
// circles stays its person's to go on with, whoever else has the agent work
// there meanwhile, and starts by itself once a run that was still at work
// leaves something new.
func TestWhatStoppedInCirclesIsNotLost(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia, ana, beta := w.person("mia"), w.person("ana"), w.agent("beta")
		w.agent("alpha")
		key := w.do(mia, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		comp := w.ready("SVA")
		c := w.claim(comp)
		w.roundsOf(beta, key, 12, c.Run.ID)
		if _, err := w.asRun(w.run(c.Run.ID).AgentID, c.Run.ID, "message.create", M{"task": key, "body": "@beta your turn"}); err != nil {
			t.Fatal(err)
		}
		runs := w.runsOf(beta)
		stopped := runs[len(runs)-1]
		w.finish(comp, c, "Passed on.")
		w.do(ana, "message.create", M{"task": key, "body": "@beta what is this?"})
		w.finish(comp, w.claim(comp), "A boss.")
		if stopped.Reason != core.RunCircles || w.toldCircles(mia) != 1 {
			t.Fatalf("another person's words: %+v, told %d", stopped, w.toldCircles(mia))
		}
		w.do(mia, "run.retry", M{"id": stopped.ID})
		if run := w.openRun(beta); run.AskedBy != mia || run.RetryOf != stopped.ID {
			t.Fatalf("she went on with it: %+v", run)
		}
	})
	testdb.Each(t, func(t *testing.T, st store.Store) {
		rs := reviewWorld(t, st, nil)
		var beta core.Member
		rs.ok("beta", rs.db().Get(rs.ctx(), &beta, store.Eq("handle", "beta")))
		root := rs.run(rs.g.Ref.Run).Root
		rs.roundsOf(beta.UserID, rs.key, 12, root)
		if _, err := rs.asRun(rs.run(rs.g.Ref.Run).AgentID, rs.g.Ref.Run, "message.create", M{"task": rs.key, "body": "@beta your turn"}); err != nil {
			t.Fatal(err)
		}
		runs := rs.runsOf(beta.UserID)
		if last := runs[len(runs)-1]; last.Reason != core.RunCircles {
			t.Fatalf("in circles: %+v", last)
		}
		rs.built(headH1, 30)
		if run := rs.openRun(beta.UserID); run.Root != root || rs.toldCircles(rs.owner.ID) != 0 {
			t.Fatalf("it committed after all: %+v, told %d", run, rs.toldCircles(rs.owner.ID))
		}
	})
}

// TestWhatNoRunWorkedOnIsOfTheLineThatMadeIt: how a task turned out by the
// server's own doing goes back to the run that made the task, and is no new
// word of a person's.
func TestWhatNoRunWorkedOnIsOfTheLineThatMadeIt(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		o := newOutcomeWorld(t, st)
		first := o.runsOf(o.alpha)[0]
		if err := o.e.System(o.ctx(), o.ws.ID, o.owner.ID, func(s *engine.Sys) error {
			s.From(id.New())
			return s.Do("task.update", M{"id": "SVA-2", "status": "Done"})
		}); err != nil {
			t.Fatal(err)
		}
		if run := o.openRun(o.alpha); run.Root != first.ID || o.told()[0].Root != first.ID {
			t.Fatalf("a rule's doing: %+v, %+v; the line is %s", run, o.told(), first.ID)
		}
		// A person's own act begins a line, which what is asked again stays in.
		c := o.claimOf(o.chat)
		o.do(o.mia, "task.update", M{"id": "SVA-1", "status": "Canceled"})
		o.finish(o.r, c, "Lights on.")
		told := o.told()
		if last := told[len(told)-1]; last.Root == first.ID || last.AskedBy != o.mia {
			t.Fatalf("a person's own act: %+v", last)
		}
	})
}

// inCircles has mia's words start alpha on a task, twelve more runs of beta
// end there, and alpha, at work, ask beta once more: the line stops. It is
// alpha's claim, and beta's stopped run.
func (w *world) inCircles(comp host, mia, beta, title string) (key string, c *claimed, stopped core.Run) {
	w.t.Helper()
	key = w.do(mia, "task.create", M{"project": "SVA", "title": title, "assignee": "@alpha"}).Key
	c = w.claim(comp)
	w.roundsOf(beta, key, 12, c.Run.ID)
	if _, err := w.asRun(w.run(c.Run.ID).AgentID, c.Run.ID, "message.create", M{"task": key, "body": "@beta your turn"}); err != nil {
		w.t.Fatal(err)
	}
	runs := w.runsOf(beta)
	return key, c, runs[len(runs)-1]
}

// TestAnotherLineLeavesWhatStopped: a run of another line on the same task,
// for the same person, neither takes what waits in the one that was stopped
// nor says that it goes on; Continue starts it once, and no more.
func TestAnotherLineLeavesWhatStopped(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia, beta := w.person("mia"), w.agent("beta")
		w.agent("alpha")
		comp := w.ready("SVA")
		key, c, stopped := w.inCircles(comp, mia, beta, "Draw the boss")
		w.finish(comp, c, "Passed on.")
		w.do(mia, "message.create", M{"task": key, "body": "@beta what is this?"})
		other := w.claim(comp)
		if len(other.Items) != 1 || other.Items[0].Type != core.NoteMentioned {
			t.Fatalf("her own words were given with what waits: %+v", other.Items)
		}
		w.finish(comp, other, "A boss.")
		if stopped.Reason != core.RunCircles || w.toldCircles(mia) != 1 {
			t.Fatalf("the stopped line: %+v, told %d", stopped, w.toldCircles(mia))
		}
		w.do(mia, "run.retry", M{"id": stopped.ID})
		again := w.claim(comp)
		if again.Items[0].Type != core.NoteMentioned || w.toldCircles(mia) != 0 {
			t.Fatalf("it goes on as it was asked: %+v, told %d", again.Items, w.toldCircles(mia))
		}
		w.finish(comp, again, "Drawn.")
		if _, err := w.try(mia, "run.retry", M{"id": stopped.ID}); err == nil {
			t.Fatal("what went on and was done was started again")
		}
	})
}

// TestWordsToARunAtWorkMoveItsLine: what a person writes to an agent at
// work, and it took, is a word from them.
func TestWordsToARunAtWorkMoveItsLine(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		beta := sw.agent("beta")
		g, key := sw.atWork()
		sw.roundsOf(beta, key, 12, g.Ref.Run)
		sw.say(key, "Then paint it.")
		items := sw.give(g)
		sw.ok("taken", sw.r.Taken(g.Ref, []string{items[0].ID}))
		if _, err := sw.asRun(sw.run(g.Ref.Run).AgentID, g.Ref.Run, "message.create", M{"task": key, "body": "@beta your turn"}); err != nil {
			t.Fatal(err)
		}
		for _, run := range sw.runsOf(beta) {
			if run.Reason == core.RunCircles {
				t.Fatalf("stopped, though its person had just spoken: %+v", run)
			}
		}
	})
}

// TestContinueIsForOnesOwn: Continue starts what waits for the person who
// said it; what waits in the same line for another keeps waiting for them.
func TestContinueIsForOnesOwn(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia, ana, beta := w.person("mia"), w.person("ana"), w.agent("beta")
		w.agent("alpha")
		comp := w.ready("SVA")
		key, c, stopped := w.inCircles(comp, mia, beta, "Draw the boss")
		other := w.do(mia, "task.create", M{"project": "SVA", "title": "Draw the door"}).Key
		w.roundsOf(beta, other, 12, c.Run.ID)
		if _, err := w.asRun(w.run(c.Run.ID).AgentID, c.Run.ID, "message.create", M{"task": other, "body": "@beta and this"}); err != nil {
			t.Fatal(err)
		}
		runs := w.runsOf(beta)
		hers := runs[len(runs)-1]
		if key == other || hers.Reason != core.RunCircles || w.toldCircles(mia) != 2 {
			t.Fatalf("both stopped: %+v, told %d", hers, w.toldCircles(mia))
		}
		if err := w.st.Write(w.ctx(), w.ws.ID, func(tx store.Tx) error {
			if _, err := tx.Update(w.ctx(), "runs", map[string]any{"asked_by": ana}, store.Eq("id", hers.ID)); err != nil {
				return err
			}
			_, err := tx.Update(w.ctx(), "notifications", map[string]any{"asked_by": ana}, store.Eq("seq", hers.CauseSeq), store.Eq("user_id", beta))
			return err
		}); err != nil {
			t.Fatal(err)
		}
		w.finish(comp, c, "Passed on.")
		w.do(mia, "run.retry", M{"id": stopped.ID})
		w.finish(comp, w.claim(comp), "Drawn.")
		for _, run := range w.runsOf(beta) {
			if run.ThreadID == hers.ThreadID && run.Open() {
				t.Fatalf("what waits for ana was started by mia: %+v", run)
			}
		}
		w.do(ana, "run.retry", M{"id": hers.ID})
		if run := w.openRun(beta); run.AskedBy != ana || run.ThreadID != hers.ThreadID {
			t.Fatalf("she went on with hers: %+v", run)
		}
	})
}

// TestAStopGoesOnOnceItsAgentIsFree: a stop that is told to go on while its
// agent works on something else there goes on when that ends.
func TestAStopGoesOnOnceItsAgentIsFree(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		mia, beta := w.person("mia"), w.agent("beta")
		w.agent("alpha")
		comp := w.ready("SVA")
		key, c, stopped := w.inCircles(comp, mia, beta, "Draw the boss")
		other := w.do(mia, "task.create", M{"project": "SVA", "title": "Draw the door"}).Key
		w.roundsOf(beta, other, 12, c.Run.ID)
		if _, err := w.asRun(w.run(c.Run.ID).AgentID, c.Run.ID, "message.create", M{"task": other, "body": "@beta and this"}); err != nil {
			t.Fatal(err)
		}
		runs := w.runsOf(beta)
		second := runs[len(runs)-1]
		w.finish(comp, c, "Passed on.")
		w.do(mia, "message.create", M{"task": other, "body": "@beta what is this?"})
		busy := w.claim(comp)
		w.do(mia, "run.retry", M{"id": stopped.ID})
		if w.toldCircles(mia) != 0 {
			t.Fatalf("all of the line goes on, and the inbox says so %d times", w.toldCircles(mia))
		}
		w.finish(comp, busy, "A door.")
		found := false
		for _, run := range w.runsOf(beta) {
			found = found || run.ThreadID == second.ThreadID && run.Open() && run.Root == second.Root
		}
		if key == other || !found {
			t.Fatal("what was told to go on did not start as the agent's other work there ended")
		}
	})
}
