package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/agrigoryan/quadit/internal/testdb"
)

// refusalOf is a refusal's code and reason.
const computerGone = "computer_gone"

type refusalOf struct {
	Error struct{ Code, Reason string }
}

// TestAComputerThatNoLongerStandsIsToldSo: every refusal of a computer's
// own route that comes of the computer's own standing carries the reason
// computer_gone, whatever its status: its token replaced or revoked, the
// computer removed, its owner removed, suspended or disabled. Refusals of
// what it asked (a folder its owner may not write in, a lost claim) carry
// none.
func TestAComputerThatNoLongerStandsIsToldSo(t *testing.T) {
	t.Parallel()
	s := newSite(t, testdb.SQLite(t))
	s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
	s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})

	gone := func(t *testing.T, token, method, path string, body any, status int) {
		t.Helper()
		var out refusalOf
		s.call(t, nil, token, method, path, body, status, &out)
		if out.Error.Reason != computerGone {
			t.Errorf("%s %s answered %d with reason %q, want %q", method, path, status, out.Error.Reason, computerGone)
		}
	}
	notGone := func(t *testing.T, token, method, path string, body any, status int) {
		t.Helper()
		var out refusalOf
		s.call(t, nil, token, method, path, body, status, &out)
		if out.Error.Reason == computerGone {
			t.Errorf("%s %s says the computer is gone: it is not", method, path)
		}
	}
	made := func(hc *http.Client, name string) madeComputer {
		var m madeComputer
		s.call(t, hc, "", "POST", w+"/runners", M{"name": name}, 201, &m)
		s.call(t, nil, m.Token, "PUT", w+"/runner", registration("00000000000000"+name[len(name)-2:]), 200, nil)
		return m
	}

	t.Run("token replaced", func(t *testing.T) {
		m := made(s.owner, "Laptop 01")
		s.call(t, s.owner, "", "POST", w+"/runners/"+m.Runner.ID+"/token", nil, 201, nil)
		gone(t, m.Token, "PUT", w+"/runner", registration("0000000000000001"), 401)
		gone(t, m.Token, "POST", w+"/runner/claim", nil, 401)
	})
	t.Run("computer removed", func(t *testing.T) {
		m := made(s.owner, "Laptop 02")
		s.call(t, s.owner, "", "DELETE", w+"/runners/"+m.Runner.ID, nil, 200, nil)
		gone(t, m.Token, "POST", w+"/runner/claim", nil, 401)
	})

	bea, beaID := s.invitedPerson(t)
	beas := made(bea, "Bea's 03")
	t.Run("not the computer's standing", func(t *testing.T) {
		notGone(t, beas.Token, "PUT", w+"/runner/folders/NOPE", M{"label": "~/x", "mode": "in_place"}, 404)
		s.change(t, s.owner, "", "member.update", M{"id": "@bea", "scope": M{"read_only": true}})
		notGone(t, beas.Token, "PUT", w+"/runner/folders/SVA", M{"label": "~/sva", "mode": "in_place"}, 403)
		s.change(t, s.owner, "", "member.update", M{"id": "@bea", "scope": nil})
		var lost refusalOf
		status, body := s.send(t, nil, beas.Token, "POST", w+"/runner/runs/nope/renew")
		_ = json.Unmarshal([]byte(body), &lost)
		if status == 200 || lost.Error.Reason == computerGone {
			t.Errorf("a renew of no run answered %d: %s", status, body)
		}
	})
	t.Run("owner suspended", func(t *testing.T) {
		s.change(t, s.owner, "", "member.update", M{"id": "@bea", "suspended": true})
		gone(t, beas.Token, "POST", w+"/runner/claim", nil, 403)
		s.change(t, s.owner, "", "member.update", M{"id": "@bea", "suspended": false})
		s.call(t, nil, beas.Token, "POST", w+"/runner/claim", nil, 200, nil)
	})
	t.Run("owner removed", func(t *testing.T) {
		// Removing a person revokes their computers' tokens.
		s.change(t, s.owner, "", "member.remove", M{"id": "@bea"})
		gone(t, beas.Token, "POST", w+"/runner/claim", nil, 401)
		gone(t, beas.Token, "PUT", w+"/runner", registration("0000000000000003"), 401)
	})
	t.Run("owner disabled", func(t *testing.T) {
		// Disabling an account revokes its tokens too.
		s.change(t, s.owner, "", "member.add", M{"user": beaID})
		again := made(bea, "Bea's 04")
		s.call(t, s.owner, "", "PATCH", "/api/v1/admin/users/"+beaID, M{"disabled": true}, 200, nil)
		gone(t, again.Token, "POST", w+"/runner/claim", nil, 401)
	})
}
