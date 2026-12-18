package server_test

import (
	"context"
	"errors"
	"testing"

	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/server"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// hostHere is a process that may hold the agents, as the app's is.
type hostHere struct {
	e    func() *engine.Engine
	host string
	h    *engine.Hold
}

func (a *hostHere) HostID() string { return a.host }
func (a *hostHere) CanHold() bool  { return true }
func (a *hostHere) Holding() bool  { return a.h != nil }
func (a *hostHere) Wake()          {}
func (a *hostHere) Await(context.Context, string) (seam.Outcome, error) {
	return seam.Outcome{}, errors.New("no runner here")
}
func (a *hostHere) Here(ctx context.Context, seenHost string, seenFence int64) error {
	if seenHost == "" {
		h, err := a.e().TakeHold(ctx, engine.HoldOptions{Host: a.host})
		if err == nil {
			a.h = h
		}
		if errors.Is(err, engine.ErrHeldElsewhere) {
			err = engine.ErrHoldChanged
		}
		return err
	}
	h, err := a.e().RebindHold(ctx, engine.HoldOptions{Host: a.host}, seenHost, seenFence)
	if err == nil {
		a.h = h
	}
	return err
}

// TestTheAgentsAreReadAndSetByTheInstallAdmin: the install admin reads
// the agents and changes their settings; nobody else does; a project's
// source asked before any machine holds the agents is refused
// agents_unbound; once held, a change of place is a request its admin
// follows by id, and the source reads with it.
func TestTheAgentsAreReadAndSetByTheInstallAdmin(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		var s *site
		a := &hostHere{host: id.New()}
		s = newSiteWith(t, st, func(cfg *server.Config) { cfg.Agents = a })
		a.e = s.srv.Engine
		bea, _ := s.invitedPerson(t)
		var raw map[string]any
		s.call(t, s.owner, "", "GET", "/api/v1/admin/agents", nil, 200, &raw)
		for _, list := range []string{"programs", "logins", "quarantine", "requests"} {
			if _, isList := raw[list].([]any); !isList {
				t.Fatalf("%s is not a list: %v", list, raw[list])
			}
		}
		var got engine.AgentsAdmin
		s.call(t, s.owner, "", "GET", "/api/v1/admin/agents", nil, 200, &got)
		if got.Hold.HostID != nil || !got.CanHold || got.Hold.ThisHost != a.host {
			t.Fatalf("before any hold: %+v", got.Hold)
		}
		s.call(t, bea, "", "GET", "/api/v1/admin/agents", nil, 403, nil)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.call(t, s.owner, "", "PUT", w+"/projects/SVA/source", M{"expect": nil, "path": "/src/sva", "mode": "in_place"}, 409, nil)

		s.call(t, s.owner, "", "POST", "/api/v1/admin/agents/here", M{"understood": true, "seen": M{"host_id": nil, "fence": 0}}, 200, nil)
		t.Cleanup(func() { a.h.Close() })
		s.call(t, s.owner, "", "PATCH", "/api/v1/admin/agents", M{"parallel": 3, "enabled": true}, 200, &got)
		if got.Parallel != 3 || !got.Enabled || got.Hold.HostID == nil || *got.Hold.HostID != a.host || !got.Hold.HolderHere {
			t.Fatalf("after the change: %+v", got)
		}
		s.call(t, s.owner, "", "PATCH", "/api/v1/admin/agents", M{"parallel": 99}, 400, nil)
		s.call(t, s.owner, "", "POST", "/api/v1/admin/agents/here", M{"understood": true, "seen": M{"host_id": a.host, "fence": 0}}, 409, nil)

		var asked struct {
			Request engine.HostRequestView `json:"request"`
		}
		s.call(t, s.owner, "", "PUT", w+"/projects/SVA/source", M{"expect": nil, "path": "/src/sva", "mode": "in_place"}, 202, &asked)
		if asked.Request.Kind != "source_set" || asked.Request.State != "open" {
			t.Fatalf("the request: %+v", asked.Request)
		}
		s.call(t, s.owner, "", "GET", "/api/v1/host-requests/"+asked.Request.ID, nil, 200, nil)
		s.call(t, bea, "", "GET", "/api/v1/host-requests/"+asked.Request.ID, nil, 404, nil)
		var read engine.ReadSource
		s.call(t, s.owner, "", "GET", w+"/projects/SVA/source", nil, 200, &read)
		if read.Source != nil || read.Request == nil || read.Request.ID != asked.Request.ID || read.Worktrees == nil {
			t.Fatalf("the source's read: %+v", read)
		}
		s.call(t, bea, "", "GET", w+"/agents/host", nil, 200, nil)
	})
}
