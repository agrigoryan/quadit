package sqlstore_test

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/store/sqlstore"
)

// TestUpgradeMarksHookSecretsPlainAndDatesGrants: before version 37 a
// webhook's secret and a GitHub integration's hook secret were stored
// plain. The upgrade marks each plain, for the server to seal when it
// starts, and leaves none that is empty, and the rest of an integration's
// state, as they were. An MCP client's pair is dated as granted when it was
// made; an API token is not a grant. An archive from before comes out the
// same.
func TestUpgradeMarksHookSecretsPlainAndDatesGrants(t *testing.T) {
	for _, d := range []sqlstore.Dialect{sqlstore.SQLite, sqlstore.Postgres} {
		t.Run(d.Name, func(t *testing.T) {
			ctx := context.Background()
			st := openWritableAt(t, d, 36)
			e := engine.New(st, nil)
			ws, owner, err := e.Bootstrap(ctx, engine.BootstrapArgs{OwnerName: "Aram", OwnerEmail: "aram@example.com", OwnerHandle: "aram", WorkspaceSlug: "games", WorkspaceName: "Games"})
			if err != nil {
				t.Fatal(err)
			}
			db := st.In(ws.ID)
			insert := func(row any) {
				t.Helper()
				if err := db.Insert(ctx, row); err != nil {
					t.Fatal(err)
				}
			}
			hook := func(secret string) string {
				h := core.Webhook{ID: id.New(), WorkspaceID: ws.ID, Name: "h", URL: "https://example.com/h", Secret: secret, Active: true, CreatedBy: owner.ID, CreatedAt: 1, UpdatedSeq: 1}
				insert(h)
				return h.ID
			}
			hooks := map[string]string{hook("s3cret"): "plain:s3cret", hook(""): "", hook("v1:looks-sealed"): "plain:v1:looks-sealed"}
			integration := func(kind, state string) string {
				in := core.Integration{ID: id.New(), WorkspaceID: ws.ID, Kind: kind, Name: "i", Active: true, CreatedBy: owner.ID, CreatedAt: 1, UpdatedSeq: 1}
				if state != "" {
					in.State = json.RawMessage(state)
				}
				insert(in)
				return in.ID
			}
			integrations := map[string]string{
				integration("github", `{"hook_secret":"h00k","pulls_cursor":"x"}`): `{"hook_secret":"plain:h00k","pulls_cursor":"x"}`,
				integration("github", `{"hook_secret":""}`):                        `{"hook_secret":""}`,
				integration("github", `{"pulls_cursor":"y"}`):                      `{"pulls_cursor":"y"}`,
				integration("github", ""):                                          `null`,
				integration("other", `{"hook_secret":"h00k"}`):                     `{"hook_secret":"h00k"}`,
			}
			token := func(kind string, at int64) string {
				tk := core.APIToken{ID: id.New(), WorkspaceID: ws.ID, UserID: owner.ID, Name: "t", TokenHash: id.New(), Prefix: "q", Kind: kind, CreatedBy: owner.ID, CreatedAt: at}
				insert(tk)
				return tk.ID
			}
			tokens := map[string]int64{token(core.TokenOAuth, 1234): 1234, token(core.TokenAPI, 5678): 0}

			upgrade(t, st)

			checkHooks := func(t *testing.T, want map[string]string) {
				t.Helper()
				for hid, secret := range want {
					var h core.Webhook
					if err := db.Get(ctx, &h, store.Eq("id", hid)); err != nil {
						t.Fatal(err)
					}
					if h.Secret != secret {
						t.Errorf("a webhook's secret is %q, want %q", h.Secret, secret)
					}
				}
			}
			checkIntegrations := func(t *testing.T, want map[string]string) {
				t.Helper()
				for iid, state := range want {
					var in core.Integration
					if err := db.Get(ctx, &in, store.Eq("id", iid)); err != nil {
						t.Fatal(err)
					}
					sameJSONAs(t, in.State, state)
				}
			}
			checkTokens := func(t *testing.T, want map[string]int64) {
				t.Helper()
				for tid, at := range want {
					var tk core.APIToken
					if err := db.Get(ctx, &tk, store.Eq("id", tid)); err != nil {
						t.Fatal(err)
					}
					if tk.GrantedAt != at {
						t.Errorf("a %s token is granted at %d, want %d", tk.Kind, tk.GrantedAt, at)
					}
				}
			}
			checkHooks(t, hooks)
			checkIntegrations(t, integrations)
			checkTokens(t, tokens)

			t.Run("an older archive", func(t *testing.T) {
				hid, iid, tid := id.New(), id.New(), id.New()
				load := func(table string, row map[string]any) {
					t.Helper()
					if err := st.Load(ctx, table, []map[string]any{row}); err != nil {
						t.Fatalf("%s: %v", table, err)
					}
				}
				load("webhooks", map[string]any{"id": hid, "workspace_id": ws.ID, "name": "h", "url": "https://example.com/h", "secret": "old", "active": true,
					"created_by": owner.ID, "created_at": 1, "updated_seq": 1})
				load("integrations", map[string]any{"id": iid, "workspace_id": ws.ID, "kind": "github", "name": "i", "state": map[string]any{"hook_secret": "older"},
					"active": true, "created_by": owner.ID, "created_at": 1, "updated_seq": 1})
				load("api_tokens", map[string]any{"id": tid, "workspace_id": ws.ID, "user_id": owner.ID, "name": "t", "token_hash": id.New(), "prefix": "q",
					"kind": core.TokenOAuth, "created_by": owner.ID, "created_at": 42})
				if err := st.UpgradeLoaded(ctx, 36); err != nil {
					t.Fatal(err)
				}
				checkHooks(t, map[string]string{hid: "plain:old"})
				checkIntegrations(t, map[string]string{iid: `{"hook_secret":"plain:older"}`})
				checkTokens(t, map[string]int64{tid: 42})
			})
		})
	}
}

// sameJSONAs fails t when got does not say what want does.
func sameJSONAs(t *testing.T, got json.RawMessage, want string) {
	t.Helper()
	if len(got) == 0 {
		got = json.RawMessage(`null`)
	}
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("%s: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("got %s, want %s", got, want)
	}
}
