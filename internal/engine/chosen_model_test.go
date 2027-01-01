package engine_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// modelWorld is a workspace whose agent's program offers three models, the
// agent set to one of them at medium.
func modelWorld(t *testing.T, st store.Store) *seamWorld {
	sw := held(t, st, "SVA")
	sw.k.pass(engine.HoldQuiet + time.Second)
	sw.ok("models", sw.r.Models(sw.fence(), core.ProgramClaude, []core.Model{
		{ID: "big", Name: "Big 5", Default: true, Levels: []string{"low", "medium", "high", "max"}},
		{ID: "mid", Name: "Mid 5", Levels: []string{"low", "medium", "high"}},
		{ID: "small", Name: "Small 5"},
	}, true))
	sw.do(sw.owner.ID, "agent.update", M{"id": "@alpha", "program": core.ProgramClaude, "model": "mid", "effort": "medium"})
	return sw
}

// worked ends the run granted and says what it was to work with.
func (sw *seamWorld) worked() string {
	sw.t.Helper()
	g := sw.grant()
	sw.ok("preparing", sw.r.Preparing(g.Ref))
	sw.ok("launched", sw.r.Launched(g.Ref))
	a := seam.Accepted{ID: id.New(), ProgramSession: g.Session.NativeSession, Fresh: !g.Session.Resume, SessionGen: g.Session.Generation}
	if a.Fresh {
		a.ProgramSession = id.New()
	}
	gen, err := sw.r.Accept(g.Ref, a)
	sw.ok("accept", err)
	sw.finished(g, seam.Ended{State: core.RunDone, Final: "Done.", SessionGen: gen.SessionGen})
	return g.Agent.Model + " " + g.Agent.Effort
}

// TestATasksOwnModelAndLevel: a task's model and level go before its
// agent's, from the next run on, and count for its assignee alone.
func TestATasksOwnModelAndLevel(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := modelWorld(t, st)
		me := sw.owner.ID
		key := sw.do(me, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha", "model": "BIG 5", "effort": "Max"}).Key
		if task := sw.task(key); task.Model != "big" || task.Effort != "max" || task.ModelBy != me {
			t.Fatalf("made with %q %q by %q", task.Model, task.Effort, task.ModelBy)
		}
		again := func(want string, change M) {
			t.Helper()
			if change != nil {
				change["id"] = key
				sw.do(me, "task.update", change)
			}
			sw.say(key, "Go on")
			if got := sw.worked(); got != want {
				t.Errorf("after %v the run works with %q, not %q", change, got, want)
			}
		}
		if got := sw.worked(); got != "big max" {
			t.Errorf("the first run works with %q", got)
		}
		again("mid high", M{"model": "mid"})     // max, lowered to what the model takes
		again("small ", M{"model": "small"})     // a model without levels
		again("mid high", M{"model": "default"}) // the agent's model at the task's level
		again("mid medium", M{"effort": nil})    // the agent's own again
		if task := sw.task(key); task.ModelBy != "" {
			t.Errorf("nothing is chosen, by %q", task.ModelBy)
		}

		// A model its program offers no more does not fail the run.
		sw.do(me, "task.update", M{"id": key, "model": "big", "effort": "low"})
		sw.ok("models", sw.r.Models(sw.fence(), core.ProgramClaude, []core.Model{{ID: "mid", Name: "Mid 5", Levels: []string{"low", "medium"}}}, true))
		again("mid low", nil)

		// Another agent, asked something there, works as it is set.
		sw.do(me, "agent.create", M{"handle": "beta", "name": "Beta", "program": core.ProgramClaude, "effort": "medium"})
		sw.do(me, "message.create", M{"task": key, "body": "@beta what do you think?"})
		if got := sw.worked(); got != " medium" {
			t.Errorf("the one asked works with %q", got)
		}
	})
}

// TestAModelItsAgentHasNot is refused with those there are.
func TestAModelItsAgentHasNot(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := modelWorld(t, st)
		me := sw.owner.ID
		if e := sw.refused(engine.CodeInvalid, me, "task.create", M{"project": "SVA", "title": "A", "assignee": "@alpha", "model": "huge"}); !slices.Contains(e.Allowed, "big") {
			t.Errorf("an unknown model: %+v", e)
		}
		if e := sw.refused(engine.CodeInvalid, me, "task.create", M{"project": "SVA", "title": "A", "model": "big"}); !strings.Contains(e.Message, "assign the task") {
			t.Errorf("a model for nobody: %+v", e)
		}
		if e := sw.refused(engine.CodeInvalid, me, "task.create", M{"project": "SVA", "title": "A", "effort": "hard"}); !slices.Contains(e.Allowed, "high") {
			t.Errorf("an unknown level: %+v", e)
		}
	})
}

// TestAPersonsChoiceOfModelStays: a task's agent may choose where nobody
// did, and never goes against a person or another agent.
func TestAPersonsChoiceOfModelStays(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := modelWorld(t, st)
		beta := sw.agent("beta")
		key := sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "A task"}).Key
		sw.do(beta, "task.update", M{"id": key, "effort": "high"})
		if task := sw.task(key); task.Effort != "high" || task.ModelBy != beta {
			t.Fatalf("the agent's choice: %q by %q", task.Effort, task.ModelBy)
		}
		sw.do(sw.owner.ID, "task.update", M{"id": key, "effort": "low"})
		sw.refused(engine.CodeForbidden, beta, "task.update", M{"id": key, "effort": "max"})
		// Nor against another agent, which may have passed a person's word on.
		other := sw.do(sw.agent("gamma"), "task.create", M{"project": "SVA", "title": "Another", "effort": "high"}).Key
		sw.refused(engine.CodeForbidden, beta, "task.update", M{"id": other, "effort": "low"})
	})
}

// TestAChatsOwnModelAndLevel: the replies in a chat work with its model and
// level, those to a schedule alone with the schedule's, and with the
// agent's own again once they are taken back.
func TestAChatsOwnModelAndLevel(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := modelWorld(t, st)
		me := sw.owner.ID
		chat := sw.mainChat("SVA")
		sw.refused(engine.CodeInvalid, me, "chat.set_model", M{"id": chat, "model": "big"}) // nobody answers yet
		works := func(what, want string) {
			t.Helper()
			if got := sw.worked(); got != want {
				t.Errorf("%s works with %q, not %q", what, got, want)
			}
		}
		sw.do(me, "chat.set_model", M{"id": chat, "effort": "high"})
		sw.chat(me, "@alpha", "Plan the boss")
		works("a reply", "mid high")
		sw.do(me, "chat.set_model", M{"id": chat, "model": "big"})
		sw.do(me, "message.create", M{"chat": chat, "body": "And the gate"})
		works("a reply with a model chosen", "big high")

		every := M{"kind": "every", "minutes": 60}
		sw.refused(engine.CodeInvalid, me, "schedule.create", M{"chat": chat, "body": "Look", "timing": every, "model": "huge"})
		id := sw.do(me, "schedule.create", M{"chat": chat, "body": "Look", "timing": every, "model": "mid", "effort": "low"}).Ref
		sw.do(me, "schedule.run", M{"id": id})
		works("a schedule's reply", "mid low")
		sw.do(me, "schedule.run", M{"id": id})
		sw.do(me, "message.create", M{"chat": chat, "body": "And tell me of the gate"})
		works("a reply to a person too", "big high")
		sw.do(me, "schedule.update", M{"id": id, "model": nil})
		sw.do(me, "schedule.run", M{"id": id})
		works("a schedule's reply at its level alone", "big low")

		// Of several, the last to post counts, one that posts once too.
		sw.do(me, "schedule.run", M{"id": id})
		once := sw.do(me, "schedule.create", M{"chat": chat, "body": "Once", "timing": M{"kind": "once", "date": "2099-01-01", "time": "09:00", "zone": "UTC"}, "model": "mid", "effort": "high"}).Ref
		sw.do(me, "schedule.run", M{"id": once})
		works("a reply to two schedules", "mid high")

		sw.do(me, "chat.set_model", M{"id": chat, "model": "default", "effort": nil})
		sw.do(me, "message.create", M{"chat": chat, "body": "And the wall"})
		works("a reply as the agent is set", "mid medium")

		beta := sw.agent("beta")
		sw.do(me, "agent.update", M{"id": "@beta", "program": core.ProgramClaude, "model": "small"})
		// What was chosen for one agent's replies is not for another's.
		sw.do(me, "chat.set_model", M{"id": chat, "model": "big", "effort": "high"})
		sw.do(me, "chat.set_agent", M{"id": chat, "agent": "@alpha"}) // the same one: nothing changes
		sw.do(me, "message.create", M{"chat": chat, "body": "And the roof"})
		works("a reply of the same agent", "big high")
		sw.do(me, "chat.set_agent", M{"id": chat, "agent": "@beta"})
		sw.do(me, "message.create", M{"chat": chat, "body": "And the moat"})
		works("another agent's reply", "small ")
		sw.refused(engine.CodeForbidden, beta, "chat.set_model", M{"id": chat, "effort": "low"})
	})
}
