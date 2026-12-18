package sqlstore

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

// TestAPageOfAnyTitleLength: a page whose title is long and of no pattern
// (a pasted key, a log line) is stored and found by it, on Postgres too,
// where the index of titles must take it.
func TestAPageOfAnyTitleLength(t *testing.T) {
	eachDB(t, func(t *testing.T, s *Store) {
		ctx := context.Background()
		ws, me := id.New(), id.New()
		if err := s.Insert(ctx, core.Workspace{ID: ws, Slug: "w" + ws[len(ws)-8:], Name: "W", CreatedAt: 1, UpdatedAt: 1}); err != nil {
			t.Fatal(err)
		}
		if err := s.Insert(ctx, core.User{ID: me, Kind: "person", Name: "Me", Email: me + "@example.com", CreatedAt: 1, UpdatedAt: 1}); err != nil {
			t.Fatal(err)
		}
		raw := make([]byte, 10_000)
		if _, err := rand.Read(raw); err != nil {
			t.Fatal(err)
		}
		title := base64.StdEncoding.EncodeToString(raw)
		page := id.New()
		th := core.Thread{ID: core.ThreadID(id.New()), WorkspaceID: ws, Kind: core.ThreadDoc, CreatedAt: 1}
		if err := s.Insert(ctx, th); err != nil {
			t.Fatal(err)
		}
		if err := s.Insert(ctx, core.Doc{ID: page, WorkspaceID: ws, ThreadID: th.ID, Kind: "page", Title: title, Rank: "a", CreatedBy: me, CreatedAt: 1, UpdatedAt: 1}); err != nil {
			t.Fatal(err)
		}
		var found []core.Doc
		if err := s.In(ws).List(ctx, &found, store.Where(store.InAnyCase("title", []string{title}))); err != nil || len(found) != 1 {
			t.Fatalf("found %d, %v", len(found), err)
		}
	})
}
