package server_test

import (
	"testing"

	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestASourcesAdminFieldsAreAPersonsAlone (A4): a source's canonical place
// and base ref are read by a person who is an admin of the project, not
// by an admin agent through its own token.
func TestASourcesAdminFieldsAreAPersonsAlone(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": "Alpha", "handle": "alpha", "role": "admin"})
		var tok struct {
			Token string `json:"token"`
		}
		s.call(t, s.owner, "", "POST", w+"/tokens", M{"user": "@alpha"}, 201, &tok)
		s.readyAgents(t, "SVA")
		type read struct {
			Source *struct {
				Canonical string `json:"canonical"`
				BaseRef   string `json:"base_ref"`
			}
		}
		var owner, agent read
		s.call(t, s.owner, "", "GET", w+"/projects/SVA/source", nil, 200, &owner)
		if owner.Source == nil || owner.Source.Canonical == "" {
			t.Fatalf("the source as its admin reads it: %+v", owner.Source)
		}
		s.call(t, nil, tok.Token, "GET", w+"/projects/SVA/source", nil, 200, &agent)
		if agent.Source == nil || agent.Source.Canonical != "" || agent.Source.BaseRef != "" {
			t.Fatalf("the source as an admin agent reads it: %+v", agent.Source)
		}
	})
}
