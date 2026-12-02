package sqlstore_test

import (
	"context"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestSearch: a word in an entry's title counts for more than the same
// word in its body, on both databases; and text of any characters is a
// search, never an error.
func TestSearch(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ctx := context.Background()
		ws := core.Workspace{ID: id.New(), Slug: "games", Name: "Games", CreatedAt: 1, UpdatedAt: 1}
		if err := st.Insert(ctx, ws); err != nil {
			t.Fatal(err)
		}
		db := st.In(ws.ID)
		titled, bodied := id.New(), id.New()
		for _, d := range []store.SearchDoc{
			{Kind: "task", EntityID: bodied, ScopeType: "task", ScopeID: bodied, Title: "OPS-2 Weekly notes", Body: "billing call; billing numbers; billing follow-up"},
			{Kind: "task", EntityID: titled, ScopeType: "task", ScopeID: titled, Title: "OPS-1 Migrate billing database",
				Body: strings.Repeat("some unrelated words about other things here. ", 6)},
			{Kind: "task", EntityID: id.New(), ScopeType: "task", ScopeID: id.New(), Title: "Zoë’s café — “naïve” plan", Body: "notes"},
		} {
			if err := db.Index(ctx, d); err != nil {
				t.Fatal(err)
			}
		}

		t.Run("a title match comes first", func(t *testing.T) {
			hits, err := db.Search(ctx, store.SearchQuery{Text: "billing", Viewer: id.New()})
			if err != nil {
				t.Fatal(err)
			}
			if len(hits) != 2 || hits[0].EntityID != titled {
				t.Fatalf("hits %+v: want the title match first", hits)
			}
		})
		t.Run("any accents", func(t *testing.T) {
			for _, text := range []string{"cafe", "CAFÉ", "zoe naive"} {
				if hits, err := db.Search(ctx, store.SearchQuery{Text: text, Viewer: id.New()}); err != nil || len(hits) != 1 {
					t.Errorf("%q found %v, %v; want the café entry", text, hits, err)
				}
			}
		})
		t.Run("any characters", func(t *testing.T) {
			for _, text := range []string{"café — “naïve”", "zoë’s", "plan 🚀", "«café»", "it's & | ! :*"} {
				if _, err := db.Search(ctx, store.SearchQuery{Text: text, Viewer: id.New()}); err != nil {
					t.Errorf("%q: %v", text, err)
				}
			}
		})
	})
}
