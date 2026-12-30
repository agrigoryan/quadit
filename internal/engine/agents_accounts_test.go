package engine_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/seam"
	"github.com/agrigoryan/quadit/internal/runner/wire"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestPhase5BAPIKeyAccountsEngine verifies install-level and workspace-owned
// API-key accounts: creation, encryption, cross-workspace isolation, granting
// even when host login is signed out, independent usage-limit holds, key
// rotation, secret deletion guards, in-use deletion refusal, and purge cleanup.
func TestPhase5BAPIKeyAccountsEngine(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		sealer, err := auth.NewSealer([]byte("phase5b-test-install-secret-32by"))
		sw.ok("new sealer", err)
		sw.e = engine.New(st, sealer)
		sw.e.SetClock(sw.k.now)
		sw.take()
		ctx := sw.ctx()
		// Create a second workspace to test cross-workspace isolation.
		ws2, _, err := sw.e.Bootstrap(ctx, engine.BootstrapArgs{
			WorkspaceSlug: "other-co",
			WorkspaceName: "Other Co",
			OwnerID:       sw.owner.ID,
		})
		sw.ok("bootstrap ws2", err)

		// 1. Create a workspace-owned Claude API-key account in ws1 and an install-level Codex one.
		wsKeyPlain := "sk-ant-workspace-secret-value-12345"
		wsAcc, err := sw.e.CreateAccount(ctx, sw.ws.ID, sw.owner.ID, engine.AccountCreateArgs{
			Program: core.ProgramClaude,
			Name:    "Workspace Anthropic",
			APIKey:  wsKeyPlain,
		})
		sw.ok("create workspace account", err)
		if wsAcc.Scope != engine.AccountScopeWorkspace || wsAcc.WorkspaceID != sw.ws.ID {
			t.Fatalf("unexpected workspace account view: %+v", wsAcc)
		}

		installKeyPlain := "sk-openai-install-secret-value-67890"
		instAcc, err := sw.e.CreateAccount(ctx, "", sw.owner.ID, engine.AccountCreateArgs{
			Program: core.ProgramCodex,
			Name:    "Shared OpenAI",
			APIKey:  installKeyPlain,
		})
		sw.ok("create install account", err)
		if instAcc.Scope != engine.AccountScopeInstall || instAcc.WorkspaceID != "" {
			t.Fatalf("unexpected install account view: %+v", instAcc)
		}

		// Stored secret must be encrypted (never plaintext) and secret.delete must be refused.
		var ak core.AccountKey
		sw.ok("read account_api_keys", st.In("").Get(ctx, &ak, store.Eq("account_id", wsAcc.ID)))
		if ak.SecretID == "" || ak.Value != "" {
			t.Fatalf("workspace account key should reference secrets, got %+v", ak)
		}
		var sec core.Secret
		sw.ok("read secret", sw.db().Get(ctx, &sec, store.Eq("id", ak.SecretID)))
		if sec.Value == "" || strings.Contains(sec.Value, wsKeyPlain) {
			t.Fatalf("secret value was not encrypted")
		}
		if _, err := sw.try(sw.owner.ID, "secret.delete", M{"id": sec.ID}); err == nil {
			t.Fatal("secret.delete succeeded for a secret in use by an API-key account")
		}
		if _, err := sw.try(sw.owner.ID, "secret.set", M{"name": sec.Name, "value": "short"}); err == nil {
			t.Fatal("secret.set succeeded for a secret managed by an API-key account")
		}

		// Cross-workspace isolation: ws2 cannot see, update, delete, or bind ws1's account.
		ws2List, err := sw.e.ReadWorkspaceAccounts(ctx, ws2.ID)
		sw.ok("list ws2 accounts", err)
		for _, a := range ws2List {
			if a.ID == wsAcc.ID {
				t.Fatalf("ws2 listed ws1's private API-key account")
			}
		}
		if _, err := sw.e.UpdateAccount(ctx, ws2.ID, wsAcc.ID, sw.owner.ID, engine.AccountUpdateArgs{Name: new("Hijacked")}); err == nil {
			t.Fatal("ws2 was allowed to update ws1's account")
		}
		if err := sw.e.DeleteAccount(ctx, ws2.ID, wsAcc.ID, sw.owner.ID); err == nil {
			t.Fatal("ws2 was allowed to delete ws1's account")
		}
		if err := sw.e.DeleteAccount(ctx, "", wsAcc.ID, sw.owner.ID); err == nil {
			t.Fatal("install scope was allowed to delete workspace account")
		}

		// Program mismatch refused: cannot bind a Codex account to a Claude agent.
		var alpha core.Member
		sw.ok("read alpha", sw.db().Get(ctx, &alpha, store.Eq("handle", "alpha")))
		if _, err := sw.try(sw.owner.ID, "agent.update", M{"id": alpha.UserID, "account_id": instAcc.ID}); err == nil {
			t.Fatal("binding codex account to claude agent was not refused")
		}

		// Bind @alpha to wsAcc (Claude API-key account).
		sw.do(sw.owner.ID, "agent.update", M{"id": alpha.UserID, "account_id": wsAcc.ID})

		// Mark the host Claude login as SIGNED OUT — an API-key agent must STILL be granted!
		_, err = st.In("").Update(ctx, "host_logins", map[string]any{"signed_in": false}, store.Eq("program", core.ProgramClaude))
		sw.ok("sign out host claude", err)

		// Queue a task for @alpha and grant it.
		sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Run under API key", "assignee": "@alpha"})
		g := sw.grant()
		if g.Agent.AccountID != wsAcc.ID {
			t.Fatalf("grant AccountID = %q, want %q", g.Agent.AccountID, wsAcc.ID)
		}
		if g.Agent.APIKey != wsKeyPlain {
			t.Fatalf("grant APIKey mismatch: got %q", g.Agent.APIKey)
		}

		// Deleting while in use (both agent bound and run open) must be refused with in_use.
		err = sw.e.DeleteAccount(ctx, sw.ws.ID, wsAcc.ID, sw.owner.ID)
		var e *engine.Error
		if !errors.As(err, &e) || e.Reason != engine.CodeInUse {
			t.Fatalf("DeleteAccount while in use got %v, want in_use", err)
		}

		// End the run with usage_limit -> holds wsAcc (NOT the host login!).
		sw.ok("preparing", sw.r.Preparing(g.Ref))
		sw.ok("launched", sw.r.Launched(g.Ref))
		sw.ok("end usage_limit", sw.r.End(g.Ref, wire.Ended{
			ID:     id.New(),
			State:  wire.StateFailed,
			Reason: wire.ReasonUsageLimit,
			Final:  "rate limit hit",
		}))
		sw.ok("reaped", sw.r.Reaped(g.Ref.Fence, g.Ref.ClaimID))

		var accAfter core.Account
		sw.ok("read held account", st.In("").Get(ctx, &accAfter, store.Eq("id", wsAcc.ID)))
		if accAfter.HeldUntil <= sw.e.Now() || accAfter.LimitStreak != 1 {
			t.Fatalf("expected wsAcc held after usage_limit, got %+v", accAfter)
		}
		var hostAcc core.Account
		sw.ok("read host account", st.In("").Get(ctx, &hostAcc, store.Eq("kind", core.AccountHostLogin), store.Eq("program", core.ProgramClaude)))
		if hostAcc.HeldUntil != 0 {
			t.Fatalf("host login account was falsely held when api_key account hit usage_limit")
		}

		// Rotating the API key clears the hold and grants the new key.
		rotatedPlain := "sk-ant-workspace-rotated-key-99999"
		_, err = sw.e.UpdateAccount(ctx, sw.ws.ID, wsAcc.ID, sw.owner.ID, engine.AccountUpdateArgs{APIKey: &rotatedPlain})
		sw.ok("rotate api key", err)
		sw.ok("read rotated account", st.In("").Get(ctx, &accAfter, store.Eq("id", wsAcc.ID)))
		if accAfter.HeldUntil != 0 || accAfter.LimitStreak != 0 {
			t.Fatalf("expected hold cleared after key rotation, got %+v", accAfter)
		}

		// Re-run and confirm rotated key is granted.
		sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Run under rotated key", "assignee": "@alpha"})
		g2 := sw.grant()
		if g2.Agent.APIKey != rotatedPlain {
			t.Fatalf("grant after rotation got %q, want %q", g2.Agent.APIKey, rotatedPlain)
		}
		sw.ok("preparing 2", sw.r.Preparing(g2.Ref))
		sw.ok("launched 2", sw.r.Launched(g2.Ref))
		sw.ok("end 2", sw.r.End(g2.Ref, wire.Ended{ID: id.New(), State: wire.StateFailed, Reason: wire.ReasonProgramError}))
		sw.ok("reaped 2", sw.r.Reaped(g2.Ref.Fence, g2.Ref.ClaimID))

		// Unbind @alpha (back to default host login) and delete wsAcc cleanly.
		sw.do(sw.owner.ID, "agent.update", M{"id": alpha.UserID, "account_id": nil})
		sw.ok("delete unbound account", sw.e.DeleteAccount(ctx, sw.ws.ID, wsAcc.ID, sw.owner.ID))

		// Verify secret was wiped and account soft-deleted while historical runs remain valid.
		sw.ok("read wiped secret", sw.db().Get(ctx, &sec, store.Eq("id", ak.SecretID)))
		if sec.Value != "" || sec.DeletedAt == 0 {
			t.Fatalf("expected secret wiped and soft-deleted, got value=%q deleted_at=%d", sec.Value, sec.DeletedAt)
		}
		var runCount int
		runCount, err = sw.db().Count(ctx, "runs", store.Eq("account_id", wsAcc.ID))
		sw.ok("count historical runs", err)
		if runCount != 2 {
			t.Fatalf("expected 2 historical runs preserved, got %d", runCount)
		}
		var dummy seam.Grant
		_ = dummy
		_ = time.Second
	})
}

// TestAKeyRefusedIsGivenToNoRunUntilItChanges: a run whose program refused
// its account's API key waits for another key, instead of being started with
// the same one over and over.
func TestAKeyRefusedIsGivenToNoRunUntilItChanges(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		sw := held(t, st, "SVA")
		sealer, err := auth.NewSealer([]byte("the-install-key-of-this-test-32b"))
		sw.ok("new sealer", err)
		sw.e = engine.New(st, sealer)
		sw.e.SetClock(sw.k.now)
		sw.take()
		for name, workspace := range map[string]string{"the workspace's": sw.ws.ID, "the install's": ""} {
			acc, err := sw.e.CreateAccount(sw.ctx(), workspace, sw.owner.ID, engine.AccountCreateArgs{Program: core.ProgramClaude, Name: name, APIKey: "sk-ant-refused-key-of-this-test-1"})
			sw.ok("create account", err)
			sw.do(sw.owner.ID, "agent.update", M{"id": "@alpha", "account_id": acc.ID})
			sw.do(sw.owner.ID, "task.create", M{"project": "SVA", "title": "Draw it", "assignee": "@alpha"})
			g := sw.grant()
			sw.ok("preparing", sw.r.Preparing(g.Ref))
			sw.ok("launched", sw.r.Launched(g.Ref))
			sw.k.pass(time.Second)
			sw.ok("end", sw.r.End(g.Ref, wire.Ended{ID: id.New(), State: wire.StateFailed, Reason: wire.ReasonNotSignedIn}))
			sw.ok("reaped", sw.r.Reaped(g.Ref.Fence, g.Ref.ClaimID))
			sw.noGrant()
			key := "sk-ant-another-key-of-this-test-2"
			_, err = sw.e.UpdateAccount(sw.ctx(), workspace, acc.ID, sw.owner.ID, engine.AccountUpdateArgs{APIKey: &key})
			sw.ok("change the key", err)
			next := sw.grant()
			if next.Agent.APIKey != key {
				t.Fatalf("%s: granted with %q", name, next.Agent.APIKey)
			}
			sw.finished(next, seam.Ended{State: core.RunFailed, Reason: core.RunProgramError})
		}
	})
}
