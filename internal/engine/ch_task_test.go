package engine_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestTaskCreateNamesTheFirstThingWrong pins the order task.create checks
// its arguments in: a request wrong in many ways is told about the first,
// and once that is put right, about the next.
func TestTaskCreateNamesTheFirstThingWrong(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		args := M{"project": "SVA", "parent": "SVA-99", "template": "nope", "title": " ", "priority": 9, "estimate": -1,
			"status": "nope", "assignee": "@nobody", "waiting_on": "@nobody", "due_on": "someday", "labels": []string{"nope"},
			"epic": "nope", "milestone": "nope", "cycle": "nope", "number": -1, "rank": "!"}
		// Each wrong argument, in the order it is reported, with what puts it right.
		order := []struct {
			field string
			fix   func()
		}{
			{"parent", func() { delete(args, "parent") }},
			{"template", func() { delete(args, "template") }},
			{"title", func() { args["title"] = "Jump" }},
			{"priority", func() { delete(args, "priority") }},
			{"estimate", func() { delete(args, "estimate") }},
			{"status", func() { delete(args, "status") }},
			{"assignee", func() { delete(args, "assignee") }},
			{"waiting_on", func() { delete(args, "waiting_on") }},
			{"due_on", func() { delete(args, "due_on") }},
			{"labels", func() { delete(args, "labels") }},
			{"epic", func() { delete(args, "epic") }},
			{"milestone", func() { delete(args, "milestone") }},
			{"cycle", func() { delete(args, "cycle") }},
			{"number", func() { delete(args, "number") }},
			{"rank", func() { delete(args, "rank") }},
		}
		for _, want := range order {
			_, err := w.try(w.owner.ID, "task.create", args)
			var ee *engine.Error
			if !errors.As(err, &ee) || ee.Field != want.field {
				t.Fatalf("want the refusal to name %q first, got %v (%+v)", want.field, err, ee)
			}
			want.fix()
		}
		w.do(w.owner.ID, "task.create", args)
	})
}

// TestATakenNumberAndAnIDInUseSayWhichTheyAre: two refusals with the code
// conflict give a reason a caller can act on without reading the message.
func TestATakenNumberAndAnIDInUseSayWhichTheyAre(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		made := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Boss design", "number": 3}).Ref
		if e := w.refused(engine.CodeConflict, w.owner.ID, "task.create", M{"project": "SVA", "title": "Boss art", "number": 3}); e.Reason != engine.ReasonNumberTaken {
			t.Fatalf("a number taken gives the reason %q, want %q", e.Reason, engine.ReasonNumberTaken)
		}
		if e := w.refused(engine.CodeConflict, w.owner.ID, "task.create", M{"id": made, "project": "SVA", "title": "Boss art"}); e.Reason != engine.ReasonInUse {
			t.Fatalf("an id in use gives the reason %q, want %q", e.Reason, engine.ReasonInUse)
		}
	})
}

// TestATaskIsMadeWithItsFilesAndLinks: task.create attaches the files and
// sets the links it is given in the same change, so a task never exists
// without them, and a create refused for one of them leaves nothing behind.
func TestATaskIsMadeWithItsFilesAndLinks(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ctx := context.Background()
		w := newWorld(t, st)
		bob := w.person("bob")
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		sketch := w.uploaded(w.owner.ID, "sketch.png", "image/png", 3)
		notes := w.uploaded(w.owner.ID, "notes.txt", "text/plain", 5)
		bobs := w.uploaded(bob, "bob.png", "image/png", 3)
		attachedTo := func(fileID string) []core.Attachment {
			t.Helper()
			var atts []core.Attachment
			if err := w.db().List(ctx, &atts, store.Where(store.Eq("file_id", fileID))); err != nil {
				t.Fatal(err)
			}
			return atts
		}
		madeNamed := func(title string) int {
			t.Helper()
			n, err := w.db().Count(ctx, "tasks", store.Eq("title", title))
			if err != nil {
				t.Fatal(err)
			}
			return n
		}

		t.Run("the files and links come with it", func(t *testing.T) {
			made := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Boss design",
				"attachments": []M{{"file": sketch}, {"file": notes}},
				"links":       []M{{"url": "https://example.com/boss", "title": "Sketches"}}}).Ref
			for _, f := range []string{sketch, notes} {
				atts := attachedTo(f)
				if len(atts) != 1 || atts[0].SubjectType != "task" || atts[0].SubjectID != made || atts[0].TaskID != made {
					t.Fatalf("file %s is attached as %+v, want once, to the task", f, atts)
				}
			}
			var links []core.TaskLink
			if err := w.db().List(ctx, &links, store.Where(store.Eq("task_id", made))); err != nil {
				t.Fatal(err)
			}
			if len(links) != 1 || links[0].Kind != core.LinkURL || links[0].URL != "https://example.com/boss" || links[0].Title != "Sketches" {
				t.Fatalf("the task's links are %+v", links)
			}
		})

		t.Run("someone else's upload is refused, and nothing is made", func(t *testing.T) {
			ann := w.person("ann")
			fresh := w.uploaded(ann, "fresh.png", "image/png", 3)
			e := w.refused(engine.CodeNotFound, ann, "task.create", M{"project": "SVA", "title": "Boss art",
				"attachments": []M{{"file": fresh}, {"file": bobs}}})
			if e.Field != "file" {
				t.Errorf("the refusal names %q, want file", e.Field)
			}
			if n := madeNamed("Boss art"); n != 0 {
				t.Errorf("%d tasks were made", n)
			}
			if atts := attachedTo(fresh); len(atts) != 0 {
				t.Errorf("the caller's own file was attached all the same: %+v", atts)
			}
		})

		t.Run("a link it cannot take refuses the create", func(t *testing.T) {
			e := w.refused(engine.CodeInvalid, w.owner.ID, "task.create", M{"project": "SVA", "title": "Boss music",
				"links": []M{{"title": "nowhere"}}})
			if e.Field != "url" {
				t.Errorf("the refusal names %q, want url", e.Field)
			}
			if n := madeNamed("Boss music"); n != 0 {
				t.Errorf("%d tasks were made", n)
			}
		})
	})
}

// TestATaskMadeWithAMessage: task.create's message is a first comment by
// the creator, in the same change. The assignee is given the task with
// it: their one item is the assignment, about the message, and an agent's
// run is handed the message whole. Without an assignee it is just the
// first comment.
func TestATaskMadeWithAMessage(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		alpha := w.agent("alpha")
		mia := w.person("mia")
		comp := w.computer(w.owner.ID, "SVA")
		message := "Draw the boss\n\nBig, **red**, with a sword. " + strings.Repeat("More detail. ", 40)
		key := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Draw the boss", "assignee": "@alpha", "message": message}).Key
		cms := w.commentsOn(key)
		if len(cms) != 1 || cms[0].Body != message || cms[0].AuthorID != w.owner.ID {
			t.Fatalf("the first comment: %+v", cms)
		}
		if in := w.inbox(alpha); len(in) != 1 || in[0].Type != core.NoteAssigned || in[0].EntityType != "comment" || in[0].EntityID != cms[0].ID {
			t.Fatalf("the agent's items: %+v", in)
		}
		c := w.claim(comp)
		if len(c.Items) != 1 || c.Items[0].Type != core.NoteAssigned || c.Items[0].Text != message {
			t.Fatalf("the run is handed %+v", c.Items)
		}

		given := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Ink it", "assignee": "@mia", "message": "Ink the boss."}).Key
		if in := w.inbox(mia); len(in) != 1 || in[0].Type != core.NoteAssigned || in[0].Snippet != "Ink the boss." {
			t.Fatalf("the person's items: %+v", in)
		}
		plain := w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Notes", "message": "Just notes."}).Key
		if cms := w.commentsOn(plain); len(cms) != 1 || cms[0].Body != "Just notes." || len(w.commentsOn(given)) != 1 {
			t.Fatalf("the first comment without an assignee: %+v", cms)
		}
		if n := len(w.runsOf(alpha)); n != 1 {
			t.Fatalf("%d runs of the agent", n)
		}
	})
}
