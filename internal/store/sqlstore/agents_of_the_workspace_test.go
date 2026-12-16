package sqlstore_test

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/store/sqlstore"
)

// TestUpgradeDropsWhatServedListening: version 39 drops the listeners,
// the connect codes, the listeners' cursors (by their exact names), what
// members said of listening, connecting and helpers, and the person
// responsible for an agent, on a database with rows of each. It ends the
// credentials the old model handed out: outstanding OAuth authorization
// codes, OAuth tokens held as an agent, and a helper's membership and
// tokens. Every other account, membership, token and cursor stays as it
// was, and an agent still needs a workspace.
func TestUpgradeDropsWhatServedListening(t *testing.T) {
	for _, d := range []sqlstore.Dialect{sqlstore.SQLite, sqlstore.Postgres} {
		t.Run(d.Name, func(t *testing.T) {
			ctx := context.Background()
			st := openWritableAt(t, d, 38)
			e := engine.New(st, nil)
			ws, owner, err := e.Bootstrap(ctx, engine.BootstrapArgs{OwnerName: "Aram", OwnerEmail: "aram@example.com", OwnerHandle: "aram", WorkspaceSlug: "games", WorkspaceName: "Games"})
			if err != nil {
				t.Fatal(err)
			}
			do := func(actor, typ string, args map[string]any) string {
				t.Helper()
				raw, _ := json.Marshal(args)
				res, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: actor}, engine.Change{ID: id.New(), Type: typ, Args: raw})
				if err != nil {
					t.Fatalf("%s: %v", typ, err)
				}
				return res.Ref
			}
			project := do(owner.ID, "project.create", map[string]any{"key": "SVA", "name": "Game"})
			coder := do(owner.ID, "agent.create", map[string]any{"program": "claude", "name": "Coder", "handle": "coder"})
			scribe := do(owner.ID, "agent.create", map[string]any{"program": "claude", "name": "Scribe", "handle": "scribe"})
			task := do(owner.ID, "task.create", map[string]any{"project": "SVA", "title": "Boss fight"})
			now := time.Now().UnixMilli()
			for _, stmt := range []string{
				fmt.Sprintf(`INSERT INTO listeners (id, workspace_id, agent_id, project_id, lease, lease_until, heard_at, held_by)
					VALUES ('%s', '%s', '%s', '%s', 'KQ7MX4PA', %d, %d, 'a chat')`, id.New(), ws.ID, coder, project, now+60_000, now),
				fmt.Sprintf(`INSERT INTO connect_codes (id, workspace_id, agent_id, tool, code_hash, created_by, created_at, expires_at)
					VALUES ('%s', '%s', '%s', 'claude', 'hash', '%s', %d, %d)`, id.New(), ws.ID, coder, owner.ID, now, now+60_000),
				fmt.Sprintf(`UPDATE members SET listening_until = %d, listen_lease = 'KQ7MX4PA', listen_heard_at = %d, listen_by = 'a chat',
					connected_at = %d, delegated_by = '%s', delegated_task = '%s' WHERE user_id = '%s'`, now+60_000, now, now, owner.ID, task, coder),
			} {
				if err := st.Exec(ctx, stmt); err != nil {
					t.Fatal(err)
				}
			}
			db := st.In(ws.ID)
			token := func(user, kind string) string {
				t.Helper()
				tok := core.APIToken{ID: id.New(), WorkspaceID: ws.ID, UserID: user, Name: kind, TokenHash: id.New(), Prefix: "qd_", Kind: kind, CreatedBy: owner.ID, CreatedAt: now}
				if err := db.Insert(ctx, tok); err != nil {
					t.Fatal(err)
				}
				return tok.ID
			}
			ended := map[string]bool{token(coder, core.TokenAPI): true, token(coder, core.TokenOAuth): true, token(scribe, core.TokenOAuth): true}
			kept := []string{token(scribe, core.TokenAPI), token(owner.ID, core.TokenOAuth), token(owner.ID, core.TokenAPI)}
			for _, kind := range []string{core.OneTimeOAuthCode, core.OneTimeOAuthConsent} {
				code := core.OneTimeToken{ID: id.New(), Kind: kind, TokenHash: id.New(), UserID: owner.ID, Data: json.RawMessage(`{"act_as":"` + coder + `"}`), CreatedAt: now, ExpiresAt: now + 300_000}
				if err := st.Insert(ctx, code); err != nil {
					t.Fatal(err)
				}
			}
			for _, name := range []string{"listen", "listen:" + project, "mine", "Listen:" + project, "listening"} {
				if err := db.Insert(ctx, core.Cursor{WorkspaceID: ws.ID, UserID: coder, Name: name, Seq: 1, UpdatedAt: now}); err != nil {
					t.Fatal(err)
				}
			}
			var membersBefore []core.Member
			if err := db.List(ctx, &membersBefore, store.Q{Order: "user_id"}); err != nil {
				t.Fatal(err)
			}

			upgrade(t, st)
			for _, table := range []string{"listeners", "connect_codes"} {
				if err := st.Exec(ctx, "SELECT 1 FROM "+table); err == nil {
					t.Errorf("the table %s is still there", table)
				}
			}
			for _, col := range []string{"listening_until", "listen_lease", "listen_heard_at", "listen_by", "connected_at", "delegated_by", "delegated_task"} {
				if err := st.Exec(ctx, "SELECT "+col+" FROM members"); err == nil {
					t.Errorf("members.%s is still there", col)
				}
			}
			if err := st.Exec(ctx, "SELECT responsible_id FROM users"); err == nil {
				t.Error("users.responsible_id is still there")
			}
			var cursors []core.Cursor
			if err := db.List(ctx, &cursors, store.Q{Order: "name"}); err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, c := range cursors {
				names = append(names, c.Name)
			}
			if want := []string{"Listen:" + project, "listening", "mine"}; !reflect.DeepEqual(names, want) {
				t.Errorf("after the upgrade the cursors are %q, want %q", names, want)
			}
			var tokens []core.APIToken
			if err := db.List(ctx, &tokens, store.Q{}); err != nil {
				t.Fatal(err)
			}
			for _, tok := range tokens {
				if gone := tok.RevokedAt != 0; gone != ended[tok.ID] {
					t.Errorf("the %s token of %s: revoked %v, want %v", tok.Kind, tok.UserID, gone, ended[tok.ID])
				}
			}
			if len(tokens) != len(ended)+len(kept) {
				t.Errorf("after the upgrade there are %d tokens, want %d", len(tokens), len(ended)+len(kept))
			}
			var codes []core.OneTimeToken
			if err := st.List(ctx, &codes, store.Q{}); err != nil || len(codes) != 1 || codes[0].Kind != core.OneTimeOAuthConsent {
				t.Errorf("after the upgrade the one-time tokens are %+v (%v), want only the consent", codes, err)
			}
			var agent core.User
			if err := st.Get(ctx, &agent, store.Eq("id", coder)); err != nil || agent.Kind != core.KindAgent || agent.WorkspaceID != ws.ID {
				t.Errorf("the agent after the upgrade: %+v (%v)", agent, err)
			}
			var membersAfter []core.Member
			if err := db.List(ctx, &membersAfter, store.Q{Order: "user_id"}); err != nil || len(membersAfter) != len(membersBefore) {
				t.Fatalf("after the upgrade the members are %+v (%v), want %+v", membersAfter, err, membersBefore)
			}
			for i := range membersBefore {
				membersBefore[i].Program = "" // version 40 leaves every agent from before with no program
			}
			for i := range membersAfter {
				if after := membersAfter[i]; after.UserID == coder {
					if after.SuspendedAt == 0 {
						t.Error("the helper is not suspended after the upgrade")
					}
					membersAfter[i].SuspendedAt = 0
				}
			}
			if !reflect.DeepEqual(membersAfter, membersBefore) {
				t.Errorf("after the upgrade the members are %+v, want %+v (the helper suspended)", membersAfter, membersBefore)
			}
			homeless := core.User{ID: id.New(), Kind: core.KindAgent, Name: "Nowhere", CreatedAt: 1, UpdatedAt: 1}
			if err := st.Insert(ctx, homeless); err == nil {
				t.Error("an agent of no workspace was taken")
			}
		})
	}
}
