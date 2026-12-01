package engine_test

import (
	"context"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestCommentsOnAnEpic: a comment can be on an epic, as on a task or a
// page: it tells those it mentions (an agent among them), those it answers
// in its thread and the epic's watchers, never its author; its events are
// the epic's; it carries files; its thread is resolved, edited and
// deleted as any other. What only a task or a page has is refused.
func TestCommentsOnAnEpic(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		ctx := context.Background()
		ann, bob, coder := w.person("ann"), w.person("bob"), w.agent("coder")
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		w.do(w.owner.ID, "task.create", M{"project": "SVA", "title": "Explosion"})
		epic := w.do(w.owner.ID, "epic.create", M{"project": "SVA", "name": "Combat"}).Ref
		w.do(ann, "watch.set", M{"type": "epic", "subject": epic})
		itemOf := func(t *testing.T, userID, commentID string) (core.Notification, bool) {
			t.Helper()
			for _, n := range w.inbox(userID) {
				if n.EntityID == commentID {
					return n, true
				}
			}
			return core.Notification{}, false
		}
		told := func(t *testing.T, userID, commentID, typ string, addressed bool) {
			t.Helper()
			n, ok := itemOf(t, userID, commentID)
			if !ok {
				t.Fatalf("not told of the comment")
			}
			if n.Type != typ || n.Addressed != addressed || n.EpicID != epic || n.Title != "Combat" || n.TaskID != "" {
				t.Errorf("told %+v, want %s addressed %v about the epic", n, typ, addressed)
			}
		}
		file := core.File{ID: id.New(), WorkspaceID: w.ws.ID, Name: "plan.png", ContentType: "image/png", Size: 3, StorageKey: "k/" + id.New(),
			State: core.FileReady, UploadedBy: w.owner.ID, CreatedAt: w.e.Now()}
		if err := st.Write(ctx, w.ws.ID, func(tx store.Tx) error { return tx.Insert(ctx, file) }); err != nil {
			t.Fatal(err)
		}

		var first string
		t.Run("it mentions, tells watchers, carries files, and is the epic's", func(t *testing.T) {
			res := w.do(w.owner.ID, "comment.create", M{"epic": "Combat", "body": "@bob and @coder: the plan is attached", "attachments": []M{{"file": file.ID}}})
			first = res.Ref
			cm := w.comment(first)
			if cm.EpicID != epic || cm.SubjectType != "epic" || cm.SubjectID != epic || cm.TaskID != "" || cm.DocID != "" {
				t.Fatalf("the comment is %+v", cm)
			}
			told(t, bob, first, core.NoteMentioned, true)
			told(t, coder, first, core.NoteMentioned, true)
			told(t, ann, first, core.NoteComment, false)
			if _, ok := itemOf(t, w.owner.ID, first); ok {
				t.Error("the author was told of their own comment")
			}
			var created *core.Event
			for i, ev := range res.Events {
				if ev.Type == "comment.created" {
					created = &res.Events[i]
				}
			}
			if created == nil || created.ScopeType != "epic" || created.ScopeID != epic || created.ProjectID == "" {
				t.Fatalf("the comment's event is %+v", created)
			}
			var atts []core.Attachment
			if err := w.db().List(ctx, &atts, store.Where(store.Eq("subject_id", first))); err != nil {
				t.Fatal(err)
			}
			if len(atts) != 1 || atts[0].FileID != file.ID || atts[0].TaskID != "" {
				t.Errorf("the comment's files are %+v", atts)
			}
		})
		t.Run("a reply answers the thread and stays on the epic", func(t *testing.T) {
			reply := w.do(bob, "comment.create", M{"parent": first, "body": "Looks right."}).Ref
			if cm := w.comment(reply); cm.EpicID != epic || cm.ParentID != first || cm.SubjectType != "epic" {
				t.Fatalf("the reply is %+v", cm)
			}
			told(t, w.owner.ID, reply, core.NoteReplied, true)
			w.refused(engine.CodeNotFound, bob, "comment.create", M{"parent": first, "task": "SVA-1", "body": "Elsewhere."})
		})
		t.Run("it is resolved, edited and deleted as any comment", func(t *testing.T) {
			w.do(bob, "comment.update", M{"id": first, "resolved": true})
			if cm := w.comment(first); cm.ResolvedAt == 0 {
				t.Error("the thread is not resolved")
			}
			w.do(w.owner.ID, "comment.update", M{"id": first, "body": "The plan, attached."})
			res := w.do(w.owner.ID, "comment.delete", M{"id": first})
			for _, ev := range res.Events {
				if ev.EntityType == "comment" && (ev.ScopeType != "epic" || ev.ScopeID != epic) {
					t.Errorf("%s is in %s %s", ev.Type, ev.ScopeType, ev.ScopeID)
				}
			}
		})
		t.Run("what only a task or a page has is refused", func(t *testing.T) {
			w.refused(engine.CodeInvalid, w.owner.ID, "comment.create", M{"epic": epic, "body": "Done.", "kind": "result"})
			w.refused(engine.CodeInvalid, w.owner.ID, "comment.create", M{"epic": epic, "body": "Yours.", "waiting_on": "@bob"})
			w.refused(engine.CodeInvalid, w.owner.ID, "comment.create", M{"epic": epic, "task": "SVA-1", "body": "Both."})
			w.refused(engine.CodeNotFound, w.owner.ID, "comment.create", M{"epic": "Nope", "body": "Where?"})
		})
	})
}

// TestAnEpicsCommentsAreFoundWhileTheEpicIs: search finds a comment on an
// epic, not while the epic is in the trash, again once it is restored, and
// after the index is made again from the rows.
func TestAnEpicsCommentsAreFoundWhileTheEpicIs(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		w := newWorld(t, st)
		w.do(w.owner.ID, "project.create", M{"key": "SVA", "name": "Samurai vs Alien"})
		epic := w.do(w.owner.ID, "epic.create", M{"project": "SVA", "name": "Combat"}).Ref
		cm := w.do(w.owner.ID, "comment.create", M{"epic": epic, "body": "the wombat boss"}).Ref
		found := func() bool {
			t.Helper()
			hits, err := w.db().Search(context.Background(), store.SearchQuery{Text: "wombat", Viewer: w.owner.ID})
			if err != nil {
				t.Fatal(err)
			}
			for _, h := range hits {
				if h.EntityID == cm {
					return true
				}
			}
			return false
		}
		if !found() {
			t.Fatal("the comment is not found")
		}
		w.do(w.owner.ID, "epic.delete", M{"id": epic})
		if found() {
			t.Error("the comment is found while its epic is in the trash")
		}
		w.do(w.owner.ID, "epic.restore", M{"id": epic})
		if !found() {
			t.Error("the comment is not found once its epic is restored")
		}
		// Lost from the index, as after a restore from a backup, and made again.
		if err := st.Write(context.Background(), w.ws.ID, func(tx store.Tx) error { return tx.Unindex(context.Background(), cm) }); err != nil {
			t.Fatal(err)
		}
		if found() {
			t.Fatal("the comment is still found once taken out of the index")
		}
		if err := w.e.Reindex(context.Background(), w.ws.ID); err != nil {
			t.Fatal(err)
		}
		if !found() {
			t.Error("the comment is not found after the index is made again")
		}
	})
}
