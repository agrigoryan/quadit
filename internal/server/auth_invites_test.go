package server_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestAnInvitationIsAllowedAsAddingTheMemberWouldBe: inviting someone is
// adding a member, and is allowed exactly as member.add is. A credential or
// a membership that may only read invites nobody; an agent that must ask
// before adding people asks before inviting them; and an invitation made
// with a credential limited to some projects admits the new member to
// those projects only, never as an owner. An approval is spent only on an
// invitation made.
func TestAnInvitationIsAllowedAsAddingTheMemberWouldBe(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, plain store.Store) {
		st := newFaultyStore(plain)
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Boss design"})
		s.change(t, s.owner, "", "task.create", M{"project": "OPS", "title": "Rotate the keys"})
		admin := func(t *testing.T, handle string, scope M) string {
			t.Helper()
			s.change(t, s.owner, "", "agent.create", M{"program": "claude", "name": handle, "handle": handle, "role": "admin", "scope": scope})
			var out struct{ Token string }
			s.call(t, s.owner, "", "POST", w+"/tokens", M{"user": "@" + handle}, 201, &out)
			return out.Token
		}
		invites := "/api/v1/w/-/invites"

		t.Run("not with a read-only credential", func(t *testing.T) {
			var ro struct{ Token string }
			s.call(t, s.owner, "", "POST", w+"/tokens", M{"user": "me", "read_only": true}, 201, &ro)
			s.call(t, nil, ro.Token, "POST", invites, M{"email": "ro@example.com"}, 403, nil)
		})
		t.Run("not with a read-only membership", func(t *testing.T) {
			reader := admin(t, "reader", M{"read_only": true, "needs_approval": []string{}})
			s.call(t, nil, reader, "POST", invites, M{"email": "reader@example.com"}, 403, nil)
		})
		t.Run("with an approval when adding people needs one", func(t *testing.T) {
			asker := admin(t, "asker", nil) // a new agent asks before adding people
			if out := s.call(t, nil, asker, "POST", invites, M{"email": "new@example.com"}, 403, nil); !strings.Contains(out, "needs_approval") {
				t.Fatalf("an invitation went out without the approval adding a member needs: %s", out)
			}
			ask := s.change(t, nil, asker, "decision.open", M{"task": "SVA-1", "kind": "approval", "action": "member.add", "ask": "@aram",
				"args": M{"user": "new@example.com", "role": "member"}, "question": "Invite new@example.com?"})["ref"].(string)
			s.change(t, s.owner, "", "decision.pick", M{"id": ask, "outcome": "approved"})
			s.call(t, nil, asker, "POST", invites, M{"email": "other@example.com", "approval": ask}, 403, nil)
			s.call(t, nil, asker, "POST", invites, M{"email": "new@example.com", "approval": ask}, 201, nil)
			s.call(t, nil, asker, "POST", invites, M{"email": "new@example.com", "approval": ask}, 403, nil) // an approval is used once
		})
		t.Run("an approval outlives an invitation that could not be made", func(t *testing.T) {
			asker := admin(t, "retrier", nil)
			ask := s.change(t, nil, asker, "decision.open", M{"task": "SVA-1", "kind": "approval", "action": "member.add", "ask": "@aram",
				"args": M{"user": "late@example.com", "role": "member"}, "question": "Invite late@example.com?"})["ref"].(string)
			s.change(t, s.owner, "", "decision.pick", M{"id": ask, "outcome": "approved"})
			fired := st.faults.arm(fault{op: "insert", table: "invites", times: 1})
			s.call(t, nil, asker, "POST", invites, M{"email": "late@example.com", "approval": ask}, 500, nil)
			if fired() != 1 {
				t.Fatalf("the fault fired %d times", fired())
			}
			s.call(t, nil, asker, "POST", invites, M{"email": "late@example.com", "approval": ask}, 201, nil)
		})
		t.Run("limited to the projects of the credential", func(t *testing.T) {
			var limited struct{ Token string }
			s.call(t, s.owner, "", "POST", w+"/tokens", M{"user": "me", "projects": []string{"SVA"}}, 201, &limited)
			s.call(t, nil, limited.Token, "POST", invites, M{"role": "owner"}, 403, nil)
			var inv struct{ Link string }
			s.call(t, nil, limited.Token, "POST", invites, M{"role": "admin"}, 201, &inv)
			token := inv.Link[strings.LastIndex(inv.Link, "/")+1:]
			b := browser()
			s.call(t, b, "", "POST", "/api/v1/auth/invite/"+token, M{"name": "Cy", "email": "cy@example.com", "password": "another-long-password"}, 200, nil)
			s.call(t, b, "", "GET", w+"/tasks/SVA-1", nil, 200, nil)
			s.call(t, b, "", "GET", w+"/tasks/OPS-1", nil, 404, nil)
		})
	})
}

// TestAnInvitationIsTriedAsANewAccountOnlyAFewTimesAnHour: an invitation
// link cannot be used to have the server hash passwords without end; it is
// tried as a new account its uses and ten more times an hour, from any
// address, and then refused before hashing. Many invitations accepted
// from one address are not held back.
func TestAnInvitationIsTriedAsANewAccountOnlyAFewTimesAnHour(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.invitedPerson(t) // bea@example.com
		var inv struct{ Link string }
		s.call(t, s.owner, "", "POST", w+"/invites", M{}, 201, &inv)
		token := inv.Link[strings.LastIndex(inv.Link, "/")+1:]
		body := M{"name": "Bea", "email": "bea@example.com", "password": "another-long-password"}
		for range 11 { // its one use, and ten more
			s.call(t, browser(), "", "POST", "/api/v1/auth/invite/"+token, body, 409, nil)
		}
		s.call(t, browser(), "", "POST", "/api/v1/auth/invite/"+token, body, 429, nil)
		for i := range 12 {
			var other struct{ Link string }
			s.call(t, s.owner, "", "POST", w+"/invites", M{}, 201, &other)
			s.call(t, browser(), "", "POST", "/api/v1/auth/invite/"+other.Link[strings.LastIndex(other.Link, "/")+1:],
				M{"name": "Member", "email": fmt.Sprintf("member-%d@example.com", i), "password": "another-long-password"}, 200, nil)
		}
	})
}

// TestAnInvitationRefusedMakesNoAccountAndSpendsNoUse: a link whose
// maker may no longer invite, or that admits nobody when it is used, or
// that meets a database that fails, makes no account and leaves its use
// for another try; a database that fails is not a link already used.
func TestAnInvitationRefusedMakesNoAccountAndSpendsNoUse(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, plain store.Store) {
		ctx := context.Background()
		st := newFaultyStore(plain)
		s := newSite(t, st)
		invite := func(t *testing.T, as *http.Client) (token string, inv core.Invite) {
			t.Helper()
			var out struct {
				Link   string
				Invite core.Invite
			}
			s.call(t, as, "", "POST", w+"/invites", M{"role": "member"}, 201, &out)
			return out.Link[strings.LastIndex(out.Link, "/")+1:], out.Invite
		}
		accept := func(t *testing.T, token, name string, want int) string {
			t.Helper()
			return s.call(t, browser(), "", "POST", "/api/v1/auth/invite/"+token,
				M{"name": name, "email": strings.ToLower(name) + "@example.com", "password": "another-long-password"}, want, nil)
		}
		noAccount := func(t *testing.T, name string) {
			t.Helper()
			var u core.User
			if there, err := store.Find(ctx, plain, &u, store.Eq("email", strings.ToLower(name)+"@example.com")); err != nil || there {
				t.Fatalf("an account was made for %s (%v)", name, err)
			}
		}
		usesOf := func(t *testing.T, inv core.Invite) int {
			t.Helper()
			var now core.Invite
			if err := plain.Get(ctx, &now, store.Eq("id", inv.ID)); err != nil {
				t.Fatal(err)
			}
			return now.Uses
		}

		t.Run("when its maker may no longer invite", func(t *testing.T) {
			token, _ := invite(t, s.owner)
			bea := browser()
			s.call(t, bea, "", "POST", "/api/v1/auth/invite/"+token, M{"name": "Bea", "email": "bea@example.com", "password": "another-long-password"}, 200, nil)
			s.change(t, s.owner, "", "member.update", M{"id": "@bea", "role": "admin"})
			stale, _ := invite(t, bea)
			s.change(t, s.owner, "", "member.remove", M{"id": "@bea"})
			accept(t, stale, "Cy", 404)
			noAccount(t, "Cy")
		})
		t.Run("when its maker reaches less now, or only reads", func(t *testing.T) {
			s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
			s.change(t, s.owner, "", "project.create", M{"key": "OPS", "name": "Operations"})
			token, _ := invite(t, s.owner)
			ida := browser()
			s.call(t, ida, "", "POST", "/api/v1/auth/invite/"+token, M{"name": "Ida", "email": "ida@example.com", "password": "another-long-password"}, 200, nil)
			s.change(t, s.owner, "", "member.update", M{"id": "@ida", "role": "admin"})
			for i, narrower := range []M{{"projects": []string{"SVA"}}, {"read_only": true}} {
				s.change(t, s.owner, "", "member.update", M{"id": "@ida", "scope": nil})
				wide, _ := invite(t, ida)
				s.change(t, s.owner, "", "member.update", M{"id": "@ida", "scope": narrower})
				name := []string{"Jo", "Kit"}[i]
				accept(t, wide, name, 404)
				noAccount(t, name)
			}
		})
		t.Run("when it admits nobody", func(t *testing.T) {
			s.change(t, s.owner, "", "project.create", M{"key": "ZZ", "name": "Gone soon"})
			var p core.Project
			if err := plain.Get(ctx, &p, store.Eq("key", "ZZ")); err != nil {
				t.Fatal(err)
			}
			token, inv := invite(t, s.owner)
			if _, err := plain.Update(ctx, "invites", map[string]any{"scope": &core.Scope{Projects: []string{p.ID}}}, store.Eq("id", inv.ID)); err != nil {
				t.Fatal(err)
			}
			s.change(t, s.owner, "", "project.delete", M{"id": "ZZ"})
			if out := accept(t, token, "Dee", 404); !strings.Contains(out, "does not exist") {
				t.Fatalf("refused as a used link: %s", out)
			}
			noAccount(t, "Dee")
			if n := usesOf(t, inv); n != 0 {
				t.Fatalf("the link was spent: %d uses", n)
			}
		})
		t.Run("when the database fails", func(t *testing.T) {
			token, inv := invite(t, s.owner)
			st.faults.set("incr invites")
			out := accept(t, token, "Eve", 500)
			st.faults.clear()
			if strings.Contains(out, "already used") {
				t.Fatalf("a failing database was answered as a used link: %s", out)
			}
			noAccount(t, "Eve")
			accept(t, token, "Eve", 200)
			if n := usesOf(t, inv); n != 1 {
				t.Fatalf("the link has %d uses, want 1", n)
			}
		})
		t.Run("when its session cannot be stored", func(t *testing.T) {
			token, inv := invite(t, s.owner)
			st.faults.set("insert sessions")
			accept(t, token, "Fay", 500)
			st.faults.clear()
			noAccount(t, "Fay")
			if n := usesOf(t, inv); n != 0 {
				t.Fatalf("the link was spent: %d uses", n)
			}
			accept(t, token, "Fay", 200)
		})
		// While it is accepted, after its first checks: the link is revoked,
		// or its maker removed.
		meanwhile := func(t *testing.T, as *http.Client, change func(inv core.Invite)) {
			t.Helper()
			token, inv := invite(t, as)
			release := make(chan struct{})
			held := st.faults.arm(fault{op: "get", table: "members", times: 1, hold: release,
				match: func(_ map[string]any, where []store.Cond) bool { return whereHas(where, "user_id", inv.CreatedBy) }})
			answered := make(chan int, 1)
			go func() {
				resp, err := browser().Post(s.url+"/api/v1/auth/invite/"+token, "application/json",
					strings.NewReader(`{"name": "Gus", "email": "gus@example.com", "password": "another-long-password"}`))
				if err != nil {
					answered <- 0
					return
				}
				resp.Body.Close()
				answered <- resp.StatusCode
			}()
			eventually(t, "the acceptance to be under way", func() bool { return held() == 1 })
			change(inv)
			close(release)
			if code := <-answered; code != http.StatusNotFound {
				t.Fatalf("the acceptance was answered %d, want 404", code)
			}
			noAccount(t, "Gus")
			if n := usesOf(t, inv); n != 0 {
				t.Fatalf("the link was spent: %d uses", n)
			}
		}
		t.Run("when it is revoked meanwhile", func(t *testing.T) {
			meanwhile(t, s.owner, func(inv core.Invite) {
				if _, err := plain.Update(ctx, "invites", map[string]any{"revoked_at": time.Now().UnixMilli()}, store.Eq("id", inv.ID)); err != nil {
					t.Fatal(err)
				}
			})
		})
		t.Run("when its maker is removed meanwhile", func(t *testing.T) {
			token, _ := invite(t, s.owner)
			hal := browser()
			s.call(t, hal, "", "POST", "/api/v1/auth/invite/"+token, M{"name": "Hal", "email": "hal@example.com", "password": "another-long-password"}, 200, nil)
			s.change(t, s.owner, "", "member.update", M{"id": "@hal", "role": "admin"})
			meanwhile(t, hal, func(core.Invite) { s.change(t, s.owner, "", "member.remove", M{"id": "@hal"}) })
		})
	})
}
