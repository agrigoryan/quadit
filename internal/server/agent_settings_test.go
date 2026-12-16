package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestAnAgentsInstructionsAreForAdminsAlone: what an agent is told is in
// no member row a page or a client copies, nor in the feed, old or new; an
// admin reads it with the agent's own settings, and nobody else does.
func TestAnAgentsInstructionsAreForAdminsAlone(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		bea, _ := s.invitedPerson(t)
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "model": "opus", "name": "Ink", "handle": "ink", "instructions": "First plan, kept close."})
		s.change(t, s.owner, "", "agent.update", M{"id": "@ink", "instructions": "  Second plan,\n\tkept close.\n"})
		for _, read := range []string{"/bootstrap", "/list/members", "/events?after=0", "/me"} {
			for who, hc := range map[string]*http.Client{"the owner": s.owner, "Bea": bea} {
				if body := s.call(t, hc, "", "GET", w+read, nil, 200, nil); strings.Contains(body, "plan") {
					t.Errorf("%s reads an agent's instructions in %s", who, read)
				}
			}
		}
		var settings struct {
			Handle, Program, Model, Instructions string
		}
		s.call(t, s.owner, "", "GET", w+"/agents/@ink/settings", nil, 200, &settings)
		if settings.Handle != "ink" || settings.Program != "claude" || settings.Model != "opus" || settings.Instructions != "  Second plan,\n\tkept close.\n" {
			t.Errorf("the agent's settings: %+v", settings)
		}
		s.call(t, bea, "", "GET", w+"/agents/@ink/settings", nil, 403, nil)
		s.call(t, nil, s.agentToken(t, "helper"), "GET", "/api/v1/w/-/agents/@ink/settings", nil, 403, nil)
		s.call(t, s.owner, "", "GET", w+"/agents/@nobody/settings", nil, 404, nil)
	})
}
