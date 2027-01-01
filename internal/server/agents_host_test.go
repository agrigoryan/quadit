package server_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/server"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// hostHere is a process that may hold the agents, as the app's is.
type hostHere struct {
	e     func() *engine.Engine
	host  string
	h     *engine.Hold
	woken atomic.Int32
}

func (a *hostHere) HostID() string { return a.host }
func (a *hostHere) CanHold() bool  { return true }
func (a *hostHere) Holding() bool  { return a.h != nil }
func (a *hostHere) Wake()          { a.woken.Add(1) }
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
		s = newSiteWith(t, st, func(cfg *server.Config) {
			cfg.Agents = a
			cfg.AgentsPassEnv = []string{"AWS_PROFILE", "VERTEX_REGION_*"}
		})
		a.e = s.srv.Engine
		bea, beaID := s.invitedPerson(t)
		var raw map[string]any
		s.call(t, s.owner, "", "GET", "/api/v1/admin/agents", nil, 200, &raw)
		if pass, _ := raw["pass_env"].([]any); len(pass) != 2 || pass[0] != "AWS_PROFILE" || pass[1] != "VERTEX_REGION_*" {
			t.Fatalf("the pass list's names: %v", raw["pass_env"])
		}
		for _, list := range []string{"programs", "logins", "quarantine", "requests", "pass_env"} {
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
		s.call(t, s.owner, "", "PUT", w+"/projects/SVA/source", M{"expect": nil, "path": testdb.OSPath("/src/sva"), "mode": "in_place"}, 409, nil)

		s.call(t, s.owner, "", "POST", "/api/v1/admin/agents/here", M{"understood": true, "seen": M{"host_id": nil, "fence": 0}}, 200, nil)
		t.Cleanup(func() { a.h.Close() })
		before := a.woken.Load()
		s.call(t, s.owner, "", "PATCH", "/api/v1/admin/agents", M{"parallel": 3, "enabled": true}, 200, &got)
		if a.woken.Load() == before {
			t.Error("a change of the agents' settings did not wake the runner")
		}
		// A change a grant may follow wakes it through the dispatcher.
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Draw the boss"})
		before = a.woken.Load()
		s.change(t, s.owner, "", "task.update", M{"id": "SVA-1", "status": "done"})
		for deadline := time.Now().Add(10 * time.Second); a.woken.Load() == before; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("a task closed did not wake the runner")
			}
		}
		if got.Parallel != 3 || !got.Enabled || got.Hold.HostID == nil || *got.Hold.HostID != a.host || !got.Hold.HolderHere {
			t.Fatalf("after the change: %+v", got)
		}
		s.call(t, s.owner, "", "PATCH", "/api/v1/admin/agents", M{"parallel": 99}, 400, nil)
		s.call(t, s.owner, "", "POST", "/api/v1/admin/agents/here", M{"understood": true, "seen": M{"host_id": a.host, "fence": 0}}, 409, nil)

		var asked struct {
			Request engine.HostRequestView `json:"request"`
		}
		s.call(t, s.owner, "", "PUT", w+"/projects/SVA/source", M{"expect": nil, "path": testdb.OSPath("/src/sva"), "mode": "in_place"}, 202, &asked)
		if asked.Request.Kind != "source_set" || asked.Request.State != "open" {
			t.Fatalf("the request: %+v", asked.Request)
		}
		s.call(t, s.owner, "", "GET", "/api/v1/host-requests/"+asked.Request.ID, nil, 200, nil)
		s.call(t, bea, "", "GET", "/api/v1/host-requests/"+asked.Request.ID, nil, 404, nil)
		// An admin of the workspace reads its project's request (S29), not
		// once suspended, nor scoped to other projects.
		s.change(t, s.owner, "", "member.update", M{"id": beaID, "role": "admin"})
		s.call(t, bea, "", "GET", "/api/v1/host-requests/"+asked.Request.ID, nil, 200, nil)
		s.change(t, s.owner, "", "project.create", M{"key": "GAL", "name": "Galaxy"})
		s.change(t, s.owner, "", "member.update", M{"id": beaID, "scope": M{"projects": []string{"GAL"}}})
		s.call(t, bea, "", "GET", "/api/v1/host-requests/"+asked.Request.ID, nil, 404, nil)
		s.change(t, s.owner, "", "member.update", M{"id": beaID, "scope": nil})
		s.call(t, bea, "", "GET", "/api/v1/host-requests/"+asked.Request.ID, nil, 200, nil)
		s.change(t, s.owner, "", "member.update", M{"id": beaID, "suspended": true})
		s.call(t, bea, "", "GET", "/api/v1/host-requests/"+asked.Request.ID, nil, 404, nil)
		s.change(t, s.owner, "", "member.update", M{"id": beaID, "suspended": false})
		var read engine.ReadSource
		s.call(t, s.owner, "", "GET", w+"/projects/SVA/source", nil, 200, &read)
		if read.Source != nil || read.Request == nil || read.Request.ID != asked.Request.ID || read.Worktrees == nil {
			t.Fatalf("the source's read: %+v", read)
		}
		s.call(t, bea, "", "GET", w+"/agents/host", nil, 200, nil)
	})
}

// TestAProgramIsSignedInFromItsOwnComputer: an install admin at the computer
// that runs the agents starts a program's sign-in there; from elsewhere, or
// as anyone else, none is started.
func TestAProgramIsSignedInFromItsOwnComputer(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		const signIn = "/api/v1/admin/agents/sign-in"
		a := &hostHere{host: id.New()}
		s := newSiteWith(t, st, func(cfg *server.Config) { cfg.Agents = a })
		a.e = s.srv.Engine
		can := func() (admin, member bool) {
			t.Helper()
			var out struct {
				Can   bool   `json:"can_sign_in"`
				Setup string `json:"setup"`
			}
			s.call(t, s.owner, "", "GET", "/api/v1/admin/agents", nil, 200, &out)
			admin = out.Can
			s.call(t, s.owner, "", "GET", w+"/agents/host", nil, 200, &out)
			if out.Setup != core.SetupClean {
				t.Fatalf("the setup: %q", out.Setup)
			}
			return admin, out.Can
		}
		if admin, member := can(); admin || member {
			t.Fatal("a sign-in can be started where no agents run")
		}
		s.call(t, s.owner, "", "POST", "/api/v1/admin/agents/here", M{"understood": true, "seen": M{"host_id": nil, "fence": 0}}, 200, nil)
		t.Cleanup(func() { a.h.Close() })
		if admin, member := can(); !admin || !member {
			t.Fatal("the owner at the computer cannot start a sign-in")
		}
		bea, _ := s.invitedPerson(t)
		var host struct {
			Can bool `json:"can_sign_in"`
		}
		s.call(t, bea, "", "GET", w+"/agents/host", nil, 200, &host)
		s.call(t, bea, "", "POST", signIn, M{"program": "codex"}, 403, nil)
		if host.Can {
			t.Error("a member is told they can start a sign-in")
		}
		s.call(t, s.owner, "", "POST", signIn, M{"program": "gemini"}, 400, nil)
		var asked struct {
			Request engine.HostRequestView `json:"request"`
		}
		woken := a.woken.Load()
		s.call(t, s.owner, "", "POST", signIn, M{"program": "codex"}, 202, &asked)
		if asked.Request.Kind != core.RequestSignIn || asked.Request.State != core.RequestOpen || a.woken.Load() == woken {
			t.Fatalf("the request: %+v", asked.Request)
		}
	})
}

// TestTheAppPausesTheAgentsToQuit: only the app that runs the server,
// with its key, reads what is under way and pauses the agents while it
// asks about quitting; the pause stops a new run's grant and ends with
// resume. The install admin asks the holder to clear a quarantine and
// for its leftovers.
func TestTheAppPausesTheAgentsToQuit(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		a := &hostHere{host: id.New()}
		s := startSite(t, st, nil, func(cfg *server.Config) { cfg.Agents = a; cfg.AppKey = appKey })
		a.e = s.srv.Engine
		app, other := theApp(appKey, ""), theApp("d3Jvbmcta2V5LXdyb25nLWtleS13cm9uZy1rZXktd3Jvbmcta2V5LXdy", "")
		// The owner, signed in by the app, in its window: a page of the
		// server's own.
		owner := theApp(appKey, "same-origin")
		s.call(t, owner, "", "POST", "/api/v1/auth/setup", M{"name": "Owner", "workspace_name": "Personal"}, 201, nil)
		type open struct {
			Runs        *int   `json:"runs_open"`
			Operations  *int   `json:"operations_open"`
			PausedUntil *int64 `json:"quit_paused_until"`
			Holds       bool   `json:"holds"`
		}
		var got open
		s.call(t, other, "", "GET", "/api/v1/app/agents", nil, 404, nil)
		s.call(t, browser(), "", "POST", "/api/v1/app/agents/pause", nil, 404, nil)
		s.call(t, app, "", "GET", "/api/v1/app/agents", nil, 200, &got)
		if got.Runs == nil || got.Operations == nil || got.PausedUntil != nil || got.Holds {
			t.Fatalf("the app's read: %+v", got)
		}
		s.call(t, owner, "", "POST", "/api/v1/admin/agents/here", M{"understood": true, "seen": M{"host_id": nil, "fence": 0}}, 200, nil)
		t.Cleanup(func() { a.h.Close() })
		s.call(t, app, "", "POST", "/api/v1/app/agents/pause", nil, 200, &got)
		if got.PausedUntil == nil || !got.Holds {
			t.Fatalf("paused: %+v", got)
		}
		if s.srv.Engine().QuitPaused == nil || !s.srv.Engine().QuitPaused() {
			t.Fatal("the engine does not see the quit pause")
		}
		// Admission is tried: nothing is granted while the quit pauses it.
		s.call(t, owner, "", "PATCH", "/api/v1/admin/agents", M{"enabled": true}, 200, nil)
		r := s.srv.Engine().Runner(t.Context(), a.h)
		if g, wait, err := r.Grant(seam.Fence(a.h.Fence()), id.New()); g != nil || err != nil || len(wait.Reasons) != 1 || wait.Reasons[0] != core.WaitsPaused {
			t.Fatalf("a grant in the quit's pause: %v %+v %v", g, wait, err)
		}
		s.call(t, app, "", "POST", "/api/v1/app/agents/resume", nil, 200, &got)
		if got.PausedUntil != nil || s.srv.Engine().QuitPaused() {
			t.Fatalf("resumed: %+v", got)
		}
		if g, wait, err := r.Grant(seam.Fence(a.h.Fence()), id.New()); g != nil || err != nil || len(wait.Reasons) != 0 {
			t.Fatalf("a grant once resumed (nothing asked): %v %+v %v", g, wait, err)
		}

		s.call(t, owner, "", "POST", "/api/v1/admin/agents/quarantine/"+id.New()+"/clear", nil, 404, nil)
		var asked struct {
			Request engine.HostRequestView `json:"request"`
		}
		s.call(t, browser(), "", "POST", "/api/v1/admin/agents/leftovers", nil, 401, nil)
		s.call(t, owner, "", "POST", "/api/v1/admin/agents/leftovers", nil, 202, &asked)
		if asked.Request.Kind != "leftovers" || asked.Request.State != "open" {
			t.Fatalf("leftovers: %+v", asked.Request)
		}
		s.call(t, owner, "", "GET", "/api/v1/host-requests/"+asked.Request.ID, nil, 200, nil)
	})
}
