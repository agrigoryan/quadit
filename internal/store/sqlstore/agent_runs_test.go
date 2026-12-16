package sqlstore_test

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/store/sqlstore"
)

// TestUpgradeKeepsCommentsAndInboxItemsAsTheyWere: version 27 only adds
// what a runner recorded and whether an item was addressed, so the rows of
// before read as they were (a listener no runner holds is upgraded with
// them, until version 39 drops listeners); and an inbox item is addressed
// when its type is made only for its member (an assignment, version 28),
// not when a follower hears it too (a comment).
func TestUpgradeKeepsCommentsAndInboxItemsAsTheyWere(t *testing.T) {
	for _, d := range []sqlstore.Dialect{sqlstore.SQLite, sqlstore.Postgres} {
		t.Run(d.Name, func(t *testing.T) {
			ctx := context.Background()
			st := openWritableAt(t, d, 26)
			e := engine.New(st, nil)
			ws, owner, err := e.Bootstrap(ctx, engine.BootstrapArgs{OwnerName: "Aram", OwnerEmail: "aram@example.com", OwnerHandle: "aram", WorkspaceSlug: "games", WorkspaceName: "Games"})
			if err != nil {
				t.Fatal(err)
			}
			do := func(actor, typ string, args map[string]any) string {
				t.Helper()
				raw, _ := json.Marshal(args)
				res, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: actor}, engine.Change{ID: id.New(), Type: typ, Args: raw})
				if err != nil {
					t.Fatalf("%s: %v", typ, err)
				}
				return res.Ref
			}
			project := do(owner.ID, "project.create", map[string]any{"key": "SVA", "name": "Game"})
			coder := do(owner.ID, "agent.create", map[string]any{"program": "claude", "name": "Coder", "handle": "coder"})
			mia := core.User{ID: id.New(), Kind: core.KindPerson, Name: "Mia", Email: "mia@example.com", CreatedAt: 1, UpdatedAt: 1}
			if err := st.Insert(ctx, mia); err != nil {
				t.Fatal(err)
			}
			do(owner.ID, "member.add", map[string]any{"user": mia.ID, "handle": "mia"})
			task := do(owner.ID, "task.create", map[string]any{"project": "SVA", "title": "Boss fight"})
			do(owner.ID, "task.update", map[string]any{"id": task, "assignee": mia.ID})
			comment := do(mia.ID, "comment.create", map[string]any{"task": task, "body": "Done: the boss fights back"})
			until, heard := time.Now().Add(time.Minute).UnixMilli(), time.Now().UnixMilli()
			if err := st.Exec(ctx, fmt.Sprintf(`INSERT INTO listeners (workspace_id, agent_id, project_id, lease, lease_until, heard_at, held_by, handed_seq)
				VALUES ('%s', '%s', '%s', 'KQ7MX4PA', %d, %d, 'a chat', 7)`, ws.ID, coder, project, until, heard)); err != nil {
				t.Fatal(err)
			}
			db := st.In(ws.ID)
			var commentBefore core.Comment
			if err := db.Get(ctx, &commentBefore, store.Eq("id", comment)); err != nil {
				t.Fatal(err)
			}
			var notesBefore []core.Notification
			if err := db.List(ctx, &notesBefore, store.Q{Order: "seq"}); err != nil {
				t.Fatal(err)
			}
			if len(notesBefore) == 0 {
				t.Fatal("the workspace has no inbox items to upgrade")
			}
			// What the engine of now says of them is in a column the database
			// of before has not: after the upgrade it reads true for the
			// types made only for their member (version 28), false for the
			// rest, which a follower hears too.
			byNature := []string{core.NoteAssigned, core.NoteMentioned, core.NoteWaitingOn, core.NoteAsked, core.NotePicked, core.NoteUnclear, core.NoteReplied}
			kinds := map[bool]int{}
			for i, n := range notesBefore {
				notesBefore[i].Addressed = slices.Contains(byNature, n.Type)
				kinds[notesBefore[i].Addressed]++
			}
			if kinds[true] == 0 || kinds[false] == 0 {
				t.Fatalf("the workspace's inbox items are not of both kinds: %+v", notesBefore)
			}

			upgrade(t, st)
			var commentAfter core.Comment
			if err := db.Get(ctx, &commentAfter, store.Eq("id", comment)); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(commentAfter, commentBefore) {
				t.Errorf("after the upgrade the comment is %+v, want %+v", commentAfter, commentBefore)
			}
			var notesAfter []core.Notification
			if err := db.List(ctx, &notesAfter, store.Q{Order: "seq"}); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(notesAfter, notesBefore) {
				t.Errorf("after the upgrade the inbox items are %+v, want %+v", notesAfter, notesBefore)
			}
		})
	}
}
