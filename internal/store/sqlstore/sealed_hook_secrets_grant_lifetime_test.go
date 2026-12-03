package sqlstore_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/reposync"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/store/sqlstore"
)

// TestUpgradeMarksHookSecretsPlainAndDatesGrants: before version 37 a
// webhook's secret and a GitHub integration's hook secret were stored
// plain, the latter in the state a sync writes. The upgrade marks each
// plain, for the server to seal when it starts, moving the integration's
// to a column of its own; it leaves none that is empty, and the rest of an
// integration's state, as they were. An MCP client's pair is dated as granted when it was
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
			// The state each is left with, and its hook secret.
			integrations := map[string][2]string{
				integration("github", `{"hook_secret":"h00k","pulls_cursor":"x"}`): {`{"pulls_cursor":"x"}`, "plain:h00k"},
				integration("github", `{"hook_secret":""}`):                        {`{}`, ""},
				integration("github", `{"pulls_cursor":"y"}`):                      {`{"pulls_cursor":"y"}`, ""},
				integration("github", ""):                                          {`null`, ""},
				integration("other", `{"hook_secret":"h00k"}`):                     {`{"hook_secret":"h00k"}`, ""},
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
			checkIntegrations := func(t *testing.T, want map[string][2]string) {
				t.Helper()
				for iid, w := range want {
					var in core.Integration
					if err := db.Get(ctx, &in, store.Eq("id", iid)); err != nil {
						t.Fatal(err)
					}
					sameJSONAs(t, in.State, w[0])
					if in.HookSecret != w[1] {
						t.Errorf("an integration's hook secret is %q, want %q", in.HookSecret, w[1])
					}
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
				checkIntegrations(t, map[string][2]string{iid: {`{}`, "plain:older"}})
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

// TestUpgradeEndsTokensWhoseMakerHasLeft: before version 37 a token a
// person made for an agent went on working when they were removed,
// suspended or disabled. The upgrade ends those, and leaves the ones whose
// maker still stands, and a member's own; an archive from before comes out
// the same.
func TestUpgradeEndsTokensWhoseMakerHasLeft(t *testing.T) {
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
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			person := func(handle string, disabled, removed, suspended int64) string {
				u := core.User{ID: id.New(), Kind: core.KindPerson, Name: handle, Email: handle + "@example.com", CreatedAt: 1, UpdatedAt: 1, DisabledAt: disabled}
				must(st.Insert(ctx, u))
				must(db.Insert(ctx, core.Member{WorkspaceID: ws.ID, UserID: u.ID, Role: core.RoleMember, Handle: handle, Kind: core.KindPerson, Name: handle,
					CreatedAt: 1, RemovedAt: removed, SuspendedAt: suspended}))
				return u.ID
			}
			agent := id.New()
			must(st.Insert(ctx, core.User{ID: agent, Kind: core.KindAgent, Name: "Bot", WorkspaceID: ws.ID, ResponsibleID: owner.ID, CreatedAt: 1, UpdatedAt: 1}))
			must(db.Insert(ctx, core.Member{WorkspaceID: ws.ID, UserID: agent, Role: core.RoleMember, Handle: "bot", Kind: core.KindAgent, Name: "Bot", CreatedAt: 1}))
			token := func(userID, by string) string {
				tk := core.APIToken{ID: id.New(), WorkspaceID: ws.ID, UserID: userID, Name: "t", TokenHash: id.New(), Prefix: "q", Kind: core.TokenAPI, CreatedBy: by, CreatedAt: 1}
				must(db.Insert(ctx, tk))
				return tk.ID
			}
			removed := person("removed", 0, 5, 0)
			ended := []string{token(agent, removed), token(agent, person("disabled", 5, 0, 0)), token(agent, person("suspended", 0, 0, 5))}
			kept := []string{token(agent, owner.ID), token(agent, person("standing", 0, 0, 0)), token(removed, removed)}

			upgrade(t, st)

			check := func(t *testing.T, ended, kept []string) {
				t.Helper()
				for _, tid := range append(ended, kept...) {
					var tk core.APIToken
					must(db.Get(ctx, &tk, store.Eq("id", tid)))
					if wantEnded := slices.Contains(ended, tid); (tk.RevokedAt != 0) != wantEnded {
						t.Errorf("a token made by %s: revoked at %d, want ended %v", tk.CreatedBy, tk.RevokedAt, wantEnded)
					}
				}
			}
			check(t, ended, kept)

			t.Run("an older archive", func(t *testing.T) {
				tid := id.New()
				must(st.Load(ctx, "api_tokens", []map[string]any{{"id": tid, "workspace_id": ws.ID, "user_id": agent, "name": "t", "token_hash": id.New(), "prefix": "q",
					"kind": core.TokenAPI, "created_by": removed, "created_at": 42}}))
				must(st.UpgradeLoaded(ctx, 36))
				check(t, []string{tid}, kept)
			})
		})
	}
}

// TestUpgradeBlanksTheSecretsAnApprovalKept: before version 37 an approval
// kept the secrets of the change it was for, its events carried them, and
// the audit log kept those whose names were not written in lower case. The
// upgrade blanks each, in whatever case, and leaves the other arguments,
// those of other changes and an empty secret as they were; an archive from
// before comes out the same.
func TestUpgradeBlanksTheSecretsAnApprovalKept(t *testing.T) {
	for _, d := range []sqlstore.Dialect{sqlstore.SQLite, sqlstore.Postgres} {
		t.Run(d.Name, func(t *testing.T) {
			ctx := context.Background()
			st := openWritableAt(t, d, 36)
			e := engine.New(st, nil)
			ws, owner, err := e.Bootstrap(ctx, engine.BootstrapArgs{OwnerName: "Aram", OwnerEmail: "aram@example.com", OwnerHandle: "aram", WorkspaceSlug: "games", WorkspaceName: "Games"})
			if err != nil {
				t.Fatal(err)
			}
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			actor := engine.Actor{UserID: owner.ID}
			apply := func(typ string, args string) string {
				res, err := e.Apply(ctx, ws.ID, actor, engine.Change{ID: id.New(), Type: typ, Args: json.RawMessage(args)})
				must(err)
				return res.Ref
			}
			apply("project.create", `{"key": "SVA", "name": "Samurai vs Alien"}`)
			task := apply("task.create", `{"project": "SVA", "title": "Deploy"}`)
			db := st.In(ws.ID)
			seq := int64(1_000_000)
			kept := map[string]string{
				`{"name":"K","value":"v4lue","hosts":["a.example.com"]}`:                      `{"name":"K","value":"•••","hosts":["a.example.com"]}`,
				`{"name":"K","Value":"v4lue","env":true,"n":2}`:                               `{"name":"K","Value":"•••","env":true,"n":2}`,
				`{"name":"out","url":"https://example.com/h","SECRET":"whsec","events":null}`: `{"name":"out","url":"https://example.com/h","SECRET":"•••","events":null}`,
				`{"name":"K","value":""}`:                                                     `{"name":"K","value":""}`,
				`{"id":"SVA-1","secret":"not one"}`:                                           `{"id":"SVA-1","secret":"not one"}`,
				`{"task":"SVA-1","action":"secret.set","args":{"name":"K","value":"nested"}}`: `"•••"`,
				`{"name":"out","url":"https://example.com/h","ſecret":"whsec"}`:               `{"name":"out","url":"https://example.com/h","ſecret":"•••"}`,
			}
			actions := map[string]string{
				`{"name":"K","value":"v4lue","hosts":["a.example.com"]}`:                      "secret.set",
				`{"name":"K","Value":"v4lue","env":true,"n":2}`:                               "secret.set",
				`{"name":"out","url":"https://example.com/h","SECRET":"whsec","events":null}`: "webhook.create",
				`{"name":"K","value":""}`:                                                     "secret.set",
				`{"id":"SVA-1","secret":"not one"}`:                                           "task.delete",
				`{"task":"SVA-1","action":"secret.set","args":{"name":"K","value":"nested"}}`: "decision.open",
				`{"name":"out","url":"https://example.com/h","ſecret":"whsec"}`:               "webhook.create",
			}
			decisions, events := map[string]string{}, map[int64]string{}
			for args, want := range kept {
				dec := core.Decision{ID: id.New(), WorkspaceID: ws.ID, TaskID: task, Kind: core.DecisionApproval, Question: "May I?", Action: actions[args],
					ActionArgs: json.RawMessage(args), State: core.StateOpen, Rank: "a", CreatedBy: owner.ID, CreatedAt: 1, UpdatedAt: 1}
				must(db.Insert(ctx, dec))
				decisions[dec.ID] = want
				seq++
				data, _ := json.Marshal(map[string]any{"row": map[string]any{"id": dec.ID, "action": dec.Action, "action_args": json.RawMessage(args)}})
				must(db.Insert(ctx, core.Event{WorkspaceID: ws.ID, Seq: seq, At: 1, ActorID: owner.ID, ChangeID: id.New(), Type: "decision.opened",
					EntityType: "decision", EntityID: dec.ID, ScopeType: "task", ScopeID: task, Data: data}))
				events[seq] = want
			}
			audits := map[string]string{}
			audit := func(action, data, want string) {
				a := core.AuditEntry{ID: id.New(), At: 1, WorkspaceID: ws.ID, ActorID: owner.ID, Action: action, Data: json.RawMessage(data)}
				must(st.Insert(ctx, a))
				audits[a.ID] = want
			}
			audit("webhook.create", `{"name":"out","Secret":"whsec","url":"https://example.com/h"}`, `{"name":"out","Secret":"•••","url":"https://example.com/h"}`)
			audit("secret.set", `{"name":"K","VALUE":"v4lue"}`, `{"name":"K","VALUE":"•••"}`)
			audit("setting.changed", `{"Value":true}`, `{"Value":true}`)
			audit("integration.create", `{"kind":"github","toKen":"gh-plain"}`, `{"kind":"github","toKen":"•••"}`)

			upgrade(t, st)

			check := func(t *testing.T) {
				t.Helper()
				for did, want := range decisions {
					var dec core.Decision
					must(db.Get(ctx, &dec, store.Eq("id", did)))
					sameJSONAs(t, dec.ActionArgs, want)
				}
				for s, want := range events {
					var ev core.Event
					must(db.Get(ctx, &ev, store.Eq("seq", s)))
					var data struct {
						Row struct {
							ActionArgs json.RawMessage `json:"action_args"`
						} `json:"row"`
					}
					must(json.Unmarshal(ev.Data, &data))
					sameJSONAs(t, data.Row.ActionArgs, want)
				}
				for aid, want := range audits {
					var a core.AuditEntry
					must(st.Get(ctx, &a, store.Eq("id", aid)))
					sameJSONAs(t, a.Data, want)
				}
			}
			check(t)

			t.Run("an older archive", func(t *testing.T) {
				did := id.New()
				must(st.Load(ctx, "decisions", []map[string]any{{"id": did, "workspace_id": ws.ID, "task_id": task, "kind": core.DecisionApproval, "question": "May I?",
					"action": "secret.set", "action_args": map[string]any{"name": "K", "value": "older"}, "state": core.StateOpen, "rank": "b",
					"created_by": owner.ID, "created_at": 1, "updated_at": 1}}))
				must(st.UpgradeLoaded(ctx, 36))
				decisions[did] = `{"name":"K","value":"•••"}`
				check(t)
			})
		})
	}
}

// TestUpgradeMarksTheMetricsTokenPlainAndBlanksItsRecord: before version 37
// the metrics token was stored plain, and the audit log kept it as set. The
// upgrade marks it plain, for the server to seal when it starts, and blanks
// it in the audit log; other settings and records stay as they were.
func TestUpgradeMarksTheMetricsTokenPlainAndBlanksItsRecord(t *testing.T) {
	for _, d := range []sqlstore.Dialect{sqlstore.SQLite, sqlstore.Postgres} {
		t.Run(d.Name, func(t *testing.T) {
			ctx := context.Background()
			st := openWritableAt(t, d, 36)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(st.Upsert(ctx, core.Setting{Name: "metrics.token", Value: json.RawMessage(`"scrape-me"`), UpdatedAt: 1}, "name"))
			must(st.Upsert(ctx, core.Setting{Name: "install.name", Value: json.RawMessage(`"Games"`), UpdatedAt: 1}, "name"))
			token := core.AuditEntry{ID: id.New(), At: 1, Action: "setting.changed", TargetType: "setting", TargetID: "metrics.token", Data: json.RawMessage(`"scrape-me"`)}
			name := core.AuditEntry{ID: id.New(), At: 1, Action: "setting.changed", TargetType: "setting", TargetID: "install.name", Data: json.RawMessage(`"Games"`)}
			must(st.Insert(ctx, token))
			must(st.Insert(ctx, name))

			upgrade(t, st)

			for setting, want := range map[string]string{"metrics.token": `"plain:scrape-me"`, "install.name": `"Games"`} {
				var row core.Setting
				must(st.Get(ctx, &row, store.Eq("name", setting)))
				sameJSONAs(t, row.Value, want)
			}
			for aid, want := range map[string]string{token.ID: `"•••"`, name.ID: `"Games"`} {
				var a core.AuditEntry
				must(st.Get(ctx, &a, store.Eq("id", aid)))
				sameJSONAs(t, a.Data, want)
			}
		})
	}
}

// TestUpgradeKeepsAnInstallAdminsSourceSyncing: a repository source now
// syncs only while whoever last set it runs the install. The upgrade takes
// its maker as that: the install admin's own source, a folder on the
// server's disk, syncs on with nothing done; one made by someone who does
// not run the install stops, saying an install admin must save it again.
func TestUpgradeKeepsAnInstallAdminsSourceSyncing(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	tmp := t.TempDir()
	origin := filepath.Join(tmp, "origin.git")
	work := filepath.Join(tmp, "work")
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git(tmp, "init", "--quiet", "--bare", "-b", "main", origin)
	git(tmp, "clone", "--quiet", origin, work)
	if err := os.WriteFile(filepath.Join(work, "a.md"), []byte("# A\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(work, "add", "--all")
	git(work, "commit", "--quiet", "-m", "a")
	git(work, "push", "--quiet", "origin", "HEAD:main")

	for _, d := range []sqlstore.Dialect{sqlstore.SQLite, sqlstore.Postgres} {
		t.Run(d.Name, func(t *testing.T) {
			ctx := context.Background()
			st := openWritableAt(t, d, 36)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			e := engine.New(st, nil)
			ws, owner, err := e.Bootstrap(ctx, engine.BootstrapArgs{OwnerName: "Aram", OwnerEmail: "aram@example.com", OwnerHandle: "aram", WorkspaceSlug: "games", WorkspaceName: "Games"})
			must(err)
			_, err = st.Update(ctx, "users", map[string]any{"is_admin": true}, store.Eq("id", owner.ID))
			must(err)
			bea := core.User{ID: id.New(), Kind: core.KindPerson, Name: "Bea", Email: "bea@example.com", CreatedAt: 1, UpdatedAt: 1}
			must(st.Insert(ctx, bea))
			made := func(title string) string {
				t.Helper()
				res, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: owner.ID, InstallAdmin: true}, engine.Change{ID: id.New(), Type: "source.create",
					Args: json.RawMessage(`{"title": "` + title + `", "repo": "` + filepath.ToSlash(origin) + `"}`)})
				must(err)
				return res.Ref
			}
			own, beas := made("Handbook"), made("Notes")
			_, err = st.Update(ctx, "doc_sources", map[string]any{"created_by": bea.ID}, store.Eq("id", beas))
			must(err)

			upgrade(t, st)

			syncer := &reposync.Syncer{Store: st, Engine: e, Log: slog.New(slog.DiscardHandler), DataDir: t.TempDir()}
			for src, stops := range map[string]bool{own: false, beas: true} {
				var row core.DocSource
				must(st.In(ws.ID).Get(ctx, &row, store.Eq("id", src)))
				_, err := syncer.Sync(ctx, row)
				switch {
				case !stops && err != nil:
					t.Errorf("the install admin's source does not sync after the upgrade: %v", err)
				case stops && (err == nil || !strings.Contains(err.Error(), "an install admin must save it again")):
					t.Errorf("a source made by someone who does not run the install syncs, or says %v", err)
				}
			}
		})
	}
}
