package engine_test

import (
	"slices"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// itemTexts are what a claim's items say, in order.
func itemTexts(c *claimed) []string {
	var out []string
	for _, it := range c.Items {
		out = append(out, it.Text)
	}
	return out
}

// TestWhatWaitsGoesToTheAgentChosen: another agent chosen for a chat is
// asked what waits there: messages no run took up, and questions asked of
// the agent before, whose run not started yet ends.
func TestWhatWaitsGoesToTheAgentChosen(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		o := newOutcomeWorld(t, st)
		w := o.world
		w.do(o.mia, "message.create", M{"chat": o.chat, "body": "First"})
		w.do(o.mia, "message.create", M{"chat": o.chat, "body": "@alpha second"})
		dec := w.do(o.mia, "decision.open", M{"chat": o.chat, "question": "Which arena?", "ask": "@alpha", "options": []M{{"label": "Old"}, {"label": "New"}}}).Ref
		before := w.openRun(o.alpha)
		w.do(o.mia, "chat.set_agent", M{"id": o.chat, "agent": "@beta"})
		if run := w.run(before.ID); run.State != core.RunNotStarted {
			t.Fatalf("alpha's run: %+v", run)
		}
		var d core.Decision
		if err := w.db().Get(w.ctx(), &d, store.Eq("id", dec)); err != nil || d.AskedID != o.beta {
			t.Fatalf("the question is asked of %q, %v", d.AskedID, err)
		}
		c := o.claimOf(o.chat)
		if c.Agent.Handle != "@beta" || c.AskedBy != "@mia" {
			t.Fatalf("who answers: %s, for %s", c.Agent.Handle, c.AskedBy)
		}
		if got := itemTexts(c); !slices.Contains(got, "First") || !slices.Contains(got, "@alpha second") {
			t.Fatalf("beta's items: %q", got)
		}
		w.finish(o.r, c, "On both.")
		for _, run := range w.runsOf(o.alpha) {
			if run.Open() && run.ThreadID == w.chatRow(o.chat).ThreadID {
				t.Fatalf("alpha still has a run there: %+v", run)
			}
		}
	})
}

// TestAReplyInProgressIsFinishedByItsAgent: another agent chosen while a
// reply is in progress leaves it to end, and it is posted; what was said
// meanwhile, and what tasks handed off before come to, is the new agent's.
func TestAReplyInProgressIsFinishedByItsAgent(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		o := newOutcomeWorld(t, st)
		w := o.world
		w.agent("gamma")
		w.do(o.mia, "message.create", M{"chat": o.chat, "body": "How is it?"})
		c := o.claimOf(o.chat)
		w.accept(o.r, c)
		w.do(o.mia, "message.create", M{"chat": o.chat, "body": "And the lights?"})
		if e := w.refused(engine.CodeConflict, o.mia, "chat.reset", M{"id": o.chat}); e == nil {
			t.Fatal("the context was reset under a reply")
		}
		w.do(o.mia, "chat.set_agent", M{"id": o.chat, "agent": "@gamma"})
		if run := w.run(c.Run.ID); run.State != core.RunRunning {
			t.Fatalf("the reply in progress: %+v", run)
		}
		w.finish2(o.r, c, "Going well.")
		if said := w.commentsOn(o.chat); said[len(said)-1].AuthorID != o.alpha {
			t.Fatalf("the last message: %+v", said[len(said)-1])
		}
		next := o.claimOf(o.chat)
		if next.Agent.Handle != "@gamma" || !slices.Contains(itemTexts(next), "And the lights?") {
			t.Fatalf("who follows: %s, %q", next.Agent.Handle, itemTexts(next))
		}
		w.finish(o.r, next, "On.")

		before := len(o.told())
		w.do(o.mia, "task.update", M{"id": "SVA-1", "status": "Done"})
		if n := len(o.told()); n != before {
			t.Fatalf("the agent before was told of its task: %d", n-before)
		}
		if got := o.claimOf(o.chat); got.Agent.Handle != "@gamma" || len(got.Items) != 1 || got.Items[0].Outcome == nil {
			t.Fatalf("the outcome's run: %s, %+v", got.Agent.Handle, got.Items)
		}
	})
}

// TestWhatARunNeverTookUpIsToldAgain: a session is told what was said since
// its program last took a prompt: a run that failed before that leaves it
// to the next.
func TestWhatARunNeverTookUpIsToldAgain(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		o := newOutcomeWorld(t, st)
		w := o.world
		w.chat(o.mia, "@beta", "Beta, a word")
		w.finish(o.r, o.claimOf(o.chat), "Here.")
		w.chat(o.mia, "@alpha", "Back to you")
		c := o.claimOf(o.chat)
		if len(c.History) != 2 {
			t.Fatalf("what alpha missed: %+v", c.History)
		}
		if err := w.endRun(c, engine.RunEnd{State: core.RunFailed, Reason: core.RunStartFailed}); err != nil {
			t.Fatal(err)
		}
		w.do(o.mia, "message.create", M{"chat": o.chat, "body": "Again?"})
		again := o.claimOf(o.chat)
		if !again.Session.Resume || len(again.History) < 2 || again.History[0].Text != "Beta, a word" {
			t.Fatalf("after a run that never began: resume %v, %+v", again.Session.Resume, again.History)
		}
		if err := w.acceptRun(again, id.New(), false); err != nil {
			t.Fatal(err)
		}
	})
}

// TestNothingAskedBeforeAResetIsAnsweredAfterIt: the context is not reset
// under a reply that waits to start. Once that is stopped, what it was
// asked is given to no agent after the reset, nor asked again, and the
// session that starts is not told that one was lost.
func TestNothingAskedBeforeAResetIsAnsweredAfterIt(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		o := newOutcomeWorld(t, st)
		w := o.world
		w.do(o.mia, "message.create", M{"chat": o.chat, "body": "The secret is heron"})
		waiting := w.openRun(o.alpha)
		w.refused(engine.CodeConflict, o.mia, "chat.reset", M{"id": o.chat})
		w.do(o.mia, "run.stop", M{"id": waiting.ID})
		w.do(o.mia, "chat.reset", M{"id": o.chat})
		w.refused(engine.CodeConflict, o.mia, "run.retry", M{"id": waiting.ID})
		w.chat(o.mia, "@beta", "Hello")
		c := o.claimOf(o.chat)
		if got := itemTexts(c); !slices.Contains(got, "Hello") || slices.Contains(got, "The secret is heron") || c.History != nil {
			t.Fatalf("beta is given %q, told %+v", got, c.History)
		}
		w.finish(o.r, c, "Hi.")
		w.chat(o.mia, "@alpha", "And you?")
		if c = o.claimOf(o.chat); c.Session.Resume || c.Session.Lost {
			t.Fatalf("alpha's session after the reset: %+v", c.Session)
		}
		w.finish(o.r, c, "Hi too.")
	})
}

// TestAnAnswerGoesToTheAgentThatAnswersNow: the answer to a question an
// agent asked in a chat is news for the agent chosen since.
func TestAnAnswerGoesToTheAgentThatAnswersNow(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		o := newOutcomeWorld(t, st)
		w := o.world
		w.do(o.mia, "message.create", M{"chat": o.chat, "body": "Ask me something"})
		c := o.claimOf(o.chat)
		asked, err := w.asRun(o.alpha, c.Run.ID, "decision.open", M{"chat": o.chat, "question": "Which arena?", "ask": "@mia", "options": []M{{"label": "Old"}, {"label": "New"}}})
		if err != nil {
			t.Fatal(err)
		}
		w.finish(o.r, c, "Asked.")
		w.do(o.mia, "chat.set_agent", M{"id": o.chat, "agent": "@beta"})
		var opts []core.Option
		if err := w.db().List(w.ctx(), &opts, store.Q{Where: []store.Cond{store.Eq("decision_id", asked.Ref)}, Order: "rank"}); err != nil {
			t.Fatal(err)
		}
		w.do(o.mia, "decision.pick", M{"id": asked.Ref, "option": opts[0].ID})
		if c = o.claimOf(o.chat); c.Agent.Handle != "@beta" || len(c.Items) != 1 || c.Items[0].Type != core.NotePicked {
			t.Fatalf("who is told: %s, %+v", c.Agent.Handle, c.Items)
		}
	})
}

// TestAMessageNoAgentWouldAnswerIsRefused: a message for an agent that does
// not answer there now, or in a chat whose agent cannot answer any more, is
// refused, a question's thread included.
func TestAMessageNoAgentWouldAnswerIsRefused(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		o := newOutcomeWorld(t, st)
		w := o.world
		refused := func(reason string, args M) {
			t.Helper()
			if e := w.refused(engine.CodeConflict, o.mia, "message.create", args); e.Reason != reason {
				t.Fatalf("%v is refused as %+v, want %s", args, e, reason)
			}
		}
		refused(engine.ReasonAgentChanged, M{"chat": o.chat, "agent": "@beta", "body": "For beta"})
		w.do(o.mia, "message.create", M{"chat": o.chat, "agent": "@alpha", "body": "For alpha"})
		dec := w.do(o.mia, "decision.open", M{"chat": o.chat, "question": "Which arena?", "ask": "@alpha", "options": []M{{"label": "Old"}, {"label": "New"}}}).Ref
		w.do(w.owner.ID, "member.update", M{"id": "@alpha", "suspended": true})
		refused(engine.ReasonNoAgent, M{"chat": o.chat, "body": "Anyone?"})
		refused(engine.ReasonNoAgent, M{"decision": dec, "body": "Anyone?"})
	})
}

// TestAnAgentOutsideARunLeavesAPersonsChatAlone: an agent's own credential
// does not reach a person's chat, so marking its whole inbox takes nothing
// that waits there.
func TestAnAgentOutsideARunLeavesAPersonsChatAlone(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		o := newOutcomeWorld(t, st)
		w := o.world
		own := w.ask(o.mia, w.workspaceChat(o.mia), "@alpha", "Between us")
		w.do(o.alpha, "notification.read", M{"all": true, "archive": true})
		if n := w.rows("notifications", store.Eq("thread_id", w.chatRow(own).ThreadID), store.Eq("user_id", o.alpha), store.Null("archived_at")); n != 1 {
			t.Fatalf("%d messages still wait, want 1", n)
		}
	})
}

// TestAnInheritedHandoffIsForWhoAskedInTheChat: a task made by another
// person's run on a task a person's own chat handed off is news to that
// chat, for its person.
func TestAnInheritedHandoffIsForWhoAskedInTheChat(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		o := newOutcomeWorld(t, st)
		w := o.world
		cy := w.person("cy")
		own := w.ask(o.mia, w.workspaceChat(o.mia), "@alpha", "Make a task")
		c := o.claimOf(own)
		made, err := w.asRun(o.alpha, c.Run.ID, "task.create", M{"project": "SVA", "title": "The gate"})
		if err != nil {
			t.Fatal(err)
		}
		w.finish(o.r, c, "Made.")
		w.do(cy, "task.update", M{"id": made.Ref, "assignee": "@beta"})
		c = o.claimOf(made.Key)
		if _, err := w.asRun(o.beta, c.Run.ID, "task.create", M{"project": "SVA", "title": "Its hinge"}); err != nil {
			t.Fatal(err)
		}
		if n := w.rows("handoffs", store.Eq("thread_id", w.chatRow(own).ThreadID), store.Eq("asked_by", o.mia)); n != 2 {
			t.Fatalf("%d hand-offs are for mia, want both", n)
		}
	})
}
