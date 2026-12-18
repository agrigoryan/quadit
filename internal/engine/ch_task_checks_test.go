package engine_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestAMemberWhoCannotReadAProjectIsGivenNoWorkInIt: a task of a project a
// member may not read cannot be given to them, wait on them or ask them a
// question, whoever writes it; and they are not told of it when it
// mentions them. In a project they may read, the same is allowed.
func TestAMemberWhoCannotReadAProjectIsGivenNoWorkInIt(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		narrow := w.do(w.owner.ID, "agent.create", M{"program": "claude", "name": "Narrow", "handle": "narrow", "scope": M{"projects": []string{"SVA"}}}).Ref
		w.do(w.owner.ID, "task.create", M{"project": "OPS", "title": "Rotate keys"})

		for _, refused := range []struct {
			field, typ string
			args       M
		}{
			{"assignee", "task.create", M{"project": "OPS", "title": "Patch the kernel", "assignee": "@narrow"}},
			{"waiting_on", "task.create", M{"project": "OPS", "title": "Patch the kernel", "waiting_on": "@narrow"}},
			{"assignee", "task.update", M{"id": "OPS-1", "assignee": "@narrow"}},
			{"waiting_on", "task.update", M{"id": "OPS-1", "waiting_on": "@narrow"}},
			{"waiting_on", "message.create", M{"task": "OPS-1", "body": "Your turn.", "waiting_on": "@narrow"}},
			{"ask", "decision.open", M{"task": "OPS-1", "question": "Which vault?", "options": []M{{"label": "Ours"}, {"label": "Theirs"}}, "ask": "@narrow"}},
		} {
			if e := w.refused(engine.CodeInvalid, w.owner.ID, refused.typ, refused.args); e.Field != refused.field {
				t.Errorf("%s is refused for %q, want %q: %v", refused.typ, e.Field, refused.field, e)
			}
		}
		w.do(w.owner.ID, "message.create", M{"task": "OPS-1", "body": "@narrow knows the vault."})
		if inbox := w.inbox(narrow); len(inbox) != 0 {
			t.Fatalf("a member is told of a task of a project they may not read: %+v", inbox)
		}
		if t1 := w.task("OPS-1"); t1.AssigneeID != "" || t1.WaitingOnID != "" {
			t.Fatalf("OPS-1 was given to the member after all: %+v", t1)
		}

		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Boss design", "assignee": "@narrow", "waiting_on": "@narrow"})
		w.do(w.owner.ID, "decision.open", M{"task": "SVA-1", "question": "Which explosion?", "options": []M{{"label": "Ring"}, {"label": "Burst"}}, "ask": "@narrow"})
		w.do(w.owner.ID, "message.create", M{"task": "SVA-1", "body": "@narrow over to you.", "waiting_on": "@narrow"})
		if inbox := w.inbox(narrow); len(inbox) == 0 {
			t.Fatal("a member is not told of work in a project they may read")
		}
	})
}

// TestATaskIsNotMovedAwayFromWhoseWorkItIs: a task cannot be moved to a
// project that the member it is given to, waits on or asks cannot read;
// the refusal names them. Once they are taken off it, it moves.
func TestATaskIsNotMovedAwayFromWhoseWorkItIs(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		w.do(w.owner.ID, "agent.create", M{"program": "claude", "name": "Narrow", "handle": "narrow", "scope": M{"projects": []string{"SVA"}}})
		w.do(w.owner.ID, "agent.create", M{"program": "claude", "name": "Asked", "handle": "asked", "scope": M{"projects": []string{"SVA"}}})
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Boss design", "assignee": "@narrow", "waiting_on": "@narrow"})
		decision := w.do(w.owner.ID, "decision.open", M{"task": "SVA-1", "question": "Which explosion?", "options": []M{{"label": "Ring"}, {"label": "Burst"}}, "ask": "@asked"}).Ref

		e := w.refused(engine.CodeInvalid, w.owner.ID, "task.move", M{"id": "SVA-1", "project": "OPS"})
		if e.Field != "project" || !strings.Contains(e.Message, "@narrow") || !strings.Contains(e.Message, "@asked") {
			t.Fatalf("the refusal does not name who cannot read the project: %v", e)
		}
		if got := w.task("SVA-1"); got.Key != "SVA-1" {
			t.Fatalf("the task moved after all: %s", got.Key)
		}

		w.do(w.owner.ID, "task.update", M{"id": "SVA-1", "assignee": nil, "waiting_on": nil})
		w.refused(engine.CodeInvalid, w.owner.ID, "task.move", M{"id": "SVA-1", "project": "OPS"})
		w.do(w.owner.ID, "decision.delete", M{"id": decision})
		w.do(w.owner.ID, "task.move", M{"id": "SVA-1", "project": "OPS"})
	})
}

// TestAnAgentsQuestionGoesToWhoGaveItTheTask: an agent that asks nobody
// by name asks the person who gave it the task (asked_by), by the same
// rule as naming them: a task of a project that person cannot read is
// refused, saying so. A task nobody gave it is refused: it names someone.
func TestAnAgentsQuestionGoesToWhoGaveItTheTask(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		mia := core.User{ID: id.New(), Kind: core.KindPerson, Name: "Mia", Email: "mia-" + id.New() + "@example.com", CreatedAt: 1, UpdatedAt: 1}
		if err := st.Insert(context.Background(), mia); err != nil {
			t.Fatal(err)
		}
		w.do(w.owner.ID, "member.add", M{"user": mia.ID, "handle": "mia", "scope": M{"projects": []string{"SVA"}}})
		helper := w.agent("helper")
		w.do(helper, "task.create", M{"project": "OPS", "title": "Rotate keys"})
		w.do(mia.ID, "task.create", M{"project": "SVA", "title": "Boss design", "assignee": "@helper"})
		question := func(task string) M {
			return M{"task": task, "question": "Which one?", "options": []M{{"label": "This"}, {"label": "That"}}}
		}

		e := w.refused(engine.CodeInvalid, helper, "decision.open", question("OPS-1"))
		if e.Field != "ask" || !strings.Contains(e.Message, "name who to ask") {
			t.Fatalf("the refusal of a task nobody gave does not say to name someone: %v", e)
		}
		w.do(w.owner.ID, "member.update", M{"id": "@mia", "scope": M{"projects": []string{"OPS"}}})
		e = w.refused(engine.CodeInvalid, helper, "decision.open", question("SVA-1"))
		if e.Field != "ask" || !strings.Contains(e.Message, "@mia") {
			t.Fatalf("the refusal does not say who cannot read the project: %v", e)
		}
		w.do(w.owner.ID, "member.update", M{"id": "@mia", "scope": M{"projects": []string{"SVA"}}})
		w.do(helper, "decision.open", question("SVA-1"))
		if got := w.task("SVA-1").WaitingOnID; got != mia.ID {
			t.Fatalf("SVA-1 waits on %q, want the person who gave it", got)
		}
	})
}

// TestAnAgentIsNeverTheAskerOfATask: a task's asked_by is always a person.
// An agent that names itself (or another agent) with for does not become
// the one a task assigned to it is worked for; and when asked_by names an
// agent all the same (a row from before this rule), a question that names
// nobody is refused rather than put to that agent or to the asker itself.
func TestAnAgentIsNeverTheAskerOfATask(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		ctx := context.Background()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		helper, scribe := w.agent("helper"), w.agent("scribe")
		for _, who := range []string{"me", "@scribe"} {
			raw, _ := json.Marshal(M{"project": "SVA", "title": "Plan for " + who, "assignee": "@helper"})
			res, err := w.e.Apply(ctx, w.ws.ID, engine.Actor{UserID: helper}, engine.Change{ID: id.New(), Type: "task.create", Args: raw, For: who})
			if err != nil {
				t.Fatalf("task.create for %s: %v", who, err)
			}
			if got := w.task(res.Key).AskedBy; got != "" {
				t.Errorf("a task an agent made for %s is asked by %q, want nobody", who, got)
			}
		}
		question := M{"task": "SVA-1", "question": "Which one?", "options": []M{{"label": "This"}, {"label": "That"}}}
		for _, asker := range []string{helper, scribe} {
			if _, err := st.Update(ctx, "tasks", M{"asked_by": asker}, store.Eq("key", "SVA-1")); err != nil {
				t.Fatal(err)
			}
			if e := w.refused(engine.CodeInvalid, helper, "decision.open", question); e.Field != "ask" {
				t.Errorf("a question by default to the agent %s: %v, want a refusal of ask", asker, e)
			}
		}
		if got := w.task("SVA-1").WaitingOnID; got != "" {
			t.Errorf("SVA-1 waits on %q, want nobody", got)
		}
	})
}
