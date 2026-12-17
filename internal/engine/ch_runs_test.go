package engine_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestARunThatCameToNothingIsAskedAgain: the person a run was for asks
// again what the latest run of a conversation was asked when it failed,
// was stopped or did not start, with nothing of the conversation open: a
// new run that names the run it asks again, of the same cause, for them,
// carrying that cause and what they have pending. Nothing else is asked
// again, and nobody else asks it: they write to the agent (D16).
func TestARunThatCameToNothingIsAskedAgain(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		mia := w.person("mia")
		comp := w.computer(w.owner.ID, "SVA")
		w.computer(mia, "SVA")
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

		// The stopped run is latest, and was the owner's: Mia, who may
		// write the task, does not ask it again, nor does the agent.
		w.refused(engine.CodeForbidden, alpha, "run.retry", M{"id": next.ID})
		w.refused(engine.CodeForbidden, mia, "run.retry", M{"id": next.ID})
		if toRetry, err := engine.RunsToRetry(w.ctx(), w.db(), w.member(mia), w.runsOf(alpha), w.e.Now()); err != nil || len(toRetry) != 0 {
			t.Fatalf("the runs Mia may retry: %v, %v", toRetry, err)
		}
		toRetry, err := engine.RunsToRetry(w.ctx(), w.db(), w.member(w.owner.ID), w.runsOf(alpha), w.e.Now())
		if err != nil || len(toRetry) != 1 || !toRetry[next.ID] {
			t.Fatalf("the runs the owner may retry: %v, %v", toRetry, err)
		}
		latest := w.run(next.ID)
		retried := w.run(w.do(w.owner.ID, "run.retry", M{"id": latest.ID}).Ref)
		if retried.State != core.RunRequested || retried.AskedBy != w.owner.ID || retried.ByAgent || retried.CauseSeq != latest.CauseSeq ||
			retried.CauseType != latest.CauseType || retried.ConversationID != latest.ConversationID || retried.RetryOf != latest.ID {
			t.Fatalf("the run asked again: %+v\nof %+v", retried, latest)
		}
		w.refused(engine.CodeConflict, w.owner.ID, "run.retry", M{"id": latest.ID}) // one is open again
		claim := w.claim(comp)
		if claim.Run.ID != retried.ID || len(claim.Items) == 0 || claim.Items[0].Seq != latest.CauseSeq || claim.Items[0].Type != "retry_stopped" {
			t.Fatalf("the retried run carries: %s, %+v", seen(claim), claim.Items)
		}

		// Done is not asked again; nor what asks nothing any more.
		w.finish(comp, claim, "Red.")
		w.refused(engine.CodeConflict, w.owner.ID, "run.retry", M{"id": retried.ID})
		toRetry, err = engine.RunsToRetry(w.ctx(), w.db(), w.member(w.owner.ID), w.runsOf(alpha), w.e.Now())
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

// TestARunThatFailedBeforeItsProgramTookThePromptGivesItsItemsBack: what a
// run was given and its program never took is pending again when it fails
// (a queued message says so again), and a retry carries all of it, the
// cause first.
func TestARunThatFailedBeforeItsProgramTookThePromptGivesItsItemsBack(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		comp := w.computer(w.owner.ID, "SVA")
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		comment := w.do(w.owner.ID, "comment.create", M{"task": key, "body": "In ink."}).Ref
		c := w.claim(comp)
		if len(c.Items) != 2 {
			t.Fatalf("the claim: %s", seen(c))
		}
		if err := w.e.EndRun(w.ctx(), w.ws.ID, report(comp, c), engine.RunEnd{State: core.RunFailed, Reason: core.RunStartFailed}); err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(w.runsOf(alpha), core.Run.Open) {
			t.Fatal("a run started by itself after one failed")
		}
		queued, err := engine.QueuedFor(w.ctx(), w.db(), w.task(key), w.e.Now())
		if err != nil || len(queued[comment]) != 1 {
			t.Fatalf("what waits for the agent after its run failed unstarted: %v, %v", queued, err)
		}
		retried := w.do(w.owner.ID, "run.retry", M{"id": c.Run.ID}).Ref
		again := w.claim(comp)
		if again.Run.ID != retried || len(again.Items) != 2 || again.Items[0].Seq != c.Items[0].Seq || again.Items[0].Type != "retry_failed" ||
			again.Items[1].Type != core.NoteComment && again.Items[1].Type != core.NoteMentioned {
			t.Fatalf("the retry of a run that failed unstarted: %s", seen(again))
		}
	})
}

// TestANewSessionStartsWhenNothingIsOpen: a person makes an agent's
// conversation on a task give up its program's session while nothing of it
// is open; the feed says so on the task, once however often it is asked,
// and the next run starts a new session.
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
		if err := w.e.AcceptRun(w.ctx(), w.ws.ID, report(comp, c), id.New(), true, nil); err != nil {
			t.Fatal(err)
		}
		w.refused(engine.CodeConflict, w.owner.ID, "conversation.fresh", M{"task": key, "agent": "@alpha"})
		if err := w.e.EndRun(w.ctx(), w.ws.ID, report(comp, c), engine.RunEnd{State: core.RunDone, Final: "Drawn."}); err != nil {
			t.Fatal(err)
		}
		w.refused(engine.CodeForbidden, alpha, "conversation.fresh", M{"task": key, "agent": "@alpha"})
		w.refused(engine.CodeInvalid, w.owner.ID, "conversation.fresh", M{"task": key, "agent": "@aram"})

		res := w.do(w.owner.ID, "conversation.fresh", M{"task": key, "agent": "@alpha"})
		// Asked again, the session is given up already: nothing more is said.
		w.do(w.owner.ID, "conversation.fresh", M{"task": key, "agent": "@alpha"})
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

// TestARunOrTaskOneMayNotReadIsNotThere: asking again a run, or a new
// session on a task, of a project the person may not read is answered as
// for one that does not exist: nothing says it is there.
func TestARunOrTaskOneMayNotReadIsNotThere(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		alpha := w.agent("alpha")
		ops := w.person("ops")
		w.do(w.owner.ID, "member.update", M{"id": ops, "scope": M{"projects": []string{"OPS"}}})
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha"}).Key
		run := w.openRun(alpha)
		w.do(w.owner.ID, "run.stop", M{"id": run.ID})

		hidden := w.refused(engine.CodeNotFound, ops, "run.retry", M{"id": run.ID})
		missing := w.refused(engine.CodeNotFound, ops, "run.retry", M{"id": id.New()})
		if hidden.Field != missing.Field || strings.Contains(hidden.Message, key) || strings.Contains(hidden.Message, "SVA") {
			t.Fatalf("a hidden run: %+v; a missing one: %+v", hidden, missing)
		}
		hiddenTask := w.refused(engine.CodeNotFound, ops, "conversation.fresh", M{"task": w.task(key).ID, "agent": "@alpha"})
		if hiddenTask.Field != "task" || strings.Contains(hiddenTask.Message, key) {
			t.Fatalf("a hidden task: %+v", hiddenTask)
		}
	})
}
