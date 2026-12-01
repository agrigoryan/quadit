package engine_test

import (
	"context"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestAHelperAnswersToItsMakerWithinItsReach: a helper made for a task
// answers to the person who made it, or to the person its maker answers
// to when an agent made it, and to nobody else named; and it is made only
// for a task in a project its maker reaches.
func TestAHelperAnswersToItsMakerWithinItsReach(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "project.create", M{"key": "OPS", "name": "Operations"})
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Boss"})
		bob := w.person("bob")
		coder := w.agent("coder") // the owner answers for it

		t.Run("its maker, or its maker's person", func(t *testing.T) {
			if e := w.refused(engine.CodeInvalid, bob, "agent.create", M{"name": "Ink", "handle": "ink", "task": "SVA-1", "responsible": "@aram"}); e.Field != "responsible" {
				t.Errorf("a member's helper naming the owner: %+v", e)
			}
			w.refused(engine.CodeInvalid, coder, "agent.create", M{"name": "Ink", "handle": "ink", "task": "SVA-1", "responsible": "@bob"})
			mine := w.do(bob, "agent.create", M{"name": "Ink", "handle": "ink", "task": "SVA-1", "responsible": "@bob"}).Ref
			var u core.User
			if err := st.Get(context.Background(), &u, store.Eq("id", mine)); err != nil || u.ResponsibleID != bob {
				t.Errorf("bob's helper answers to %q, %v", u.ResponsibleID, err)
			}
			w.do(coder, "agent.create", M{"name": "Pen", "handle": "pen", "task": "SVA-1", "responsible": "@aram"})
		})
		t.Run("only for a task its maker reaches", func(t *testing.T) {
			w.do(w.owner.ID, "member.update", M{"id": "@bob", "scope": M{"projects": []string{"OPS"}}})
			w.refused(engine.CodeForbidden, bob, "agent.create", M{"name": "Far", "handle": "far", "task": "SVA-1"})
		})
	})
}
