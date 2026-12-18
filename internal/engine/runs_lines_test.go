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
		laptop := w.computer(w.owner.ID, "SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		c := w.claim(laptop)
		w.accept(laptop, c)
		w.limited(laptop, c)
		w.do(w.owner.ID, "comment.create", M{"task": key, "body": "@alpha the colors too"})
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
		laptop := w.computer(w.owner.ID, "SVA")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		c := w.claim(laptop)
		w.accept(laptop, c)
		w.limited(laptop, c)
		k.pass(5 * time.Hour)
		w.online(laptop)
		again := w.claim(laptop)
		w.accept(laptop, again)
		w.limited(laptop, again)
		if _, err := w.db().Update(w.ctx(), "agent_sessions", map[string]any{"session_state": core.SessionLost}, store.Eq("agent_id", alpha)); err != nil {
			t.Fatal(err)
		}
		k.pass(5 * time.Hour)
		w.online(laptop)
		fresh := w.claim(laptop)
		if fresh.ContinuesRun != "" || len(fresh.Items) != 1 || fresh.Items[0].Type != core.NoteAssigned {
			t.Fatalf("a continuation's continuation started afresh: %s", seen(fresh))
		}
		// Its own line now, it keeps what caused the first: when it fails,
		// that is asked again.
		if run, first := w.run(fresh.Run.ID), w.run(c.Run.ID); run.CauseSeq != first.CauseSeq || run.CauseType != core.NoteAssigned {
			t.Fatalf("the cause of a continuation started afresh: %d %s, the first's %d", run.CauseSeq, run.CauseType, first.CauseSeq)
		}
		if err := w.e.EndRun(w.ctx(), w.ws.ID, report(laptop, fresh), engine.RunEnd{State: core.RunFailed, Reason: core.RunStartFailed}); err != nil {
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
		laptop := w.computer(w.owner.ID, "SVA")
		for _, byClock := range []bool{true, false} {
			key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
			c := w.claim(laptop)
			w.accept(laptop, c)
			w.limited(laptop, c)
			next := w.openRun(alpha)
			w.do(w.owner.ID, "task.update", M{"id": key, "status": "done"})
			k.pass(5 * time.Hour)
			w.online(laptop)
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
		laptop := w.computer(w.owner.ID, "SVA")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		for range 55 {
			c := w.claim(laptop)
			w.accept(laptop, c)
			w.limited(laptop, c)
			k.pass(5 * time.Hour)
			w.online(laptop)
		}
		last := w.openRun(alpha)
		w.expire()
		if r := w.run(last.ID); r.State != core.RunRequested {
			t.Fatalf("the 56th run of a line, by the clock: %s %s", r.State, r.Reason)
		}
		if _, err := w.db().Update(w.ctx(), "agent_sessions", map[string]any{"session_state": core.SessionLost}, store.Eq("agent_id", alpha)); err != nil {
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
		laptop := w.computer(w.owner.ID, "SVA")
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
		w.online(laptop)
		again := w.claim(laptop)
		w.accept(laptop, again)
		w.limited(laptop, again)
		if _, err := w.db().Update(w.ctx(), "decisions", map[string]any{"state": core.StateNotNeeded}, store.Eq("id", res.Ref)); err != nil {
			t.Fatal(err)
		}
		if _, err := w.db().Update(w.ctx(), "agent_sessions", map[string]any{"session_state": core.SessionLost}, store.Eq("agent_id", alpha)); err != nil {
			t.Fatal(err)
		}
		k.pass(5 * time.Hour)
		w.online(laptop)
		if c, err := w.e.ClaimRun(w.ctx(), w.ws.ID, laptop.ID, nil); err != nil || c != nil {
			t.Fatalf("a settled answer started afresh: %s, %v", seen(c), err)
		}
	})
}

// TestAContinuationStartedAfreshGivesUpItsSession: a continuation whose
// folder is removed starts afresh and its conversation gives up the
// session in the same write: the folder set again as it was, the claim
// carries what was asked as new and resumes nothing.
func TestAContinuationStartedAfreshGivesUpItsSession(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		laptop := w.computer(w.owner.ID, "SVA")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		c := w.claim(laptop)
		w.accept(laptop, c)
		w.limited(laptop, c)
		k.pass(5 * time.Hour)
		w.online(laptop)
		var folder core.RunnerFolder
		if err := w.db().Get(w.ctx(), &folder, store.Eq("runner_id", laptop.ID)); err != nil {
			t.Fatal(err)
		}
		if err := w.st.Write(w.ctx(), w.ws.ID, func(tx store.Tx) error {
			if _, err := tx.Delete(w.ctx(), "runner_folders", store.Eq("id", folder.ID)); err != nil {
				return err
			}
			return engine.FolderRemoved(w.ctx(), tx, w.ws.ID, laptop.ID, folder.ProjectID, time.UnixMilli(w.e.Now()))
		}); err != nil {
			t.Fatal(err)
		}
		folder.ID = id.New()
		if err := w.db().Insert(w.ctx(), folder); err != nil {
			t.Fatal(err)
		}
		fresh := w.claim(laptop)
		if fresh.ContinuesRun != "" || fresh.Conversation.Resume || fresh.Conversation.NativeSession != "" || len(fresh.Items) != 1 {
			t.Fatalf("a continuation started afresh, its folder set again: %s, resume %v", seen(fresh), fresh.Conversation.Resume)
		}
	})
}

// TestAContinuationIsUntiedOnceItsFolderChangesMode (C2): a continuation
// waiting for its session's computer starts afresh once that folder is
// replaced by one of another mode, which cannot resume the session: any
// computer with a folder for the project takes it.
func TestAContinuationIsUntiedOnceItsFolderChangesMode(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		laptop := w.computer(w.owner.ID, "SVA")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		c := w.claim(laptop)
		w.accept(laptop, c)
		w.limited(laptop, c)
		replace := func(mode string) {
			t.Helper()
			if err := w.st.Write(w.ctx(), w.ws.ID, func(tx store.Tx) error {
				if _, err := tx.Update(w.ctx(), "runner_folders", map[string]any{"mode": mode}, store.Eq("runner_id", laptop.ID)); err != nil {
					return err
				}
				return engine.FolderReplaced(w.ctx(), tx, w.ws.ID, laptop.ID, c.Task.ProjectID, time.UnixMilli(w.e.Now()))
			}); err != nil {
				t.Fatal(err)
			}
		}
		replace(core.FolderInPlace)
		if next := w.openRun(alpha); next.ContinuesRun != c.Run.ID {
			t.Fatalf("a continuation whose folder was set again as it was: %+v", next)
		}
		replace(core.FolderWorktree)
		if next := w.openRun(alpha); next.ContinuesRun != "" {
			t.Fatalf("a continuation whose folder changed mode is still tied: %+v", next)
		}
		desk := w.computer(w.owner.ID, "SVA")
		k.pass(5 * time.Hour)
		w.online(desk)
		if fresh := w.claim(desk); fresh.ContinuesRun != "" || fresh.Conversation.Resume {
			t.Fatalf("a continuation untied, claimed elsewhere: %s", seen(fresh))
		}
	})
}

// TestAContinuationIsNotTiedToAComputerWithoutItsFolder: a run whose
// computer's folder was removed while it ran, met by a usage limit, goes
// on afresh, for any computer with a folder for the project, not tied to
// the one that has none.
func TestAContinuationIsNotTiedToAComputerWithoutItsFolder(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		laptop := w.computer(w.owner.ID, "SVA")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		c := w.claim(laptop)
		w.accept(laptop, c)
		var folder core.RunnerFolder
		if err := w.db().Get(w.ctx(), &folder, store.Eq("runner_id", laptop.ID)); err != nil {
			t.Fatal(err)
		}
		if err := w.st.Write(w.ctx(), w.ws.ID, func(tx store.Tx) error {
			if _, err := tx.Delete(w.ctx(), "runner_folders", store.Eq("id", folder.ID)); err != nil {
				return err
			}
			return engine.FolderRemoved(w.ctx(), tx, w.ws.ID, laptop.ID, folder.ProjectID, time.UnixMilli(w.e.Now()))
		}); err != nil {
			t.Fatal(err)
		}
		w.limited(laptop, c)
		desk := w.computer(w.owner.ID, "SVA")
		k.pass(5 * time.Hour)
		w.online(desk)
		fresh := w.claim(desk)
		if fresh.ContinuesRun != "" || fresh.Conversation.Resume || len(fresh.Items) != 1 {
			t.Fatalf("a continuation whose computer had no folder for it: %s", seen(fresh))
		}
	})
}

// TestAContinuationWhoseClaimLapsedAfterItsFolderWentStartsAfresh: a
// continuation claimed on the computer its session is on, whose folder is
// removed while it is claimed, and whose claim then lapses, goes back to
// the queue started afresh: another computer with a folder for the project
// takes it, instead of its waiting for ever for the one without.
func TestAContinuationWhoseClaimLapsedAfterItsFolderWentStartsAfresh(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		k := w.withClock()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.agent("alpha")
		laptop := w.computer(w.owner.ID, "SVA")
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"})
		c := w.claim(laptop)
		w.accept(laptop, c)
		w.limited(laptop, c)
		k.pass(5 * time.Hour)
		w.online(laptop)
		again := w.claim(laptop)
		if again.ContinuesRun == "" {
			t.Fatalf("the laptop's claim after the limit: %s", seen(again))
		}
		var folder core.RunnerFolder
		if err := w.db().Get(w.ctx(), &folder, store.Eq("runner_id", laptop.ID)); err != nil {
			t.Fatal(err)
		}
		if err := w.st.Write(w.ctx(), w.ws.ID, func(tx store.Tx) error {
			if _, err := tx.Delete(w.ctx(), "runner_folders", store.Eq("id", folder.ID)); err != nil {
				return err
			}
			return engine.FolderRemoved(w.ctx(), tx, w.ws.ID, laptop.ID, folder.ProjectID, time.UnixMilli(w.e.Now()))
		}); err != nil {
			t.Fatal(err)
		}
		k.pass(11 * time.Minute)
		if err := w.e.ExpireRuns(w.ctx()); err != nil {
			t.Fatal(err)
		}
		desk := w.computer(w.owner.ID, "SVA")
		fresh := w.claim(desk)
		if fresh.Run.ID != again.Run.ID || fresh.ContinuesRun != "" || fresh.Conversation.Resume {
			t.Fatalf("the continuation whose claim lapsed with its folder gone: %s", seen(fresh))
		}
	})
}
