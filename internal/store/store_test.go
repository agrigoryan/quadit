package store_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestOneOfThoseWhoReadARowDueClaimsIt: of several servers that read the
// same last sync and each claim the pass, one gets it, whether the row was
// synced before or never; a later claim from what it now says gets it again.
func TestOneOfThoseWhoReadARowDueClaimsIt(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ctx := context.Background()
		ws := core.Workspace{ID: id.New(), Slug: "games", Name: "Games", CreatedAt: 1, UpdatedAt: 1}
		owner := core.User{ID: id.New(), Kind: core.KindPerson, Name: "Aram", CreatedAt: 1, UpdatedAt: 1}
		for _, row := range []any{ws, owner} {
			if err := st.Insert(ctx, row); err != nil {
				t.Fatal(err)
			}
		}
		db := st.In(ws.ID)
		for _, was := range []int64{0, 1000} {
			in := core.Integration{ID: id.New(), Kind: "github", Active: true, LastSyncAt: was, CreatedBy: owner.ID, CreatedAt: 1}
			if err := db.Insert(ctx, in); err != nil {
				t.Fatal(err)
			}
			var won atomic.Int32
			var servers sync.WaitGroup
			for server := range 8 {
				servers.Go(func() {
					claimed, err := store.Claim(ctx, db, "integrations", in.ID, "last_sync_at", was, 2000+int64(server))
					if err != nil {
						t.Error(err)
					}
					if claimed {
						won.Add(1)
					}
				})
			}
			servers.Wait()
			if won.Load() != 1 {
				t.Fatalf("from %d, %d servers claimed the pass", was, won.Load())
			}
			var now core.Integration
			if err := db.Get(ctx, &now, store.Eq("id", in.ID)); err != nil {
				t.Fatal(err)
			}
			if claimed, err := store.Claim(ctx, db, "integrations", in.ID, "last_sync_at", now.LastSyncAt, 3000); err != nil || !claimed {
				t.Fatalf("the next pass was not claimed: %v", err)
			}
		}
	})
}
