package sqlstore

import (
	"context"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

// TestAPageSharedInOneWorkspaceOpensNoEventOfAnother: the private events of
// a page purged in one workspace stay hidden from a reader of a page with
// the same id, shared with them in another, whether the feed is read bound
// to a workspace or not.
func TestAPageSharedInOneWorkspaceOpensNoEventOfAnother(t *testing.T) {
	eachDB(t, func(t *testing.T, s *Store) {
		ctx := context.Background()
		must := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		owner, reader, page := id.New(), id.New(), id.New()
		must(s.Insert(ctx, core.User{ID: owner, Kind: "person", Name: "Owner", Email: owner + "@example.com", CreatedAt: 1, UpdatedAt: 1}))
		must(s.Insert(ctx, core.User{ID: reader, Kind: "person", Name: "Reader", Email: reader + "@example.com", CreatedAt: 1, UpdatedAt: 1}))
		var wss []string
		for range 2 {
			ws := id.New()
			must(s.Insert(ctx, core.Workspace{ID: ws, Slug: "w" + ws[len(ws)-8:], Name: "W", CreatedAt: 1, UpdatedAt: 1}))
			wss = append(wss, ws)
		}
		// In the first, the page was private and is gone; its events stay.
		must(s.Insert(ctx, core.Event{WorkspaceID: wss[0], Seq: 1, At: 1, ActorID: owner, ChangeID: id.New(), Type: "doc.updated",
			EntityType: "doc", EntityID: page, ScopeType: "doc", ScopeID: page, AudienceID: owner}))
		// In the second, a page with its id is shared with the reader.
		must(s.Insert(ctx, core.Doc{ID: page, WorkspaceID: wss[1], Kind: "page", Title: "Shared", OwnerID: owner, SharedWith: []string{reader},
			Rank: "a", CreatedBy: owner, CreatedAt: 1, UpdatedAt: 1}))

		all, err := s.Events(ctx, store.EventFilter{Viewer: reader})
		must(err)
		bound, err := s.In(wss[0]).Events(ctx, store.EventFilter{Viewer: reader})
		must(err)
		if len(all)+len(bound) != 0 {
			t.Fatalf("the reader sees the other workspace's private events: %d unbound, %d bound", len(all), len(bound))
		}
	})
}
