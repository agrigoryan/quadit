package sqlstore_test

import (
	"context"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/store/sqlstore"
)

// TestUpgradeGivesEachRunItsLine: version 43 gives every run kept before
// its line: the first run of the continuations it goes on from, itself for
// a run that goes on from none, or from a run not kept.
func TestUpgradeGivesEachRunItsLine(t *testing.T) {
	for _, d := range []sqlstore.Dialect{sqlstore.SQLite, sqlstore.Postgres} {
		t.Run(d.Name, func(t *testing.T) {
			ctx := context.Background()
			st := openAtVersion(t, d, 42)
			ws := core.Workspace{ID: id.New(), Slug: "games", Name: "Games", CreatedAt: 1, UpdatedAt: 1}
			agent := core.User{ID: id.New(), Kind: core.KindPerson, Name: "Aram", CreatedAt: 1, UpdatedAt: 1}
			if err := st.Insert(ctx, ws); err != nil {
				t.Fatal(err)
			}
			// The person as version 42 has them, without today's later columns.
			if err := st.Exec(ctx, "INSERT INTO users (id, kind, name, created_at, updated_at) VALUES ('"+agent.ID+"', 'person', 'Aram', 1, 1)"); err != nil {
				t.Fatal(err)
			}
			task, project := id.New(), id.New()
			// The conversation as that version has it, without today's later columns.
			conv := core.Conversation{ID: id.New()}
			if err := st.Exec(ctx, "INSERT INTO conversations (id, workspace_id, kind, task_id, agent_id, project_id, program, native_session, session_state, "+
				"folder_label, generation, created_at, updated_seq) VALUES ('"+conv.ID+"', '"+ws.ID+"', 'task', '"+task+"', '"+agent.ID+"', '"+project+"', '', '', 'none', '', 0, 1, 0)"); err != nil {
				t.Fatal(err)
			}
			first, second, third, other, orphan := id.New(), id.New(), id.New(), id.New(), id.New()
			for _, r := range [][2]string{{first, ""}, {second, first}, {third, second}, {other, ""}, {orphan, id.New()}} {
				continues := "NULL"
				if r[1] != "" {
					continues = "'" + r[1] + "'"
				}
				if err := st.Exec(ctx, "INSERT INTO runs (id, workspace_id, conversation_id, agent_id, task_id, project_id, state, continues_run, requested_at, updated_seq) "+
					"VALUES ('"+r[0]+"', '"+ws.ID+"', '"+conv.ID+"', '"+agent.ID+"', '"+task+"', '"+project+"', 'done', "+continues+", 1, 1)"); err != nil {
					t.Fatal(err)
				}
			}
			if err := st.MigrateTo(ctx, 0); err != nil {
				t.Fatal(err)
			}
			want := map[string]string{first: first, second: first, third: first, other: other, orphan: orphan}
			for run, line := range want {
				var r core.Run
				if err := st.In(ws.ID).Get(ctx, &r, store.Eq("id", run)); err != nil {
					t.Fatal(err)
				}
				if r.Line != line {
					t.Errorf("run %s: line %q, want %q", run, r.Line, line)
				}
			}
		})
	}
}
