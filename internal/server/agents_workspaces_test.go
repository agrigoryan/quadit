package server_test

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/server"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestWorkspaceAgentsAccessByCaller exercises every route, change and row
// projection for workspace-bound agents across every kind of caller:
// install admin (member and non-member), workspace admin (person), regular
// member, project-scoped admin token, and admin-role agent token.
func TestWorkspaceAgentsAccessByCaller(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		var s *site
		a := &hostHere{host: id.New()}
		dataDir := t.TempDir()
		s = newSiteWith(t, st, func(cfg *server.Config) {
			cfg.Agents = a
			cfg.DataDir = dataDir
		})
		a.e = s.srv.Engine
		s.call(t, s.owner, "", "POST", "/api/v1/admin/agents/here", M{"understood": true, "seen": M{"host_id": nil, "fence": 0}}, 200, nil)
		t.Cleanup(func() { a.h.Close() })
		s.call(t, s.owner, "", "PATCH", "/api/v1/admin/agents", M{"enabled": true, "parallel": 4}, 200, nil)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})

		// Callers in workspace "games": wsAdmin (workspace admin, NOT install admin),
		// member (regular member), adminAgent (agent with admin role), scopedTok.
		invite := func(name, email string) (*http.Client, string) {
			t.Helper()
			var inv struct{ Link string }
			s.call(t, s.owner, "", "POST", w+"/invites", M{}, 201, &inv)
			tok := inv.Link[strings.LastIndex(inv.Link, "/")+1:]
			cl := browser()
			var joined struct {
				User struct{ ID string } `json:"user"`
			}
			s.call(t, cl, "", "POST", "/api/v1/auth/invite/"+tok, M{"name": name, "email": email, "password": "another-long-password"}, 200, &joined)
			return cl, joined.User.ID
		}
		wsAdmin, wsAdminID := invite("WS Admin", "wsadmin@example.com")
		s.change(t, s.owner, "", "member.update", M{"id": wsAdminID, "role": "admin"})
		member, _ := invite("Member", "member@example.com")
		s.change(t, s.owner, "", "agent.create", M{"name": "Bot", "handle": "bot", "program": "claude", "role": "admin"})
		var agentTok struct{ Token string }
		s.call(t, s.owner, "", "POST", w+"/tokens", M{"name": "bot-tok", "user": "@bot"}, 201, &agentTok)
		var scopedTok struct{ Token string }
		s.call(t, wsAdmin, "", "POST", w+"/tokens", M{"name": "scoped", "projects": []string{"SVA"}}, 201, &scopedTok)

		// Create a second workspace where s.owner (install admin) is NOT a member,
		// with new_workspaces_allowed = false.
		s.call(t, s.owner, "", "PATCH", "/api/v1/admin/agents", M{"new_workspaces_allowed": false}, 200, nil)
		ws2, _, err := s.srv.Engine().Bootstrap(t.Context(), engine.BootstrapArgs{
			WorkspaceSlug: "tenant", WorkspaceName: "Tenant",
			OwnerName: "Tenant Owner", OwnerEmail: "tenant@example.com",
		})
		if err != nil {
			t.Fatal(err)
		}

		// 1. GET /api/v1/admin/agents/workspaces: install admin only.
		var grants []engine.WorkspaceGrant
		s.call(t, s.owner, "", "GET", "/api/v1/admin/agents/workspaces", nil, 200, &grants)
		if len(grants) != 2 {
			t.Fatalf("expected 2 workspace grants, got %d: %+v", len(grants), grants)
		}
		bySlug := map[string]engine.WorkspaceGrant{}
		for _, g := range grants {
			bySlug[g.Workspace.Slug] = g
		}
		gamesID := bySlug["games"].Workspace.ID
		if !bySlug["games"].Allowed || bySlug["tenant"].Allowed {
			t.Fatalf("expected games allowed=true and tenant allowed=false (new_workspaces_allowed=false): %+v", bySlug)
		}
		s.call(t, wsAdmin, "", "GET", "/api/v1/admin/agents/workspaces", nil, 403, nil)
		s.call(t, member, "", "GET", "/api/v1/admin/agents/workspaces", nil, 403, nil)
		s.call(t, nil, agentTok.Token, "GET", "/api/v1/admin/agents/workspaces", nil, 403, nil)
		s.call(t, browser(), "", "GET", "/api/v1/admin/agents/workspaces", nil, 401, nil)

		// 2. PATCH /api/v1/admin/agents/workspaces/{id}: install admin works even
		// on a workspace they are not a member of (tenant); non-install-admins 403;
		// validation rejects relative paths, dataDir overlap, bad ceiling.
		root := testdb.OSPath("/srv/games")
		var updated engine.WorkspaceGrant
		s.call(t, s.owner, "", "PATCH", "/api/v1/admin/agents/workspaces/"+ws2.ID, M{"allowed": true, "ceiling": 2}, 200, &updated)
		if !updated.Allowed || updated.Ceiling == nil || *updated.Ceiling != 2 {
			t.Fatalf("updated tenant grant: %+v", updated)
		}
		s.call(t, s.owner, "", "PATCH", "/api/v1/admin/agents/workspaces/"+gamesID, M{"ceiling": 3, "roots": []string{root}}, 200, &updated)
		if updated.Ceiling == nil || *updated.Ceiling != 3 || len(updated.Roots) != 1 || updated.Roots[0] != root {
			t.Fatalf("updated games grant: %+v", updated)
		}
		// Reject invalid roots & ceilings.
		s.call(t, s.owner, "", "PATCH", "/api/v1/admin/agents/workspaces/"+gamesID, M{"roots": []string{"relative/path"}}, 400, nil)
		s.call(t, s.owner, "", "PATCH", "/api/v1/admin/agents/workspaces/"+gamesID, M{"roots": []string{dataDir}}, 400, nil)
		s.call(t, s.owner, "", "PATCH", "/api/v1/admin/agents/workspaces/"+gamesID, M{"roots": []string{filepath.Join(dataDir, "sub")}}, 400, nil)
		s.call(t, s.owner, "", "PATCH", "/api/v1/admin/agents/workspaces/"+gamesID, M{"roots": []string{filepath.Dir(dataDir)}}, 400, nil)
		s.call(t, s.owner, "", "PATCH", "/api/v1/admin/agents/workspaces/"+gamesID, M{"ceiling": 0}, 400, nil)
		s.call(t, s.owner, "", "PATCH", "/api/v1/admin/agents/workspaces/"+id.New(), M{"allowed": false}, 404, nil)
		// Non-install-admins cannot PATCH grants.
		s.call(t, wsAdmin, "", "PATCH", "/api/v1/admin/agents/workspaces/"+gamesID, M{"allowed": false}, 403, nil)
		s.call(t, member, "", "PATCH", "/api/v1/admin/agents/workspaces/"+gamesID, M{"allowed": false}, 403, nil)
		s.call(t, nil, agentTok.Token, "PATCH", "/api/v1/admin/agents/workspaces/"+gamesID, M{"allowed": false}, 403, nil)

		// 3. workspace.agents.set change: workspace admin (person, full access) succeeds;
		// cannot exceed ceiling; cannot set allowed/ceiling/roots; member, scoped admin,
		// agent token all refused 403.
		s.change(t, wsAdmin, "", "workspace.agents.set", M{"enabled": false, "parallel": 2})
		s.call(t, wsAdmin, "", "POST", w+"/changes", M{"id": id.New(), "type": "workspace.agents.set", "args": M{"parallel": 4}}, 400, nil)
		s.call(t, wsAdmin, "", "POST", w+"/changes", M{"id": id.New(), "type": "workspace.agents.set", "args": M{"allowed": false}}, 400, nil)
		s.call(t, wsAdmin, "", "POST", w+"/changes", M{"id": id.New(), "type": "workspace.agents.set", "args": M{"ceiling": 1}}, 400, nil)
		s.call(t, wsAdmin, "", "POST", w+"/changes", M{"id": id.New(), "type": "workspace.agents.set", "args": M{"roots": []string{root}}}, 400, nil)
		s.call(t, member, "", "POST", w+"/changes", M{"id": id.New(), "type": "workspace.agents.set", "args": M{"enabled": true}}, 403, nil)
		s.call(t, nil, scopedTok.Token, "POST", w+"/changes", M{"id": id.New(), "type": "workspace.agents.set", "args": M{"enabled": true}}, 403, nil)
		s.call(t, nil, agentTok.Token, "POST", w+"/changes", M{"id": id.New(), "type": "workspace.agents.set", "args": M{"enabled": true}}, 403, nil)
		// Clear parallel back to null.
		s.change(t, wsAdmin, "", "workspace.agents.set", M{"enabled": true, "parallel": nil})

		// 4. Row projection (list/workspace_agents, bootstrap, and events):
		// workspace admin sees roots; member and agent do not.
		readRow := func(cl *http.Client, tok string) map[string]any {
			t.Helper()
			var body struct {
				Rows []map[string]any `json:"workspace_agents"`
			}
			s.call(t, cl, tok, "GET", w+"/list/workspace_agents", nil, 200, &body)
			if len(body.Rows) != 1 {
				t.Fatalf("expected 1 workspace_agents row, got %d", len(body.Rows))
			}
			return body.Rows[0]
		}
		adminRow := readRow(wsAdmin, "")
		if _, hasRoots := adminRow["roots"]; !hasRoots {
			t.Fatalf("workspace admin must see roots: %+v", adminRow)
		}
		if int(adminRow["limit"].(float64)) != 3 {
			t.Fatalf("expected effective limit=3, got %v", adminRow["limit"])
		}
		memberRow := readRow(member, "")
		if _, hasRoots := memberRow["roots"]; hasRoots {
			t.Fatalf("regular member must NOT see roots: %+v", memberRow)
		}
		agentRow := readRow(nil, agentTok.Token)
		if _, hasRoots := agentRow["roots"]; hasRoots {
			t.Fatalf("agent must NOT see roots: %+v", agentRow)
		}
		scopedRow := readRow(nil, scopedTok.Token)
		if _, hasRoots := scopedRow["roots"]; hasRoots {
			t.Fatalf("project-scoped admin token must NOT see roots: %+v", scopedRow)
		}
		// Workspace audit log must not contain install-scoped agents.workspace.updated (which holds roots).
		var auditBody struct {
			Entries []struct {
				Action string `json:"action"`
			} `json:"entries"`
		}
		s.call(t, nil, agentTok.Token, "GET", w+"/audit", nil, 200, &auditBody)
		for _, e := range auditBody.Entries {
			if e.Action == "agents.workspace.updated" {
				t.Fatalf("agents.workspace.updated must not appear in workspace audit log")
			}
		}
		// Events: workspace admin sees roots filled in; member does not.
		checkEvents := func(cl *http.Client, wantRoots bool) {
			t.Helper()
			var feed struct {
				Events []struct {
					Type string          `json:"type"`
					Data json.RawMessage `json:"data"`
				} `json:"events"`
			}
			s.call(t, cl, "", "GET", w+"/events?types=workspace_agents.updated", nil, 200, &feed)
			if len(feed.Events) == 0 {
				t.Fatalf("expected workspace_agents.updated events")
			}
			var data struct {
				Row map[string]any `json:"row"`
			}
			if err := json.Unmarshal(feed.Events[len(feed.Events)-1].Data, &data); err != nil {
				t.Fatal(err)
			}
			_, hasRoots := data.Row["roots"]
			if hasRoots != wantRoots {
				t.Fatalf("event row roots: want=%v got=%v (%+v)", wantRoots, hasRoots, data.Row)
			}
		}
		checkEvents(wsAdmin, true)
		checkEvents(member, false)

		// POST /changes?events=1 for workspace.agents.set must also project
		// roots for the workspace admin so applyOwnEvents does not wipe them.
		var chResp struct {
			Results []struct {
				Events []struct {
					Type string          `json:"type"`
					Data json.RawMessage `json:"data"`
				} `json:"events"`
			} `json:"results"`
		}
		s.call(t, wsAdmin, "", "POST", w+"/changes?events=1", M{
			"id": id.New(), "type": "workspace.agents.set", "args": M{"enabled": true, "parallel": 2},
		}, 200, &chResp)
		if len(chResp.Results) != 1 || len(chResp.Results[0].Events) == 0 {
			t.Fatalf("expected events from POST /changes?events=1: %+v", chResp)
		}
		var chData struct {
			Row map[string]any `json:"row"`
		}
		if err := json.Unmarshal(chResp.Results[0].Events[0].Data, &chData); err != nil {
			t.Fatal(err)
		}
		if chRoots, ok := chData.Row["roots"].([]any); !ok || len(chRoots) != 1 || chRoots[0] != root {
			t.Fatalf("POST /changes?events=1 must preserve workspace admin roots: %+v", chData.Row)
		}

		// 5. Source route roots check over HTTP: wsAdmin gets 403 outside_roots outside root (with root path),
		// project-scoped admin token gets 403 outside_roots WITHOUT disclosing root paths, and wsAdmin gets 202 inside root.
		var errBody struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		s.call(t, wsAdmin, "", "PUT", w+"/projects/SVA/source", M{
			"expect": nil, "path": testdb.OSPath("/srv/elsewhere/sva"), "mode": "worktree",
		}, 403, &errBody)
		if errBody.Error.Code != engine.CodeOutsideRoots || !strings.Contains(errBody.Error.Message, root) {
			t.Fatalf("want code %s mentioning root %s, got %+v", engine.CodeOutsideRoots, root, errBody.Error)
		}
		errBody.Error = struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}{}
		s.call(t, nil, scopedTok.Token, "PUT", w+"/projects/SVA/source", M{
			"expect": nil, "path": testdb.OSPath("/srv/elsewhere/sva"), "mode": "worktree",
		}, 403, &errBody)
		if errBody.Error.Code != engine.CodeOutsideRoots || strings.Contains(errBody.Error.Message, root) {
			t.Fatalf("project-scoped admin must get %s without root paths, got %+v", engine.CodeOutsideRoots, errBody.Error)
		}
		s.call(t, wsAdmin, "", "PUT", w+"/projects/SVA/source", M{
			"expect": nil, "path": filepath.Join(root, "sva"), "mode": "worktree",
		}, 202, nil)
		// Clear roots to empty: admin row still has "roots": [] (not omitted).
		s.call(t, s.owner, "", "PATCH", "/api/v1/admin/agents/workspaces/"+gamesID, M{"roots": []string{}}, 200, &updated)
		if len(updated.Roots) != 0 {
			t.Fatalf("expected empty roots, got %v", updated.Roots)
		}
		adminRow = readRow(wsAdmin, "")
		rootsVal, hasRoots := adminRow["roots"]
		if !hasRoots || rootsVal == nil {
			t.Fatalf("workspace admin with empty roots must still get roots: []: %+v", adminRow)
		}
	})
}
