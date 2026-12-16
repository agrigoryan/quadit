package server_test

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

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
