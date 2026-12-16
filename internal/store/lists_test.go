package store_test

import (
	"context"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestAListOfIdsLongerThanAStatementTakes: a read and a write by a list of
// ids longer than one statement may carry (SQLite takes 32,766 values),
// with each id many times over, are made in chunks of distinct ids: every
// row is read once and written once.
func TestAListOfIdsLongerThanAStatementTakes(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ctx := context.Background()
		ws := core.Workspace{ID: id.New(), Slug: "lists", Name: "Lists", CreatedAt: 1, UpdatedAt: 1}
		if err := st.Insert(ctx, ws); err != nil {
			t.Fatal(err)
		}
		db := st.In(ws.ID)
		var kept []string
		if err := st.Write(ctx, ws.ID, func(tx store.Tx) error {
			for i := range 3 {
				l := core.Label{ID: id.New(), WorkspaceID: ws.ID, Name: "label " + string(rune('a'+i)), Color: "#000000", CreatedAt: 1}
				if err := tx.Insert(ctx, l); err != nil {
					return err
				}
				kept = append(kept, l.ID)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		var ids []string
		for i := range 40_000 {
			if i%10_000 == 0 {
				ids = append(ids, kept...)
			}
			ids = append(ids, id.New())
		}
		got, err := store.ListIn[core.Label](ctx, db, "id", ids)
		if err != nil || len(got) != 3 {
			t.Fatalf("read by a long list: %d rows, %v", len(got), err)
		}
		n, err := store.UpdateIn(ctx, db, "labels", map[string]any{"color": "#ffffff"}, "id", ids)
		if err != nil || n != 3 {
			t.Fatalf("written by a long list: %d rows, %v", n, err)
		}
	})
}
