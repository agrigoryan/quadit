package server_test

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// computerView is a computer as GET /runners and PUT /runner show it.
type computerView struct {
	ID       string
	OwnerID  string `json:"owner_id"`
	Name     string
	Version  string
	Parallel int
	Paused   bool
	Online   bool
	Details  bool
	SeenAt   int64 `json:"seen_at"`
	Programs []struct {
		Program  string
		Version  string
		SignedIn bool `json:"signed_in"`
	}
	Folders []struct {
		ProjectID  string `json:"project_id"`
		ProjectKey string `json:"project_key"`
		Label      string
		Mode       string
		Base       string
		Merge      string
		Push       string
		Worktrees  []struct {
			core.Worktree
			Path     string
			TaskKey  string `json:"task_key"`
			Sessions []struct {
				AgentID    string `json:"agent_id"`
				Program    string
				Session    string
				Generation int
			}
		}
	}
	Accounts []struct {
		Program    string
		HeldUntil  int64  `json:"held_until"`
		HeldReason string `json:"held_reason"`
	}
}

// madeComputer is the answer to POST /runners.
type madeComputer struct {
	Runner computerView
	Token  string
}

// computers lists the computers the caller sees, by name.
func (s *site) computers(t *testing.T, hc *http.Client, token string) map[string]computerView {
	t.Helper()
	var out struct{ Runners []computerView }
	s.call(t, hc, token, "GET", w+"/runners", nil, 200, &out)
	byName := map[string]computerView{}
	for _, r := range out.Runners {
		byName[r.Name] = r
	}
	return byName
}

// registration is what a computer with machine id machine says of itself.
func registration(machine string) M {
	return M{"machine_id": machine, "version": "0.13.0", "programs": []M{
		{"program": "claude", "version": "2.1.347", "signed_in": true},
		{"program": "codex", "version": "0.177.1", "signed_in": false},
	}}
}

// TestAPersonMakesAComputerAndSeesTheirOwn: a person makes a computer of
// their own, signed in or with a token that may do all they may, and its
// token is in the answer once. Every member sees every computer with its
// owner; its folders and programs only its owner and admins (see
// TestAMemberSeesAnothersComputerWithoutItsFolders); an agent has none and
// makes none, and a narrowed credential makes no computer's token.
func TestAPersonMakesAComputerAndSeesTheirOwn(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		owner := s.ownerID(t)
		bea, beaID := s.invitedPerson(t)
		var laptop madeComputer
		s.call(t, s.owner, "", "POST", w+"/runners", M{"name": "  Aram's laptop "}, 201, &laptop)
		if laptop.Token == "" || laptop.Runner.Name != "Aram's laptop" || laptop.Runner.OwnerID != owner || laptop.Runner.Parallel != 2 ||
			laptop.Runner.Online || laptop.Runner.Paused || len(laptop.Runner.Folders) != 0 {
			t.Fatalf("the new computer: %+v", laptop)
		}
		var mine struct{ Token string }
		s.call(t, bea, "", "POST", w+"/tokens", M{"name": "cli"}, 201, &mine)
		var desk madeComputer
		s.call(t, nil, mine.Token, "POST", w+"/runners", M{"name": "Bea's desk"}, 201, &desk)
		if desk.Runner.OwnerID != beaID {
			t.Fatalf("a computer made with Bea's token is %s's", desk.Runner.OwnerID)
		}

		if got := s.computers(t, bea, ""); len(got) != 2 || got["Bea's desk"].ID != desk.Runner.ID || got["Aram's laptop"].OwnerID != owner {
			t.Errorf("Bea sees %v, want both with their owners", got)
		}
		if got := s.computers(t, s.owner, ""); len(got) != 2 || got["Bea's desk"].OwnerID != beaID || got["Aram's laptop"].OwnerID != owner {
			t.Errorf("the admin sees %v, want both with their owners", got)
		}

		coder := s.agentToken(t, "builder")
		s.call(t, nil, coder, "GET", "/api/v1/w/-/runners", nil, 403, nil)
		s.call(t, nil, coder, "POST", "/api/v1/w/-/runners", M{"name": "Coder's box"}, 403, nil)
		for _, body := range []M{{"name": "Bea's", "read_only": true}, {"name": "Bea's", "projects": []string{}}} {
			var narrowed struct{ Token string }
			s.call(t, bea, "", "POST", w+"/tokens", body, 201, &narrowed)
			if _, ok := body["read_only"]; !ok {
				s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Game"})
				s.call(t, bea, "", "POST", w+"/tokens", M{"name": "one project", "projects": []string{"SVA"}}, 201, &narrowed)
			}
			s.call(t, nil, narrowed.Token, "POST", w+"/runners", M{"name": "Narrow"}, 403, nil)
		}
		for _, name := range []string{"", "   ", strings.Repeat("x", 65), "two\nlines"} {
			s.call(t, s.owner, "", "POST", w+"/runners", M{"name": name}, 400, nil)
		}
	})
}

// TestAComputerRegistersAndKeepsItsFolders: a computer registers with its
// token: its machine is fixed the first time, each program found gets an
// account, and it is online. It adds and replaces a folder for a project
// its owner may write in, and removes it; nothing else is taken. A folder
// of a project the reader may not read is not shown.
func TestAComputerRegistersAndKeepsItsFolders(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		project := s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Game"})["ref"].(string)
		s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})
		bea, beaID := s.invitedPerson(t)
		s.change(t, s.owner, "", "member.update", M{"id": beaID, "scope": M{"projects": []string{"SVA"}}})
		var desk madeComputer
		s.call(t, bea, "", "POST", w+"/runners", M{"name": "Desk"}, 201, &desk)
		token := desk.Token

		var reg struct {
			Runner    computerView
			Workspace struct{ ID, Slug, Name string }
		}
		s.call(t, nil, token, "PUT", w+"/runner", registration("0123456789abcdef"), 200, &reg)
		r := reg.Runner
		// The workspace a computer's token is in, which it can learn no
		// other way (quadit runner join writes it down).
		if ws := reg.Workspace; ws.ID == "" || ws.Slug != "games" || ws.Name != "Games" {
			t.Fatalf("the computer's workspace: %+v", ws)
		}
		if !r.Online || r.SeenAt == 0 || r.Version != "0.13.0" || r.Name != "Desk" || len(r.Programs) != 2 || !r.Programs[0].SignedIn || r.Programs[1].SignedIn {
			t.Fatalf("the registered computer: %+v", r)
		}
		if len(r.Accounts) != 2 || r.Accounts[0].Program != "claude" || r.Accounts[1].Program != "codex" || r.Accounts[0].HeldUntil != 0 {
			t.Fatalf("the computer's accounts: %+v", r.Accounts)
		}
		again := registration("0123456789abcdef")
		again["name"] = "Bea's desk"
		again["programs"] = []M{{"program": "claude", "version": "2.2", "signed_in": true}}
		s.call(t, nil, token, "PUT", "/api/v1/w/-/runner", again, 200, &reg)
		if r := reg.Runner; r.Name != "Bea's desk" || len(r.Programs) != 1 || r.Programs[0].Version != "2.2" || len(r.Accounts) != 2 {
			t.Fatalf("registered again, the computer is %+v", r)
		}
		s.call(t, nil, token, "PUT", w+"/runner", registration("fedcba9876543210"), 409, nil)
		var other madeComputer
		s.call(t, bea, "", "POST", w+"/runners", M{"name": "Same machine"}, 201, &other)
		// The computer the caller takes the token to be for: another's is
		// refused before anything is written (the machine is not bound).
		wrong := registration("aaaaaaaaaaaaaaaa")
		wrong["computer"], wrong["name"] = r.ID, "Not mine"
		s.call(t, nil, other.Token, "PUT", w+"/runner", wrong, 409, nil)
		var listed struct{ Runners []computerView }
		s.call(t, bea, "", "GET", w+"/runners", nil, 200, &listed)
		for _, c := range listed.Runners {
			if c.ID == other.Runner.ID && (c.Name != "Same machine" || c.SeenAt != 0) {
				t.Fatalf("a registration refused for another computer wrote %+v", c)
			}
		}
		s.call(t, nil, other.Token, "PUT", w+"/runner", registration("0123456789abcdef"), 409, nil)
		for _, bad := range []M{
			{"machine_id": "not hex"},
			{"machine_id": "0123456789abcdef", "programs": []M{{"program": "cursor"}}},
			{"machine_id": "0123456789abcdef", "programs": []M{{"program": "claude"}, {"program": "claude"}}},
			{"machine_id": "0123456789abcdef", "version": "two\nlines"},
		} {
			s.call(t, nil, token, "PUT", w+"/runner", bad, 400, nil)
		}

		var set struct {
			Folder struct{ ProjectKey, Label, Mode string } `json:"folder"`
		}
		s.call(t, nil, token, "PUT", w+"/runner/folders/SVA", M{"label": "~/devel/game", "mode": "in_place"}, 200, &set)
		s.call(t, nil, token, "PUT", w+"/runner/folders/"+project, M{"label": "~/devel/game2", "mode": "in_place"}, 200, nil)
		s.call(t, nil, token, "PUT", w+"/runner/folders/OPS", M{"label": "~/devel/ops", "mode": "in_place"}, 404, nil)
		s.call(t, nil, token, "PUT", w+"/runner/folders/NOPE", M{"label": "~/devel/nope", "mode": "in_place"}, 404, nil)
		for _, bad := range []M{
			{"label": "~/devel/game", "mode": "sideways"},
			{"label": "~/devel/game", "mode": ""},
			{"label": "~/devel/game", "mode": "in_place", "base": "main"},
			{"label": "~/devel/game", "mode": "worktree", "base": "two words"},
			{"label": "~/devel/game", "mode": "worktree", "base": "-x"},
			{"label": "devel/game", "mode": "in_place"},
		} {
			s.call(t, nil, token, "PUT", w+"/runner/folders/SVA", bad, 400, nil)
		}
		folders := s.computers(t, bea, "")["Bea's desk"].Folders
		if len(folders) != 1 || folders[0].ProjectKey != "SVA" || folders[0].ProjectID != project || folders[0].Label != "~/devel/game2" || folders[0].Mode != "in_place" {
			t.Fatalf("the computer's folders: %+v", folders)
		}
		// A worktree folder, with its base and without; added again, a
		// folder takes the mode it is given.
		s.call(t, nil, token, "PUT", w+"/runner/folders/SVA", M{"label": "~/devel/game", "mode": "worktree", "base": "release/1.2"}, 200, nil)
		if f := s.computers(t, bea, "")["Bea's desk"].Folders; len(f) != 1 || f[0].Mode != "worktree" || f[0].Base != "release/1.2" {
			t.Fatalf("a worktree folder is kept as %+v", f)
		}
		s.call(t, nil, token, "PUT", w+"/runner/folders/SVA", M{"label": "~/devel/game", "mode": "worktree"}, 200, nil)
		if f := s.computers(t, bea, "")["Bea's desk"].Folders; len(f) != 1 || f[0].Mode != "worktree" || f[0].Base != "" {
			t.Fatalf("a worktree folder added again without its base is kept as %+v", f)
		}
		s.call(t, nil, token, "PUT", w+"/runner/folders/SVA", M{"label": "~/devel/game2", "mode": "in_place"}, 200, nil)
		var studio madeComputer
		s.call(t, s.owner, "", "POST", w+"/runners", M{"name": "Studio"}, 201, &studio)
		s.call(t, nil, studio.Token, "PUT", w+"/runner", registration("00000000000000aa"), 200, nil)
		s.call(t, nil, studio.Token, "PUT", w+"/runner/folders/SVA", M{"label": "/work/game", "mode": "in_place"}, 200, nil)
		s.call(t, nil, studio.Token, "PUT", w+"/runner/folders/OPS", M{"label": "/work/ops", "mode": "in_place"}, 200, nil)
		var svaOnly struct{ Token string }
		s.call(t, s.owner, "", "POST", w+"/tokens", M{"name": "sva only", "projects": []string{"SVA"}}, 201, &svaOnly)
		if all, limited := s.computers(t, s.owner, "")["Studio"].Folders, s.computers(t, nil, svaOnly.Token)["Studio"].Folders; len(all) != 2 || len(limited) != 1 || limited[0].ProjectKey != "SVA" {
			t.Errorf("the owner sees the folders %+v, and with a token for SVA %+v", all, limited)
		}

		s.call(t, nil, token, "DELETE", w+"/runner/folders/SVA", nil, 200, nil)
		s.call(t, nil, token, "DELETE", w+"/runner/folders/SVA", nil, 200, nil)
		if folders := s.computers(t, bea, "")["Bea's desk"].Folders; len(folders) != 0 {
			t.Fatalf("after its removal the folders are %+v", folders)
		}
	})
}

// TestAComputerIsChangedByItsOwnerOrAnAdmin: its owner or an admin
// renames a computer, pauses and resumes it, sets how many runs it takes
// at once, gives it a new token and removes it; another member does none of
// it. Removed, its token stops working, its folders and accounts go, and it
// is no longer listed.
func TestAComputerIsChangedByItsOwnerOrAnAdmin(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Game"})
		bea, _ := s.invitedPerson(t)
		var laptop madeComputer
		s.call(t, s.owner, "", "POST", w+"/runners", M{"name": "Laptop"}, 201, &laptop)
		at := w + "/runners/" + laptop.Runner.ID
		s.call(t, nil, laptop.Token, "PUT", w+"/runner", registration("0123456789abcdef"), 200, nil)
		s.call(t, nil, laptop.Token, "PUT", w+"/runner/folders/SVA", M{"label": "~/devel/game", "mode": "in_place"}, 200, nil)

		s.call(t, bea, "", "PATCH", at, M{"paused": true}, 403, nil)
		s.call(t, bea, "", "POST", at+"/token", nil, 403, nil)
		s.call(t, bea, "", "DELETE", at, nil, 403, nil)
		var changed struct{ Runner computerView }
		s.call(t, s.owner, "", "PATCH", at, M{"name": "Studio", "paused": true, "parallel": 8}, 200, &changed)
		if r := changed.Runner; r.Name != "Studio" || !r.Paused || r.Parallel != 8 || len(r.Folders) != 1 {
			t.Fatalf("the changed computer: %+v", r)
		}
		s.call(t, s.owner, "", "PATCH", at, M{"paused": false}, 200, &changed)
		if changed.Runner.Paused || changed.Runner.Name != "Studio" {
			t.Fatalf("resumed, the computer is %+v", changed.Runner)
		}
		for _, bad := range []M{{"parallel": 0}, {"parallel": 9}, {"name": ""}} {
			s.call(t, s.owner, "", "PATCH", at, bad, 400, nil)
		}

		var fresh struct{ Token string }
		s.call(t, s.owner, "", "POST", at+"/token", nil, 201, &fresh)
		s.call(t, nil, laptop.Token, "PUT", w+"/runner", registration("0123456789abcdef"), 401, nil)
		s.call(t, nil, fresh.Token, "PUT", w+"/runner", registration("0123456789abcdef"), 200, nil)

		s.call(t, s.owner, "", "DELETE", at, nil, 200, nil)
		s.call(t, s.owner, "", "DELETE", at, nil, 200, nil)
		s.call(t, nil, fresh.Token, "PUT", w+"/runner", registration("0123456789abcdef"), 401, nil)
		s.call(t, s.owner, "", "PATCH", at, M{"paused": true}, 404, nil)
		if got := s.computers(t, s.owner, ""); len(got) != 0 {
			t.Fatalf("after its removal the computers are %v", got)
		}
		for _, table := range []string{"runner_folders", "accounts"} {
			if n, err := st.In(siteWorkspaceID(t, st)).Count(t.Context(), table); err != nil || n != 0 {
				t.Errorf("%s holds %d rows (%v) after the computer's removal", table, n, err)
			}
		}
		var again madeComputer
		s.call(t, s.owner, "", "POST", w+"/runners", M{"name": "Laptop again"}, 201, &again)
		s.call(t, nil, again.Token, "PUT", w+"/runner", registration("0123456789abcdef"), 200, nil)
	})
}

// TestAComputersTokenStopsWithItsOwner: a computer's token stops working
// while its owner is suspended, and for good when the owner is removed.
func TestAComputersTokenStopsWithItsOwner(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		bea, beaID := s.invitedPerson(t)
		var desk madeComputer
		s.call(t, bea, "", "POST", w+"/runners", M{"name": "Desk"}, 201, &desk)
		s.call(t, nil, desk.Token, "PUT", w+"/runner", registration("0123456789abcdef"), 200, nil)
		s.change(t, s.owner, "", "member.update", M{"id": beaID, "suspended": true})
		s.call(t, nil, desk.Token, "PUT", w+"/runner", registration("0123456789abcdef"), 403, nil)
		s.change(t, s.owner, "", "member.update", M{"id": beaID, "suspended": false})
		s.call(t, nil, desk.Token, "PUT", w+"/runner", registration("0123456789abcdef"), 200, nil)
		s.change(t, s.owner, "", "member.remove", M{"id": beaID})
		s.call(t, nil, desk.Token, "PUT", w+"/runner", registration("0123456789abcdef"), 401, nil)
	})
}

// TestAComputersTokenIsNoPersonsToken: a computer's token is not among
// the tokens a person or an admin lists, and the token routes do not
// revoke it.
func TestAComputersTokenIsNoPersonsToken(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		var laptop madeComputer
		s.call(t, s.owner, "", "POST", w+"/runners", M{"name": "Laptop"}, 201, &laptop)
		var listed struct {
			Tokens []struct{ ID, Kind string }
		}
		s.call(t, s.owner, "", "GET", w+"/tokens", nil, 200, &listed)
		if len(listed.Tokens) != 0 {
			t.Fatalf("the tokens listed: %+v", listed.Tokens)
		}
		var stored core.APIToken
		if err := st.In(siteWorkspaceID(t, st)).Get(t.Context(), &stored, store.Eq("runner_id", laptop.Runner.ID)); err != nil {
			t.Fatal(err)
		}
		s.call(t, s.owner, "", "DELETE", w+"/tokens/"+stored.ID, nil, 403, nil)
		s.call(t, nil, laptop.Token, "PUT", w+"/runner", registration("0123456789abcdef"), 200, nil)
	})
}

// openToAnyone are the routes that take no credential by design, each
// answering a computer's token as it answers no credential at all, with
// the reason. Every other route outside the computer's own refuses a
// computer's token itself (TestARunnerTokenOpensOnlyTheRunnerRoutes).
var openToAnyone = map[string]string{
	"GET /healthz":                                  "monitoring: the process is up",
	"GET /readyz":                                   "monitoring: the database and the file store answer",
	"GET /metrics":                                  "monitoring: counters, guarded by the network, not by a credential",
	"GET /licenses":                                 "the licenses, for anyone",
	"GET /api/v1/version":                           "what this server is, asked before signing in",
	"GET /api/v1/changes":                           "the catalog of changes, the same for everyone",
	"GET /api/v1/events/types":                      "the list of event types, the same for everyone",
	"GET /api/v1/openapi.json":                      "this description",
	"GET /api/v1/auth/config":                       "how to sign in, asked before signing in",
	"POST /api/v1/auth/login":                       "signing in: before any credential",
	"POST /api/v1/auth/logout":                      "signing out: ends the session in the cookie, if any",
	"POST /api/v1/auth/register":                    "making an account: before any credential",
	"POST /api/v1/auth/setup":                       "the first set-up: before any credential",
	"POST /api/v1/auth/reset/request":               "a forgotten password: before any credential",
	"POST /api/v1/auth/reset/confirm":               "a forgotten password: before any credential",
	"GET /api/v1/auth/invite/{token}":               "an invitation, opened by its link",
	"POST /api/v1/auth/invite/{token}":              "an invitation, taken by its link",
	"POST /api/v1/auth/passkeys/login/start":        "signing in with a passkey: before any credential",
	"POST /api/v1/auth/passkeys/login/finish":       "signing in with a passkey: before any credential",
	"GET /api/v1/auth/oauth/{provider}/start":       "signing in with a provider: before any credential",
	"GET /api/v1/auth/oauth/{provider}/callback":    "signing in with a provider: before any credential",
	"GET /api/v1/auth/render-session":               "the picture renderer's one-time link, its own credential",
	"POST /api/v1/auth/app-proof":                   "the desktop app proving it runs this server, with its own key",
	"POST /api/v1/auth/app-session":                 "the desktop app signing its window in, with its own key",
	"GET /.well-known/oauth-authorization-server":   "OAuth discovery, for anyone",
	"GET /.well-known/oauth-protected-resource":     "OAuth discovery, for anyone",
	"GET /.well-known/oauth-protected-resource/mcp": "OAuth discovery, for anyone",
	"GET /oauth/authorize":                          "OAuth: a client's request, answered before signing in",
	"POST /oauth/authorize":                         "OAuth: a person's answer, taken from a session alone",
	"POST /oauth/register":                          "OAuth: a client registers itself",
	"POST /oauth/token":                             "OAuth: a code or refresh token traded, its own credential",
	"POST /desktop/connect":                         "the desktop app's sign-in page, from a session alone",
	"GET /desktop/finish":                           "the desktop app's sign-in hand-off, its own credential",
	"POST /hooks/github/{id}":                       "GitHub's deliveries, signed with the integration's secret",
	"GET /mcp":                                      "MCP answers POST only",
	"POST /mcp":                                     "MCP signs in as the token by GET /me, which refuses it: MCP's own 401",
}

// TestARunnerTokenOpensOnlyTheRunnerRoutes walks every route the server
// answers (its own description of them, made from the list the mux is) with
// a computer's token, alone and beside a person's session cookie, in its
// workspace and in another. Outside the computer's own routes each one
// answers with the confinement's own refusal (403, forbidden, its words),
// but the few in openToAnyone, which answer it as they answer no credential
// at all: so a route added later is closed to it without anyone thinking
// of it. The computer's own routes take it in its own workspace alone, and
// refuse a person's session and token. A route that does not answer fails.
func TestARunnerTokenOpensOnlyTheRunnerRoutes(t *testing.T) {
	t.Parallel()
	st := testdb.SQLite(t)
	s := newSite(t, st)
	s.call(t, s.owner, "", "POST", "/api/v1/workspaces", M{"name": "Elsewhere", "slug": "elsewhere"}, 201, nil)
	var laptop madeComputer
	s.call(t, s.owner, "", "POST", w+"/runners", M{"name": "Laptop"}, 201, &laptop)
	var person struct{ Token string }
	s.call(t, s.owner, "", "POST", w+"/tokens", M{"name": "cli"}, 201, &person)
	var spec struct {
		Paths map[string]map[string]any
	}
	s.call(t, nil, "", "GET", "/api/v1/openapi.json", nil, 200, &spec)
	answered := func(method, route string, status int, body string) bool {
		if status == 0 {
			t.Errorf("%s %s did not answer: %s", method, route, body)
		}
		return status != 0
	}
	confined := func(status int, body string) bool {
		var refusal struct {
			Error struct{ Code, Message string }
		}
		_ = json.Unmarshal([]byte(body), &refusal)
		return status == 403 && refusal.Error.Code == "forbidden" &&
			refusal.Error.Message == "a computer's token works only on the computer's own routes (/runner)"
	}
	const own = "/api/v1/w/{workspace}/runner"
	walked, opened, open := 0, 0, map[string]bool{}
	for _, path := range slices.Sorted(maps.Keys(spec.Paths)) {
		for method := range spec.Paths[path] {
			method = strings.ToUpper(method)
			route := method + " " + path
			walked++
			for _, slug := range []string{"games", "elsewhere"} {
				address := pathPart.ReplaceAllString(strings.ReplaceAll(path, "{workspace}", slug), "x")
				token := laptop.Token
				if route == "DELETE "+own {
					// The computer removing itself: one of its own, so that
					// the laptop walks on.
					var spare madeComputer
					s.call(t, s.owner, "", "POST", w+"/runners", M{"name": "Spare " + slug}, 201, &spare)
					token = spare.Token
				}
				status, body := s.send(t, nil, token, method, address)
				if !answered(method, address, status, body) {
					continue
				}
				switch {
				case path == own || strings.HasPrefix(path, own+"/"):
					if slug == "elsewhere" {
						if status < 400 {
							t.Errorf("%s takes the computer's token in another workspace: %d %s", route, status, body)
						}
						continue
					}
					opened++
					if status == 401 || status == 403 {
						t.Errorf("%s refuses the computer's own token: %d %s", route, status, body)
					}
					for _, other := range []struct {
						name   string
						hc     *http.Client
						token  string
						refuse int
					}{
						{"a session", s.owner, "", 401},
						{"a person's token", nil, person.Token, 403},
					} {
						status, body := s.send(t, other.hc, other.token, method, address)
						if answered(method, address, status, body) && status != other.refuse {
							t.Errorf("%s takes %s: %d %s", route, other.name, status, body)
						}
					}
				case openToAnyone[route] != "":
					open[route] = true
					if bare, bareBody := s.send(t, nil, "", method, address); answered(method, address, bare, bareBody) && bare != status {
						t.Errorf("%s, open to anyone, answers a computer's token %d (%.200s), and no credential %d (%.200s)", route, status, body, bare, bareBody)
					}
				default:
					if !confined(status, body) {
						t.Errorf("%s in %s does not refuse a computer's token as one: %d %.200s", route, slug, status, body)
					}
					if status, body := s.send(t, s.owner, laptop.Token, method, address); answered(method, address, status, body) && !confined(status, body) {
						t.Errorf("%s in %s, with a session cookie beside a computer's token, does not refuse it as one: %d %.200s", route, slug, status, body)
					}
				}
			}
		}
	}
	for route := range openToAnyone {
		if !open[route] {
			t.Errorf("%s is said to be open to anyone, and is no route", route)
		}
	}
	if walked < 120 || opened != 11 {
		t.Fatalf("walked %d routes, %d of them the computer's own", walked, opened)
	}
}

// TestADisabledOwnersComputerIsRefusedEverywhere: the token of a computer
// whose owner's account is disabled opens nothing, its own routes included.
func TestADisabledOwnersComputerIsRefusedEverywhere(t *testing.T) {
	t.Parallel()
	s := newSite(t, testdb.SQLite(t))
	bea, beaID := s.invitedPerson(t)
	var desk madeComputer
	s.call(t, bea, "", "POST", w+"/runners", M{"name": "Desk"}, 201, &desk)
	s.call(t, nil, desk.Token, "PUT", w+"/runner", registration("0123456789abcdef"), 200, nil)
	s.call(t, s.owner, "", "PATCH", "/api/v1/admin/users/"+beaID, M{"disabled": true}, 200, nil)
	for _, call := range []struct{ method, path string }{
		{"PUT", w + "/runner"}, {"PUT", w + "/runner/folders/SVA"}, {"DELETE", w + "/runner/folders/SVA"}, {"GET", w + "/me"}, {"GET", w + "/runners"},
	} {
		if status, body := s.send(t, nil, desk.Token, call.method, call.path); status != 401 {
			t.Errorf("%s %s with the computer of a disabled account: %d %s", call.method, call.path, status, body)
		}
	}
}

// pathPart is a part of an address that is filled in: {id}, {key}.
var pathPart = regexp.MustCompile(`\{[a-z_]+\}`)

// send makes a request with no body, from browser hc (nil for none) with
// token (or none), and gives the status and what came back. An answer that
// does not come or end soon (a stream let open), or a request that cannot
// be sent, is status 0, with the error.
func (s *site) send(t *testing.T, hc *http.Client, token, method, path string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, s.url+path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if hc == nil {
		hc = notFollowing(http.DefaultClient)
	}
	soon := *hc
	soon.Timeout = 10 * time.Second
	resp, err := soon.Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, err.Error()
	}
	return resp.StatusCode, string(raw)
}

// TestAMemberSeesAnothersComputerWithoutItsFolders: a member sees another
// person's computer by its name, its owner, whether it is online and
// whether it is paused, never its folders, programs or accounts; its owner
// and an admin see those too.
func TestAMemberSeesAnothersComputerWithoutItsFolders(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		owner := s.ownerID(t)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Game"})
		bea, beaID := s.invitedPerson(t)
		var studio madeComputer
		s.call(t, s.owner, "", "POST", w+"/runners", M{"name": "Studio"}, 201, &studio)
		s.call(t, nil, studio.Token, "PUT", w+"/runner", registration("00000000000000aa"), 200, nil)
		s.call(t, nil, studio.Token, "PUT", w+"/runner/folders/SVA", M{"label": "/work/game", "mode": "in_place"}, 200, nil)
		s.call(t, s.owner, "", "PATCH", w+"/runners/"+studio.Runner.ID, M{"paused": true}, 200, nil)
		var desk madeComputer
		s.call(t, bea, "", "POST", w+"/runners", M{"name": "Desk"}, 201, &desk)
		s.call(t, nil, desk.Token, "PUT", w+"/runner", registration("00000000000000bb"), 200, nil)
		s.call(t, nil, desk.Token, "PUT", w+"/runner/folders/SVA", M{"label": "~/game", "mode": "in_place"}, 200, nil)

		seen := s.computers(t, bea, "")
		if got := seen["Studio"]; got.OwnerID != owner || !got.Online || !got.Paused || got.SeenAt == 0 || got.Details ||
			len(got.Folders) != 0 || len(got.Programs) != 0 || len(got.Accounts) != 0 || got.Version != "" {
			t.Errorf("Bea sees the owner's computer as %+v, want its name, owner, presence and pause alone", got)
		}
		if got := seen["Desk"]; !got.Details || len(got.Folders) != 1 || len(got.Programs) != 2 || got.OwnerID != beaID {
			t.Errorf("Bea sees her own computer as %+v, want all of it", got)
		}
		for name, got := range s.computers(t, s.owner, "") {
			if !got.Details || len(got.Folders) != 1 || len(got.Programs) != 2 || len(got.Accounts) != 2 {
				t.Errorf("the admin sees %s as %+v, want all of it", name, got)
			}
		}
	})
}
