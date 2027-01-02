package sqlstore

import (
	"context"
	"testing"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
)

// chosenProgramSchema is the version from which a model chosen says which
// program's it is.
const chosenProgramSchema = 79

// TestAModelChosenIsOfItsAgentsProgram: a model kept for a task, a chat or
// a schedule from before was one of its agent's program, and says so after
// the upgrade. One nobody is there for says nothing any more, and a level
// alone is of no program.
func TestAModelChosenIsOfItsAgentsProgram(t *testing.T) {
	for _, d := range []Dialect{SQLite, Postgres} {
		t.Run(d.Name, func(t *testing.T) {
			ctx := context.Background()
			b := newBeforeMainChats(t, d)
			if err := b.s.MigrateTo(ctx, chosenProgramSchema-1); err != nil {
				t.Fatal(err)
			}
			b.exec(`UPDATE members SET program = 'codex' WHERE user_id = ?`, b.agent)
			status := id.New()
			b.exec(`INSERT INTO statuses (id, workspace_id, project_id, name, category, rank, is_default, created_at, updated_seq) VALUES (?, ?, ?, 'Todo', 'unstarted', 'a', TRUE, 1, 1)`, status, b.ws, b.aaa)
			task := func(number int, assignee any, model, effort string) string {
				tk, th := id.New(), id.New()
				b.exec(`INSERT INTO threads (id, workspace_id, project_id, kind, created_at) VALUES (?, ?, ?, 'task', 1)`, th, b.ws, b.aaa)
				b.exec(`INSERT INTO tasks (id, workspace_id, thread_id, project_id, number, key, title, status_id, rank, created_by, created_at, updated_at, created_seq, updated_seq, activity_seq, assignee_id, model, effort, model_by)
					VALUES (?, ?, ?, ?, ?, ?, 'T', ?, 'a', ?, 1, 1, 1, 1, 1, ?, ?, ?, ?)`, tk, b.ws, th, b.aaa, number, "AAA-"+string(rune('0'+number)), status, b.person, assignee, model, effort, b.person)
				return tk
			}
			chosen, level, nobodys := task(1, b.agent, "astra", "high"), task(2, b.agent, "", "high"), task(3, nil, "astra", "")
			b.exec(`UPDATE chats SET model = 'luna', agent_id = ? WHERE project_id = ?`, b.agent, b.aaa)
			b.exec(`INSERT INTO schedules (id, workspace_id, chat_id, person_id, created_by, body, timing, created_at, updated_seq, model) SELECT ?, workspace_id, id, ?, ?, 'Look', '{}', 1, 1, 'astra' FROM chats WHERE project_id = ?`,
				id.New(), b.person, b.person, b.aaa)

			if err := b.s.MigrateTo(ctx, 0); err != nil {
				t.Fatal(err)
			}
			for tk, want := range map[string]core.Task{
				chosen:  {Program: "codex", Model: "astra", Effort: "high", ModelBy: b.person},
				level:   {Effort: "high", ModelBy: b.person},
				nobodys: {},
			} {
				var got core.Task
				if err := b.s.Get(ctx, &got, store.Eq("id", tk)); err != nil {
					t.Fatal(err)
				}
				if got.Chosen() != want.Chosen() || got.ModelBy != want.ModelBy {
					t.Errorf("a task is for %+v by %q, want %+v by %q", got.Chosen(), got.ModelBy, want.Chosen(), want.ModelBy)
				}
			}
			var chat core.Chat
			if err := b.s.Get(ctx, &chat, store.Eq("project_id", b.aaa)); err != nil {
				t.Fatal(err)
			}
			var schedule core.Schedule
			if err := b.s.Get(ctx, &schedule, store.Eq("chat_id", string(chat.ID))); err != nil {
				t.Fatal(err)
			}
			if chat.Program != "codex" || chat.Model != "luna" || schedule.Program != "codex" || schedule.Model != "astra" {
				t.Errorf("the chat is for %+v, its schedule for %+v", chat.Chosen(), schedule.Chosen())
			}
		})
	}
}
