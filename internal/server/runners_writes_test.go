package server_test

// Who may change a computer, decided as things stand when the change is
// written, and the computer's own writes, refused once it was removed or
// given a new token, whatever was true when the call came in.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestOnlyItsOwnerMakesAComputersToken: a computer acts with its owner's
// reach, so only its owner makes it a new token; an admin renames, pauses
// and removes another person's computer, and makes it no token.
func TestOnlyItsOwnerMakesAComputersToken(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		bea, _ := s.invitedPerson(t)
		var desk madeComputer
		s.call(t, bea, "", "POST", w+"/runners", M{"name": "Desk"}, 201, &desk)
		at := w + "/runners/" + desk.Runner.ID
		s.call(t, s.owner, "", "POST", at+"/token", nil, 403, nil)
		s.call(t, nil, desk.Token, "PUT", w+"/runner", registration("0123456789abcdef"), 200, nil)
		s.call(t, s.owner, "", "PATCH", at, M{"name": "Bea's desk", "paused": true}, 200, nil)
		s.call(t, bea, "", "POST", at+"/token", nil, 201, nil)
		s.call(t, s.owner, "", "DELETE", at, nil, 200, nil)
	})
}

// TestAComputerIsChangedOnlyWithAFullCredential: renaming, pausing,
// re-tokening and removing a computer, which serves every project its owner
// works in, take a credential that may do all its holder may, as making one
// does; a token kept to one project, or read-only, lists computers and
// changes none.
func TestAComputerIsChangedOnlyWithAFullCredential(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Game"})
		var laptop madeComputer
		s.call(t, s.owner, "", "POST", w+"/runners", M{"name": "Laptop"}, 201, &laptop)
		at := w + "/runners/" + laptop.Runner.ID
		for _, body := range []M{{"name": "one project", "projects": []string{"SVA"}}, {"name": "reads", "read_only": true}} {
			var narrow struct{ Token string }
			s.call(t, s.owner, "", "POST", w+"/tokens", body, 201, &narrow)
			if got := s.computers(t, nil, narrow.Token); len(got) != 1 {
				t.Errorf("%s lists %v", body["name"], got)
			}
			s.call(t, nil, narrow.Token, "PATCH", at, M{"paused": true}, 403, nil)
			s.call(t, nil, narrow.Token, "POST", at+"/token", nil, 403, nil)
			s.call(t, nil, narrow.Token, "DELETE", at, nil, 403, nil)
		}
		var full struct{ Token string }
		s.call(t, s.owner, "", "POST", w+"/tokens", M{"name": "all"}, 201, &full)
		s.call(t, nil, full.Token, "PATCH", at, M{"paused": true}, 200, nil)
		s.call(t, nil, full.Token, "POST", at+"/token", nil, 201, nil)
		s.call(t, nil, full.Token, "DELETE", at, nil, 200, nil)
	})
}

// TestAComputerIsChangedWithTheAuthorityHeldWhenItIsWritten: an admin
// made a member, or an owner made read-only, just before their change to
// a computer is written changes nothing.
func TestAComputerIsChangedWithTheAuthorityHeldWhenItIsWritten(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ds := &demoteFirst{Store: st}
		s := newSite(t, ds)
		bea, beaID := s.invitedPerson(t)
		s.change(t, s.owner, "", "member.update", M{"id": "@bea", "role": "admin"})
		var laptop madeComputer
		s.call(t, s.owner, "", "POST", w+"/runners", M{"name": "Laptop"}, 201, &laptop)
		at := w + "/runners/" + laptop.Runner.ID
		set := func(who string, change M) func(ctx context.Context) error {
			return func(ctx context.Context) error {
				_, err := st.In(siteWorkspaceID(t, st)).Update(ctx, "members", change, store.Eq("user_id", who))
				return err
			}
		}
		ds.demote = set(beaID, M{"role": "member"})
		for _, call := range []struct{ method, path string }{{"PATCH", at}, {"DELETE", at}} {
			ds.armed.Store(true)
			s.call(t, bea, "", call.method, call.path, M{"name": "Taken", "paused": true}, 403, nil)
		}
		if got := s.computers(t, s.owner, "")["Laptop"]; got.Paused || got.ID == "" {
			t.Fatalf("a demoted admin changed the computer: %+v", got)
		}

		ds.demote = set(s.ownerID(t), M{"scope": &core.Scope{ReadOnly: true}})
		ds.armed.Store(true)
		s.call(t, s.owner, "", "POST", at+"/token", nil, 403, nil)
	})
}

// TestAComputersWriteBegunBeforeItWasRemovedWritesNothing: a computer's
// registration or folder that was on its way when the computer was
// removed, or given a new token, writes nothing.
func TestAComputersWriteBegunBeforeItWasRemovedWritesNothing(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ds := &demoteFirst{Store: st}
		s := newSite(t, ds)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Game"})
		db := st.In(siteWorkspaceID(t, st))
		for _, meanwhile := range []struct {
			name, table, key, machine string
			set                       M
		}{
			{"removed", "runners", "id", "00000000000000aa", M{"removed_at": int64(1)}},
			{"given a new token", "api_tokens", "runner_id", "00000000000000bb", M{"revoked_at": int64(1)}},
		} {
			t.Run(meanwhile.name, func(t *testing.T) {
				var laptop madeComputer
				s.call(t, s.owner, "", "POST", w+"/runners", M{"name": "Laptop " + meanwhile.name}, 201, &laptop)
				machine := meanwhile.machine
				one := registration(machine)
				one["programs"] = []M{{"program": "claude", "signed_in": true}}
				s.call(t, nil, laptop.Token, "PUT", w+"/runner", one, 200, nil)
				ds.demote = func(ctx context.Context) error {
					_, err := db.Update(ctx, meanwhile.table, meanwhile.set, store.Eq(meanwhile.key, laptop.Runner.ID))
					return err
				}
				ds.armed.Store(true)
				s.call(t, nil, laptop.Token, "PUT", w+"/runner", registration(machine), 401, nil)
				ds.armed.Store(true)
				s.call(t, nil, laptop.Token, "PUT", w+"/runner/folders/SVA", M{"label": "~/game", "mode": "in_place"}, 401, nil)
				for table, want := range map[string]int{"accounts": 1, "runner_folders": 0} {
					if n, err := db.Count(t.Context(), table, store.Eq("runner_id", laptop.Runner.ID)); err != nil || n != want {
						t.Errorf("%s holds %d rows of the computer (%v), want %d", table, n, err, want)
					}
				}
			})
		}
	})
}

// TestTwoFirstRegistrationsBindOneMachine: a computer's token sent from two
// machines at once registers one of them; the other is told the computer
// is another machine's.
func TestTwoFirstRegistrationsBindOneMachine(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		var laptop madeComputer
		s.call(t, s.owner, "", "POST", w+"/runners", M{"name": "Laptop"}, 201, &laptop)
		machines := []string{"00000000000000aa", "00000000000000bb"}
		statuses := make([]int, len(machines))
		var wg sync.WaitGroup
		for i, machine := range machines {
			wg.Go(func() {
				raw, _ := json.Marshal(registration(machine))
				req, _ := http.NewRequest(http.MethodPut, s.url+w+"/runner", bytes.NewReader(raw))
				req.Header.Set("Authorization", "Bearer "+laptop.Token)
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Error(err)
					return
				}
				resp.Body.Close()
				statuses[i] = resp.StatusCode
			})
		}
		wg.Wait()
		var won string
		switch {
		case statuses[0] == 200 && statuses[1] == 409:
			won = machines[0]
		case statuses[0] == 409 && statuses[1] == 200:
			won = machines[1]
		default:
			t.Fatalf("two first registrations answered %v, want one 200 and one 409", statuses)
		}
		var r core.Runner
		if err := st.In(siteWorkspaceID(t, st)).Get(t.Context(), &r, store.Eq("id", laptop.Runner.ID)); err != nil || r.MachineID != won {
			t.Fatalf("the computer is bound to %q (%v), want %q", r.MachineID, err, won)
		}
	})
}

// TestAFoldersAuditNamesItsComputerAndProjectOnly: the audit record of a
// folder added or removed names the computer and the project's id, and
// neither the folder's label nor the project's key, which an admin kept to
// other projects reads there.
func TestAFoldersAuditNamesItsComputerAndProjectOnly(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		project := s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Game"})["ref"].(string)
		var laptop madeComputer
		s.call(t, s.owner, "", "POST", w+"/runners", M{"name": "Laptop"}, 201, &laptop)
		s.call(t, nil, laptop.Token, "PUT", w+"/runner", registration("0123456789abcdef"), 200, nil)
		s.call(t, nil, laptop.Token, "PUT", w+"/runner/folders/SVA", M{"label": "~/secret/game", "mode": "in_place"}, 200, nil)
		s.call(t, nil, laptop.Token, "DELETE", w+"/runner/folders/SVA", nil, 200, nil)
		var entries []core.AuditEntry
		if err := st.List(t.Context(), &entries, store.Where(store.Like("action", "runner.folder.%"))); err != nil {
			t.Fatal(err)
		}
		if len(entries) != 2 {
			t.Fatalf("%d audit entries of folders, want 2", len(entries))
		}
		for _, e := range entries {
			data := string(e.Data)
			if e.TargetType != "runner" || e.TargetID != laptop.Runner.ID || !strings.Contains(data, project) ||
				strings.Contains(data, "secret") || strings.Contains(data, "SVA") {
				t.Errorf("the audit entry %s: %s %s %s", e.Action, e.TargetType, e.TargetID, data)
			}
		}
	})
}

// TestAFolderIsAddedOnlyWhereItsOwnerWorksAndRemovedAnyway: a folder is
// added for a project its owner may write in now; one they may not read is
// not found, as one that is not there; one they may only read is refused.
// A folder is removed by its project's key or id whatever its owner may
// do there now.
func TestAFolderIsAddedOnlyWhereItsOwnerWorksAndRemovedAnyway(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Game"})
		s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})
		bea, beaID := s.invitedPerson(t)
		var desk madeComputer
		s.call(t, bea, "", "POST", w+"/runners", M{"name": "Desk"}, 201, &desk)
		s.call(t, nil, desk.Token, "PUT", w+"/runner", registration("0123456789abcdef"), 200, nil)
		folder := M{"label": "~/devel/game", "mode": "in_place"}
		s.call(t, nil, desk.Token, "PUT", w+"/runner/folders/SVA", folder, 200, nil)
		s.call(t, nil, desk.Token, "PUT", w+"/runner/folders/OPS", folder, 200, nil)

		s.change(t, s.owner, "", "member.update", M{"id": beaID, "scope": M{"projects": []string{"OPS"}}})
		unreadable := s.call(t, nil, desk.Token, "PUT", w+"/runner/folders/SVA", folder, 404, nil)
		missing := s.call(t, nil, desk.Token, "PUT", w+"/runner/folders/NOPE", folder, 404, nil)
		if strings.ReplaceAll(unreadable, "SVA", "NOPE") != missing {
			t.Errorf("a project the owner may not read answers %s, and one that is not there %s", unreadable, missing)
		}
		s.change(t, s.owner, "", "member.update", M{"id": beaID, "scope": M{"projects": []string{"OPS"}, "read_only": true}})
		s.call(t, nil, desk.Token, "PUT", w+"/runner/folders/OPS", folder, 403, nil)

		s.call(t, nil, desk.Token, "DELETE", w+"/runner/folders/SVA", nil, 200, nil)
		s.call(t, nil, desk.Token, "DELETE", w+"/runner/folders/"+s.projectID(t, st, "OPS"), nil, 200, nil)
		if n, err := st.In(siteWorkspaceID(t, st)).Count(t.Context(), "runner_folders", store.Eq("runner_id", desk.Runner.ID)); err != nil || n != 0 {
			t.Fatalf("the computer keeps %d folders (%v)", n, err)
		}
	})
}

// TestRemovingAMemberRemovesTheirComputers: a member removed loses their
// computers in the same change: their folders and accounts go, and the
// machine is free for a computer of someone else. An account disabled
// keeps its computers, whose tokens end.
func TestRemovingAMemberRemovesTheirComputers(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Game"})
		bea, beaID := s.invitedPerson(t)
		var desk madeComputer
		s.call(t, bea, "", "POST", w+"/runners", M{"name": "Desk"}, 201, &desk)
		s.call(t, nil, desk.Token, "PUT", w+"/runner", registration("0123456789abcdef"), 200, nil)
		s.call(t, nil, desk.Token, "PUT", w+"/runner/folders/SVA", M{"label": "~/game", "mode": "in_place"}, 200, nil)

		s.call(t, s.owner, "", "PATCH", "/api/v1/admin/users/"+beaID, M{"disabled": true}, 200, nil)
		if got := s.computers(t, s.owner, ""); got["Desk"].ID != desk.Runner.ID {
			t.Fatalf("with Bea's account disabled the computers are %v", got)
		}
		s.call(t, nil, desk.Token, "PUT", w+"/runner", registration("0123456789abcdef"), 401, nil)
		s.call(t, s.owner, "", "PATCH", "/api/v1/admin/users/"+beaID, M{"disabled": false}, 200, nil)

		s.change(t, s.owner, "", "member.remove", M{"id": beaID})
		if got := s.computers(t, s.owner, ""); len(got) != 0 {
			t.Fatalf("with Bea removed the computers are %v", got)
		}
		db := st.In(siteWorkspaceID(t, st))
		for _, table := range []string{"runner_folders", "accounts"} {
			if n, err := db.Count(t.Context(), table); err != nil || n != 0 {
				t.Errorf("%s holds %d rows (%v) once Bea was removed", table, n, err)
			}
		}
		var laptop madeComputer
		s.call(t, s.owner, "", "POST", w+"/runners", M{"name": "Laptop"}, 201, &laptop)
		s.call(t, nil, laptop.Token, "PUT", w+"/runner", registration("0123456789abcdef"), 200, nil)
	})
}

// projectID is the id of the project with key.
func (s *site) projectID(t *testing.T, st store.Store, key string) string {
	t.Helper()
	var p core.Project
	if err := st.In(siteWorkspaceID(t, st)).Get(t.Context(), &p, store.Eq("key", key)); err != nil {
		t.Fatal(err)
	}
	return p.ID
}
