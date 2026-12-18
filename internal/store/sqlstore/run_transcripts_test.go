package sqlstore_test

import (
	"context"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/store/sqlstore"
)

// TestUpgradeGivesRunsTheirTranscripts: version 44 runs on a database with
// runs in it; each reads as before, with nothing said of its model, files
// or stop, and takes a transcript after.
func TestUpgradeGivesRunsTheirTranscripts(t *testing.T) {
	for _, d := range []sqlstore.Dialect{sqlstore.SQLite, sqlstore.Postgres} {
		t.Run(d.Name, func(t *testing.T) {
			ctx := context.Background()
			st := openAtVersion(t, d, 43)
			ws := core.Workspace{ID: id.New(), Slug: "games", Name: "Games", CreatedAt: 1, UpdatedAt: 1}
			agent := core.User{ID: id.New(), Kind: core.KindPerson, Name: "Aram", CreatedAt: 1, UpdatedAt: 1}
			if err := st.Insert(ctx, ws); err != nil {
				t.Fatal(err)
			}
			// The person as version 43 has them, without today's later columns.
			if err := st.Exec(ctx, "INSERT INTO users (id, kind, name, created_at, updated_at) VALUES ('"+agent.ID+"', 'person', 'Aram', 1, 1)"); err != nil {
				t.Fatal(err)
			}
			task, project := id.New(), id.New()
			// The conversation as that version has it, without today's later columns.
			conv := core.AgentSession{ID: id.New()}
			if err := st.Exec(ctx, "INSERT INTO conversations (id, workspace_id, kind, task_id, agent_id, project_id, program, native_session, session_state, "+
				"folder_label, generation, created_at, updated_seq) VALUES ('"+conv.ID+"', '"+ws.ID+"', 'task', '"+task+"', '"+agent.ID+"', '"+project+"', '', '', 'none', '', 0, 1, 0)"); err != nil {
				t.Fatal(err)
			}
			run := id.New()
			if err := st.Exec(ctx, "INSERT INTO runs (id, workspace_id, conversation_id, agent_id, task_id, project_id, state, line, requested_at, stop_requested_at, summary, updated_seq) "+
				"VALUES ('"+run+"', '"+ws.ID+"', '"+conv.ID+"', '"+agent.ID+"', '"+task+"', '"+project+"', 'stopped', '"+run+"', 1, 2, 'Stopped.', 1)"); err != nil {
				t.Fatal(err)
			}
			if err := st.MigrateTo(ctx, 0); err != nil {
				t.Fatal(err)
			}
			db := st.In(ws.ID)
			var r core.Run
			if err := db.Get(ctx, &r, store.Eq("id", run)); err != nil {
				t.Fatal(err)
			}
			if r.Summary != "Stopped." || r.Model != "" || r.Files != nil || r.FilesMore != 0 || r.Forced || r.ForcedAt != 0 || r.StopConfirmed != nil || r.Usage != nil {
				t.Fatalf("a run kept from before: %+v", r)
			}
			item := core.RunItem{WorkspaceID: ws.ID, RunID: run, Ordinal: 1, Rev: 1, Kind: core.ItemText, State: core.ItemOK, Body: "words"}
			head := core.RunTranscript{RunID: run, WorkspaceID: ws.ID, Rev: 1}
			for _, row := range []any{item, head} {
				if err := db.Insert(ctx, row); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
