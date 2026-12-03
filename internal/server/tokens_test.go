package server_test

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestThePersonResponsibleForAnAgentMayMakeItsTokens: who may let a client
// work as an agent by OAuth (the person who answers for it, or an admin)
// may also make it a token, so the desktop app can connect a harness for a
// person who does not run the workspace. Another person's agent, or a
// person, stays theirs.
func TestThePersonResponsibleForAnAgentMayMakeItsTokens(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		bea, beaID := s.invitedPerson(t)
		s.change(t, s.owner, "", "agent.create", M{"name": "Bea's helper", "handle": "beas-helper", "responsible": beaID})
		s.change(t, s.owner, "", "agent.create", M{"name": "Owner's helper", "handle": "owners-helper"})

		t.Run("for an agent they answer for", func(t *testing.T) {
			var made struct{ Token string }
			s.call(t, bea, "", "POST", w+"/tokens", M{"user": "@beas-helper", "name": "Claude Code"}, 201, &made)
			var me struct{ Handle string }
			s.call(t, nil, made.Token, "GET", w+"/me", nil, 200, &me)
			if me.Handle != "@beas-helper" {
				t.Fatalf("the token works as %s", me.Handle)
			}
		})
		t.Run("not for another person's agent", func(t *testing.T) {
			s.call(t, bea, "", "POST", w+"/tokens", M{"user": "@owners-helper"}, 403, nil)
		})
		t.Run("not for a person", func(t *testing.T) {
			var owner struct{ Handle string }
			s.call(t, s.owner, "", "GET", w+"/me", nil, 200, &owner)
			s.call(t, bea, "", "POST", w+"/tokens", M{"user": owner.Handle}, 403, nil)
		})
	})
}

// TestTheMakerOfAnAgentsTokenMayRevokeIt: a person who made a token for an
// agent they answer for sees it in their list of tokens and may revoke it,
// so the desktop app's Disconnect works for someone who does not run the
// workspace. A token someone else made for that agent stays the admins'.
func TestTheMakerOfAnAgentsTokenMayRevokeIt(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		bea, beaID := s.invitedPerson(t)
		s.change(t, s.owner, "", "agent.create", M{"name": "Bea's helper", "handle": "beas-helper", "responsible": beaID})
		var hers, owners struct {
			Token string
			Info  struct{ ID string }
		}
		s.call(t, bea, "", "POST", w+"/tokens", M{"user": "@beas-helper", "name": "Claude Code"}, 201, &hers)
		s.call(t, s.owner, "", "POST", w+"/tokens", M{"user": "@beas-helper", "name": "the owner's"}, 201, &owners)

		var listed struct{ Tokens []struct{ ID string } }
		s.call(t, bea, "", "GET", w+"/tokens", nil, 200, &listed)
		var ids []string
		for _, tk := range listed.Tokens {
			ids = append(ids, tk.ID)
		}
		if !slices.Contains(ids, hers.Info.ID) || slices.Contains(ids, owners.Info.ID) {
			t.Fatalf("Bea's list holds %v; want the token she made (%s) and not the owner's (%s)", ids, hers.Info.ID, owners.Info.ID)
		}
		s.call(t, bea, "", "DELETE", w+"/tokens/"+owners.Info.ID, nil, 403, nil)
		s.call(t, bea, "", "DELETE", w+"/tokens/"+hers.Info.ID, nil, 200, nil)
		s.call(t, nil, hers.Token, "GET", w+"/me", nil, 401, nil)
	})
}

// TestAHelperNamingAnotherPersonGetsNoTokenFromItsMaker: a helper made for
// a task before helpers had to answer to their maker, naming the owner,
// gets no token from the member who made it; one that answers to its maker
// does.
func TestAHelperNamingAnotherPersonGetsNoTokenFromItsMaker(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		s.change(t, s.owner, "", "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		s.change(t, s.owner, "", "task.create", M{"project": "SVA", "title": "Draw the boss"})
		bea, _ := s.invitedPerson(t)
		s.change(t, bea, "", "agent.create", M{"name": "Ink", "handle": "ink", "task": "SVA-1"})
		named, _ := s.change(t, bea, "", "agent.create", M{"name": "Pen", "handle": "pen", "task": "SVA-1"})["ref"].(string)
		if _, err := st.Update(context.Background(), "users", map[string]any{"responsible_id": s.ownerID(t)}, store.Eq("id", named)); err != nil {
			t.Fatal(err)
		}
		s.call(t, bea, "", "POST", w+"/tokens", M{"user": "@ink"}, 201, nil)
		s.call(t, bea, "", "POST", w+"/tokens", M{"user": "@pen"}, 403, nil)
	})
}

// TestARevokeIsAWrite: a read-only token revokes no token, not even its
// own member's; a token that may write does.
func TestARevokeIsAWrite(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		var full, readOnly struct {
			Token string
			Info  struct{ ID string }
		}
		s.call(t, s.owner, "", "POST", w+"/tokens", M{"user": "me", "name": "full"}, 201, &full)
		s.call(t, s.owner, "", "POST", w+"/tokens", M{"user": "me", "read_only": true}, 201, &readOnly)
		s.call(t, nil, readOnly.Token, "DELETE", w+"/tokens/"+full.Info.ID, nil, 403, nil)
		s.call(t, nil, full.Token, "GET", w+"/me", nil, 200, nil)
		s.call(t, nil, full.Token, "DELETE", w+"/tokens/"+readOnly.Info.ID, nil, 200, nil)
	})
}

// demoteFirst is a store whose next write, once armed, is preceded by
// demote: an admin demoted just as a token they asked for is stored.
type demoteFirst struct {
	store.Store
	armed  atomic.Bool
	demote func(ctx context.Context) error
}

func (d *demoteFirst) Write(ctx context.Context, workspaceID string, fn func(store.Tx) error) error {
	if d.armed.CompareAndSwap(true, false) {
		if err := d.demote(ctx); err != nil {
			return err
		}
	}
	return d.Store.Write(ctx, workspaceID, fn)
}

// TestATokenIsMadeOnlyWithAuthorityHeldWhenItIsStored: an admin who asks
// for a token for an agent they do not answer for, and is made a member
// just before it is stored, gets none: the authority is checked again in
// the write that stores it.
func TestATokenIsMadeOnlyWithAuthorityHeldWhenItIsStored(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ds := &demoteFirst{Store: st}
		s := newSite(t, ds)
		bea, beaID := s.invitedPerson(t)
		s.change(t, s.owner, "", "member.update", M{"id": "@bea", "role": "admin"})
		s.change(t, s.owner, "", "agent.create", M{"name": "Helper", "handle": "helper"})
		ds.demote = func(ctx context.Context) error {
			_, err := st.Update(ctx, "members", M{"role": "member"}, store.Eq("user_id", beaID))
			return err
		}
		ds.armed.Store(true)
		s.call(t, bea, "", "POST", w+"/tokens", M{"user": "@helper"}, 403, nil)
		if n, err := st.Count(t.Context(), "api_tokens", store.Eq("created_by", beaID)); err != nil || n != 0 {
			t.Fatalf("%d tokens were made by a demoted admin (%v)", n, err)
		}
	})
}
