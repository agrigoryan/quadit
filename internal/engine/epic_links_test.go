package engine_test

import (
	"context"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestAnEpicsResources: link.set takes an epic instead of a task, for a
// url or a page: setting the same one again updates it, a page linked so
// is named by the epic, its events are the epic's, and link.remove takes
// it away. Code links are a task's alone.
func TestAnEpicsResources(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		ctx := context.Background()
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Explosion"})
		epic := w.do(w.owner.ID, "epic.create", M{"project": "SVA", "name": "Combat"}).Ref
		page := w.do(w.owner.ID, "doc.create", M{"title": "Combat design"}).Ref
		links := func() []core.TaskLink {
			t.Helper()
			var ls []core.TaskLink
			if err := w.db().List(ctx, &ls, store.Q{Where: []store.Cond{store.Eq("epic_id", epic), store.Live}, Order: "created_at"}); err != nil {
				t.Fatal(err)
			}
			return ls
		}

		var spec string
		t.Run("a url and a page", func(t *testing.T) {
			res := w.do(w.owner.ID, "link.set", M{"epic": "Combat", "kind": "url", "url": "https://example.com/spec", "title": "Spec"})
			spec = res.Ref
			for _, ev := range res.Events {
				if ev.Type == "link.created" && (ev.ScopeType != "epic" || ev.ScopeID != epic) {
					t.Errorf("link.created is in %s %s", ev.ScopeType, ev.ScopeID)
				}
			}
			w.do(w.owner.ID, "link.set", M{"epic": epic, "kind": "doc", "ref": page})
			ls := links()
			if len(ls) != 2 || ls[0].URL != "https://example.com/spec" || ls[0].TaskID != "" || ls[1].Ref != page {
				t.Fatalf("the epic's links are %+v", ls)
			}
			var refs []core.Ref
			if err := w.db().List(ctx, &refs, store.Where(store.Eq("to_id", page))); err != nil {
				t.Fatal(err)
			}
			if len(refs) != 1 || refs[0].FromScopeType != "epic" || refs[0].FromScopeID != epic {
				t.Errorf("the page is named by %+v", refs)
			}
		})
		t.Run("the same url again updates it", func(t *testing.T) {
			if again := w.do(w.owner.ID, "link.set", M{"epic": epic, "kind": "url", "url": "https://example.com/spec", "title": "The spec"}).Ref; again != spec {
				t.Errorf("a second link %s was made", again)
			}
			if ls := links(); len(ls) != 2 || ls[0].Title != "The spec" {
				t.Errorf("the epic's links are %+v", ls)
			}
		})
		t.Run("removed", func(t *testing.T) {
			res := w.do(w.owner.ID, "link.remove", M{"id": spec})
			if ev := res.Events[0]; ev.ScopeType != "epic" || ev.ScopeID != epic {
				t.Errorf("link.deleted is in %s %s", ev.ScopeType, ev.ScopeID)
			}
			if ls := links(); len(ls) != 1 {
				t.Errorf("the epic's links are %+v", ls)
			}
		})
		t.Run("what an epic does not take", func(t *testing.T) {
			w.refused(engine.CodeInvalid, w.owner.ID, "link.set", M{"epic": epic, "kind": "pr", "repo": "a/b", "ref": "7"})
			w.refused(engine.CodeInvalid, w.owner.ID, "link.set", M{"epic": epic, "task": "SVA-1", "kind": "url", "url": "https://example.com"})
			w.refused(engine.CodeInvalid, w.owner.ID, "link.set", M{"kind": "url", "url": "https://example.com"})
		})
	})
}
