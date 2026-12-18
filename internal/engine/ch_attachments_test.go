package engine_test

import (
	"context"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestWhoMayAttachAFile: a file is attached by whoever uploaded it, by an
// admin who sees every file (but not one on a page hidden from them), and,
// from a template, by whoever uses the template; a template holds only
// files its maker may attach.
func TestWhoMayAttachAFile(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ctx := context.Background()
		w := newWorld(t, st)
		alice, bob := w.person("alice"), w.person("bob")
		admin := w.do(w.owner.ID, "agent.create", M{"program": "claude", "name": "Importer", "handle": "importer", "role": "admin"}).Ref
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Boss design"})
		attachedOn := func(optionID string) int {
			t.Helper()
			n, err := w.db().Count(ctx, "attachments", store.Eq("option_id", optionID), store.Live)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}

		t.Run("a member may not attach another's upload", func(t *testing.T) {
			w.refused(engine.CodeNotFound, bob, "attachment.add", M{"task": "SVA-1", "file": w.uploaded(alice, "a.png", "image/png", 3)})
		})

		t.Run("an admin may attach another's upload, as a resumed import does", func(t *testing.T) {
			w.do(admin, "attachment.add", M{"task": "SVA-1", "file": w.uploaded(w.owner.ID, "export.png", "image/png", 3)})
		})

		t.Run("an admin may not attach a file on a page hidden from them", func(t *testing.T) {
			page := w.do(w.owner.ID, "doc.create", M{"title": "Salaries", "private": true}).Ref
			private := w.uploaded(w.owner.ID, "salaries.png", "image/png", 3)
			w.do(w.owner.ID, "attachment.add", M{"doc": page, "file": private})
			w.refused(engine.CodeNotFound, admin, "attachment.add", M{"task": "SVA-1", "file": private})
		})

		var review string
		t.Run("a template's files come with it, for whoever uses it", func(t *testing.T) {
			image := w.uploaded(alice, "reference.png", "image/png", 3)
			review = w.do(alice, "template.create", M{"project": "SVA", "name": "Review", "preset": M{"decision": M{
				"question": "Which look?", "options": []M{{"label": "This one", "attachments": []M{{"file": image}}}, {"label": "Another"}}}}}).Ref
			made := w.do(bob, "task.create", M{"project": "SVA", "title": "Boss look", "template": "Review"}).Ref
			var asked core.Decision
			if err := w.db().Get(ctx, &asked, store.Eq("thread_id", w.task(made).ThreadID)); err != nil {
				t.Fatal(err)
			}
			var options []core.Option
			if err := w.db().List(ctx, &options, store.Q{Where: []store.Cond{store.Eq("decision_id", asked.ID)}, Order: "rank"}); err != nil {
				t.Fatal(err)
			}
			if len(options) != 2 || attachedOn(options[0].ID) != 1 {
				t.Fatalf("the template's option came as %+v", options)
			}
		})

		t.Run("a template holds only files its maker may attach", func(t *testing.T) {
			theirs := w.uploaded(alice, "theirs.png", "image/png", 3)
			preset := M{"decision": M{"question": "Which?", "options": []M{{"label": "A", "attachments": []M{{"file": theirs}}}, {"label": "B"}}}}
			w.refused(engine.CodeNotFound, bob, "template.create", M{"project": "SVA", "name": "Borrowed", "preset": preset})
			mine := w.do(bob, "template.create", M{"project": "SVA", "name": "Own"}).Ref
			w.refused(engine.CodeNotFound, bob, "template.update", M{"id": mine, "preset": preset})
			// Changing a template leaves the files it already holds where they are.
			w.do(bob, "template.update", M{"id": review, "name": "Look review"})
		})
	})
}

// TestWhatATaskComesWithNeedsItsOwnApproval: an agent that must have
// link.set approved cannot set a link by making a task with it.
func TestWhatATaskComesWithNeedsItsOwnApproval(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		careful := w.do(w.owner.ID, "agent.create", M{"program": "claude", "name": "Careful", "handle": "careful", "scope": M{"needs_approval": []string{"link.set"}}}).Ref
		w.refused(engine.CodeNeedsApproval, careful, "task.create", M{"project": "SVA", "title": "Boss design", "links": []M{{"url": "https://example.com/boss"}}})
		if n, err := w.db().Count(context.Background(), "tasks", store.Eq("title", "Boss design")); err != nil || n != 0 {
			t.Fatalf("%d tasks were made (%v)", n, err)
		}
		w.do(careful, "task.create", M{"project": "SVA", "title": "Boss design"})
	})
}
