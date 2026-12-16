package engine_test

// A continuation's line: a run that met a usage limit goes on in a new
// run, and whatever that new run took on, or the runs before it carried,
// reaches the program in the end, never left on a run that failed.

import (
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestAContinuationMetByALimitAgainKeepsWhatItTookOn: a continuation that
// took a new message and met the limit again before its program took the
// prompt lets the message go to the run that goes on after it.
func TestAContinuationMetByALimitAgainKeepsWhatItTookOn(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		laptop := w.computer(w.owner.ID, "SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		c := w.claim(laptop)
		w.accept(laptop, c)
		w.limited(laptop, c)
		w.do(w.owner.ID, "comment.create", M{"task": key, "body": "@alpha the colours too"})
		k.pass(5 * time.Hour)
		w.online(laptop)
		again := w.claim(laptop)
		if len(again.Items) != 1 || again.Items[0].Type != core.NoteMentioned {
			t.Fatalf("the continuation's claim: %s", seen(again))
		}
		w.limited(laptop, again)
		k.pass(5 * time.Hour)
		w.online(laptop)
		third := w.claim(laptop)
		if third.ContinuesRun != c.Run.ID || len(third.Items) != 1 || third.Items[0].Type != core.NoteMentioned {
			t.Fatalf("the run after a continuation met by the limit again: %s", seen(third))
		}
	})
}
