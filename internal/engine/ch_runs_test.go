package engine_test

import (
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestARunThatCameToNothingIsAskedAgain: a person asks again what the
// latest run of a conversation was asked when it failed, was stopped or did
// not start, with nothing of the conversation open: a new run of the same
// cause, for them, carrying that cause and what they have pending. Nothing
// else is asked again, and only by whom the run may be for.
func TestARunThatCameToNothingIsAskedAgain(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		alpha := w.agent("alpha")
		mia := w.person("mia")
		ops := w.person("ops")
		w.do(w.owner.ID, "member.update", M{"id": ops, "scope": M{"projects": []string{"OPS"}}})
		comp := w.computer(w.owner.ID, "SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key

		c := w.claim(comp)
		w.accept(comp, c)
		w.do(w.owner.ID, "comment.create", M{"task": key, "body": "In ink."})
		w.refused(engine.CodeConflict, w.owner.ID, "run.retry", M{"id": c.Run.ID}) // still running
		if err := w.e.EndRun(w.ctx(), w.ws.ID, report(comp, c), engine.RunEnd{State: core.RunFailed, Reason: core.RunProgramError}); err != nil {
			t.Fatal(err)
		}
		failed := w.run(c.Run.ID)
		// The comment sent while it worked made the next run: that one is
		// latest now, and open.
		next := w.openRun(alpha)
		w.refused(engine.CodeConflict, w.owner.ID, "run.retry", M{"id": failed.ID})
		w.do(w.owner.ID, "run.stop", M{"id": next.ID})

		// The stopped run is latest: Mia asks it again, for her.
		w.refused(engine.CodeForbidden, alpha, "run.retry", M{"id": next.ID})
		w.refused(engine.CodeForbidden, ops, "run.retry", M{"id": next.ID})
		toRetry, err := engine.RunsToRetry(w.ctx(), w.db(), w.member(mia), w.runsOf(alpha), w.e.Now())
		if err != nil || len(toRetry) != 1 || !toRetry[next.ID] {
			t.Fatalf("the runs Mia may retry: %v, %v", toRetry, err)
		}
		latest := w.run(next.ID)
		retried := w.run(w.do(mia, "run.retry", M{"id": latest.ID}).Ref)
		if retried.State != core.RunRequested || retried.AskedBy != mia || retried.ByAgent || retried.CauseSeq != latest.CauseSeq ||
			retried.CauseType != latest.CauseType || retried.ConversationID != latest.ConversationID {
			t.Fatalf("the run asked again: %+v\nof %+v", retried, latest)
		}
		w.refused(engine.CodeConflict, mia, "run.retry", M{"id": latest.ID}) // one is open again
		hers := w.computer(mia, "SVA")
		claim := w.claim(hers)
		if claim.Run.ID != retried.ID || len(claim.Items) == 0 || claim.Items[0].Seq != latest.CauseSeq {
			t.Fatalf("the retried run carries: %s, %+v", seen(claim), claim.Items)
		}

		// Done is not asked again; nor what asks nothing any more.
		w.finish(hers, claim, "Red.")
		w.refused(engine.CodeConflict, mia, "run.retry", M{"id": retried.ID})
		toRetry, err = engine.RunsToRetry(w.ctx(), w.db(), w.member(mia), w.runsOf(alpha), w.e.Now())
		if err != nil || len(toRetry) != 0 {
			t.Fatalf("a done run may be retried: %v, %v", toRetry, err)
		}
		closed := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Closed", "assignee": "@alpha"}).Key
		stopped := w.openRun(alpha)
		w.do(w.owner.ID, "run.stop", M{"id": stopped.ID})
		w.do(w.owner.ID, "task.update", M{"id": closed, "status": "done"})
		w.refused(engine.CodeConflict, w.owner.ID, "run.retry", M{"id": stopped.ID})
		w.refused(engine.CodeNotFound, w.owner.ID, "run.retry", M{"id": id.New()})
	})
}

// TestANewSessionStartsWhenNothingIsOpen: a person makes an agent's
// conversation on a task give up its program's session while nothing of it
// is open; the feed says so on the task, and the next run starts a new
// session.
func TestANewSessionStartsWhenNothingIsOpen(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		w.agent("beta")
		comp := w.computer(w.owner.ID, "SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key

		// A conversation not yet begun has nothing to give up.
		if res := w.do(w.owner.ID, "conversation.fresh", M{"task": key, "agent": "@beta"}); res.Ref != "" {
			t.Fatalf("a conversation never begun: %+v", res)
		}
		c := w.claim(comp)
		if err := w.e.AcceptRun(w.ctx(), w.ws.ID, report(comp, c), id.New(), true); err != nil {
			t.Fatal(err)
		}
		w.refused(engine.CodeConflict, w.owner.ID, "conversation.fresh", M{"task": key, "agent": "@alpha"})
		if err := w.e.EndRun(w.ctx(), w.ws.ID, report(comp, c), engine.RunEnd{State: core.RunDone, Final: "Drawn."}); err != nil {
			t.Fatal(err)
		}
		w.refused(engine.CodeForbidden, alpha, "conversation.fresh", M{"task": key, "agent": "@alpha"})
		w.refused(engine.CodeInvalid, w.owner.ID, "conversation.fresh", M{"task": key, "agent": "@aram"})

		res := w.do(w.owner.ID, "conversation.fresh", M{"task": key, "agent": "@alpha"})
		var conv core.Conversation
		if err := w.db().Get(w.ctx(), &conv, store.Eq("id", res.Ref)); err != nil {
			t.Fatal(err)
		}
		if conv.NativeSession != "" || conv.SessionState != core.SessionNone || conv.AgentID != alpha {
			t.Fatalf("the conversation after a new session was asked: %+v", conv)
		}
		evs, err := w.db().Events(w.ctx(), store.EventFilter{Types: []string{"conversation.fresh"}, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if len(evs) != 1 || evs[0].ScopeID != w.task(key).ID || evs[0].ActorID != w.owner.ID {
			t.Fatalf("the feed: %+v", evs)
		}
		if data, err := evs[0].Payload(); err != nil || data.AgentID != alpha || data.ID != conv.ID {
			t.Fatalf("the event's data: %+v, %v", data, err)
		}
		w.do(w.owner.ID, "comment.create", M{"task": key, "body": "Once more, from the start."})
		if next := w.claim(comp); next.Conversation.Resume || next.Conversation.NativeSession != "" {
			t.Fatalf("the next run resumes: %+v", next.Conversation)
		}
	})
}
