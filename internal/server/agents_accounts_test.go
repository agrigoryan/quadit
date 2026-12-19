package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestPhase5BAPIKeyAccountsHTTP verifies HTTP routes, access boundaries, and
// audit redaction for install-level and workspace-owned API-key accounts.
func TestPhase5BAPIKeyAccountsHTTP(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		w := "/api/v1/w/games"
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		agentID := s.change(t, s.owner, "", "agent.create", M{"name": "Alpha", "handle": "alpha", "program": "claude"})["ref"].(string)

		// Invite Bea as a normal member, and Carl as a workspace admin (not install admin).
		invite := func(name, email string) (*http.Client, string) {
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
		bea, _ := invite("Bea", "bea@example.com")
		carl, carlID := invite("Carl", "carl@example.com")
		s.change(t, s.owner, "", "member.update", M{"id": carlID, "role": "admin"})

		// Agent token cannot manage workspace accounts.
		var agentTok struct{ Token string }
		s.call(t, s.owner, "", "POST", w+"/tokens", M{"name": "alpha-tok", "user": "@alpha"}, 201, &agentTok)

		// 1. Install-level accounts: only install admin can create/update/delete.
		installKey := "sk-openai-install-http-secret-1111"
		s.call(t, carl, "", "POST", "/api/v1/admin/agents/accounts", M{"program": "codex", "name": "Nope", "api_key": installKey}, 403, nil)
		var instAcc engine.AccountView
		s.call(t, s.owner, "", "POST", "/api/v1/admin/agents/accounts", M{"program": "codex", "name": "Install Codex", "api_key": installKey}, 201, &instAcc)
		if instAcc.Scope != engine.AccountScopeInstall || instAcc.Name != "Install Codex" {
			t.Fatalf("unexpected install account: %+v", instAcc)
		}

		// GET /api/v1/admin/agents lists install accounts.
		var adminView engine.AgentsAdmin
		s.call(t, s.owner, "", "GET", "/api/v1/admin/agents", nil, 200, &adminView)
		if len(adminView.Accounts) != 1 || adminView.Accounts[0].ID != instAcc.ID {
			t.Fatalf("expected 1 install account in GET /admin/agents, got %+v", adminView.Accounts)
		}

		// 2. Workspace-owned accounts: member & agent token refused 403; workspace admin allowed.
		wsKey := "sk-ant-workspace-http-secret-2222"
		s.call(t, bea, "", "POST", w+"/agents/accounts", M{"program": "claude", "name": "Bea Nope", "api_key": wsKey}, 403, nil)
		s.call(t, nil, agentTok.Token, "POST", w+"/agents/accounts", M{"program": "claude", "name": "Agent Nope", "api_key": wsKey}, 403, nil)

		var wsAcc engine.AccountView
		s.call(t, carl, "", "POST", w+"/agents/accounts", M{"program": "claude", "name": "Team Claude", "api_key": wsKey}, 201, &wsAcc)
		if wsAcc.Scope != engine.AccountScopeWorkspace || wsAcc.Name != "Team Claude" {
			t.Fatalf("unexpected workspace account: %+v", wsAcc)
		}

		// Workspace admin cannot mutate install-level account through workspace route (404).
		s.call(t, carl, "", "PATCH", w+"/agents/accounts/"+instAcc.ID, M{"name": "Stolen"}, 404, nil)
		s.call(t, carl, "", "DELETE", w+"/agents/accounts/"+instAcc.ID, nil, 404, nil)

		// Any workspace member can list usable accounts (without secret values).
		var listed []engine.AccountView
		s.call(t, bea, "", "GET", w+"/agents/accounts", nil, 200, &listed)
		if len(listed) != 2 {
			t.Fatalf("expected 2 accounts (workspace + install), got %+v", listed)
		}

		// Bind @alpha to wsAcc -> DELETE returns 409 in_use -> unbind -> DELETE returns 204.
		s.change(t, carl, "", "agent.update", M{"id": agentID, "account_id": wsAcc.ID})
		s.call(t, carl, "", "DELETE", w+"/agents/accounts/"+wsAcc.ID, nil, 409, nil)
		s.change(t, carl, "", "agent.update", M{"id": agentID, "account_id": nil})
		s.call(t, carl, "", "DELETE", w+"/agents/accounts/"+wsAcc.ID, nil, 204, nil)

		// Rotate & remove install account cleanly.
		rotated := "sk-openai-install-rotated-3333"
		s.call(t, s.owner, "", "PATCH", "/api/v1/admin/agents/accounts/"+instAcc.ID, M{"name": "Install Codex v2", "api_key": rotated}, 200, &instAcc)
		if instAcc.Name != "Install Codex v2" {
			t.Fatalf("expected renamed account, got %+v", instAcc)
		}
		s.call(t, s.owner, "", "DELETE", "/api/v1/admin/agents/accounts/"+instAcc.ID, nil, 204, nil)

		// Verify audit log never contains any raw API key!
		var entries []core.AuditEntry
		if err := st.List(t.Context(), &entries, store.Q{}); err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			raw := string(entry.Data)
			for _, secret := range []string{installKey, wsKey, rotated} {
				if strings.Contains(raw, secret) {
					t.Fatalf("audit log leaked raw API key in %s: %s", entry.Action, raw)
				}
			}
		}
	})
}
