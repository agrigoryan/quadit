package engine_test

// A continuation's line: a run that met a usage limit goes on in a new
// run, and whatever that new run took on, or the runs before it carried,
// reaches the program in the end, never left on a run that failed.

import (
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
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
		laptop := w.ready("SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		c := w.claim(laptop)
		w.accept(laptop, c)
		w.limited(laptop, c)
		w.do(w.owner.ID, "message.create", M{"task": key, "body": "@alpha the colors too"})
		k.pass(5 * time.Hour)
		again := w.claim(laptop)
		if len(again.Items) != 1 || again.Items[0].Type != core.NoteMentioned {
			t.Fatalf("the continuation's claim: %s", seen(again))
		}
		w.limited(laptop, again)
		k.pass(5 * time.Hour)
		third := w.claim(laptop)
		if third.ContinuesRun != c.Run.ID || len(third.Items) != 1 || third.Items[0].Type != core.NoteMentioned {
			t.Fatalf("the run after a continuation met by the limit again: %s", seen(third))
		}
	})
}

// TestAContinuationStartedAfreshCarriesItsWholeLine: a run that goes on
// from a continuation, started afresh, carries what every run of its line
// carried, back to the first, and keeps the first's cause, which a retry
// of it asks again.
func TestAContinuationStartedAfreshCarriesItsWholeLine(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		laptop := w.ready("SVA")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		c := w.claim(laptop)
		w.accept(laptop, c)
		w.limited(laptop, c)
		k.pass(5 * time.Hour)
		again := w.claim(laptop)
		w.accept(laptop, again)
		w.limited(laptop, again)
		if _, err := w.db().Update(w.ctx(), "agent_sessions", map[string]any{"session_state": core.SessionNone, "native_session": "", "program": "", "folder": "", "binding": nil}, store.Eq("agent_id", alpha)); err != nil {
			t.Fatal(err)
		}
		k.pass(5 * time.Hour)
		fresh := w.claim(laptop)
		if fresh.ContinuesRun != "" || len(fresh.Items) != 1 || fresh.Items[0].Type != core.NoteAssigned {
			t.Fatalf("a continuation's continuation started afresh: %s", seen(fresh))
		}
		// Its own line now, it keeps what caused the first: when it fails,
		// that is asked again.
		if run, first := w.run(fresh.Run.ID), w.run(c.Run.ID); run.CauseSeq != first.CauseSeq || run.CauseType != core.NoteAssigned {
			t.Fatalf("the cause of a continuation started afresh: %d %s, the first's %d", run.CauseSeq, run.CauseType, first.CauseSeq)
		}
		if err := w.endRun(fresh, engine.RunEnd{State: core.RunFailed, Reason: core.RunStartFailed}); err != nil {
			t.Fatal(err)
		}
		retried := w.run(w.do(w.owner.ID, "run.retry", M{"id": fresh.Run.ID}).Ref)
		if retried.CauseSeq != w.run(c.Run.ID).CauseSeq || retried.RetryOf != fresh.Run.ID {
			t.Fatalf("the retry of a continuation started afresh: %+v", retried)
		}
	})
}

// TestAContinuationGoesOnOnlyWhileItsLineStillAsks: a continuation whose
// line no longer asks anything (its task closed) is not started, by the
// clock and by a claim alike.
func TestAContinuationGoesOnOnlyWhileItsLineStillAsks(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		laptop := w.ready("SVA")
		for _, byClock := range []bool{true, false} {
			key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
			c := w.claim(laptop)
			w.accept(laptop, c)
			w.limited(laptop, c)
			next := w.openRun(alpha)
			w.do(w.owner.ID, "task.update", M{"id": key, "status": "done"})
			k.pass(5 * time.Hour)
			if byClock {
				w.expire()
			} else {
				w.noClaim(laptop)
			}
			if r := w.run(next.ID); r.State != core.RunNotStarted || r.Reason != core.RunNoLongerAsked {
				t.Fatalf("a continuation of a task closed (by the clock: %v): %+v", byClock, r)
			}
		}
	})
}

// TestALongLineStillAsksWhatItsFirstRunCarried: however many runs a line
// of continuations has, what its first run carried still asks: the clock
// leaves its last run waiting, and started afresh that run carries it.
func TestALongLineStillAsksWhatItsFirstRunCarried(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		laptop := w.ready("SVA")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		for range 55 {
			c := w.claim(laptop)
			w.accept(laptop, c)
			w.limited(laptop, c)
			k.pass(5 * time.Hour)
		}
		last := w.openRun(alpha)
		w.expire()
		if r := w.run(last.ID); r.State != core.RunRequested {
			t.Fatalf("the 56th run of a line, by the clock: %s %s", r.State, r.Reason)
		}
		if _, err := w.db().Update(w.ctx(), "agent_sessions", map[string]any{"session_state": core.SessionNone, "native_session": "", "program": "", "folder": "", "binding": nil}, store.Eq("agent_id", alpha)); err != nil {
			t.Fatal(err)
		}
		fresh := w.claim(laptop)
		if fresh.ContinuesRun != "" || len(fresh.Items) != 1 || fresh.Items[0].Type != core.NoteAssigned {
			t.Fatalf("the 56th run of a line, started afresh: %s", seen(fresh))
		}
	})
}

// TestAnAnswerSettledSinceIsNotDeliveredAgain: an answer sent back to the
// agent that a run carried and that was settled since (its question no
// longer needed) asks nothing: a continuation started afresh does not
// deliver it again, and with nothing else to say is not started.
func TestAnAnswerSettledSinceIsNotDeliveredAgain(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		laptop := w.ready("SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		first := w.claim(laptop)
		w.accept(laptop, first)
		res, err := w.asRun(alpha, first.Run.ID, "decision.open", M{"task": key, "question": "Which boss?", "ask": "@aram",
			"options": []M{{"label": "Big"}, {"label": "Small"}}})
		if err != nil {
			t.Fatal(err)
		}
		w.finish2(laptop, first, "Asked.")
		w.do(w.owner.ID, "decision.pick", M{"id": res.Ref, "option": 1})
		answered := w.claim(laptop)
		if len(answered.Items) != 1 || answered.Items[0].Type != core.NotePicked {
			t.Fatalf("the claim of the answer: %s", seen(answered))
		}
		w.accept(laptop, answered)
		w.limited(laptop, answered)
		k.pass(5 * time.Hour)
		again := w.claim(laptop)
		w.accept(laptop, again)
		w.limited(laptop, again)
		if _, err := w.db().Update(w.ctx(), "decisions", map[string]any{"state": core.StateNotNeeded}, store.Eq("id", res.Ref)); err != nil {
			t.Fatal(err)
		}
		if _, err := w.db().Update(w.ctx(), "agent_sessions", map[string]any{"session_state": core.SessionNone, "native_session": "", "program": "", "folder": "", "binding": nil}, store.Eq("agent_id", alpha)); err != nil {
			t.Fatal(err)
		}
		k.pass(5 * time.Hour)
		if c, _ := w.grant(); c != nil {
			t.Fatalf("a settled answer started afresh: %s", seen(c))
		}
	})
}

// TestAContinuationGoesOnOnlyInItsSessionsPlace: a continuation goes on
// in its session only in the folder the session was made in, under the
// binding whose program home keeps it: its source set at another path, or
// a claim under another binding, starts it afresh, carrying what was
// asked.
func TestAContinuationGoesOnOnlyInItsSessionsPlace(t *testing.T) {
	t.Parallel()
	// Each case on a database of its own: the agents' hold is the
	// install's.
	for _, change := range []string{"none", "binding", "source"} {
		t.Run(change, func(t *testing.T) {
			t.Parallel()
			testdb.Each(t, func(t *testing.T, st store.Store) {
				w := newWorld(t, st)
				k := w.withClock()
				w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
				w.agent("alpha")
				laptop := w.ready("SVA")
				w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
				c := w.claim(laptop)
				w.accept(laptop, c)
				w.limited(laptop, c)
				k.pass(5 * time.Hour)
				switch change {
				case "binding":
					w.rebind()
				case "source":
					// Set at another path: a new incarnation of the source.
					var src core.ProjectSource
					if err := w.db().Get(w.ctx(), &src, store.Eq("project_id", c.Owner().ProjectID), store.Null("retired_at")); err != nil {
						t.Fatal(err)
					}
					w.install("project_sources", map[string]any{"retired_at": w.e.Now(), "retired_by": w.owner.ID, "retired_why": "moved"}, store.Eq("id", src.ID))
					src.ID, src.Path, src.Canonical, src.Identity, src.Rev = id.New(), "/src/elsewhere", "/src/elsewhere", "1:elsewhere", src.Rev+1
					if err := w.db().Insert(w.ctx(), src); err != nil {
						t.Fatal(err)
					}
				}
				next := w.claim(laptop)
				if goesOn := change == "none"; (next.ContinuesRun != "") != goesOn || next.Session.Resume != goesOn || !goesOn && len(next.Items) != 1 {
					t.Fatalf("a continuation after its %s changed: %s, resume %v", change, seen(next), next.Session.Resume)
				}
			})
		})
	}
}
