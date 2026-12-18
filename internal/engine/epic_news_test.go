package engine_test

import (
	"context"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// epicNews is what a member's inbox holds about an epic itself, as
// "snippet" lines, oldest first.
func (w *world) epicNews(userID, epicID string) []core.Notification {
	w.t.Helper()
	var news []core.Notification
	for _, n := range w.inbox(userID) {
		if n.ThreadID == w.threadOf(epicID) {
			news = append(news, n)
		}
	}
	return news
}

// TestWatchersHearOfTheEpicItself: a watcher of an epic is told when its
// state, dates or lead change and when a milestone is added, removed or
// moved, in one item per change saying what; the one who made the change
// is not, nor is a member who does not watch it. Watching it still means
// hearing of its tasks.
func TestWatchersHearOfTheEpicItself(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		ann, bob := w.person("ann"), w.person("bob")
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		epic := w.do(w.owner.ID, "epic.create", M{"project": "SVA", "name": "Combat"}).Ref
		w.do(ann, "watch.set", M{"type": "epic", "subject": epic})
		last := func(t *testing.T) core.Notification {
			t.Helper()
			news := w.epicNews(ann, epic)
			if len(news) == 0 {
				t.Fatal("the watcher was told nothing")
			}
			return news[len(news)-1]
		}
		told := func(t *testing.T, entity, entityID, snippet string) {
			t.Helper()
			n := last(t)
			if n.Type != core.NoteEpicChanged || n.Title != "Combat" || n.EntityType != entity || n.EntityID != entityID || n.Snippet != snippet || n.ActorID != w.owner.ID || n.Addressed {
				t.Errorf("the watcher was told %+v, want %s %s: %q", n, entity, entityID, snippet)
			}
		}

		t.Run("state, dates and lead, in one item", func(t *testing.T) {
			w.do(w.owner.ID, "epic.update", M{"id": epic, "state": "active", "target_on": "2026-12-20", "lead": "@bob"})
			told(t, "epic", epic, "State: planned → active; Target: none → 2026-12-20; Lead: none → @bob")
		})
		t.Run("not what else changes", func(t *testing.T) {
			before := len(w.epicNews(ann, epic))
			w.do(w.owner.ID, "epic.update", M{"id": epic, "description": "swords", "color": "red", "priority": 2})
			if after := len(w.epicNews(ann, epic)); after != before {
				t.Errorf("a description, color and priority change told the watcher (%d items, was %d)", after, before)
			}
		})
		var milestone string
		t.Run("a milestone added, moved and removed", func(t *testing.T) {
			milestone = w.do(w.owner.ID, "milestone.create", M{"epic": epic, "name": "Beta", "target_on": "2026-12-10"}).Ref
			told(t, "milestone", milestone, "Milestone added: Beta (2026-12-10)")
			w.do(w.owner.ID, "milestone.update", M{"id": milestone, "target_on": "2026-12-12"})
			told(t, "milestone", milestone, "Milestone Beta: 2026-12-10 → 2026-12-12")
			w.do(w.owner.ID, "milestone.delete", M{"id": milestone})
			told(t, "milestone", milestone, "Milestone removed: Beta")
		})
		t.Run("not the one who made the change, nor one who does not watch", func(t *testing.T) {
			if news := w.epicNews(w.owner.ID, epic); len(news) != 0 {
				t.Errorf("the owner, who made every change and watches the epic, was told %+v", news)
			}
			if news := w.epicNews(bob, epic); len(news) != 0 {
				t.Errorf("bob, the lead, who does not watch, was told %+v", news)
			}
		})
		t.Run("the watcher's own change tells the others", func(t *testing.T) {
			w.do(ann, "epic.update", M{"id": epic, "start_on": "2026-12-01"})
			news := w.epicNews(w.owner.ID, epic)
			if len(news) != 1 || news[0].Snippet != "Start: none → 2026-12-01" || news[0].ActorID != ann {
				t.Errorf("the owner, who watches, was told %+v", news)
			}
		})
		t.Run("watching it is still watching its tasks", func(t *testing.T) {
			w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Explosion", "epic": epic})
			w.do(w.owner.ID, "message.create", M{"task": "SVA-1", "body": "Bigger."})
			found := false
			for _, n := range w.inbox(ann) {
				found = found || n.ThreadID == w.task("SVA-1").ThreadID
			}
			if !found {
				t.Error("the watcher of the epic was not told of a comment on its task")
			}
		})
	})
}

// TestAnEpicHasAPriority: an epic takes a priority as a task does, by
// number or name, keeps it, and refuses one out of range.
func TestAnEpicHasAPriority(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		priority := func(id string) int {
			t.Helper()
			var e core.Epic
			if err := w.db().Get(context.Background(), &e, store.Eq("id", id)); err != nil {
				t.Fatal(err)
			}
			return e.Priority
		}
		plain := w.do(w.owner.ID, "epic.create", M{"project": "SVA", "name": "Plain"}).Ref
		if p := priority(plain); p != 0 {
			t.Errorf("an epic made without one has priority %d", p)
		}
		urgent := w.do(w.owner.ID, "epic.create", M{"project": "SVA", "name": "Urgent", "priority": 1}).Ref
		if p := priority(urgent); p != 1 {
			t.Errorf("priority %d, want 1", p)
		}
		w.do(w.owner.ID, "epic.update", M{"id": urgent, "priority": "low"})
		if p := priority(urgent); p != 4 {
			t.Errorf("priority %d after low, want 4", p)
		}
		w.refused(engine.CodeInvalid, w.owner.ID, "epic.create", M{"project": "SVA", "name": "Bad", "priority": 5})
		w.refused(engine.CodeInvalid, w.owner.ID, "epic.update", M{"id": urgent, "priority": -1})
		w.refused(engine.CodeInvalid, w.owner.ID, "epic.update", M{"id": urgent, "priority": "soonish"})
	})
}
