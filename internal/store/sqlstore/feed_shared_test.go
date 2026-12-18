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
		th := core.Thread{ID: core.ThreadID(id.New()), WorkspaceID: wss[1], Kind: core.ThreadDoc, CreatedAt: 1}
		must(s.Insert(ctx, th))
		must(s.Insert(ctx, core.Doc{ID: page, WorkspaceID: wss[1], ThreadID: th.ID, Kind: "page", Title: "Shared", OwnerID: owner, SharedWith: []string{reader},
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

// TestAPageMadeAgainWithAnOldIdOpensNoEventOfTheOldOne: a private page
// purged, and a page made later in the same workspace with its id and
// shared, opens to its readers its own events only, not the old page's.
func TestAPageMadeAgainWithAnOldIdOpensNoEventOfTheOldOne(t *testing.T) {
	eachDB(t, func(t *testing.T, s *Store) {
		ctx := context.Background()
		must := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		owner, reader, page, ws := id.New(), id.New(), id.New(), id.New()
		must(s.Insert(ctx, core.User{ID: owner, Kind: "person", Name: "Owner", Email: owner + "@example.com", CreatedAt: 1, UpdatedAt: 1}))
		must(s.Insert(ctx, core.User{ID: reader, Kind: "person", Name: "Reader", Email: reader + "@example.com", CreatedAt: 1, UpdatedAt: 1}))
		must(s.Insert(ctx, core.Workspace{ID: ws, Slug: "w" + ws[len(ws)-8:], Name: "W", CreatedAt: 1, UpdatedAt: 1}))
		for seq, audience := range map[int64]string{1: owner, 5: owner} {
			must(s.Insert(ctx, core.Event{WorkspaceID: ws, Seq: seq, At: 1, ActorID: owner, ChangeID: id.New(), Type: "doc.updated",
				EntityType: "doc", EntityID: page, ScopeType: "doc", ScopeID: page, AudienceID: audience}))
		}
		// The old page (seq 1) is gone; the new one is made at seq 5.
		th := core.Thread{ID: core.ThreadID(id.New()), WorkspaceID: ws, Kind: core.ThreadDoc, CreatedAt: 1}
		must(s.Insert(ctx, th))
		must(s.Insert(ctx, core.Doc{ID: page, WorkspaceID: ws, ThreadID: th.ID, Kind: "page", Title: "Shared", OwnerID: owner, SharedWith: []string{reader},
			Rank: "a", CreatedBy: owner, CreatedAt: 1, UpdatedAt: 1, CreatedSeq: 5}))
		for name, db := range map[string]store.DB{"unbound": s, "bound": s.In(ws)} {
			evs, err := db.Events(ctx, store.EventFilter{Viewer: reader})
			must(err)
			if len(evs) != 1 || evs[0].Seq != 5 {
				t.Fatalf("%s: the reader sees %d events; want only the new page's", name, len(evs))
			}
		}
	})
}

// TestAReaderOfNoChatReadsNoChatsEvents: the feed of one chat with no chat
// named (a run on a task) holds no chat's event, not even one whose chat
// has the id the store uses for nothing.
func TestAReaderOfNoChatReadsNoChatsEvents(t *testing.T) {
	eachDB(t, func(t *testing.T, s *Store) {
		ctx := context.Background()
		must := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		owner, ws, task := id.New(), id.New(), id.New()
		must(s.Insert(ctx, core.User{ID: owner, Kind: "person", Name: "Owner", Email: owner + "@example.com", CreatedAt: 1, UpdatedAt: 1}))
		must(s.Insert(ctx, core.Workspace{ID: ws, Slug: "w" + ws[len(ws)-8:], Name: "W", CreatedAt: 1, UpdatedAt: 1}))
		for seq, scope := range map[int64][2]string{1: {"chat", id.Nil}, 2: {"chat", id.New()}, 3: {"task", task}} {
			must(s.Insert(ctx, core.Event{WorkspaceID: ws, Seq: seq, At: 1, ActorID: owner, ChangeID: id.New(), Type: "message.created",
				EntityType: "message", EntityID: id.New(), ScopeType: scope[0], ScopeID: scope[1]}))
		}
		evs, err := s.In(ws).Events(ctx, store.EventFilter{OneChat: true})
		must(err)
		if len(evs) != 1 || evs[0].Seq != 3 {
			t.Fatalf("a reader of no chat reads %d events, want the task's alone", len(evs))
		}
	})
}
