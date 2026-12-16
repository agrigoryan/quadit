package server_test

import (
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
// token is in the answer once. A member sees their own computers, an admin
// every one with its owner; an agent has none and makes none, and a
// narrowed credential makes no computer's token.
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

		if got := s.computers(t, bea, ""); len(got) != 1 || got["Bea's desk"].ID != desk.Runner.ID {
			t.Errorf("Bea sees %v, want only her own", got)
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

		var reg struct{ Runner computerView }
		s.call(t, nil, token, "PUT", w+"/runner", registration("0123456789abcdef"), 200, &reg)
		r := reg.Runner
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
		s.call(t, nil, token, "PUT", w+"/runner/folders/SVA", M{"label": "~/devel/game", "mode": "worktree"}, 400, nil)
		s.call(t, nil, token, "PUT", w+"/runner/folders/SVA", M{"label": "devel/game", "mode": "in_place"}, 400, nil)
		folders := s.computers(t, bea, "")["Bea's desk"].Folders
		if len(folders) != 1 || folders[0].ProjectKey != "SVA" || folders[0].ProjectID != project || folders[0].Label != "~/devel/game2" || folders[0].Mode != "in_place" {
			t.Fatalf("the computer's folders: %+v", folders)
		}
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

// TestARunnerTokenOpensOnlyTheRunnerRoutes walks every route the server
// answers (its own description of them, made from the list the mux is) with
// a computer's token. Outside the computer's own routes each one refuses it
// as a computer's token, or answers as it does a caller with no credential
// at all: so a route added later is closed to it without anyone thinking
// of it. The computer's own routes take it, and refuse a person's session
// and token.
func TestARunnerTokenOpensOnlyTheRunnerRoutes(t *testing.T) {
	t.Parallel()
	s := newSite(t, testdb.SQLite(t))
	var laptop madeComputer
	s.call(t, s.owner, "", "POST", w+"/runners", M{"name": "Laptop"}, 201, &laptop)
	var person struct{ Token string }
	s.call(t, s.owner, "", "POST", w+"/tokens", M{"name": "cli"}, 201, &person)
	var spec struct {
		Paths map[string]map[string]any
	}
	s.call(t, nil, "", "GET", "/api/v1/openapi.json", nil, 200, &spec)
	const own = "/api/v1/w/{workspace}/runner"
	walked, opened := 0, 0
	for _, path := range slices.Sorted(maps.Keys(spec.Paths)) {
		address := strings.ReplaceAll(path, "{workspace}", "games")
		address = pathPart.ReplaceAllString(address, "x")
		for method := range spec.Paths[path] {
			method = strings.ToUpper(method)
			walked++
			status, body := s.send(t, nil, laptop.Token, method, address)
			if path == own || strings.HasPrefix(path, own+"/") {
				opened++
				if strings.Contains(body, "computer's token works only") || status == 401 {
					t.Errorf("%s %s refuses the computer's own token: %d %s", method, path, status, body)
				}
				for _, other := range []struct {
					name  string
					send  func() (int, string)
					wants int
				}{
					{"a session", func() (int, string) { return s.send(t, s.owner, "", method, address) }, 401},
					{"a person's token", func() (int, string) { return s.send(t, nil, person.Token, method, address) }, 403},
				} {
					if status, body := other.send(); status != other.wants {
						t.Errorf("%s %s takes %s: %d %s", method, path, other.name, status, body)
					}
				}
				continue
			}
			if status == 403 && strings.Contains(body, "computer's token works only on the computer's own routes") {
				continue
			}
			if bare, bareBody := s.send(t, nil, "", method, address); bare != status {
				t.Errorf("%s %s answers a computer's token %d (%.200s), and no credential %d (%.200s)", method, path, status, body, bare, bareBody)
			}
		}
	}
	if walked < 120 || opened != 3 {
		t.Fatalf("walked %d routes, %d of them the computer's own", walked, opened)
	}
}

// pathPart is a part of an address that is filled in: {id}, {key}.
var pathPart = regexp.MustCompile(`\{[a-z_]+\}`)

// send makes a request with no body, from browser hc (nil for none) with
// token (or none), and gives the status and what came back. An answer that
// does not end soon, a stream let open, is status 0.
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
	soon.Timeout = 5 * time.Second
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
