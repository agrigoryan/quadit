package sqlstore_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/store/sqlstore"
)

// TestUpgradeMakesRoomForCommentsAndLinksOnEpics: version 35 lets a
// comment be on an epic and a link be from one, which on SQLite makes the
// comments and the links tables again. Every comment, reply and link
// comes through as it was, and the events of epics and their milestones,
// which were the project's, become the epic's own timeline. A link is from
// exactly one of a task and an epic.
func TestUpgradeMakesRoomForCommentsAndLinksOnEpics(t *testing.T) {
	for _, d := range []sqlstore.Dialect{sqlstore.SQLite, sqlstore.Postgres} {
		t.Run(d.Name, func(t *testing.T) {
			ctx := context.Background()
			st := openWritableAt(t, d, 34)
			e := engine.New(st, nil)
			ws, owner, err := e.Bootstrap(ctx, engine.BootstrapArgs{OwnerName: "Aram", OwnerEmail: "aram@example.com", OwnerHandle: "aram", WorkspaceSlug: "games", WorkspaceName: "Games"})
			if err != nil {
				t.Fatal(err)
			}
			do := func(typ string, args map[string]any) string {
				t.Helper()
				raw, _ := json.Marshal(args)
				res, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: owner.ID}, engine.Change{ID: id.New(), Type: typ, Args: raw})
				if err != nil {
					t.Fatalf("%s: %v", typ, err)
				}
				return res.Ref
			}
			project := do("project.create", map[string]any{"key": "SVA", "name": "Game"})
			epic := do("epic.create", map[string]any{"project": "SVA", "name": "Launch"})
			milestone := do("milestone.create", map[string]any{"epic": epic, "name": "Beta"})
			do("task.create", map[string]any{"project": "SVA", "title": "Boss fight"})
			first := do("comment.create", map[string]any{"task": "SVA-1", "body": "Start here"})
			reply := do("comment.create", map[string]any{"parent": first, "body": "Done"})
			link := do("link.set", map[string]any{"task": "SVA-1", "kind": "url", "url": "https://example.com/spec"})
			// Written where the engine of before wrote them: in the project.
			if err := st.Exec(ctx, `UPDATE events SET scope_type = 'project', scope_id = project_id WHERE entity_type IN ('epic', 'milestone')`); err != nil {
				t.Fatal(err)
			}

			upgrade(t, st)
			db := st.In(ws.ID)
			var cm core.Comment
			if err := db.Get(ctx, &cm, store.Eq("id", reply)); err != nil {
				t.Fatal(err)
			}
			if cm.ParentID != first || cm.Body != "Done" || cm.SubjectType != "task" {
				t.Errorf("the reply came through as %+v", cm)
			}
			var l core.TaskLink
			if err := db.Get(ctx, &l, store.Eq("id", link)); err != nil {
				t.Fatal(err)
			}
			if l.URL != "https://example.com/spec" || l.TaskID == "" {
				t.Errorf("the link came through as %+v", l)
			}
			var evs []core.Event
			if err := db.List(ctx, &evs, store.Where(store.In("entity_id", []string{epic, milestone}))); err != nil {
				t.Fatal(err)
			}
			if len(evs) != 2 {
				t.Fatalf("%d events of the epic and its milestone, want 2", len(evs))
			}
			for _, ev := range evs {
				if ev.ScopeType != "epic" || ev.ScopeID != epic || ev.ProjectID != project {
					t.Errorf("the %s event is in %s %s of project %s, want the epic's timeline", ev.EntityType, ev.ScopeType, ev.ScopeID, ev.ProjectID)
				}
			}
			// The new places are there: a comment on the epic, a link from it.
			onEpic := core.Comment{ID: id.New(), WorkspaceID: ws.ID, EpicID: epic, SubjectType: "epic", SubjectID: epic, Kind: core.CommentPlain,
				AuthorID: owner.ID, Body: "Looks good", CreatedAt: 1, CreatedSeq: 1, UpdatedSeq: 1}
			if err := db.Insert(ctx, onEpic); err != nil {
				t.Fatalf("a comment on an epic: %v", err)
			}
			fromEpic := core.TaskLink{ID: id.New(), WorkspaceID: ws.ID, EpicID: epic, Kind: core.LinkURL, URL: "https://example.com/plan", CreatedBy: owner.ID, CreatedAt: 1, UpdatedAt: 1, UpdatedSeq: 1}
			if err := db.Insert(ctx, fromEpic); err != nil {
				t.Fatalf("a link from an epic: %v", err)
			}
			// A link is from a task or an epic: neither, or both, is refused.
			orphan := fromEpic
			orphan.ID, orphan.EpicID = id.New(), ""
			if err := db.Insert(ctx, orphan); err == nil {
				t.Error("a link from nothing was stored")
			}
			both := fromEpic
			both.ID, both.TaskID = id.New(), l.TaskID
			if err := db.Insert(ctx, both); err == nil {
				t.Error("a link from a task and an epic at once was stored")
			}
		})
	}
}
