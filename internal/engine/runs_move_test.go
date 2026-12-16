package engine_test

// A task moved with work in flight: what a person stopped stays stopped,
// and everything else still asked is asked again in the new project, in
// the order it came.

import (
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestAMoveLeavesAStoppedRunsWorkStopped: a task moved while a person's
// stop of its run is outstanding does not let go what that run carried:
// once the run ends stopped, nothing starts again for it in the new
// project.
func TestAMoveLeavesAStoppedRunsWorkStopped(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		alpha := w.agent("alpha")
		laptop := w.computer(w.owner.ID, "SVA", "OPS")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		c := w.claim(laptop)
		w.accept(laptop, c)
		w.do(w.owner.ID, "run.stop", M{"id": c.Run.ID})
		w.do(w.owner.ID, "task.move", M{"id": key, "project": "OPS"})
		if err := w.e.EndRun(w.ctx(), w.ws.ID, report(laptop, c), engine.RunEnd{State: core.RunStopped}); err != nil {
			t.Fatal(err)
		}
		for _, r := range w.runsOf(alpha) {
			if r.Open() {
				t.Fatalf("a run stopped by a person, then moved, started again: %+v", r)
			}
		}
		if items := w.itemsOn(c.Run.ID); len(items) != 1 || items[0].Type != core.NoteAssigned {
			t.Fatalf("what the stopped run carried: %+v", items)
		}
	})
}

// TestAMovedLineIsAskedAgainWhole: a task moved while the third run of a
// line of continuations waits asks again, in the new project, what the
// first run of the line carried.
func TestAMovedLineIsAskedAgainWhole(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		w.agent("alpha")
		sva, ops := w.computer(w.owner.ID, "SVA"), w.computer(w.owner.ID, "OPS")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		for range 2 {
			c := w.claim(sva)
			w.accept(sva, c)
			w.limited(sva, c)
			k.pass(5 * time.Hour)
			w.online(sva)
			w.online(ops)
		}
		w.do(w.owner.ID, "task.move", M{"id": key, "project": "OPS"})
		again := w.claim(ops)
		if again.ContinuesRun != "" || len(again.Items) != 1 || again.Items[0].Type != core.NoteAssigned {
			t.Fatalf("a line moved, asked again: %s", seen(again))
		}
	})
}

// TestAMoveAsksAgainInTheOrderItCame: a task moved while its person's run
// waits, with a later person's message pending behind it, asks again for
// the first person first.
func TestAMoveAsksAgainInTheOrderItCame(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		alpha := w.agent("alpha")
		bea := w.person("bea")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		w.do(bea, "comment.create", M{"task": key, "body": "@alpha the colors too"})
		w.do(w.owner.ID, "task.move", M{"id": key, "project": "OPS"})
		if r := w.openRun(alpha); r.AskedBy != w.owner.ID {
			t.Fatalf("the run asked again first is for %s, not the one who asked first", r.AskedBy)
		}
	})
}
