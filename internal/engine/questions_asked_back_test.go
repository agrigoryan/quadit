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

// lastSaid is the last comment on key a run posted as its reply.
func (w *world) lastSaid(key string) core.Message {
	w.t.Helper()
	said := slices.DeleteFunc(w.commentsOn(key), func(m core.Message) bool { return m.RunID == "" })
	if len(said) == 0 {
		w.t.Fatalf("no run replied on %s", key)
	}
	return slices.MaxFunc(said, func(a, b core.Message) int { return int(a.CreatedSeq - b.CreatedSeq) })
}

// firstOption is the id of a question's first option.
func (q questions) firstOption(ref string) string {
	q.t.Helper()
	var options []core.Option
	if err := q.db().List(q.ctx(), &options, store.Q{Where: []store.Cond{store.Eq("decision_id", ref)}, Order: "rank", Limit: 1}); err != nil || len(options) == 0 {
		q.t.Fatalf("no option of %s: %v", ref, err)
	}
	return options[0].ID
}

// TestAskingBackIsAnsweredUnderTheQuestion: a comment on an agent's open
// question starts it, whatever program it runs; it is told that the
// comment is on its question, its reply is put there, and the question
// stays open for its answer, which starts it as ever.
func TestAskingBackIsAnsweredUnderTheQuestion(t *testing.T) {
	t.Parallel()
	for _, program := range []string{core.ProgramClaude, core.ProgramCodex, core.ProgramAntigravity} {
		t.Run(program, func(t *testing.T) {
			t.Parallel()
			testdb.Each(t, func(t *testing.T, st store.Store) {
				q := newQuestions(t, st)
				q.do(q.owner.ID, "agent.update", M{"id": "@artist", "program": program})
				comp := q.ready("SVA")
				key := q.newTask("Draw the boss")
				first := q.claim(comp)
				q.ok("accept", q.acceptRun(first, id.New(), true))
				ref := q.ask(q.artist, key, "@aram")
				q.ok("end", q.endRun(first, engine.RunEnd{State: core.RunDone, Final: "Which one?"}))

				q.do(q.owner.ID, "message.create", M{"decision": ref, "body": "What does A cost?"})
				back := q.claim(comp)
				if len(back.Items) != 1 || back.Items[0].Question != ref || back.Items[0].Decision != "" {
					t.Fatalf("what the agent is told: %+v", back.Items)
				}
				q.finish(comp, back, "A costs a day more.")
				if said := q.lastSaid(key); said.DecisionID != ref || said.Body != "A costs a day more." {
					t.Fatalf("the reply is not on the question: %+v", said)
				}
				if d := q.decision(ref); d.State != core.StateOpen {
					t.Fatalf("the question was settled by asking back: %+v", d)
				}
				q.noClaim(comp) // its own reply asks nothing

				q.do(q.owner.ID, "decision.pick", M{"id": ref, "option": 1})
				answered := q.claim(comp)
				if len(answered.Items) != 1 || answered.Items[0].Type != core.NotePicked || answered.Items[0].Decision != ref {
					t.Fatalf("the answer: %+v", answered.Items)
				}
				q.finish(comp, answered, "Drawn.")
				if said := q.lastSaid(key); said.DecisionID != "" {
					t.Fatalf("the reply to an answer is on the task: %+v", said)
				}
			})
		})
	}
}

// TestAskingBackReachesWhoAsked: the agent that asked hears a comment on
// its open question though the task is another's; one that mentions
// someone else is not for it.
func TestAskingBackReachesWhoAsked(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		q := newQuestions(t, st)
		comp := q.ready("SVA")
		key := q.do(q.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@bea"}).Key
		ref := q.ask(q.artist, key, "@aram")
		q.do(q.owner.ID, "message.create", M{"decision": ref, "body": "@bea which do you like?"})
		q.noClaim(comp)
		option := q.firstOption(ref)
		q.do(q.owner.ID, "message.create", M{"option": option, "body": "What does it cost?"})
		q.finish(comp, q.claim(comp), "A day.")
		if said := q.lastSaid(key); said.DecisionID != ref || said.OptionID != option {
			t.Fatalf("the reply is not on the option: %+v", said)
		}
	})
}

// TestAReplyToMoreThanTheQuestionIsOnTheTask: asked back and something
// else besides, or its question answered while it worked, the agent's
// reply is on the task.
func TestAReplyToMoreThanTheQuestionIsOnTheTask(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		q := newQuestions(t, st)
		comp := q.ready("SVA")
		key := q.newTask("Draw the boss")
		q.finish(comp, q.claim(comp), "On it.")
		ref := q.ask(q.artist, key, "@aram")
		q.do(q.owner.ID, "message.create", M{"decision": ref, "body": "What does A cost?"})
		q.do(q.owner.ID, "message.create", M{"task": key, "body": "And draw the hat."})
		q.finish(comp, q.claim(comp), "A day, and the hat is there.")
		if said := q.lastSaid(key); said.DecisionID != "" {
			t.Fatalf("a reply to more than the question: %+v", said)
		}
		q.do(q.owner.ID, "message.create", M{"decision": ref, "body": "And B?"})
		c := q.claim(comp)
		q.do(q.owner.ID, "decision.pick", M{"id": ref, "option": 1})
		q.finish(comp, c, "Two days.")
		if said := q.lastSaid(key); said.DecisionID != "" || said.Body != "Two days." {
			t.Fatalf("a reply on a question answered meanwhile: %+v", said)
		}
	})
}

// TestAMessageDeletedBeforeTheRunLeavesTheReplyOnTheQuestion: a comment on
// the task deleted before the agent began was never asked of it.
func TestAMessageDeletedBeforeTheRunLeavesTheReplyOnTheQuestion(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		q := newQuestions(t, st)
		comp := q.ready("SVA")
		key := q.newTask("Draw the boss")
		q.finish(comp, q.claim(comp), "On it.")
		ref := q.ask(q.artist, key, "@aram")
		gone := q.do(q.owner.ID, "message.create", M{"task": key, "body": "And draw the hat."}).Ref
		q.do(q.owner.ID, "message.delete", M{"id": gone})
		q.do(q.owner.ID, "message.create", M{"decision": ref, "body": "What does A cost?"})
		q.finish(comp, q.claim(comp), "A day.")
		if said := q.lastSaid(key); said.DecisionID != ref {
			t.Fatalf("the reply is not on the question: %+v", said)
		}
	})
}

// TestAskingBackInAChatIsAnsweredByItsAgentNow: the agent chosen for a
// chat after another asked there answers for the question, as it hears the
// question's answer.
func TestAskingBackInAChatIsAnsweredByItsAgentNow(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		o := newOutcomeWorld(t, st)
		w := o.world
		ref := w.do(o.alpha, "decision.open", M{"chat": o.chat, "question": "Which arena?", "ask": "@mia", "options": []M{{"label": "Old"}, {"label": "New"}}}).Ref
		w.do(o.mia, "chat.set_agent", M{"id": o.chat, "agent": "@beta"})
		w.do(o.mia, "message.create", M{"chat": o.chat, "body": "Go on."})
		w.finish(o.r, o.claimOf(o.chat), "On it.") // with the outcome of the task given out before
		w.do(o.mia, "message.create", M{"decision": ref, "body": "How big is the new one?"})
		c := o.claimOf(o.chat)
		if c.Agent.Handle != "@beta" || len(c.Items) != 1 || c.Items[0].Question != ref {
			t.Fatalf("what beta is told: %s %+v", c.Agent.Handle, c.Items)
		}
		w.finish(o.r, c, "Forty tiles.")
		var said []core.Message
		if err := w.db().List(w.ctx(), &said, store.Q{Where: []store.Cond{store.Eq("decision_id", ref), store.Eq("author_id", o.beta)}}); err != nil || len(said) != 1 {
			t.Fatalf("beta's reply on the question: %+v, %v", said, err)
		}
	})
}
