package sqlstore_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/store/sqlstore"
)

// looksLikeAnID tells an id the database gave from none.
func looksLikeAnID(s string) bool { return id.Valid(s) }

// TestUpgradeGivesListenersIDsAndKeepsOneOfEach: version 38 gives each
// listener an id, keeps the one heard from last where two rows were the
// same listener, and from then on refuses a second listener of the same
// agent and project, or of the same agent and everything else. A listener
// in an archive from before it, loaded on a restore, is given an id too.
func TestUpgradeGivesListenersIDsAndKeepsOneOfEach(t *testing.T) {
	for _, d := range []sqlstore.Dialect{sqlstore.SQLite, sqlstore.Postgres} {
		t.Run(d.Name, func(t *testing.T) {
			ctx := context.Background()
			st := openWritableAt(t, d, 37)
			e := engine.New(st, nil)
			ws, owner, err := e.Bootstrap(ctx, engine.BootstrapArgs{OwnerName: "Aram", OwnerEmail: "aram@example.com", OwnerHandle: "aram", WorkspaceSlug: "games", WorkspaceName: "Games"})
			if err != nil {
				t.Fatal(err)
			}
			do := func(typ string, args string) string {
				t.Helper()
				res, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: owner.ID}, engine.Change{ID: id.New(), Type: typ, Args: []byte(args)})
				if err != nil {
					t.Fatalf("%s: %v", typ, err)
				}
				return res.Ref
			}
			coder := do("agent.create", `{"name": "Coder", "handle": "coder"}`)
			project := do("project.create", `{"key": "SVA", "name": "Samurai vs Alien"}`)
			for i, of := range []string{"NULL", "NULL", "'" + project + "'", "'" + project + "'"} {
				if err := st.Exec(ctx, fmt.Sprintf(`INSERT INTO listeners (workspace_id, agent_id, project_id, lease, lease_until, heard_at, held_by)
					VALUES ('%s', '%s', %s, 'LEASE%d', 0, %d, '')`, ws.ID, coder, of, i, 100+i)); err != nil {
					t.Fatal(err)
				}
			}
			upgrade(t, st)

			db := st.In(ws.ID)
			var listeners []core.Listener
			if err := db.List(ctx, &listeners, store.Q{Order: "heard_at"}); err != nil {
				t.Fatal(err)
			}
			if len(listeners) != 2 || listeners[0].Lease != "LEASE1" || listeners[1].Lease != "LEASE3" {
				t.Fatalf("after the upgrade the listeners are %+v, want the last heard of each", listeners)
			}
			for _, l := range listeners {
				if !looksLikeAnID(l.ID) || l.ID == listeners[0].ID && l != listeners[0] {
					t.Fatalf("listener ids %q and %q", listeners[0].ID, listeners[1].ID)
				}
			}
			for _, again := range []core.Listener{
				{ID: id.New(), AgentID: coder, Lease: "AGAIN", HeldBy: ""},
				{ID: id.New(), AgentID: coder, ProjectID: project, Lease: "AGAIN"},
			} {
				if err := db.Insert(ctx, again); !errors.Is(err, store.ErrConflict) {
					t.Fatalf("a second listener of %q was not refused: %v", again.ProjectID, err)
				}
			}

			// An archive's listener from before version 38 has no id.
			if _, err := db.Delete(ctx, "listeners"); err != nil {
				t.Fatal(err)
			}
			old := map[string]any{"workspace_id": ws.ID, "agent_id": coder, "lease": "OLD", "lease_until": 1, "heard_at": 1, "held_by": "a chat"}
			if err := st.Load(ctx, "listeners", []map[string]any{old, {"workspace_id": ws.ID, "agent_id": coder, "project_id": project, "lease": "OLD2"}}); err != nil {
				t.Fatal(err)
			}
			if err := db.List(ctx, &listeners, store.Q{}); err != nil || len(listeners) != 2 || !looksLikeAnID(listeners[0].ID) || !looksLikeAnID(listeners[1].ID) {
				t.Fatalf("the archive's listeners loaded as %+v, %v", listeners, err)
			}
			// A restore of an archive from before version 25 makes listeners
			// again with that version's own INSERT, which names no id.
			if _, err := db.Delete(ctx, "listeners"); err != nil {
				t.Fatal(err)
			}
			if err := st.Exec(ctx, fmt.Sprintf(`INSERT INTO listeners (workspace_id, agent_id, lease, lease_until, heard_at, held_by)
				VALUES ('%s', '%s', 'V25', 0, 0, '')`, ws.ID, coder)); err != nil {
				t.Fatal(err)
			}
			if err := db.List(ctx, &listeners, store.Q{}); err != nil || len(listeners) != 1 || !looksLikeAnID(listeners[0].ID) {
				t.Fatalf("a listener made by version 25's statement is %+v, %v", listeners, err)
			}
		})
	}
}
