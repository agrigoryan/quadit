package engine_test

import (
	"testing"

	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestOnlyAnAdminMakesAndChangesAgents: an admin of the workspace makes,
// changes, suspends and removes agents; a member does not, and no agent
// does, whatever its role.
func TestOnlyAnAdminMakesAndChangesAgents(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		bob := w.person("bob") // a member
		lead := w.do(w.owner.ID, "agent.create", M{"name": "Lead", "handle": "lead", "role": "admin", "scope": M{"needs_approval": []string{}}}).Ref
		w.agent("coder")

		w.refused(engine.CodeForbidden, bob, "agent.create", M{"name": "Ink", "handle": "ink"})
		w.refused(engine.CodeForbidden, bob, "agent.update", M{"id": "@coder", "name": "Ink"})
		for _, ch := range []struct {
			typ  string
			args M
		}{
			{"agent.create", M{"name": "Ink", "handle": "ink"}},
			{"agent.update", M{"id": "@coder", "name": "Ink"}},
			{"agent.update", M{"id": "@lead", "name": "Boss"}},
			{"member.update", M{"id": "@coder", "suspended": true}},
			{"member.update", M{"id": "@lead", "role": "member"}},
			{"member.remove", M{"id": "@coder"}},
		} {
			if e := w.refused(engine.CodeForbidden, lead, ch.typ, ch.args); e.Message == "" {
				t.Errorf("an admin agent's %s: %+v", ch.typ, e)
			}
		}
		// An admin agent still changes the people of the workspace.
		w.do(lead, "member.update", M{"id": "@bob", "title": "Artist"})

		w.do(w.owner.ID, "agent.update", M{"id": "@coder", "name": "Ink"})
		w.do(w.owner.ID, "member.update", M{"id": "@coder", "suspended": true})
		w.do(w.owner.ID, "member.remove", M{"id": "@coder"})
	})
}
